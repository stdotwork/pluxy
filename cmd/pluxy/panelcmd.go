package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"net/http"
	"net/url"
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
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
	case "darwin":
		cmd = exec.Command("open", link)
	default:
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no desktop here")
		}
		cmd = exec.Command("xdg-open", link)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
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
	if x.overSSH() && signedIn && onThisComputer(x.client.URL) {
		return x.openFromAfar(page, link)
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

func (x *invocation) overSSH() bool {
	return x.getenv("SSH_CONNECTION") != "" && x.getenv("DISPLAY") == "" && x.getenv("WAYLAND_DISPLAY") == ""
}

func (x *invocation) tunnel() string {
	u, err := url.Parse(x.client.URL)
	from := strings.Fields(x.getenv("SSH_CONNECTION"))
	if err != nil || len(from) < 4 {
		return ""
	}
	port := cmp.Or(u.Port(), map[string]string{"https": "443"}[u.Scheme], "80")
	command := "ssh -L " + port + ":" + net.JoinHostPort(u.Hostname(), port)
	if from[3] != "22" {
		command += " -p " + from[3]
	}
	return command + " " + cmp.Or(x.getenv("USER"), x.getenv("LOGNAME"), "<you>") + "@" + from[2]
}

func (x *invocation) openFromAfar(page, link string) error {
	x.eprintf("This computer is reached over SSH, so open pluxy in the browser of the computer you sit at.\n\n1. In a new terminal there, run this and leave it open:\n\n     %s\n\n   If you reach this server by another name or address, put that one after the @.\n\n", x.errCell(x.tunnel()))
	if x.prompts() {
		if _, err := x.asker()("2. Press Enter here when it is connected, for a link that signs you in: "); err != nil {
			return errors.New("stopped")
		}
		fresh, _, err := panelLink(x, page)
		if err != nil {
			return err
		}
		link = fresh
	}
	x.eprintf("Open this link there. It works once, and lasts a minute:\n")
	return x.emit("%s\n", link)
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
