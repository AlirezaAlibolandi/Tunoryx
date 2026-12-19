package gateway

import (
	"container/heap"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"tunoryx/internal/feed"
)

type ImportIssue struct {
	Category string `json:"category,omitempty"`
	Position int    `json:"position"`
	Format   string `json:"format"`
	Protocol string `json:"protocol"`
	Reason   string `json:"reason"`
}

type ImportReport struct {
	Received      int           `json:"received"`
	Parsed        int           `json:"parsed"`
	Unique        int           `json:"unique"`
	Duplicates    int           `json:"duplicates"`
	Unsupported   int           `json:"unsupported"`
	Filtered      int           `json:"filtered"`
	Selected      int           `json:"selected"`
	Added         int           `json:"added"`
	AlreadyKnown  int           `json:"alreadyKnown"`
	Issues        []ImportIssue `json:"issues,omitempty"`
	OmittedIssues int           `json:"omittedIssues,omitempty"`
}

func (r *ImportReport) reject(position int, format, protocol, reason string) {
	r.Unsupported++
	if len(r.Issues) >= 10000 {
		r.OmittedIssues++
		return
	}
	category := "invalid"
	if strings.HasPrefix(strings.ToLower(reason), "unsupported") || strings.HasPrefix(reason, "XHTTP requires") {
		category = "unsupported"
	}
	r.Issues = append(r.Issues, ImportIssue{category, position, format, protocol, reason})
}

func importProtocol(s string) string {
	switch strings.ToLower(s) {
	case "http", "https", "socks", "socks5", "ss", "shadowsocks", "vless", "vmess", "trojan", "hysteria", "hysteria2", "hy2", "tuic":
		return strings.ToLower(s)
	default:
		return "unknown"
	}
}

func importCandidates(text string) ([]feed.Node, ImportReport, error) {
	var report ImportReport
	text = strings.TrimPrefix(strings.TrimSpace(text), "\ufeff")
	if !strings.Contains(text, "://") {
		if decoded, ok := feed.Decode(strings.Join(strings.Fields(text), "")); ok {
			text = decoded
		}
	}
	var candidates []feed.Node
	if feed.IsClash(text) {
		var rejected []feed.ClashIssue
		var err error
		candidates, rejected, err = feed.ClashIssues(text)
		if err != nil {
			return nil, report, err
		}
		report.Received = len(candidates) + len(rejected)
		for _, issue := range rejected {
			report.reject(issue.Position, "Clash", importProtocol(issue.Protocol), issue.Reason)
		}
	} else if strings.HasPrefix(strings.TrimSpace(text), "{") {
		var doc struct {
			Outbounds []json.RawMessage `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(text), &doc); err != nil {
			return nil, report, errors.New("invalid JSON subscription")
		}
		report.Received = len(doc.Outbounds)
		if report.Received == 0 {
			return nil, report, errors.New("no outbounds in JSON subscription")
		}
		for i, raw := range doc.Outbounds {
			n, err := feed.Native(raw)
			if err != nil {
				var metadata struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal(raw, &metadata)
				report.reject(i+1, "JSON", importProtocol(metadata.Type), err.Error())
			} else {
				candidates = append(candidates, n)
			}
		}
	} else {
		for index, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
				continue
			}
			report.Received++
			n, err := feed.Parse(line)
			if err != nil {
				protocol, _, _ := strings.Cut(line, "://")
				report.reject(index+1, "Link", importProtocol(protocol), err.Error())
				continue
			}
			if _, fragment, ok := strings.Cut(line, "#"); ok {
				if name, err := url.PathUnescape(fragment); err == nil && feed.FlagCountry(name) != "" {
					n.Country = feed.FlagCountry(name)
				}
			}
			candidates = append(candidates, n)
		}
	}
	report.Parsed = len(candidates)
	seen := make(map[string]bool, len(candidates))
	unique := candidates[:0]
	for _, n := range candidates {
		id := n.ImportKey()
		if seen[id] {
			report.Duplicates++
			continue
		}
		seen[id] = true
		unique = append(unique, n)
	}
	report.Unique = len(unique)
	return unique, report, nil
}

func (p *Pool) ImportDetailed(text string, ids map[string]bool, limit int, protocols []string) (ImportReport, error) {
	return p.ImportWithOwnership(text, ids, nil, limit, protocols)
}

func (p *Pool) ImportWithOwnership(text string, ids, added map[string]bool, limit int, protocols []string) (ImportReport, error) {
	candidates, report, err := importCandidates(text)
	if err != nil {
		return report, err
	}
	filtered := candidates[:0]
	for _, n := range candidates {
		allowed := len(protocols) == 0
		for _, protocol := range protocols {
			if strings.EqualFold(protocol, n.Type) {
				allowed = true
				break
			}
		}
		if !allowed || (limit > 0 && len(filtered) >= limit) {
			report.Filtered++
			continue
		}
		filtered = append(filtered, n)
	}
	candidates = filtered
	report.Selected = len(candidates)
	p.importMu.Lock()
	defer p.importMu.Unlock()
	for len(candidates) > 0 {
		chunk := candidates[:min(100, len(candidates))]
		candidates = candidates[len(chunk):]
		encoded := map[string]string{}
		pending := map[string]*entry{}
		p.mu.Lock()
		for _, n := range chunk {
			id := n.Key()
			if p.nodes[id] == nil {
				if existing := p.importIDs[n.ImportKey()]; p.nodes[existing] != nil {
					id = existing
				}
			}
			if p.nodes[id] != nil {
				report.AlreadyKnown++
				if ids != nil {
					ids[id] = true
				}
				continue
			}
			if len(p.nodes)+len(pending) >= 100000 {
				p.mu.Unlock()
				return report, errors.New("capacity reached")
			}
			b, _ := json.Marshal(n)
			encoded[id] = string(b)
			pending[id] = &entry{node: n, next: time.Now()}
		}
		p.mu.Unlock()
		if len(encoded) == 0 {
			continue
		}
		if err := p.db.PutBatch(encoded); err != nil {
			return report, err
		}
		p.mu.Lock()
		for id, n := range pending {
			p.nodes[id] = n
			p.importIDs[n.node.ImportKey()] = id
			if added != nil {
				added[id] = true
				n.sourceDisabled = true
			} else {
				heap.Push(&p.queue, n)
			}
			if ids != nil {
				ids[id] = true
			}
		}
		p.mu.Unlock()
		report.Added += len(pending)
	}
	p.mu.Lock()
	p.Rejected += report.Unsupported
	p.mu.Unlock()
	return report, nil
}
