package main

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func (x *invocation) draw(lines func(width int) []line) bool {
	s := x.screen()
	if !s.drawn() {
		return false
	}
	for _, l := range lines(s.width) {
		x.printf("%s\n", strings.TrimRight(s.render(l), " "))
	}
	return true
}

func hint(about string, commands ...string) line {
	l := toned(quiet, about)
	for i, c := range commands {
		if i > 0 {
			l = l.say(quiet, "   ")
		}
		l = l.say(accent, c)
	}
	return l
}

func (o *overview) keep(accounts []management.Account) {
	o.accounts, o.handles = accounts, namedAccounts(accounts)
	slices.SortStableFunc(o.accounts, func(a, b management.Account) int {
		return cmp.Or(cmp.Compare(providerTitle(a.Extension), providerTitle(b.Extension)), cmp.Compare(standing(a), standing(b)), cmp.Compare(shownName(a), shownName(b)))
	})
}

func (o *overview) keepKeys(keys []management.ClientKey) {
	if o.keys == nil {
		o.keys = map[string]string{}
	}
	for _, k := range keys {
		o.keys[k.ID] = cmpOr(k.Label, k.Masked)
	}
}

func (x *invocation) around(accounts, keys bool) *overview {
	o := &overview{at: time.Now()}
	if accounts {
		var r management.AccountsReply
		_, _ = x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r)
		o.keep(r.Accounts)
	}
	if keys {
		var r management.ClientKeysReply
		_, _ = x.client.Call(x.ctx, http.MethodGet, "/client-keys", nil, nil, &r)
		o.keepKeys(r.Keys)
	}
	return o
}

func (o *overview) accountNames(ids []string) string {
	var out []string
	for _, id := range ids {
		name := id
		for _, a := range o.accounts {
			if a.ID == id || a.PublicID == id {
				name = shownName(a)
			}
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), ", ")
}

func accountListLines(accounts []management.Account, filtered bool, width int) []line {
	o := &overview{at: time.Now()}
	o.keep(accounts)
	switch {
	case len(accounts) == 0 && filtered:
		return []line{hint("No account fits. All of them: ", "pluxy account list")}
	case len(accounts) == 0:
		return []line{hint("There are no accounts yet. Add one: ", "pluxy setup")}
	}
	out := append(o.accountLines(width, ""), nil)
	if p := o.accountProblems(); len(p) > 0 {
		out = append(append(out, problemLines(p, width)...), nil)
	}
	return append(out, hint("One account: ", "pluxy account show <name>").say(quiet, "   Add one: ").say(accent, "pluxy account add").wrap(width)...)
}

func (o *overview) requestLines(r management.RequestsReply, width int) []line {
	o.running = r.Requests
	out := o.runningLines(width)
	if r.UploadLink != nil {
		out = append(append(out, nil), toned(warn, r.UploadLink.Notice).wrap(width)...)
	}
	if o.recent != nil && len(o.recent.Events) > 0 {
		out = append(append(out, nil), o.eventLines(o.recent.Events, width)...)
		out = append(out, nil)
		out = append(out, hint("More: ", "pluxy history").say(quiet, "   What happened to one: ").say(accent, "pluxy why <number>").wrap(width)...)
	}
	return out
}

const eventsOnTerminal = 20

func (x *invocation) recentEvents(limit int) *management.UsageEventsReply {
	var r management.UsageEventsReply
	q := url.Values{"before": {"0"}, "limit": {itoa(limit)}}
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", q, nil, &r); err != nil || !r.Enabled {
		return nil
	}
	return &r
}

func (o *overview) pastRequests(r management.UsageEventsReply, width int) []line {
	switch {
	case !r.Enabled:
		return []line{hint("Requests are not recorded. Turn it on: ", "pluxy settings set usage.enabled=true")}
	case len(r.Events) == 0:
		return []line{toned(quiet, "No request fits.")}
	}
	events := slices.Clone(r.Events)
	slices.SortStableFunc(events, func(a, b usage.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	out := append(o.eventLines(events, width), nil)
	return append(out, hint("What happened to one, and why: ", "pluxy why <number>").wrap(width)...)
}

var groupTitles = map[string]string{"account": "Account", "key": "Key", "provider": "Provider", "device": "Computer", "model": "Model"}

func usageLines(u management.UsageReply, by string, groups []usage.Group, since string, width int) []line {
	period := "All recorded requests"
	switch {
	case since != "" && !strings.ContainsAny(since, "T:-"):
		period = "Last " + since
	case since != "":
		period = "Since " + since
	case u.Oldest != nil:
		period = "Since " + clock(*u.Oldest, time.Now())
	}
	if !u.Enabled {
		return []line{hint("Usage is not recorded. Turn it on: ", "pluxy settings set usage.enabled=true")}
	}
	head := toned(strong, period+"  ")
	if u.Requests == 0 {
		return []line{head.say(quiet, "no requests")}
	}
	var each []int64
	for _, b := range u.Series {
		each = append(each, b.Requests)
	}
	if len(each) > 1 && len(each) <= width/3 {
		head = head.say(accent, spark(each)+"  ")
	}
	head = head.with(span{text: countOf(int(u.Requests), "request", "requests")})
	if u.Failure > 0 {
		head = head.say(quiet, " · ").say(bad, fmt.Sprintf("%d failed", u.Failure))
	}
	head = head.say(quiet, " · ").with(span{text: shortCount(u.Tokens.Input) + " tokens in, " + shortCount(u.Tokens.Output) + " out"})
	out := head.wrap(width)
	money := text(usd(u.CostUSD) + " spent on API keys. Subscriptions covered work worth " + usd(u.SubscriptionCostUSD) + " at API prices.")
	if u.Unpriced > 0 {
		money = money.say(quiet, fmt.Sprintf(" %s no known price.", countOf(int(u.Unpriced), "request has", "requests have")))
	}
	out = append(append(out, money.wrap(width)...), nil)
	if len(groups) == 0 {
		return out
	}
	top := int64(1)
	for _, g := range groups {
		top = max(top, g.Requests)
	}
	bar := 12
	if width < 90 {
		bar = 6
	}
	cols := []column{{head: groupTitles[by], min: 14}, {drop: 5}, {head: "Requests", right: true}, {head: "Failed", right: true, drop: 1}, {head: "In", right: true, drop: 3}, {head: "Out", right: true, drop: 3},
		{head: "Spent", right: true}, {head: "Covered", right: true, drop: 2}, {head: "First reply", right: true, drop: 4}}
	var rows [][]line
	for _, g := range groups {
		name, provider := g.Name, g.Provider
		switch by {
		case "provider":
			name, provider = providerTitle(g.Name), g.Name
			if strings.HasPrefix(g.Name, "(") {
				name = g.Name
			}
		case "account", "key", "device":
			name = cmp.Or(g.Label, g.Name)
		}
		label := text(name)
		if provider != "" {
			label = line{swatch(slotOf("provider", provider), "● "), {text: name}}
		}
		failed := text("")
		if g.Failure > 0 {
			failed = toned(bad, shortCount(g.Failure))
		}
		full := int((g.Requests*int64(bar) + top - 1) / top)
		first := ""
		if g.TTFTRequests > 0 {
			first = tookWords(g.AverageTTFTMS)
		}
		rows = append(rows, []line{label, toned(accent, strings.Repeat("━", full)).say(quiet, strings.Repeat("─", bar-full)), text(shortCount(g.Requests)), failed, text(shortCount(g.Tokens.Input)), text(shortCount(g.Tokens.Output)),
			money2(g.CostUSD), money2(g.SubscriptionCostUSD), toned(quiet, first)})
	}
	out = append(append(out, fitGrid(cols, rows, width)...), nil)
	return append(out, hint("Split it: ", "--by account", "--by key", "--by provider", "--by device").say(quiet, "   Narrow it: ").say(accent, "--since 24h").wrap(width)...)
}

func money2(v float64) line {
	if v == 0 {
		return nil
	}
	return text(usd(v))
}

func (o *overview) modelLines(r management.ModelsReply, width int) []line {
	if len(r.Models) == 0 {
		return []line{hint("No account serves a model yet. Add one: ", "pluxy setup")}
	}
	models := slices.Clone(r.Models)
	slices.SortStableFunc(models, func(a, b route.ServedModel) int {
		return cmp.Or(cmp.Compare(providerTitle(a.Extension), providerTitle(b.Extension)), cmp.Compare(a.ID, b.ID))
	})
	cols := []column{{head: "Model", min: 18}, {head: "Reads", right: true, drop: 1}, {head: "Accounts", min: 14, wraps: true}, {head: "Is", min: 12, drop: 2}}
	var rows [][]line
	provider := "\x00"
	for _, m := range models {
		if m.Extension != provider {
			provider = m.Extension
			title := cmp.Or(m.From, "Chosen when asked")
			if provider != "" {
				title = providerTitle(provider)
			}
			rows = append(rows, []line{{swatch(slotOf("provider", cmpOr(provider, "?")), "● "), {text: title, tone: strong}}})
		}
		reads, is := "", ""
		if m.ContextLength > 0 {
			reads = shortCount(int64(m.ContextLength)) + " tokens"
		}
		if m.Upstream != "" && m.Upstream != m.ID {
			is = m.Upstream
		}
		rows = append(rows, []line{text("  " + m.ID), toned(quiet, reads), text(o.accountNames(m.Accounts)), toned(quiet, is)})
	}
	out := append(fitGrid(cols, rows, width), nil)
	return append(out, hint("Which account answers: ", "pluxy route <model>").wrap(width)...)
}

func (o *overview) keyLines(keys []management.ClientKey, width int) []line {
	if len(keys) == 0 {
		return []line{hint("There are no client keys. Make one: ", "pluxy key add --label <name>")}
	}
	var names []named
	for _, k := range keys {
		names = append(names, named{id: k.ID, name: k.Label})
	}
	cols := []column{{head: "Key", min: 12}, {head: "Value", drop: 3}, {head: "Tools", min: 8, drop: 2}, {head: "Ends", min: 8}, {head: "Accounts", min: 10, wraps: true}, {head: "Made", drop: 1}, {head: "ID", drop: 4}}
	var rows [][]line
	for _, k := range keys {
		id, ends, may := "", text(""), ""
		if handle(names, k.ID) == k.ID {
			id = k.ID
		}
		switch {
		case k.Ended:
			ends = toned(bad, "ended "+clock(*k.EndsAt, o.at))
		case k.EndsAt != nil:
			ends = text(clock(*k.EndsAt, o.at))
		}
		if k.Accounts != nil {
			may = cmpOr(o.accountNames(*k.Accounts), "none")
		}
		made := ""
		if k.Source == management.KeySourceHome {
			made = "by your home"
		}
		rows = append(rows, []line{text(cmpOr(k.Label, "no name")), toned(quiet, k.Masked), text(strings.Join(k.Tools, ", ")), ends, text(may), toned(quiet, made), toned(quiet, id)})
	}
	out := append(fitGrid(cols, rows, width), nil)
	return append(out, hint("The whole key: ", "pluxy key show <name>").say(quiet, "   Another: ").say(accent, "pluxy key add --label <name>").wrap(width)...)
}

func toolLines(tools []clientListRow, width int) []line {
	var rows [][]line
	var missing []string
	add := func(title string, fits func(clientListRow) bool) {
		first := true
		for _, r := range tools {
			if !fits(r) {
				continue
			}
			if first {
				rows, first = append(rows, []line{toned(strong, title)}), false
			}
			t, state := toolState(r)
			next := ""
			if t != good {
				next = "pluxy tool connect " + r.ID
			}
			rows = append(rows, []line{{{text: "  "}, swatch(slotOf("tool", r.ID), "● "), {text: r.Name}}, toned(t, state), text(r.Model), toned(accent, next), toned(quiet, r.Config)})
		}
	}
	add("Connected", func(r clientListRow) bool { return r.Connected })
	add("Not connected", func(r clientListRow) bool { return !r.Connected && r.Found })
	for _, r := range tools {
		if !r.Connected && !r.Found {
			missing = append(missing, r.Name)
		}
	}
	out := fitGrid([]column{{min: 14}, {min: 12}, {min: 10, drop: 1}, {drop: 2}, {min: 12, drop: 3}}, rows, width)
	if len(missing) > 0 {
		if len(out) > 0 {
			out = append(out, nil)
		}
		out = append(out, toned(strong, "Not found here  ").say(quiet, strings.Join(missing, ", ")).wrap(width)...)
	}
	out = append(out, nil)
	return append(out, hint("Any other tool: ", "pluxy tool show").wrap(width)...)
}

func toolState(r clientListRow) (tone, string) {
	switch {
	case r.Update == management.ClientUpdateOffered:
		return warn, "connected, update waiting"
	case r.Connected && r.ConnectedByPluxy:
		return good, "connected"
	case r.Connected:
		return good, "connected by hand"
	case r.State == management.ClientStateNeedsUpdate:
		return warn, "goes somewhere else"
	case r.State == management.ClientStateRefused:
		return bad, "settings cannot be changed"
	case r.State == management.ClientStateUnchecked:
		return quiet, "not checked"
	}
	return quiet, "not connected"
}

func packageLines(packages []management.Package, width int) []line {
	if len(packages) == 0 {
		return []line{hint("No package is installed. See what there is: ", "pluxy ext available")}
	}
	kinds := map[string]string{"provider": "Providers", "client": "Tool add-ons", "strategy": "Routing", "theme": "Themes"}
	kindOf := func(p management.Package) string {
		if len(p.Kinds) == 0 {
			return "Others"
		}
		return cmpOr(kinds[p.Kinds[0]], "Others")
	}
	sorted := slices.Clone(packages)
	order := []string{"Providers", "Tool add-ons", "Routing", "Themes", "Others"}
	slices.SortStableFunc(sorted, func(a, b management.Package) int {
		return cmp.Or(cmp.Compare(slices.Index(order, kindOf(a)), slices.Index(order, kindOf(b))), cmp.Compare(packageTitle(a), packageTitle(b)))
	})
	var rows [][]line
	last := ""
	for _, p := range sorted {
		if k := kindOf(p); k != last {
			rows, last = append(rows, []line{toned(strong, k)}), k
		}
		t, state := packageState(p)
		version := toned(quiet, p.Version)
		if p.Pinned {
			version = version.say(quiet, " pinned")
		}
		if p.Update != "" {
			version = version.say(warn, " → "+p.Update)
		}
		trust := trustText(p.Installed)
		if trust == "Comes with pluxy" {
			trust = ""
		}
		rows = append(rows, []line{text("  " + packageTitle(p)), toned(quiet, p.ID), version, toned(t, state), text(trust)})
	}
	return fitGrid([]column{{min: 14}, {drop: 1}, {drop: 2}, {min: 16, wraps: true}, {min: 12, drop: 3}}, rows, width)
}

func packageTitle(p management.Package) string {
	return cmp.Or(providerTitles[shortID(p.ID)], p.Title, providerTitle(p.ID))
}

func packageState(p management.Package) (tone, string) {
	switch {
	case p.Revoked != "":
		return bad, "withdrawn: " + p.Revoked
	case p.Error != "":
		return bad, "stopped: " + p.Error
	case p.RolledBack != nil:
		return warn, rolledBackText(p.RolledBack)
	case !p.Enabled:
		return quiet, "off"
	case p.Trial:
		return warn, "on trial until pluxy stops"
	}
	switch p.State {
	case "active":
		return good, "running"
	case "idle":
		return plainTone, "ready, starts when needed"
	}
	return plainTone, strings.ReplaceAll(p.State, "_", " ")
}
