// Package wirecase compares the HTTP and URL values whose case carries no meaning: media types
// (RFC 9110 section 8.3.1), authentication schemes (RFC 9110 section 11.1), URL schemes and hosts
// (RFC 3986 sections 3.1 and 3.2.2), comma-separated header tokens and header names.
package wirecase

import (
	"net/netip"
	"net/url"
	"strings"
)

// MediaType returns the type/subtype of a Content-Type or media type value, lower-cased, with
// parameters and surrounding whitespace removed. It returns "" when v has no type/subtype.
func MediaType(v string) string {
	base, _, _ := strings.Cut(v, ";")
	base = strings.TrimSpace(base)
	top, sub, ok := strings.Cut(base, "/")
	if !ok || top == "" || sub == "" || strings.ContainsAny(base, " \t,") {
		return ""
	}
	return strings.ToLower(base)
}

// IsMediaType reports whether the media type of contentType is want, ignoring case and
// parameters.
func IsMediaType(contentType, want string) bool {
	mt := MediaType(contentType)
	return mt != "" && strings.EqualFold(mt, strings.TrimSpace(want))
}

// IsEventStream reports whether contentType is text/event-stream.
func IsEventStream(contentType string) bool { return IsMediaType(contentType, "text/event-stream") }

// IsJSON reports whether contentType is application/json or a structured +json type
// (application/problem+json, ...).
func IsJSON(contentType string) bool {
	mt := MediaType(contentType)
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

// HasTopType reports whether the media type of contentType has the top-level type top ("image",
// "audio", ...).
func HasTopType(contentType, top string) bool {
	t, _, ok := strings.Cut(MediaType(contentType), "/")
	return ok && strings.EqualFold(t, top)
}

// IsDataURL reports whether s starts with the data URL scheme (RFC 2397), in any case.
func IsDataURL(s string) bool {
	_, ok := CutScheme(s, "data")
	return ok
}

// DataURL splits a base64 data URL into its media type, as written, and its data. ok is false
// unless s is a data URL whose metadata ends in ;base64 (in any case) and names a media type.
func DataURL(s string) (mediaType, data string, ok bool) {
	rest, ok := CutScheme(s, "data")
	if !ok {
		return "", "", false
	}
	meta, data, found := strings.Cut(rest, ",")
	const marker = ";base64"
	if !found || len(meta) <= len(marker) || !strings.EqualFold(meta[len(meta)-len(marker):], marker) {
		return "", "", false
	}
	return meta[:len(meta)-len(marker)], data, true
}

// CutScheme returns s without its leading "scheme:" and, for a URL with an authority, the "//"
// after it, and ok true when s starts with scheme in any case. CutScheme(s, "https") takes
// "HTTPS://host/path" to "host/path".
func CutScheme(s, scheme string) (rest string, ok bool) {
	n := len(scheme) + 1
	if len(s) < n || s[len(scheme)] != ':' || !strings.EqualFold(s[:len(scheme)], scheme) {
		return s, false
	}
	return strings.TrimPrefix(s[n:], "//"), true
}

// HasScheme reports whether the raw URL text s starts with one of schemes, in any case.
func HasScheme(s string, schemes ...string) bool {
	for _, scheme := range schemes {
		if _, ok := CutScheme(s, scheme); ok {
			return true
		}
	}
	return false
}

// Auth splits an Authorization (or Proxy-Authorization) header value into credentials for the
// named scheme: the scheme in any case, then one or more spaces or tabs, then non-empty
// credentials with surrounding whitespace removed.
func Auth(value, scheme string) (credentials string, ok bool) {
	value = strings.TrimSpace(value)
	if len(value) <= len(scheme) || !strings.EqualFold(value[:len(scheme)], scheme) {
		return "", false
	}
	rest := value[len(scheme):]
	if rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	return rest, rest != ""
}

// Bearer returns the token of an Authorization header value of the Bearer scheme (RFC 6750
// section 2.1).
func Bearer(value string) (token string, ok bool) { return Auth(value, "Bearer") }

// HasToken reports whether the comma-separated header value holds token, ignoring case and the
// whitespace around each element (Connection, Upgrade, Content-Encoding, ...).
func HasToken(value, token string) bool {
	for el := range strings.SplitSeq(value, ",") {
		el, _, _ = strings.Cut(el, ";")
		if strings.EqualFold(strings.TrimSpace(el), token) {
			return true
		}
	}
	return false
}

// Header looks name up in a header map whose keys may be in any case, as the protocol's
// map-typed headers are.
func Header(m map[string]string, name string) (value string, ok bool) {
	if v, ok := m[name]; ok {
		return v, true
	}
	for k, v := range m {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// Host returns the host of a host or host:port value, lower-cased, without the port, the
// brackets around an IPv6 address or a trailing dot.
func Host(hostport string) string {
	h := hostport
	if strings.HasPrefix(h, "[") {
		if end := strings.IndexByte(h, ']'); end > 0 {
			h = h[1:end]
		}
	} else if i := strings.LastIndexByte(h, ':'); i >= 0 && strings.Count(h, ":") == 1 {
		h = h[:i]
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}

// SameOrigin reports whether a and b have the same scheme, host and port (RFC 6454), with the
// scheme's default port standing for an absent one.
func SameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || !strings.EqualFold(a.Scheme, b.Scheme) || Host(a.Host) != Host(b.Host) {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return defaultPorts[strings.ToLower(u.Scheme)]
	}
	return port(a) == port(b)
}

// IsLoopbackHost reports whether host (a host, not host:port, possibly in brackets) is localhost
// or a loopback address, including an IPv4 loopback address written as IPv6.
func IsLoopbackHost(host string) bool {
	h := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"), ".")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}
