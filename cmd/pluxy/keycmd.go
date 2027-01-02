package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

func showKeyFlag(fs *flag.FlagSet, o *opts) {
	fs.BoolVar(&o.showKey, "show-key", false, "print the management key on standard output, when this command holds it (rotate-management: the new key, once)")
}

func (x *invocation) emit(format string, a ...any) error {
	_, err := fmt.Fprintf(x.stdout, format, a...)
	return err
}

func runKeyManagement(x *invocation) error {
	t := x.target
	var where string
	switch t.keyFrom {
	case fromConfig:
		where = "the management_key field of " + t.configName()
	case fromLocal:
		where = "core's local key on this computer, " + core.LocalKeyPath(t.config) + ", which core writes anew at each start and takes only from this computer"
	case "--key":
		where = "--key on this command line; pluxy keeps it nowhere else"
	default:
		where = "the " + t.keyFrom + " environment variable"
	}
	hashOnly := t.configName() + " keeps only a hash of the management key, so the key cannot be shown. pluxy key rotate-management --show-key makes a new one and shows it once"
	if x.opts.showKey && t.keyFrom == fromLocal {
		return errors.New(hashOnly + "; the pluxy commands use core's local key, which works only on this computer")
	}
	var err error
	switch {
	case x.json:
		out := map[string]string{"from": t.keyFrom}
		if t.keyFrom == fromConfig || t.keyFrom == fromLocal {
			out["config"] = absPath(t.config)
		}
		if x.opts.showKey {
			out["key"] = t.key
		}
		b, merr := json.Marshal(out)
		if merr != nil {
			return merr
		}
		err = x.emit("%s\n", b)
	case x.opts.showKey:
		x.eprintf("The management key, from %s:\n", x.errCell(where))
		err = x.emit("%s\n", t.key)
	case t.keyFrom == fromLocal:
		err = x.emit("The pluxy commands use %s.\n", x.cell(where))
		x.eprintf("%s.\n", hashOnly)
	default:
		err = x.emit("The management key is in %s.\n", x.cell(where))
		x.eprintf("pluxy key management --show-key prints it.\n")
		if t.keyFrom == fromConfig {
			x.eprintf("It is still in clear there: core puts a hash of it in its place when it next starts or reloads that file.\n")
		}
	}
	if err != nil {
		return fmt.Errorf("writing to standard output failed: %v", err)
	}
	return nil
}

func runKeyRotate(x *invocation) error {
	t := x.target
	switch {
	case !x.opts.showKey && x.json:
		return usageError{"--json prints the API's reply, which holds the new key: add --show-key"}
	case !x.opts.showKey && !onThisComputer(t.url):
		return usageError{fmt.Sprintf("pluxy at %s is not on this computer: without --show-key nobody would hold the new key, and only a person on that computer could make another; add --show-key to print the new key", t.url)}
	case !x.opts.yes && !x.prompts():
		return usageError{"changing the management key stops every program that uses the old one: pass --yes, or run it on a terminal to be asked"}
	}
	if !x.opts.yes && !confirm(x.stdin, x.stderr, fmt.Sprintf("Replace the management key of pluxy at %s? Every program that uses the old key stops reaching pluxy until it is given the new one. [y/N]: ", x.errCell(t.url))) {
		x.eprintf("The management key was not changed.\n")
		return nil
	}
	var staged struct {
		Value  string `json:"value"`
		Config string `json:"config"`
	}
	body, err := x.client.Call(x.ctx, http.MethodPost, "/management-key/rotate/stage", nil, nil, &staged)
	var ae *management.APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		return fmt.Errorf("%s is an older pluxy that cannot change its key in two steps. Nothing changed. Use the pluxy command of the same version as it", t.url)
	case errors.As(err, &ae):
		return err
	case err == nil && (staged.Value == "" || staged.Config == ""):
		err = errors.New("its reply held no new key")
	}
	if err != nil {
		return fmt.Errorf("%s did not answer the key change (%v). Nothing changed: your management key still works. Run the command again", t.url, err)
	}
	if x.opts.showKey {
		var werr error
		if x.json {
			_, werr = x.stdout.Write(body)
		} else {
			werr = x.emit("%s\n", staged.Value)
		}
		if werr != nil {
			return fmt.Errorf("the new key could not be printed (%v), so it was not put into use. Nothing changed: your management key still works", werr)
		}
	}
	commit := map[string]string{"value": staged.Value}
	_, err = x.client.Call(x.ctx, http.MethodPost, "/management-key/rotate/commit", nil, commit, nil)
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusConflict:
		return x.notInUse(ae)
	case errors.As(err, &ae):
		return err
	case err != nil:
		if err := x.commitAgain(commit); err != nil {
			return err
		}
	}
	x.eprintf("The management key is changed: the old one no longer works.\n")
	x.eprintf("pluxy at %s keeps only a hash of the new key, in %s, the config file it runs on.\n", x.errCell(t.url), x.errCell(staged.Config))
	if !x.opts.showKey {
		x.eprintf("The new key was not shown, and nobody holds it. To get a key, for the web panel or another computer, run pluxy key rotate-management --show-key, which makes another one and shows it once.\n")
	}
	x.giveNewKey()
	return nil
}

func (x *invocation) notInUse(err error) error {
	return fmt.Errorf("%s did not put the new key into use (%v). Nothing changed: your management key still works. Run the command again", x.target.url, err)
}

func (x *invocation) commitAgain(commit map[string]string) error {
	t := x.target
	_, err := x.client.Call(x.ctx, http.MethodPost, "/management-key/rotate/commit", nil, commit, nil)
	var ae *management.APIError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ae) && ae.Status == http.StatusConflict:
		return x.notInUse(ae)
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		check := management.Client{URL: t.url, Key: commit["value"], HTTP: t.http}
		if _, err = check.Call(x.ctx, http.MethodGet, "/status", nil, nil, nil); err == nil {
			return nil
		}
		if x.opts.showKey {
			return fmt.Errorf("%s refuses the old key now, but did not answer the new one (%v). Try the new key printed above", t.url, err)
		}
		return fmt.Errorf("%s refuses the old key now, but did not answer the new one (%v). Nobody holds the new key: on pluxy's computer, run pluxy key rotate-management --show-key", t.url, err)
	}
	if x.opts.showKey {
		return fmt.Errorf("%s stopped answering while changing the key (%v). Try the new key printed above; if it is refused, your old key still works", t.url, err)
	}
	return fmt.Errorf("%s stopped answering while changing the key (%v). If your old key is refused, it changed, and nobody holds the new key: on pluxy's computer, run pluxy key rotate-management --show-key", t.url, err)
}

func (x *invocation) giveNewKey() {
	shown := x.opts.showKey
	switch {
	case x.target.keyFrom == "PLUXY_MANAGEMENT_KEY" && shown:
		x.eprintf("PLUXY_MANAGEMENT_KEY still holds the old key: set it to the new one.\n")
	case x.target.keyFrom == "PLUXY_MANAGEMENT_KEY":
		x.eprintf("PLUXY_MANAGEMENT_KEY still holds the old key: unset it, so pluxy commands on this computer use core's local key.\n")
	case x.target.keyFrom == "--key" && shown:
		x.eprintf("The key given with --key was the old one: give the new one from now on.\n")
	case x.target.keyFrom == "--key":
		x.eprintf("The key given with --key was the old one: leave --key out, so pluxy commands on this computer use core's local key.\n")
	case x.target.keyFrom == fromLocal:
		x.eprintf("pluxy commands on this computer keep working: they use core's local key, which a new management key does not change.\n")
	}
	if !shown {
		x.eprintf("Every other program that used the old key, such as the web panel or a script, stops reaching pluxy until it is given a key that pluxy key rotate-management --show-key makes.\n")
		return
	}
	x.eprintf("Give the new key to every other program that used the old one: sign in to the web panel again; " +
		"in the desktop app, enter it on the Connection page when the app connects to this pluxy; " +
		"and update PLUXY_MANAGEMENT_KEY or --key wherever scripts set them.\n")
}

func onThisComputer(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && thismachine.Has(u.Hostname())
}

func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

func runKeyList(x *invocation) error {
	var r management.ClientKeysReply
	return x.call(http.MethodGet, "/client-keys", nil, nil, &r, func() {
		if x.draw(func(width int) []line { return x.around(true, false).keyLines(r.Keys, width) }) {
			return
		}
		rows := keyRows(r.Keys)
		if slices.ContainsFunc(r.Keys, func(k management.ClientKey) bool { return k.EndsAt != nil || k.Accounts != nil }) {
			rows[0] = append(rows[0], "ENDS", "ACCOUNTS")
			for i, k := range r.Keys {
				rows[i+1] = append(rows[i+1], keyEnds(k), x.cell(keyAccounts(k)))
			}
		}
		x.table(rows)
	})
}

func keyEnds(k management.ClientKey) string {
	return formatKeyEnd(k, "never", func(at time.Time) string { return at.Local().Format(time.DateTime) })
}

func formatKeyEnd(k management.ClientKey, never string, format func(time.Time) string) string {
	at := k.EndsAt
	if at != nil && at.Equal(time.Unix(0, 0)) {
		at = k.EndedAt
	}
	switch {
	case k.Ended && at == nil:
		return "ended"
	case at == nil:
		return never
	case k.Ended:
		return "ended " + format(*at)
	}
	return format(*at)
}

func keyAccounts(k management.ClientKey) string {
	switch {
	case k.Accounts == nil:
		return "all"
	case len(*k.Accounts) == 0:
		return "none"
	}
	return strings.Join(*k.Accounts, ", ")
}

func endOf(value string, now time.Time) (time.Time, error) {
	units := map[byte]time.Duration{'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}
	if value != "" {
		if unit := units[value[len(value)-1]]; unit != 0 {
			if n, err := strconv.Atoi(value[:len(value)-1]); err == nil && n > 0 && n <= int(100*365*24*time.Hour/unit) {
				return now.Add(time.Duration(n) * unit), nil
			}
		}
	}
	if day, err := time.ParseInLocation(time.DateOnly, value, now.Location()); err == nil {
		return day.AddDate(0, 0, 1), nil
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at, nil
	}
	return time.Time{}, usageError{fmt.Sprintf("%q is not an end: write a length such as 12h, 1d or 1w, a day such as 2027-01-31, or a time such as 2027-01-31T18:00:00Z", value)}
}

func keyRows(keys []management.ClientKey) [][]string {
	rows := [][]string{{"ID", "KEY", "LABEL", "SOURCE"}}
	for _, k := range keys {
		source := "this pluxy"
		if k.Source == management.KeySourceHome {
			source = "from home"
		}
		rows = append(rows, []string{k.ID, k.Masked, dash(k.Label), source})
	}
	return rows
}

func runKeyAdd(x *invocation) error {
	var r management.NewClientKeyReply
	body := map[string]any{}
	if x.opts.label != "" {
		body["label"] = x.opts.label
	}
	if x.opts.keyEnds != "" {
		at, err := endOf(x.opts.keyEnds, time.Now())
		if err != nil {
			return err
		}
		body["ends_at"] = at.UTC()
	}
	if x.opts.keyAccounts != "" {
		body["accounts"] = namesOrNull(x.opts.keyAccounts)
	}
	var sent any
	if len(body) > 0 {
		sent = body
	}
	return x.call(http.MethodPost, "/client-keys", nil, sent, &r, func() {
		x.printf("%s\n", r.Value)
		if r.Key.EndsAt != nil {
			x.eprintf("It works until %s.\n", keyEnds(r.Key))
		}
		x.eprintf("pluxy key show %s prints it again.\n", r.Key.ID)
	})
}

func runKeyShow(x *invocation) error {
	var r management.NewClientKeyReply
	return x.call(http.MethodPost, "/client-keys/"+url.PathEscape(x.args[0])+"/reveal", nil, nil, &r, func() {
		x.printf("%s\n", r.Value)
	})
}

func runKeyRemove(x *invocation) error {
	return x.call(http.MethodDelete, "/client-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
		x.printf("client key %s removed\n", x.args[0])
	})
}

func runKeySet(x *invocation) error {
	body := map[string]json.RawMessage{}
	for _, pair := range x.args[1:] {
		name, value, _ := strings.Cut(pair, "=")
		switch {
		case !strings.Contains(pair, "="), name != "label" && name != "ends" && name != "accounts":
			return usageError{fmt.Sprintf("%q cannot be changed here: write label=<name>, ends=<length, day or time> or accounts=<id,id>, or null for any of them to take it off", pair)}
		case name == "accounts":
			body["accounts"] = namesOrNull(value)
		case name == "ends" && value == "null":
			body["ends_at"] = json.RawMessage("null")
		case name == "ends":
			at, err := endOf(value, time.Now())
			if err != nil {
				return err
			}
			body["ends_at"], _ = json.Marshal(at.UTC())
		default:
			raw, err := setValue(name, value, false)
			if err != nil {
				return err
			}
			body["label"] = raw
		}
	}
	var r management.ClientKey
	return x.call(http.MethodPatch, "/client-keys/"+url.PathEscape(x.args[0]), nil, body, &r, func() {
		x.printf("client key %s changed: label %s, ends %s, accounts %s\n", x.cell(r.ID), x.cell(dash(r.Label)), keyEnds(r), x.cell(keyAccounts(r)))
	})
}

func runQuotaKeySet(x *invocation) error {
	return setKeyLabel(x, "quota key", "/quota-keys/"+url.PathEscape(x.args[0]))
}

func setKeyLabel(x *invocation, kind, path string) error {
	name, value, ok := strings.Cut(x.args[1], "=")
	if !ok || name != "label" {
		return usageError{fmt.Sprintf("%q cannot be changed here: write label=<name>, or label=null for none", x.args[1])}
	}
	raw, err := setValue(name, value, false)
	if err != nil {
		return err
	}
	var r management.ClientKey
	return x.call(http.MethodPatch, path, nil, map[string]json.RawMessage{"label": raw}, &r, func() {
		x.printf("%s %s labelled %s\n", kind, x.cell(r.ID), x.cell(dash(r.Label)))
	})
}

func runQuotaKeyList(x *invocation) error {
	var r management.ClientKeysReply
	return x.call(http.MethodGet, "/quota-keys", nil, nil, &r, func() {
		if x.draw(func(width int) []line {
			return otherKeyLines(r.Keys, "No quota key: with one, another program can read what is left on your accounts and today's totals, and nothing else.", "pluxy key quota", width)
		}) {
			return
		}
		x.table(keyRows(r.Keys))
	})
}

func runQuotaKeyAdd(x *invocation) error {
	var body any
	if x.opts.label != "" {
		body = map[string]string{"label": x.opts.label}
	}
	var r management.NewClientKeyReply
	return x.call(http.MethodPost, "/quota-keys", nil, body, &r, func() {
		x.printf("%s\n", r.Value)
		x.eprintf("It reads quota and today's usage totals. pluxy key quota show %s prints it again; pluxy outside-tool shows the address to give with it.\n", r.Key.ID)
	})
}

func runQuotaKeyShow(x *invocation) error {
	var r management.NewClientKeyReply
	return x.call(http.MethodPost, "/quota-keys/"+url.PathEscape(x.args[0])+"/reveal", nil, nil, &r, func() {
		x.printf("%s\n", r.Value)
	})
}

func runQuotaKeyRemove(x *invocation) error {
	return x.call(http.MethodDelete, "/quota-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
		x.printf("quota key %s removed\n", x.args[0])
	})
}

func runAgentKeySet(x *invocation) error {
	return setKeyLabel(x, "agent key", "/agent-keys/"+url.PathEscape(x.args[0]))
}

func runAgentKeyList(x *invocation) error {
	var r management.ClientKeysReply
	return x.call(http.MethodGet, "/agent-keys", nil, nil, &r, func() {
		if x.draw(func(width int) []line {
			return otherKeyLines(r.Keys, "No agent key: with one, a coding agent on another computer can ask pluxy how it is doing.", "pluxy key agent", width)
		}) {
			return
		}
		rows := keyRows(r.Keys)
		rows[0] = append(rows[0], "ACCESS")
		for i, k := range r.Keys {
			access := "read"
			if k.AllowPause {
				access = "read + pause"
			}
			rows[i+1] = append(rows[i+1], access)
		}
		x.table(rows)
	})
}

func runAgentKeyAdd(x *invocation) error {
	var body any
	if x.opts.allowPause {
		body = map[string]any{"label": x.opts.label, "allow_pause": true}
	} else if x.opts.label != "" {
		body = map[string]string{"label": x.opts.label}
	}
	var r management.NewClientKeyReply
	return x.call(http.MethodPost, "/agent-keys", nil, body, &r, func() {
		if x.opts.allowPause {
			if !r.Key.AllowPause {
				x.eprintf("This core did not grant pause access. The new key is read-only.\n")
			} else {
				x.printf("%s\n", r.Value)
				x.eprintf("This agent can read and pause accounts at %s/mcp. Paused accounts stay off until you enable them.\n", x.target.url)
				return
			}
		}
		x.printf("%s\n", r.Value)
		x.eprintf("It reaches pluxy's read-only agent tools over HTTP and nothing else: give an agent the address %s/mcp (or the one its computer reaches pluxy at) and the header Authorization: Bearer <key>. pluxy key agent show %s prints it again.\n", x.target.url, r.Key.ID)
	})
}

func runAgentKeyShow(x *invocation) error {
	var r management.NewClientKeyReply
	return x.call(http.MethodPost, "/agent-keys/"+url.PathEscape(x.args[0])+"/reveal", nil, nil, &r, func() {
		x.printf("%s\n", r.Value)
	})
}

func runAgentKeyRemove(x *invocation) error {
	return x.call(http.MethodDelete, "/agent-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
		x.printf("agent key %s removed\n", x.args[0])
	})
}

func runQuotaSource(x *invocation) error {
	var r management.QuotaSource
	return x.call(http.MethodGet, "/setup/quota-source", nil, nil, &r, func() {
		x.printf("Address: %s\n", x.cell(r.URL))
		x.printf("Send a quota key as a bearer token (pluxy key quota add makes one); client keys do not work there.\n")
		for _, t := range r.Tools {
			if t.Problem != "" {
				x.eprintf("%s: %s\n", x.errCell(t.Name), x.errCell(t.Problem))
			}
			switch {
			case t.Connected:
				x.printf("%s reads pluxy's quota (%s): pluxy outside-tool disconnect %s stops it.\n", x.cell(t.Name), x.cell(t.Settings), x.cell(t.ID))
			case t.Installed:
				x.printf("%s is installed here: pluxy outside-tool connect %s sets it up.\n", x.cell(t.Name), x.cell(t.ID))
			default:
				x.printf("%s is not installed on core's computer: add the address and a quota key in its settings, under Usage providers.\n", x.cell(t.Name))
			}
			switch {
			case t.Installed && t.AgentTools == management.AgentToolsOn:
				x.printf("%s's agents can use pluxy's agent tools (pluxy mcp): pluxy outside-tool agent-tools %s off takes them out.\n", x.cell(t.Name), x.cell(t.ID))
			case t.Installed:
				x.printf("%s's agents have no pluxy agent tools: pluxy outside-tool agent-tools %s on adds them.\n", x.cell(t.Name), x.cell(t.ID))
			}
		}
	})
}

func runQuotaSourceConnect(x *invocation, verb string) error {
	var r management.QuotaSourceConnection
	var body any
	if verb == "connect" && x.opts.agentTools.set {
		body = map[string]bool{"agent_tools": x.opts.agentTools.on}
	}
	return x.call(http.MethodPost, "/setup/quota-source/"+url.PathEscape(x.args[0])+"/"+verb, nil, body, &r, func() {
		name := x.cell(r.Tool.Name)
		if r.Tool.Settings != "" {
			change := r.Change
			if change == "removed" {
				change = "changed"
			}
			x.printf("%s: %s\n", x.cell(r.Tool.Settings), x.cell(change))
		}
		if verb == "connect" {
			x.printf("%s reads pluxy's quota now, with a key that can only read it. It picks up the change by itself.\n", name)
			printQuotaSourceAgentTools(x, r)
			return
		}
		x.printf("%s no longer reads pluxy's quota.\n", name)
		if r.AgentToolsRemoved {
			x.printf("pluxy's agent tools are out of its MCP servers.\n")
		}
		if r.KeyRemoved {
			x.printf("The quota key pluxy made for it is removed.\n")
		}
	})
}

func printQuotaSourceAgentTools(x *invocation, r management.QuotaSourceConnection) {
	name := x.cell(r.Tool.Name)
	switch {
	case r.AgentToolsProblem != "":
		x.eprintf("%s reads pluxy's quota, but pluxy could not add its agent tools: %s\n", x.errCell(r.Tool.Name), x.errCell(r.AgentToolsProblem))
	case r.Tool.AgentTools == management.AgentToolsOn:
		x.printf("%s's agents can ask pluxy about quota, models, routes and failed requests (pluxy mcp, an MCP server in its settings). A session already open reads it when it starts again.\n", name)
	}
}

func runQuotaSourceAgentTools(x *invocation) error {
	tool, word := x.args[0], x.args[1]
	if word != "on" && word != "off" {
		return usageError{fmt.Sprintf("agent tools are on or off, not %q", word)}
	}
	on := word == "on"
	var r management.QuotaSourceConnection
	return x.call(http.MethodPost, "/setup/quota-source/"+url.PathEscape(tool)+"/agent-tools", nil, map[string]bool{"on": on}, &r, func() {
		if r.Tool.Settings != "" {
			change := r.Change
			if change == management.ClientFileRemoved {
				change = management.ClientFileChanged
			}
			x.printf("%s: %s\n", x.cell(r.Tool.Settings), x.cell(change))
		}
		if on {
			printQuotaSourceAgentTools(x, r)
			return
		}
		if r.Tool.Connected {
			x.printf("pluxy's agent tools are out of %s's MCP servers; its quota source stays.\n", x.cell(r.Tool.Name))
			return
		}
		x.printf("pluxy's agent tools are out of %s's MCP servers.\n", x.cell(r.Tool.Name))
	})
}
