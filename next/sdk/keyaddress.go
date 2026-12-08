package sdk

import (
	"encoding/json"
	"net/url"
	"path"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type keyAddressData struct {
	BaseURL string `json:"base_url,omitempty"`
}

// BindKeyAddress records base on cred so callers only send cred's API key to addresses under base.
func BindKeyAddress(cred *protocol.Credential, base string) {
	if cred == nil {
		return
	}
	cred.Data, _ = json.Marshal(keyAddressData{BaseURL: base})
}

// KeyAddress returns the base URL recorded on cred. It returns ("", true) when cred is unbound
// (nil, empty or null Data, or no base_url), and ("", false) when Data cannot be read or its
// base_url is not an HTTP or HTTPS URL with a host and no user info.
func KeyAddress(cred *protocol.Credential) (base string, ok bool) {
	if cred == nil || len(cred.Data) == 0 || string(cred.Data) == "null" {
		return "", true
	}
	var d keyAddressData
	if json.Unmarshal(cred.Data, &d) != nil {
		return "", false
	}
	if d.BaseURL == "" {
		return "", true
	}
	u, err := url.Parse(d.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return d.BaseURL, true
}

// UnderAddress reports whether u shares base's scheme, host and effective port, carries no user
// info or backslash in its path, and has a cleaned path equal to or below base's path.
func UnderAddress(u *url.URL, base string) bool {
	if u == nil {
		return false
	}
	b, err := url.Parse(base)
	if err != nil || (b.Scheme != "http" && b.Scheme != "https") || b.Hostname() == "" || b.User != nil ||
		u.User != nil || strings.Contains(u.Path, `\`) ||
		!strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Hostname(), b.Hostname()) || portOf(u) != portOf(b) {
		return false
	}
	p, root := path.Clean("/"+u.Path), strings.TrimSuffix(path.Clean("/"+b.Path), "/")
	return p == root || strings.HasPrefix(p, root+"/")
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "http") {
		return "80"
	}
	return "443"
}

// LeaseKey builds a lease of c as CallOnly does, keeping the address BindKeyAddress recorded on
// it, so a lease of a bound key is sent only there too. A credential whose address KeyAddress
// cannot read is not leased: code auth, scope credential.
func LeaseKey(c *protocol.Credential) (*protocol.Credential, error) {
	bound, ok := KeyAddress(c)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential,
			Message: "this account's key carries an address pluxy cannot read, so pluxy does not lease it; sign in again"}
	}
	if bound == "" {
		return CallOnly(c, nil)
	}
	return CallOnly(c, keyAddressData{BaseURL: bound})
}
