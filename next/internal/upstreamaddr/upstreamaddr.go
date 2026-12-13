package upstreamaddr

import (
	"encoding/json"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/casefold"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func Folded(name string) string {
	n := casefold.String(name)
	for _, sep := range []string{"_", "-", ".", " "} {
		n = strings.ReplaceAll(n, sep, "")
	}
	return n
}

func Key(name string) bool {
	n := Folded(name)
	return n == "proxyurl" || strings.HasSuffix(n, "baseurl")
}

func Of(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		if strings.EqualFold(s, "direct") || strings.EqualFold(s, "none") {
			return strings.ToLower(s)
		}
		return s
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[scheme]
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func Pair(name, value string) (string, bool) {
	a := Of(value)
	if a == "" || !Key(name) {
		return "", false
	}
	return casefold.String(name) + "=" + a, true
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
			if json.Unmarshal(raw, &s) != nil {
				continue
			}
			if p, ok := Pair(name, s); ok {
				pairs = append(pairs, p)
			}
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "\n")
}

func PlainHTTP(settings json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(settings, &obj) != nil {
		return false
	}
	for name, raw := range obj {
		var s string
		if json.Unmarshal(raw, &s) == nil && Folded(name) != "proxyurl" && Key(name) && wirecase.HasScheme(Of(s), "http") {
			return true
		}
	}
	return false
}
