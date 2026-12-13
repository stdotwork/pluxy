package cred

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

type keyedLoginProvider struct{ *immediateLoginProvider }

func (p keyedLoginProvider) Info() protocol.Info {
	info := p.immediateLoginProvider.Info()
	info.LoginMethods = append(info.LoginMethods, protocol.LoginMethod{Method: "api_key", Kind: protocol.LoginAPIKey, Inputs: []protocol.LoginInput{
		{Name: "api_key", Secret: true},
		{Name: "gateway", Optional: true},
	}})
	return info
}

func TestLoginRefusesInputsTheMethodDoesNotTake(t *testing.T) {
	logins := 0
	base := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", nil), onLogin: func() { logins++ }}
	store, err := openStore(t, FileBackend{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{keyedLoginProvider{base}}, Options{})
	t.Cleanup(m.Close)

	for _, tc := range []struct {
		name, method string
		input        map[string]string
		want         []string
	}{
		{"a method with inputs", "api_key", map[string]string{"api_key": "k", "base_url": "https://x.test"},
			[]string{`login method "api_key"`, `no input "base_url"`, "api_key, gateway"}},
		{"several unknown inputs", "api_key", map[string]string{"zeta": "1", "alpha": "2", "gateway": "3"},
			[]string{`no inputs "alpha", "zeta"`}},
		{"a method with none", "device", map[string]string{"base_url": "https://x.test"},
			[]string{`login method "device"`, `no input "base_url"`, "takes no inputs"}},
	} {
		for _, reauth := range []bool{false, true} {
			_, err := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "someone"}, Method: tc.method, Input: tc.input, Reauth: reauth})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s (reauth %v): StartLogin = %v, want ErrInvalid", tc.name, reauth, err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s (reauth %v): error %q lacks %q", tc.name, reauth, err, want)
				}
			}
		}
	}
	if logins != 0 {
		t.Errorf("the extension was called %d times for a refused input", logins)
	}

	v, err := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "fine"}, Method: "api_key", Input: map[string]string{"api_key": "k", "gateway": "g"}})
	if err != nil || v.State != LoginDone || logins != 1 {
		t.Fatalf("a login with declared inputs = %+v, %v, %d calls; want done and one call", v, err, logins)
	}
	if err := m.Remove("fine"); err != nil {
		t.Fatal(err)
	}
	if v, err = m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "bare"}, Method: "device"}); err != nil || v.State != LoginDone {
		t.Fatalf("a login with no inputs = %+v, %v; want done", v, err)
	}
}
