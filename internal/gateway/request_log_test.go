package gateway

import "testing"

func TestSafeLogDestination(t *testing.T) {
	for _, v := range []string{"user:password@example.com:443", "example.com/path:443", "example.com?token=abc:443"} {
		if safeDestination(v) != "" {
			t.Fatalf("unsafe destination accepted: %s", v)
		}
	}
	if got := safeDestination("EXAMPLE.COM:443"); got != "example.com:443" {
		t.Fatal(got)
	}
	if got := safeDestination("[2001:db8::1]:443"); got != "[2001:db8::1]:443" {
		t.Fatal(got)
	}
}
