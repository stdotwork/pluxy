package core

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestADeviceHearsTheAddressItsHomeWillHaveAfterARestart(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	home.SetListenAddr("192.168.7.7:7589")
	linkCores(t, home, device)
	knows := func(address string) bool {
		return slices.ContainsFunc(linkOf(t, device).Addresses, func(a management.LinkAddress) bool { return a.URL == address })
	}
	waitFor(t, "the device knows the address its home listens at", func() bool { return knows("http://192.168.7.7:7589") })
	if err := os.WriteFile(home.opts.ConfigPath, []byte(strings.Replace(managementTestConfig, "127.0.0.1:0", "192.168.7.7:7999", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := home.Reload("test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the device knows the address its home will listen at", func() bool { return knows("http://192.168.7.7:7999") })
	if !knows("http://192.168.7.7:7589") {
		t.Error("the device dropped the address its home still listens at")
	}
}
