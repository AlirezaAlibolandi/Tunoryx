package main

import "testing"

func TestDashboardPortFromEnv(t *testing.T) {
	for _, tc := range []struct {
		value   string
		want    int
		invalid bool
	}{
		{"", 9090, false}, {"9080", 9080, false}, {"1", 1, false}, {"65535", 65535, false},
		{"0", 0, true}, {"65536", 0, true}, {"-1", 0, true}, {"+9090", 0, true}, {" 9090", 0, true}, {"abc", 0, true}, {"99999999999999999999999", 0, true},
	} {
		got, err := dashboardPortFromEnv(9090, tc.value)
		if (err != nil) != tc.invalid || got != tc.want {
			t.Errorf("%q: got %d, %v", tc.value, got, err)
		}
	}
}

func TestDashboardHostFromEnv(t *testing.T) {
	for _, tc := range []struct {
		fallback, value, want string
		invalid               bool
	}{
		{"127.0.0.1", "", "127.0.0.1", false},
		{"192.168.1.2", "", "192.168.1.2", false},
		{"127.0.0.1", "0.0.0.0", "0.0.0.0", false},
		{"127.0.0.1", "::", "::", false},
		{"127.0.0.1", "localhost", "127.0.0.1", false},
		{"127.0.0.1", "192.168.1.3", "192.168.1.3", false},
		{"127.0.0.1", "example.com", "", true},
		{"127.0.0.1", "0.0.0.0:9090", "", true},
		{"127.0.0.1", " ", "", true},
	} {
		got, err := dashboardHostFromEnv(tc.fallback, tc.value)
		if (err != nil) != tc.invalid || got != tc.want {
			t.Errorf("%q: got %q, %v", tc.value, got, err)
		}
	}
}
