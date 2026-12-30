package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

var switchCode = regexp.MustCompile(`^` + management.JoinCodePrefix + `[\w-]+$`)

func runLinkSwitch(x *invocation) error {
	var old management.LinkStatus
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &old); err != nil {
		return err
	}
	switch {
	case old.State == management.LinkNone && old.Attempt == nil:
		return usageError{"this computer is already unlinked. Run pluxy link - with the new home's join code"}
	case old.State != management.LinkLinked || old.Home == nil:
		return changeRefused{"switching requires an existing link. Check pluxy link status"}
	case old.Connection == management.ConnectionOnline:
		return changeRefused{"your current home is online. Only a disconnected home can be replaced"}
	case !old.SwitchWithCode:
		return changeRefused{"this core cannot switch homes with a code. Keep the current link and " + updateCore}
	case old.SwitchRevision == "":
		return changeRefused{"this link cannot switch right now. Check pluxy link status"}
	case !x.opts.yes && !x.prompts():
		return usageError{"confirm the switch on a terminal or add --yes to replace the old home's accounts and tool keys"}
	}

	code := strings.TrimSpace(x.args[0])
	if code == "-" || !x.opts.yes {
		defer x.lines().close()
	}
	if code == "-" {
		value, err := x.readSecretValue("new home's join code", "pluxy link switch - needs a join code on standard input")
		if err != nil {
			return err
		}
		code = strings.TrimPrefix(strings.TrimSpace(value), "pluxy link ")
	}
	if !switchCode.MatchString(code) {
		return usageError{"switching needs a join code. On the new home, run pluxy device add --accounts <ids> for a fresh one"}
	}
	if !x.opts.yes {
		x.eprintf("Switching removes the accounts and tool keys borrowed from %s (%s).\n", x.errCell(old.Home.Name), x.errCell(old.Home.Address))
		x.eprintf("Local accounts and unsent usage reports stay on this computer.\n")
		if n := old.UsagePending; n != nil && *n > 0 {
			x.eprintf("Still awaiting confirmation from the old home: %s.\n", plural(int64(*n), "record"))
		}
		x.lines().dropTyped()
		answer, err := x.asker()("Switch to the home that made this code? [y/N]: ")
		if err != nil {
			return err
		}
		if answer = strings.ToLower(answer); answer != "y" && answer != "yes" {
			x.eprintf("Kept the current link.\n")
			return nil
		}
	}

	var now management.LinkStatus
	path := "/link/switch/" + url.PathEscape(old.SwitchRevision)
	body, err := x.client.Call(x.ctx, http.MethodPost, path, nil, management.LinkToHomeRequest{Address: code}, &now)
	const check = "Run pluxy link status before trying again"
	const unknown = "the result of the switch is unknown. " + check
	if management.IsUnreachable(err) {
		return serviceDownError{unknown}
	}
	if x.ctx.Err() != nil || bytes.Contains(body, []byte(code)) {
		return errors.New(unknown)
	}
	if err != nil {
		var refused *management.APIError
		if errors.As(err, &refused) {
			switch refused.Code {
			case "code_ended":
				refused.Message = "that join code no longer works. You’re still linked to your old home"
				return withNextStep{refused, "check pluxy link status, then get a fresh code with pluxy device add --accounts <ids> on the new home"}
			case management.HomeUnreachable, management.HomeNotRunning, management.HomeBlocked, management.HomeOff, management.HomeElsewhere:
				refused.Message = "could not reach the new home. You’re still linked to your old home"
				return withNextStep{refused, "run pluxy link status here and check that pluxy is running on the new home"}
			}
		}
		return withNextStep{err, check}
	}
	if now.State != management.LinkLinked || now.Home == nil {
		return errors.New(unknown)
	}
	if !x.json {
		x.printf("Linked to your new home, %s.\n", x.cell(now.Home.Name))
		x.printf("The old home's accounts are gone from this computer. Replace any tool keys from that home.\n")
		x.printf("Local accounts and unsent usage reports stay here. Run pluxy link status to check the connection.\n")
	}
	return x.showLink(body)
}
