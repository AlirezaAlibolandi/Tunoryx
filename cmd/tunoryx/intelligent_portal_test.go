package main

import (
	"bytes"
	"strings"
	"testing"
	"tunoryx/internal/gateway"
)

func TestIntelligentPortalModeAndHistory(t *testing.T) {
	m := testCustomization(t)
	groups, options := m.routeCatalog()
	if !validPortalRoute("mode:intelligent", options) {
		t.Fatal("intelligent mode not in catalog")
	}
	record := &clientRecord{}
	const key = "primary/user/alice"
	for _, c := range []gateway.Connection{{IP: "192.0.2.1", Service: "openai"}, {IP: "192.0.2.2", Service: "youtube"}, {IP: "192.0.2.1", Service: "openai"}, {IP: "192.0.2.3", Service: "youtube"}} {
		recordPortalExit(record, key, "mode:intelligent", c)
	}
	history := record.RouteHistory[key]
	if len(history) != 3 || history[0].Service != "youtube" || history[0].PreviousIP != "192.0.2.2" || history[1].Reason != "first" {
		t.Fatal(history)
	}
	page := usagePage{Listener: "primary", Selected: "mode:intelligent", Groups: groups, Live: usageLive{Known: true, Route: "mode:intelligent", History: history, Exits: []gateway.ClientExitView{{IP: "192.0.2.1", Service: "openai", Behavior: "protected", Count: 1}}}}
	var out bytes.Buffer
	if err := personalPage.Execute(&out, page); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`value="mode:intelligent" selected`, `data-mode="intelligent"`, `data-v="Service">openai`, `data-v="Behavior">protected`, `Intelligent Auto`} {
		if !strings.Contains(out.String(), s) {
			t.Fatal("missing ", s)
		}
	}
}

func TestIntelligentAdministratorRules(t *testing.T) {
	m := testCustomization(t)
	m.pool.SetRoutingMode(gateway.RoutingIntelligent)
	v := defaultCustom(4)
	p, _, e := m.decision(&v, "primary", "", "alice", "chatgpt.com:443", "192.0.2.1:1234")
	if e != nil || p.Mode != gateway.RoutingIntelligent {
		t.Fatal(p, e)
	}
	policy := gateway.DefaultPolicy()
	policy.Mode = gateway.RoutingUnique
	policy.Regions = []string{"DE"}
	v.Profiles = append(v.Profiles, customProfile{"restricted", "Restricted", policy})
	v.Rules = []customRule{{Name: "Restricted", Type: "suffix", Value: "openai.com", Profile: "restricted", Enabled: true}, {Name: "Reject", Type: "domain", Value: "chatgpt.com", Profile: "reject", Enabled: true}}
	p, rule, e := m.decision(&v, "primary", "", "alice", "api.openai.com:443", "192.0.2.1:1234")
	if e != nil || rule != "Restricted" || p.Mode != gateway.RoutingUnique || len(p.Regions) != 1 || p.Regions[0] != "DE" {
		t.Fatal(p, rule, e)
	}
	if _, _, e = m.decision(&v, "primary", "", "alice", "chatgpt.com:443", "192.0.2.1:1234"); e == nil {
		t.Fatal("reject bypassed")
	}
}
