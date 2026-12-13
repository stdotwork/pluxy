package upstreamaddr

import (
	"encoding/json"
	"net"
	"net/url"
	"slices"
	"strings"
)

func Key(name string) bool {
	n := strings.ToLower(name)
	for _, sep := range []string{"_", "-", ".", " "} {
		n = strings.ReplaceAll(n, sep, "")
	}
	return n == "proxyurl" || strings.HasSuffix(n, "baseurl")
}

func Of(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return s
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[scheme]
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func Addresses(settings json.RawMessage, proxyURL string) string {
	var pairs []string
	if p := Of(proxyURL); p != "" {
		pairs = append(pairs, "proxy_url="+p)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(settings, &obj) == nil {
		for name, raw := range obj {
			var s string
			if Key(name) && json.Unmarshal(raw, &s) == nil && Of(s) != "" {
				pairs = append(pairs, strings.ToLower(name)+"="+Of(s))
			}
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "\n")
}
