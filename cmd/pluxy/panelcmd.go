package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"os/exec"
	"runtime"
	"strings"

	"github.com/stdotwork/pluxy/internal/panel"
	"github.com/stdotwork/pluxy/management"
)

func init() {
	panelCommand := command{words: "panel", aliases: []string{"open"}, routes: []string{"POST /panel/codes"},
		summary: "open the web panel in your browser, signed in; no management key to type",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.print, "print", false, "only print the sign-in link, which works once, for a minute, in a browser on this computer")
		},
		run: runPanel}
	setup := panelCommand
	setup.words = "network setup"
	setup.aliases = nil
	setup.summary = "open Access to set up a phone or another computer over your home network or Tailscale"
	setup.run = func(x *invocation) error { return openPanelAt(x, "?access") }
	commands = append(commands, panelCommand, setup)
}

var openInBrowser = func(getenv func(string) string, link string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
	case "darwin":
		return exec.Command("open", link).Start()
	}
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop here")
	}
	return exec.Command("xdg-open", link).Start()
}

func runPanel(x *invocation) error {
	return openPanelAt(x, "")
}

func openPanelAt(x *invocation, destination string) error {
	page := strings.TrimSuffix(x.client.URL, "/") + panel.Prefix + destination
	link, signedIn, err := panelLink(x, page)
	if err != nil {
		return err
	}
	switch {
	case x.json:
		b, err := json.Marshal(map[string]any{"url": link, "signed_in": signedIn})
		if err != nil {
			return err
		}
		return x.emit("%s\n", b)
	case x.opts.print:
		return x.emit("%s\n", link)
	}
	if openInBrowser(x.getenv, link) != nil {
		if signedIn {
			x.eprintf("Open this link in a browser on this computer. It signs you in, works once, and lasts a minute:\n")
		} else {
			x.eprintf("Open this address in a browser and sign in with the management key:\n")
		}
		return x.emit("%s\n", link)
	}
	if signedIn {
		x.eprintf("Opened pluxy in your browser, signed in. If nothing opened, run pluxy panel --print and open the link it prints.\n")
		return nil
	}
	x.eprintf("Opened %s in your browser. Sign in there with the management key.\n", x.errCell(page))
	return nil
}

func panelLink(x *invocation, page string) (link string, signedIn bool, err error) {
	client := x.client
	if t := x.target; t.keyFrom == fromConfig {
		if t.useLocalKey(t.config); t.keyFrom == fromLocal {
			client = &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
		}
	}
	var reply management.PanelCodeReply
	_, err = client.Call(x.ctx, http.MethodPost, "/panel/codes", nil, nil, &reply)
	var refused *management.APIError
	if errors.As(err, &refused) && refused.Status == http.StatusForbidden {
		return page, false, nil
	}
	if err != nil {
		return "", false, err
	}
	return page + "#sign-in=" + reply.Code, true, nil
}
