package core

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/internal/upstreamaddr"
	"github.com/stdotwork/pluxy/next/protocol"
)

func (c *Core) checkGlobalProxyMove(prev, next *snapshot) error {
	if prev == nil {
		return nil
	}
	now := upstreamaddr.Of(next.Config.ProxyURL)
	if now == upstreamaddr.Of(prev.Config.ProxyURL) || now == "" || now == "direct" || now == "none" {
		return nil
	}
	var names []string
	check := func(a route.Account, credential *protocol.Credential) {
		holds := credential != nil && (credential.APIKey != "" || credential.AccessToken != "" || credential.RefreshToken != "" || len(credential.Data) > 0)
		if a.ProxyURL == "" && upstreamaddr.PlainHTTP(a.Settings) &&
			(holds || len(upheader.Secrets(a.Headers)) > 0 || c.redactor.HoldsSecrets(a.Settings)) && !slices.Contains(names, a.ID) {
			names = append(names, a.ID)
		}
	}
	for _, a := range next.Config.Accounts() {
		check(a, a.Credential)
	}
	for _, rec := range c.creds.Records() {
		check(rec.Account, &rec.Credential)
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return &editError{http.StatusUnprocessableEntity, "refused", fmt.Sprintf(
		"the global proxy_url moves to another proxy, and the accounts %s have no proxy of their own, keep a key or secret, and use a plain http:// address, so the proxy would see the secret in clear text: give each of them an https:// address or a proxy_url of its own first",
		strings.Join(names, ", "))}
}
