package network

import "net"

func DisplayListen(configured, bound string) (addr string, everyAddress bool) {
	bHost, bPort, err := net.SplitHostPort(bound)
	if err != nil {
		return bound, false
	}
	bIP := net.ParseIP(bHost)
	if bHost != "" && (bIP == nil || !bIP.IsUnspecified()) {
		return bound, false
	}
	host := bHost
	if configured != "" {
		if cHost, _, err := net.SplitHostPort(configured); err == nil {
			if cHost == "" {
				host = "0.0.0.0"
			} else if cIP := net.ParseIP(cHost); cIP != nil && cIP.IsUnspecified() {
				if cIP.To4() != nil {
					host = "0.0.0.0"
				} else {
					host = "::"
				}
			}
		}
	}
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, bPort), true
}
