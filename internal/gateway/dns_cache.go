package gateway

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"
)

type dnsValue struct {
	ip      string
	expires time.Time
}
type dnsCache struct {
	mu       sync.Mutex
	values   map[string]dnsValue
	resolver func(context.Context, string) (string, error)
}

func newDNSCache(resolver func(context.Context, string) (string, error)) *dnsCache {
	return &dnsCache{values: map[string]dnsValue{}, resolver: resolver}
}
func (d *dnsCache) lookup(ctx context.Context, host string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !public(ip) {
			return "", errors.New("address denied")
		}
		return ip.Unmap().String(), nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	now := time.Now()
	d.mu.Lock()
	v, ok := d.values[host]
	d.mu.Unlock()
	if ok && now.Before(v.expires) {
		return v.ip, nil
	}
	ip, err := d.resolver(ctx, host)
	if err != nil {
		return "", err
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !public(addr) {
		return "", errors.New("address denied")
	}
	ip = addr.Unmap().String()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.values) >= 2048 {
		for k, v := range d.values {
			if !now.Before(v.expires) {
				delete(d.values, k)
			}
		}
		if len(d.values) >= 2048 {
			for k := range d.values {
				delete(d.values, k)
				break
			}
		}
	}
	d.values[host] = dnsValue{ip, now.Add(30 * time.Second)}
	return ip, nil
}
