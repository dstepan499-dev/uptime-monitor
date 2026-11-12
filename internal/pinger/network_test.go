package pinger

import (
	"context"
	"net/netip"
	"testing"
)

func TestValidateURL(t *testing.T) {
	for _, raw := range []string{"https://example.com", "http://example.com:80/path", "https://[2606:4700:4700::1111]/"} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{"", "ftp://example.com", "javascript:invalid", "https://user:password@example.com", "http://127.0.0.1", "http://10.0.0.1", "http://169.254.1.1", "http://[::1]", "https://example.com:8443", "https://example.com/#fragment"} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("accepted disallowed URL %s", raw)
		}
	}
}

func TestPublicIP(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "198.18.0.1", "224.0.0.1", "240.0.0.1", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "2001:db8::1", "64:ff9b::7f00:1"} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected public address %s", raw)
		}
	}
}

func TestPublicDialRejectsLocal(t *testing.T) {
	conn, err := publicDial(context.Background(), "tcp", "127.0.0.1:80")
	if conn != nil {
		conn.Close()
		t.Fatal("unexpected connection")
	}
	if err == nil {
		t.Fatal("expected rejection")
	}
}
