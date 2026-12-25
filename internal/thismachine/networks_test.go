package thismachine

import (
	"net"
	"testing"
)

func TestOnlyNetworksThatLeaveTheComputerCount(t *testing.T) {
	for name, want := range map[string]bool{
		"enp0s31f6": true, "eth0": true, "wlan0": true, "en0": true, "tailscale0": true, "utun4": true, "br0": true, "br-lan": true, "Wi-Fi": true, "vEthernet (External)": true,
		"docker0": false, "br-85035fb1dcf1": false, "vethc2e8cb8": false, "virbr0": false, "podman0": false, "lxdbr0": false,
		"bridge100": false, "vEthernet (WSL (Hyper-V firewall))": false, "vboxnet0": false, "vmnet8": false,
	} {
		if got := leadsOut(net.Interface{Name: name, Flags: net.FlagUp}); got != want {
			t.Errorf("%s leads out: %v, want %v", name, got, want)
		}
	}
	if leadsOut(net.Interface{Name: "eth0"}) {
		t.Error("an interface that is down leads out")
	}
}
