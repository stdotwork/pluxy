package thismachine

import (
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"os"
	"testing"
)

type hosts struct {
	Loopback []string `json:"loopback"`
	Other    []string `json:"other"`
}

func readHosts(t *testing.T) hosts {
	t.Helper()
	b, err := os.ReadFile("testdata/hosts.json")
	if err != nil {
		t.Fatal(err)
	}
	var h hosts
	if err := json.Unmarshal(b, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func forms(t *testing.T, host string) []string {
	t.Helper()
	u, err := url.Parse("http://" + host + ":8317/")
	if err != nil {
		t.Fatalf("%s: %v", host, err)
	}
	return []string{host, u.Hostname()}
}

func TestIsLoopbackAndHasAnswerTheSharedTable(t *testing.T) {
	h := readHosts(t)
	for _, host := range h.Loopback {
		for _, f := range forms(t, host) {
			if !IsLoopback(f) || !Has(f) {
				t.Errorf("%q: IsLoopback %v, Has %v, want both true", f, IsLoopback(f), Has(f))
			}
		}
	}
	for _, host := range h.Other {
		for _, f := range forms(t, host) {
			if IsLoopback(f) {
				t.Errorf("IsLoopback(%q) = true", f)
			}
			if Has(f) && !ownAddress(t, f) {
				t.Errorf("Has(%q) = true for an address no interface of this computer has", f)
			}
		}
	}
}

func TestHasAnAddressOfThisComputer(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok || ip.Unmap().IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		ip = ip.Unmap()
		found = true
		host := ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
		for _, f := range forms(t, host) {
			if !Has(f) {
				t.Errorf("Has(%q) = false for an address of this computer", f)
			}
			if IsLoopback(f) {
				t.Errorf("IsLoopback(%q) = true", f)
			}
		}
		if ip.Is4() {
			if mapped := "[::ffff:" + ip.String() + "]"; !Has(mapped) {
				t.Errorf("Has(%q) = false", mapped)
			}
		}
	}
	if !found {
		t.Skip("this computer has no address besides loopback and link-local ones")
	}
}

func TestHasNeverTrustsAZonedAddressOrAName(t *testing.T) {
	for _, h := range []string{"fe80::1%eth0", "[fe80::1%25eth0]", "127.1", "my-laptop", ""} {
		if Has(h) {
			t.Errorf("Has(%q) = true", h)
		}
	}
}

func ownAddress(t *testing.T, host string) bool {
	t.Helper()
	ip, err := netip.ParseAddr(bare(host))
	if err != nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(n.IP); ok && own.Unmap() == ip.Unmap() {
				return true
			}
		}
	}
	return false
}
