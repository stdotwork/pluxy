package thismachine

import (
	"net"
	"regexp"
)

var insideOnly = regexp.MustCompile(`^(docker|podman|cni|flannel|cali|virbr|veth|vnet|lxcbr|lxdbr|incusbr|vboxnet|vmnet)[0-9a-z.-]*$|^br-[0-9a-f]{12}$|^bridge1[0-9]{2}$|^vEthernet \((WSL|Default Switch)`)

func NetworkAddrs() ([]net.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return net.InterfaceAddrs()
	}
	var out []net.Addr
	for _, i := range ifaces {
		if !leadsOut(i) {
			continue
		}
		if addrs, err := i.Addrs(); err == nil {
			out = append(out, addrs...)
		}
	}
	return out, nil
}

func leadsOut(i net.Interface) bool {
	return i.Flags&net.FlagUp != 0 && !insideOnly.MatchString(i.Name)
}
