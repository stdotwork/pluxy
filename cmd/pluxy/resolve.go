package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

type thing struct {
	one, many string
	list      string
	read      func(x *invocation) ([]named, error)
}

var things = map[string]thing{
	"account": {"account", "accounts", "account list", func(x *invocation) ([]named, error) {
		var r management.AccountsReply
		_, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r)
		return namedAccounts(r.Accounts), err
	}},
	"package": {"package", "packages", "ext list", func(x *invocation) ([]named, error) {
		var r management.PackagesReply
		_, err := x.client.Call(x.ctx, http.MethodGet, "/packages", nil, nil, &r)
		var out []named
		for _, p := range r.Packages {
			out = append(out, named{id: p.ID, name: shortID(p.ID)})
		}
		return out, err
	}},
	"key":       keyThing("client key", "key list", "/client-keys"),
	"quota key": keyThing("quota key", "key quota list", "/quota-keys"),
	"agent key": keyThing("agent key", "key agent list", "/agent-keys"),
	"device": {"computer", "computers", "device list", func(x *invocation) ([]named, error) {
		var r management.DevicesReply
		_, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r)
		var out []named
		for _, d := range r.Devices {
			out = append(out, named{id: d.ID, name: d.Name})
		}
		return out, err
	}},
	"model": {"model", "models", "model list", func(x *invocation) ([]named, error) {
		var r management.ModelsReply
		_, err := x.client.Call(x.ctx, http.MethodGet, "/models", nil, nil, &r)
		var out []named
		for _, m := range r.Models {
			out = append(out, named{id: m.ID})
		}
		return out, err
	}},
	"tool": {"tool", "tools", "tool list", func(x *invocation) ([]named, error) {
		var r management.Setup
		_, err := x.client.Call(x.ctx, http.MethodGet, "/setup", nil, nil, &r)
		var out []named
		for _, c := range r.Found.Clients {
			out = append(out, named{id: c.ID, name: c.Name})
		}
		return out, err
	}},
}

func keyThing(one, list, path string) thing {
	return thing{one, one + "s", list, func(x *invocation) ([]named, error) {
		var r management.ClientKeysReply
		_, err := x.client.Call(x.ctx, http.MethodGet, path, nil, nil, &r)
		var out []named
		for _, k := range r.Keys {
			out = append(out, named{id: k.ID, name: k.Label})
		}
		return out, err
	}}
}

func kindOfArg(cmd *command, i int) string {
	if i >= len(cmd.args) {
		if !cmd.more || len(cmd.args) != 1 {
			return ""
		}
		i = 0
	}
	arg := cmd.args[i]
	group, _, _ := strings.Cut(cmd.words, " ")
	switch {
	case arg == "account", arg == "id" && group == "account":
		return "account"
	case arg == "id" && strings.HasPrefix(cmd.words, "key quota "):
		return "quota key"
	case arg == "id" && strings.HasPrefix(cmd.words, "key agent "):
		return "agent key"
	case arg == "id" && group == "key":
		return "key"
	case arg == "id" && group == "ext", arg == "provider":
		return "package"
	case arg == "device":
		return "device"
	case arg == "model":
		return "model"
	case arg == "tool" && group != "outside-tool":
		return "tool"
	}
	return ""
}

func (x *invocation) runNamed(cmd *command) error {
	if x.missing != "" {
		x.onlyLooks = strings.HasSuffix(cmd.words, " show")
		id, err := x.choose(x.missing, cmd.args[len(cmd.args)-1] == "provider")
		if err != nil {
			return err
		}
		x.args = append(slices.Clone(x.args), id)
	}
	if err := x.resolveFlags(); err != nil {
		return err
	}
	err := cmd.run(x)
	var ae *management.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" {
		return err
	}
	changed := false
	for i, said := range x.args {
		kind := kindOfArg(cmd, i)
		if kind == "" || kind == "model" || kind == "tool" || kind == "device" {
			continue
		}
		t := things[kind]
		all, lerr := t.read(x)
		if lerr != nil {
			continue
		}
		found := matching(all, said)
		switch {
		case len(found) == 1 && found[0].id != said:
			x.args = slices.Clone(x.args)
			x.args[i], x.calledAs, changed = found[0].id, said, true
		case len(found) > 1:
			return ambiguous(said, t.many, found, func(id string) string { return "pluxy " + cmd.words + " " + quoteArg(id) })
		case len(found) == 0 && !x.json:
			if near := nearest(all, said); near != "" {
				return withNextStep{err, "did you mean " + near + "? pluxy " + t.list + " shows them all"}
			}
		}
	}
	if !changed {
		return err
	}
	return cmd.run(x)
}

func (x *invocation) resolveFlags() error {
	resolve := func(value *string, kind, flag string) error {
		if *value == "" || strings.HasPrefix(*value, "acc_") || strings.Contains(*value, "/") {
			return nil
		}
		t := things[kind]
		all, err := t.read(x)
		if err != nil {
			return nil
		}
		switch found := matching(all, *value); {
		case len(found) == 1:
			*value = found[0].id
		case len(found) > 1:
			return ambiguous(*value, t.many, found, func(id string) string { return "--" + flag + " " + quoteArg(id) })
		}
		return nil
	}
	return cmpErr(resolve(&x.opts.account, "account", "account"), resolve(&x.opts.clientKey, "key", "client-key"), resolve(&x.opts.provider, "package", "provider"))
}

func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func nearest(all []named, said string) string {
	want := slug(said)
	best, at := "", 1+len([]rune(want))/3
	for _, n := range all {
		for _, name := range []string{n.id, slug(n.name)} {
			if name == "" {
				continue
			}
			if d := typos(name, want); d <= at && d < len([]rune(want)) && (best == "" || d < at) {
				best, at = handle(all, n.id), d
			}
		}
	}
	return best
}

func typos(a, b string) int {
	from, to := []rune(a), []rune(b)
	row := make([]int, len(to)+1)
	for j := range row {
		row[j] = j
	}
	for i := range from {
		last := row[0]
		row[0] = i + 1
		for j := range to {
			cost := 1
			if from[i] == to[j] {
				cost = 0
			}
			last, row[j+1] = row[j+1], min(row[j+1]+1, row[j]+1, last+cost)
		}
	}
	return row[len(to)]
}
