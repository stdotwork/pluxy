package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

type notFoundError struct{ msg string }

type changeRefused struct{ message string }

func (e changeRefused) Error() string { return e.message }

func (e notFoundError) Error() string { return e.msg }

func printCLIError(stderr io.Writer, asJSON bool, cmd *command, pos []string, t target, err error) {
	if asJSON {
		printError(stderr, true, err)
		return
	}
	if drawError(stderr, cmd, pos, t, err) {
		return
	}
	msg := fmt.Sprintf("pluxy: %s\n", formatHumanError(cmd, pos, t, err))
	if stderrIsTerminal(stderr) {
		_ = writeEscaped(stderr, []byte(msg))
		return
	}
	io.WriteString(stderr, msg)
}

func drawError(stderr io.Writer, cmd *command, pos []string, t target, err error) bool {
	s := screenOf(stderr, os.Getenv)
	if !s.drawn() {
		return false
	}
	for _, l := range errorLines(cmd, pos, t, err, s.width) {
		fmt.Fprintln(stderr, strings.TrimRight(s.render(l), " "))
	}
	return true
}

func errorLines(cmd *command, pos []string, t target, err error, width int) []line {
	what, next := "", []string(nil)
	var unreach *management.UnreachableError
	var hint withNextStep
	switch {
	case errors.As(err, new(noConfigError)) && t.configFrom != fromFlag:
		return problemLines([]problem{{tone: bad, title: "pluxy is not set up on this computer yet", why: "To use one on another computer, set PLUXY_URL and PLUXY_MANAGEMENT_KEY. To start here:", fix: []string{"setup"}, about: "starts it, adds accounts, connects your coding tools"}}, width)
	case errors.As(err, &unreach) && t.urlFrom == fromConfig && t.configFrom == fromHome:
		return problemLines([]problem{{tone: bad, title: "pluxy is not running", why: "Nothing answers at " + unreach.URL + ".", fix: []string{"start"}, about: "starts it in the background"}}, width)
	case t.notStarted && t.urlFrom == fromConfig && t.configFrom == fromHome:
		return problemLines([]problem{{tone: bad, title: "pluxy is not running", why: "It has not started on this computer yet.", fix: []string{"start"}, about: "starts it in the background"}}, width)
	case errors.As(err, &unreach) && t.urlFrom == fromConfig && t.configFrom == fromApp:
		return problemLines([]problem{{tone: bad, title: "pluxy is not running", why: "Open the pluxy app: it runs pluxy for you."}}, width)
	case errors.As(err, &hint):
		what, next = hint.err.Error(), strings.Split(hint.next, "\n")
	default:
		said := strings.Split(formatHumanError(cmd, pos, t, err), "\n")
		what, next = said[0], said[1:]
	}
	if t.url == "" && t.config != "" && t.configFrom != fromFlag && !errors.As(err, new(usageError)) {
		next = append(next, "pluxy doctor finds what is wrong and can put it right")
	}
	var out []line
	for i, l := range text(what).wrap(width - 2) {
		mark := text("  ")
		if i == 0 {
			mark = toned(bad, "✗ ")
		}
		out = append(out, append(mark, l...))
	}
	for _, n := range next {
		for _, l := range text(n).wrap(width - 2) {
			out = append(out, append(text("  "), l...))
		}
	}
	return out
}

func formatHumanError(cmd *command, pos []string, t target, err error) string {
	var own interface{ humanText() string }
	if errors.As(err, &own) {
		return own.humanText()
	}
	targetURL, configPath := t.url, t.config
	inConfig := t.urlFrom == fromConfig || t.keyFrom == fromConfig
	var unreach *management.UnreachableError
	if errors.As(err, &unreach) {
		switch {
		case t.urlFrom == fromConfig && t.configFrom == fromHome:
			return fmt.Sprintf("no core is listening at %s, the address in %s. Start it with: pluxy serve, or check --url", unreach.URL, t.configName())
		case t.urlFrom == fromConfig && t.configFrom == fromApp:
			return fmt.Sprintf("no core is listening at %s, the address in the desktop app's config %s. Start the desktop app, which runs that core (or, without the app: pluxy serve -config %s), or check --url", unreach.URL, quoteArg(configPath), quoteArg(configPath))
		case t.urlFrom == fromConfig:
			return fmt.Sprintf("no core is listening at %s. Start one with: pluxy serve -config %s, or check --url", unreach.URL, quoteArg(configPath))
		}
		return fmt.Sprintf("no core is listening at %s (from %s). Start one with: pluxy serve, or check --url", unreach.URL, t.urlFrom)
	}
	var ae *management.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized" && t.key == "":
			return fmt.Sprintf("no management key for %s. Pass --key, set PLUXY_MANAGEMENT_KEY, or use --config <file>", targetURL)
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized":
			if t.keyFrom == fromLocal {
				return fmt.Sprintf("%s refused core's local key, %s: it is not the core of %s, or it does not take the local key from this address. Pass --key or set PLUXY_MANAGEMENT_KEY", targetURL, core.LocalKeyPath(configPath), configPath)
			}
			return fmt.Sprintf("wrong management key for %s. Check --key, PLUXY_MANAGEMENT_KEY, or --config <file>", targetURL)
		case ae.Status == http.StatusConflict && ae.Code == "in_config":
			acct := ""
			if cmd != nil && strings.HasPrefix(cmd.words, "account ") && len(pos) > 0 {
				acct = pos[0]
			}
			if acct != "" {
				if inConfig {
					return fmt.Sprintf("account %q is defined in %s. Edit its entry there, then run pluxy reload", acct, configPath)
				}
				return fmt.Sprintf("account %q is defined in core's config file. Edit its entry there, then run pluxy reload", acct)
			}
			if inConfig {
				return fmt.Sprintf("%s. Edit %s, then run pluxy reload", ae.Message, configPath)
			}
			return fmt.Sprintf("%s. Edit core's config file, then run pluxy reload", ae.Message)
		case ae.Status == http.StatusConflict && ae.Code == "logging_off":
			return "core is not writing its log to a file. Turn it on with: pluxy settings set logs.to_file=true"
		}
		if next := nextStep(cmd, ae); next != "" {
			return err.Error() + "; " + next
		}
	}
	var refused extensionRefusal
	if errors.As(err, &refused) && refused.code == "not_found" && cmd != nil && cmd.words == "ext run" {
		return err.Error() + "; pluxy ext commands shows the commands"
	}
	return err.Error()
}

type withNextStep struct {
	err  error
	next string
}

func (e withNextStep) Error() string { return e.err.Error() + "; " + e.next }

func (e withNextStep) Unwrap() error { return e.err }

func missingFile(err error, path, wants string) error {
	if errors.Is(err, os.ErrNotExist) {
		return usageError{fmt.Sprintf("%s does not exist: give %s", path, wants)}
	}
	return err
}

type listingStep struct {
	status int
	next   string
}

const installSourceNext = "pluxy ext available shows what the registries offer, or give a source such as github:owner/repo or a folder"

var listingSteps = map[string]listingStep{
	"config history show": {status: http.StatusNotFound, next: "pluxy config history shows the kept revisions"},
	"config restore":      {status: http.StatusNotFound, next: "pluxy config history shows the kept revisions"},
	"key set":             {status: http.StatusNotFound, next: "pluxy key list shows the client keys"},
	"key show":            {status: http.StatusNotFound, next: "pluxy key list shows the client keys"},
	"key remove":          {status: http.StatusNotFound, next: "pluxy key list shows the client keys"},
	"key quota set":       {status: http.StatusNotFound, next: "pluxy key quota list shows the quota keys"},
	"key quota show":      {status: http.StatusNotFound, next: "pluxy key quota list shows the quota keys"},
	"key quota remove":    {status: http.StatusNotFound, next: "pluxy key quota list shows the quota keys"},
	"key agent set":       {status: http.StatusNotFound, next: "pluxy key agent list shows the agent keys"},
	"key agent show":      {status: http.StatusNotFound, next: "pluxy key agent list shows the agent keys"},
	"key agent remove":    {status: http.StatusNotFound, next: "pluxy key agent list shows the agent keys"},
	"pieces":              {status: http.StatusNotFound, next: "pluxy account list shows the accounts"},
	"route":               {status: http.StatusNotFound, next: "pluxy account list shows the accounts"},
	"request cancel":      {status: http.StatusNotFound, next: "pluxy request list shows the requests being served"},
	"log errors":          {status: http.StatusBadRequest, next: "pluxy log errors shows the error logs"},
	"ext keys remove":     {status: http.StatusNotFound, next: "pluxy ext keys shows the trusted keys"},
	"ext settings":        {status: http.StatusNotFound, next: "pluxy ext list shows the packages"},
	"ext install":         {status: http.StatusNotFound, next: installSourceNext},
	"ext try":             {status: http.StatusNotFound, next: installSourceNext},
	"theme show":          {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"theme remove":        {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"outage stand-in":     {status: http.StatusConflict, next: "pluxy outage list shows the providers that are failing"},
	"outage end":          {status: http.StatusNotFound, next: "pluxy outage list shows the providers that are failing"},
	"chain remove":        {status: http.StatusNotFound, next: "pluxy chain list shows the chains"},
}

func init() {
	for _, verb := range []string{"keep", "enable", "disable", "remove", "rollback", "pin", "unpin", "update"} {
		listingSteps["ext "+verb] = listingStep{status: http.StatusNotFound, next: "pluxy ext list shows the packages"}
	}
}

func nextStep(cmd *command, ae *management.APIError) string {
	if cmd == nil {
		return ""
	}
	if ae.Code == "unserved" {
		return "pluxy model list shows the models and the accounts that serve them"
	}
	if strings.HasPrefix(cmd.words, "account ") && len(cmd.args) > 0 && cmd.args[0] == "id" && ae.Status == http.StatusNotFound {
		return "pluxy account list shows the accounts"
	}
	step, ok := listingSteps[cmd.words]
	if !ok || ae.Status != step.status {
		return ""
	}
	return step.next
}

func printError(stderr io.Writer, asJSON bool, err error) {
	if !asJSON {
		if errors.As(err, new(usageError)) && drawError(stderr, nil, nil, target{}, err) {
			return
		}
		msg := fmt.Sprintf("pluxy: %v\n", err)
		if stderrIsTerminal(stderr) {
			_ = writeEscaped(stderr, []byte(msg))
			return
		}
		io.WriteString(stderr, msg)
		return
	}
	var ae *management.APIError
	var ce consentError
	var uf updatesFailed
	if errors.As(err, &uf) {
		code, _ := errorCode(uf.last)
		writeErrorJSON(stderr, map[string]any{"error": map[string]string{"code": code, "message": uf.Error()}})
		return
	}
	if errors.As(err, &ce) {
		writeErrorJSON(stderr, map[string]any{"error": map[string]string{"code": ce.code(), "message": err.Error()}, "gate": ce.gate})
		return
	}
	var body bytes.Buffer
	if errors.As(err, &ae) && ae.Code != "" && json.Compact(&body, ae.Body) == nil {
		body.WriteByte('\n')
		stderr.Write(body.Bytes())
		return
	}
	code, msg := errorCode(err)
	writeErrorJSON(stderr, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func printAppCoreNotice(stderr io.Writer, asJSON bool, msg string) {
	if asJSON {
		writeErrorJSON(stderr, map[string]any{"notice": map[string]string{"code": "app_core", "message": msg}})
		return
	}
	printError(stderr, false, errors.New(msg))
}

func writeErrorJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func errorCode(err error) (code, msg string) {
	code, msg = "failed", err.Error()
	var ae *management.APIError
	var ce consentError
	var ue usageError
	var nfe notFoundError
	var we waitingError
	var cf commandFailed
	var refused extensionRefusal
	switch {
	case errors.As(err, &ce):
		code = ce.code()
	case errors.As(err, &cf):
		code, msg = cf.detail.Code, cf.detail.Message
	case errors.As(err, &refused):
		code = refused.code
	case errors.As(err, &ae) && ae.Code != "":
		code, msg = ae.Code, ae.Message
	case errors.As(err, &ae):
		msg = ae.Message
	case errors.As(err, new(changeRefused)):
		code = "conflict"
	case errors.As(err, &ue):
		code = "invalid_request"
	case errors.As(err, &nfe), errors.As(err, new(noConfigError)):
		code = "not_found"
	case errors.As(err, &we):
		code = "waiting"
	case management.IsUnreachable(err), errors.As(err, new(serviceDownError)):
		code = "unreachable"
	}
	return code, msg
}

func (c command) changesNothing() bool {
	if c.readOnly {
		return true
	}
	for _, r := range c.routes {
		if !strings.HasPrefix(r, "GET ") {
			return false
		}
	}
	return len(c.routes) > 0
}

func exitCode(err error, readOnly bool) int {
	var ue usageError
	var nfe notFoundError
	var we waitingError
	var sde serviceDownError
	var oce *service.OtherConfigError
	var refused extensionRefusal
	var ae *management.APIError
	switch {
	case errors.As(err, &refused) && refused.code == "not_found":
		return exitNotFound
	case errors.As(err, &ue), errors.As(err, &refused):
		return exitUsage
	case errors.As(err, new(changeRefused)):
		return exitChange
	case errors.As(err, &nfe):
		return exitNotFound
	case errors.As(err, &we):
		return exitWaiting
	case management.IsUnreachable(err), errors.As(err, &sde):
		return exitUnreachable
	case errors.As(err, new(noLookup)):
		return exitUsage
	case errors.As(err, new(noConfigError)):
		return exitNotFound
	case errors.As(err, &oce), errors.As(err, new(consentError)):
		return exitChange
	case errors.As(err, &ae):
		switch ae.Status {
		case http.StatusBadRequest:
			return exitUsage
		case http.StatusUnauthorized, http.StatusForbidden:
			return exitRefused
		case http.StatusNotFound:
			return exitNotFound
		case http.StatusConflict, http.StatusUnprocessableEntity, http.StatusPreconditionFailed:
			if readOnly {
				return exitFailed
			}
			return exitChange
		}
	}
	return exitFailed
}
