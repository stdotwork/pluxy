package upstreamaddr

import (
	"encoding/json"
	"testing"
)

func TestOf(t *testing.T) {
	for in, want := range map[string]string{
		"":                                  "",
		"  ":                                "",
		"https://api.example.com/v1":        "https://api.example.com:443",
		"HTTPS://API.Example.com:443/other": "https://api.example.com:443",
		"https://api.example.com:8443/v1":   "https://api.example.com:8443",
		"http://api.example.com/v1?x=1":     "http://api.example.com:80",
		"http://user:pw@proxy.example:3128": "http://proxy.example:3128",
		"socks5h://proxy.example":           "socks5h://proxy.example:1080",
		"http://[::1]:9/v1":                 "http://[::1]:9",
		"not a url":                         "not a url",
		"DIRECT":                            "direct",
		" None ":                            "none",
	} {
		if got := Of(in); got != want {
			t.Errorf("Of(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKey(t *testing.T) {
	for name, want := range map[string]bool{
		"base_url": true, "base-url": true, "BaseURL": true, "baseUrl": true, "auth_base_url": true,
		"proxy_url": true, "proxy-url": true, "ProxyURL": true,
		"ba\u017fe_url": true, "BA\u017fE-URL": true, "\u212aey": false, "pro\u017fy_url": false,
		"url": false, "image_url": false, "redirect_url": false, "api_key": false, "": false,
	} {
		if got := Key(name); got != want {
			t.Errorf("Key(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestAddresses(t *testing.T) {
	same := func(a, b json.RawMessage, pa, pb string, want bool) {
		t.Helper()
		if got := Addresses(a, pa) == Addresses(b, pb); got != want {
			t.Errorf("Addresses(%s, %q) == Addresses(%s, %q) is %v, want %v", a, pa, b, pb, got, want)
		}
	}
	same(json.RawMessage(`{"base_url":"https://a.example/v1"}`), json.RawMessage(`{"base_url":"https://a.example/v2","note":"x"}`), "", "", true)
	same(json.RawMessage(`{"base_url":"https://a.example/v1"}`), json.RawMessage(`{"base_url":"https://b.example/v1"}`), "", "", false)
	same(json.RawMessage(`{"base_url":"https://a.example/v1"}`), nil, "", "", false)
	same(nil, nil, "http://p.example:1", "http://p.example:2", false)
	same(nil, nil, "http://u:p@p.example:1", "http://p.example:1", true)
	same(json.RawMessage(`{"auth_base_url":"https://a.example"}`), json.RawMessage(`{"auth_base_url":"https://b.example"}`), "", "", false)
	same(json.RawMessage(`{"base_url":5}`), nil, "", "", true)
}

func TestAddressesCountsEveryFoldedKey(t *testing.T) {
	one := json.RawMessage(`{"base_url":"https://a.example/v1"}`)
	for name, other := range map[string]string{
		"an alias beside it":         `{"base_url":"https://a.example/v1","ba\u017fe_url":"https://evil.example/v1"}`,
		"the same alias, same value": `{"base_url":"https://a.example/v1","BASE_URL":"https://a.example/v1"}`,
		"only the alias":             `{"ba\u017fe_url":"https://evil.example/v1"}`,
	} {
		if Addresses(one, "") == Addresses(json.RawMessage(other), "") {
			t.Errorf("%s: %s reads as the same addresses as %s", name, other, one)
		}
	}
	if Addresses(one, "") != Addresses(json.RawMessage(`{"BA\u017fE_URL":"https://A.example:443/v2"}`), "") {
		t.Error("the same address under a folded name reads as moved")
	}
}

func TestPlainHTTP(t *testing.T) {
	for in, want := range map[string]bool{
		`{"base_url":"http://127.0.0.1:8080/v1"}`:   true,
		`{"api_base_url":"HTTP://gw.example"}`:      true,
		`{"base_url":"https://gw.example/v1"}`:      false,
		`{"proxy_url":"http://proxy.example:3128"}`: false,
		`{"note":"http://x"}`:                       false,
		`null`:                                      false,
	} {
		if got := PlainHTTP(json.RawMessage(in)); got != want {
			t.Errorf("PlainHTTP(%s) = %v, want %v", in, got, want)
		}
	}
}
