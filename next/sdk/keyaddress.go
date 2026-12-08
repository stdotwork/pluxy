package sdk

import (
	"context"
	"encoding/json"
	"net/http"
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

// BoundKey returns the address BindKeyAddress recorded on cred, "" when there is none. A
// credential whose address KeyAddress cannot read is an error with code auth, scope credential, so
// the key is not sent anywhere.
func BoundKey(cred *protocol.Credential) (string, error) {
	bound, ok := KeyAddress(cred)
	if !ok {
		return "", &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential,
			Message: "this account's key carries an address pluxy cannot read, so pluxy does not send it; sign in again"}
	}
	return bound, nil
}

// KeyAt reports whether a key bound to bound may be sent to u: nil when bound is "" or u is under
// it, and otherwise an error with code auth, scope credential.
func KeyAt(u *url.URL, bound string) error {
	if bound == "" || UnderAddress(u, bound) {
		return nil
	}
	return &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential,
		Message: "this account's key was added for another address than its base_url (" + u.Scheme + "://" + u.Host +
			"), so pluxy does not send it there; set base_url to the address given with the key, remove base_url, or sign in again"}
}

type keyAddressKey struct{}

// WithKeyAddress returns ctx carrying bound, the address of the key a request made with ctx sends,
// for KeyRedirect. An empty bound leaves ctx as it is.
func WithKeyAddress(ctx context.Context, bound string) context.Context {
	if bound == "" {
		return ctx
	}
	return context.WithValue(ctx, keyAddressKey{}, bound)
}

// KeyRedirect reports whether an http.Client may follow a redirect to req: true unless req's
// context carries an address from WithKeyAddress and req's URL is not under it. Call it from
// CheckRedirect, since Go keeps the Authorization header on a redirect to the same host.
func KeyRedirect(req *http.Request) bool {
	bound, ok := req.Context().Value(keyAddressKey{}).(string)
	return !ok || UnderAddress(req.URL, bound)
}

// LeaseKey builds a lease of c as CallOnly does, keeping the address BindKeyAddress recorded on
// it, so a lease of a bound key is sent only there too. A credential whose address KeyAddress
// cannot read is not leased: code unsupported, scope credential.
func LeaseKey(c *protocol.Credential) (*protocol.Credential, error) {
	bound, ok := KeyAddress(c)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Message: "this account's key carries an address pluxy cannot read, so pluxy does not lease it; sign in again"}
	}
	if bound == "" {
		return CallOnly(c, nil)
	}
	return CallOnly(c, keyAddressData{BaseURL: bound})
}
