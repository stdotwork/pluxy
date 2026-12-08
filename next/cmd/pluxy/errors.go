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

	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/internal/service"
	"github.com/stdotwork/pluxy/next/management"
)

func nameMissingAccount(cmd *command, pos []string, err error) error {
	var ae *management.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" ||
		!strings.HasPrefix(cmd.words, "account ") || len(cmd.args) == 0 || cmd.args[0] != "id" || len(pos) == 0 {
		return err
	}
	if ae.Message != "no such account" && ae.Message != fmt.Sprintf("no account %q", pos[0]) {
		return err
	}
	named := *ae
	named.Message = fmt.Sprintf("no such account %q", pos[0])
	return &named
}

type notFoundError struct{ msg string }

func (e notFoundError) Error() string { return e.msg }

func printCLIError(stderr io.Writer, asJSON bool, cmd *command, pos []string, t target, err error) {
	if asJSON {
		printError(stderr, true, err)
		return
	}
	msg := fmt.Sprintf("pluxy: %s\n", formatHumanError(cmd, pos, t, err))
	if stderrIsTerminal(stderr) {
		_ = writeEscaped(stderr, []byte(msg))
		return
	}
	io.WriteString(stderr, msg)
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
		case t.urlFrom == fromConfig:
			return fmt.Sprintf("no core is listening at %s. Start one with: pluxy serve -config %s, or check --url", unreach.URL, quoteArg(configPath))
		}
		return fmt.Sprintf("no core is listening at %s (from %s). Start one with: pluxy serve, or check --url", unreach.URL, t.urlFrom)
	}
	var ae *management.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized" && ae.Message == "missing management key":
			return fmt.Sprintf("no management key for %s. Pass --key, set PLUXY_MANAGEMENT_KEY, or use --config <file>", targetURL)
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized" && ae.Message == "invalid management key":
			if t.keyFrom == fromLocal {
				return fmt.Sprintf("%s refused core's local key, %s: it is not the core of %s, or it does not take the local key from this address. Pass --key or set PLUXY_MANAGEMENT_KEY", targetURL, core.LocalKeyPath(configPath), configPath)
			}
			return fmt.Sprintf("wrong management key for %s. Check --key, PLUXY_MANAGEMENT_KEY, or --config <file>", targetURL)
		case ae.Status == http.StatusConflict && ae.Code == "conflict" && strings.Contains(ae.Message, "is set in core's config"):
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
			return "core is not writing its log to a file. Turn it on with: pluxy settings set observability.logs.logging-to-file=true"
		case ae.Status == http.StatusNotFound && ae.Code == "not_found" && cmd != nil && cmd.words == "key remove" && len(pos) > 0 && ae.Message == "no client key in the config file has this ID":
			return fmt.Sprintf("no client key has ID %q. Run pluxy key list to see the configured keys", pos[0])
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
	"key show":        {status: http.StatusNotFound, next: "pluxy key list shows the client keys"},
	"request cancel":  {status: http.StatusNotFound, next: "pluxy requests shows the requests being served"},
	"logs errors":     {status: http.StatusBadRequest, next: "pluxy logs errors shows the error logs"},
	"ext keys remove": {status: http.StatusNotFound, next: "pluxy ext keys shows the trusted keys"},
	"ext settings":    {status: http.StatusNotFound, next: "pluxy ext list shows the packages"},
	"ext install":     {status: http.StatusNotFound, next: installSourceNext},
	"ext try":         {status: http.StatusNotFound, next: installSourceNext},
	"theme show":      {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"theme remove":    {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"chain remove":    {status: http.StatusNotFound, next: "pluxy chain list shows the chains"},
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
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": uf.Error()}})
		fmt.Fprintf(stderr, "%s\n", b)
		return
	}
	if errors.As(err, &ce) {
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": ce.code(), "message": err.Error()}, "gate": ce.gate})
		fmt.Fprintf(stderr, "%s\n", b)
		return
	}
	if errors.As(err, &ae) && json.Valid(ae.Body) {
		stderr.Write(ae.Body)
		if !bytes.HasSuffix(ae.Body, []byte("\n")) {
			fmt.Fprintln(stderr)
		}
		return
	}
	code, msg := errorCode(err)
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	fmt.Fprintf(stderr, "%s\n", b)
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
	case errors.As(err, &ae):
		code, msg = ae.Code, ae.Message
	case errors.As(err, &ue):
		code = "invalid_request"
	case errors.As(err, &nfe), errors.As(err, new(noConfigError)):
		code = "not_found"
	case errors.As(err, &we):
		code = "waiting"
	case management.IsUnreachable(err):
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
	case errors.As(err, &ue), errors.As(err, &refused):
		return exitUsage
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
		case http.StatusConflict, http.StatusUnprocessableEntity:
			if readOnly {
				return exitFailed
			}
			return exitChange
		}
	}
	return exitFailed
}
