package netguard

import (
	"net/netip"
	"testing"
)

func TestPublic(t *testing.T) {
	for address, want := range map[string]bool{
		"127.0.0.1":         false,
		"10.1.2.3":          false,
		"172.16.0.1":        false,
		"192.168.1.1":       false,
		"169.254.169.254":   false,
		"100.64.0.1":        false,
		"0.0.0.0":           false,
		"224.0.0.1":         false,
		"192.0.2.1":         false,
		"198.51.100.1":      false,
		"203.0.113.1":       false,
		"240.0.0.1":         false,
		"198.18.0.1":        false,
		"::1":               false,
		"::ffff:127.0.0.1":  false,
		"::ffff:198.18.0.7": false,
		"fc00::1":           false,
		"fe80::1":           false,
		"2001::1":           false,
		"2001:2::1":         false,
		"2001:2:1::1":       true,
		"2001:db8::1":       false,
		"64:ff9b::7f00:1":   false,
		"2002:c612:7::":     false,
		"8.8.8.8":           true,
		"93.184.216.34":     true,
		"198.17.255.255":    true,
		"198.20.0.0":        true,
		"2606:4700::1111":   true,
		"64:ff9b::808:808":  true,
		"::ffff:8.8.8.8":    true,
	} {
		if got := Public(netip.MustParseAddr(address)); got != want {
			t.Errorf("Public(%s) = %v, want %v", address, got, want)
		}
	}
	if Public(netip.Addr{}) {
		t.Error("an invalid address must not be public")
	}
}

func TestFakeIPAnswers(t *testing.T) {
	fakeA := netip.MustParseAddr("198.18.0.7")
	fakeAAAA := netip.MustParseAddr("fdfe:dcba:9876::1")
	real := netip.MustParseAddr("93.184.216.34")
	if !FakeIP(fakeA) || FakeIP(real) {
		t.Error("FakeIP classification is wrong")
	}
	if !FakeAnswer([]netip.Addr{fakeA}) || FakeAnswer([]netip.Addr{fakeA, real}) {
		t.Error("FakeAnswer classification is wrong")
	}
	if !FakePaired(fakeAAAA, []netip.Addr{fakeA, fakeAAAA}) {
		t.Error("FakePaired did not recognize a paired AAAA answer")
	}
	if FakePaired(fakeAAAA, []netip.Addr{fakeAAAA}) {
		t.Error("an unpaired fake AAAA is not FakePaired")
	}
	loonAAAA := netip.MustParseAddr("fd27:712::5db8:d822")
	if !LoonPaired(loonAAAA, []netip.Addr{real, loonAAAA}) {
		t.Error("LoonPaired did not recognize a paired AAAA answer")
	}
	dropped := DropPaired([]netip.Addr{fakeA, fakeAAAA, real, loonAAAA})
	if len(dropped) != 2 || dropped[0] != fakeA || dropped[1] != real {
		t.Errorf("DropPaired() = %v", dropped)
	}
}
