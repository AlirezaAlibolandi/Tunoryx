package main

import (
	"net/netip"
	"reflect"
	"testing"
)

func TestAdvertisedEndpoints(t *testing.T) {
	var ips []netip.Addr
	for _, s := range []string{"127.0.0.1", "192.168.1.20", "10.0.0.2", "192.168.1.20", "169.254.2.1", "fe80::1", "::1", "fd00::2", "203.0.113.5"} {
		ips = append(ips, netip.MustParseAddr(s))
	}
	preferred := netip.MustParseAddr("192.168.1.20")
	for _, tc := range []struct {
		bind string
		want []string
	}{
		{"0.0.0.0:7890", []string{"192.168.1.20:7890", "10.0.0.2:7890", "203.0.113.5:7890"}},
		{"[::]:9090", []string{"[fd00::2]:9090"}},
		{"10.0.0.2:7891", []string{"10.0.0.2:7891"}},
		{"127.0.0.1:7890", []string{"127.0.0.1:7890"}},
		{"invalid", []string{}},
	} {
		if got := advertisedEndpoints(tc.bind, ips, preferred); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.bind, got, tc.want)
		}
	}
	if got := advertisedEndpoints("0.0.0.0:7890", nil, preferred); len(got) != 0 {
		t.Fatal(got)
	}
}
