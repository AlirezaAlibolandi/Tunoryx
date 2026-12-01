package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"tunoryx/internal/feed"
)

const countryTTL = 7 * 24 * time.Hour
const countryRetry = 10 * time.Minute
const countryCacheLimit = 65536
const countryProbeURL = "https://www.cloudflare.com/cdn-cgi/trace"

const countryCodes = " AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW "

type exitCountry struct {
	Code    string
	Checked time.Time
}

type countryCache struct {
	mu      sync.Mutex
	entries map[netip.Addr]exitCountry
}

var countryProbeSlots = make(chan struct{}, 4)

func validCountry(code string) bool {
	return len(code) == 2 && strings.Contains(countryCodes, " "+code+" ")
}

func (c exitCountry) valid(now time.Time) bool {
	return validCountry(c.Code) && !c.Checked.IsZero() && !c.Checked.After(now) && now.Sub(c.Checked) < countryTTL
}

func parseExitCountry(body string, expected netip.Addr) string {
	var ip netip.Addr
	var code string
	seenIP, seenCode := false, false
	for _, line := range strings.Split(body, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "ip":
			if seenIP {
				return ""
			}
			seenIP = true
			ip, _ = netip.ParseAddr(value)
		case "loc":
			if seenCode {
				return ""
			}
			seenCode = true
			code = strings.ToUpper(value)
		}
	}
	if !public(expected) || !ip.IsValid() || ip.Unmap() != expected.Unmap() || !validCountry(code) {
		return ""
	}
	return code
}

func (p *Pool) lookupExitCountry(ctx context.Context, node feed.Node, ip netip.Addr) exitCountry {
	ip = ip.Unmap()
	now := time.Now()
	c := &p.countries
	c.mu.Lock()
	if v, ok := c.entries[ip]; ok && (v.valid(now) || now.Sub(v.Checked) < countryRetry) {
		c.mu.Unlock()
		return v
	}
	select {
	case countryProbeSlots <- struct{}{}:
	default:
		c.mu.Unlock()
		return exitCountry{}
	}
	if c.entries == nil {
		c.entries = make(map[netip.Addr]exitCountry)
	}
	if len(c.entries) >= countryCacheLimit {
		for key, v := range c.entries {
			if !v.valid(now) && now.Sub(v.Checked) >= countryRetry {
				delete(c.entries, key)
			}
		}
		if len(c.entries) >= countryCacheLimit {
			for key := range c.entries {
				delete(c.entries, key)
				break
			}
		}
	}
	c.entries[ip] = exitCountry{Checked: now}
	c.mu.Unlock()
	defer func() { <-countryProbeSlots }()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return p.dial(WithTrafficCategory(ctx, "geoip_check"), node, addr)
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	result := exitCountry{Checked: now}
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, countryProbeURL, nil); err == nil {
		if resp, err := client.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if body, err := io.ReadAll(io.LimitReader(resp.Body, 4097)); err == nil && len(body) <= 4096 {
					result.Code = parseExitCountry(string(body), ip)
				}
			}
		}
	}
	c.mu.Lock()
	c.entries[ip] = result
	c.mu.Unlock()
	return result
}

func nodeRegion(n *entry) string {
	if n.ip.IsValid() && n.country.valid(time.Now()) {
		return n.country.Code
	}
	return "unknown"
}
