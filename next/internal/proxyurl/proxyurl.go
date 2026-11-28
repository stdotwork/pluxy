package proxyurl

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/protocol"
)

func direct(s string) bool {
	s = strings.TrimSpace(s)
	return strings.EqualFold(s, "direct") || strings.EqualFold(s, "none")
}

func Check(name, s string) error {
	s = strings.TrimSpace(s)
	if s == "" || direct(s) {
		return nil
	}
	if _, err := protocol.ParseProxyURL(s); err != nil {
		return fmt.Errorf("%s %q %v (or use direct or none for no proxy)", name, Redact(s), err)
	}
	return nil
}

func Resolve(own, global string) string {
	s := strings.TrimSpace(own)
	if s == "" {
		s = strings.TrimSpace(global)
	}
	if direct(s) {
		return ""
	}
	return s
}

func Redact(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || direct(s) {
		return s
	}
	u, err := protocol.ParseProxyURL(s)
	if err != nil {
		return "(not a valid proxy URL)"
	}
	_, _, has := login(u)
	if u.User != nil && !has {
		return s
	}
	r := url.URL{Scheme: u.Scheme, Host: u.Host}
	if u.User != nil {
		r.User = url.User("redacted")
	}
	return r.String()
}

func login(u *url.URL) (user, pass string, ok bool) {
	if u.User == nil {
		return "", "", false
	}
	pass, _ = u.User.Password()
	user = u.User.Username()
	return user, pass, user != "" || pass != ""
}

const minBare = 8

func Password(s string) []string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	user, pass, ok := login(u)
	if !ok {
		return nil
	}
	var out []string
	add := func(forms ...string) {
		for _, f := range forms {
			if f != "" && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	if pass == "" && len(user) < minBare {
		add(base64.StdEncoding.EncodeToString([]byte(user + ":")))
		return out
	}
	written := writtenUserinfo(s)
	decoded := user
	if pass != "" {
		decoded += ":" + pass
	}
	add(written, decoded, user+":"+pass)
	if before, after, ok := strings.Cut(written, ":"); ok {
		if len(after) >= minBare {
			add(after)
		}
		if len(before) >= minBare {
			add(before)
		}
	} else if len(written) >= minBare {
		add(written)
	}
	if len(pass) >= minBare {
		add(pass)
	}
	if len(user) >= minBare {
		add(user)
	}
	return out
}

func writtenUserinfo(s string) string {
	_, rest, ok := strings.Cut(s, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	i := strings.LastIndex(rest, "@")
	if i < 0 {
		return ""
	}
	return rest[:i]
}
