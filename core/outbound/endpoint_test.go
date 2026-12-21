package outbound

import (
	"net/netip"
	"testing"
)

func TestAddressBoundary(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "192.168.1.1", "169.254.169.254", "::ffff:127.0.0.1", "::1", "fd00::1", "2002::1", "2001:db8::1", "64:ff9b::a00:1"} {
		if Public(netip.MustParseAddr(s)) {
			t.Fatalf("non-public endpoint %s accepted", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !Public(netip.MustParseAddr(s)) {
			t.Fatalf("public endpoint %s rejected", s)
		}
	}
}
