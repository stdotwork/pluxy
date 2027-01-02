package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func (o *overview) accountDetail(a management.Account, width int) []line {
	now := o.at
	t, state := o.accountState(a)
	name := handle(o.handles, a.ID)
	label := line{swatch(slotOf("provider", a.Extension), "● "), {text: shownName(a), tone: strong}}
	details := line{{text: "  " + providerTitle(a.Extension), tone: quiet}, {text: "  " + state, tone: t}}
	out := []line{label.with(details...)}
	if out[0].width() > width {
		out = append([]line{label.cut(width)}, details.wrap(width)...)
	}
	out = append(out, nil)
	if p := accountProblem(a, name); !a.Disabled && t == bad {
		out = append(append(out, problemLines([]problem{p}, width)...), nil)
	}
	var plan string
	if a.Quota != nil && a.Quota.Quota != nil {
		plan = a.Quota.Quota.Plan
		if limits := limitLines(a.Quota.Quota.Limits, now, width); limits != nil {
			out = append(out, limits...)
			if at := a.Quota.FetchedAt; !at.IsZero() {
				out = append(out, toned(quiet, "  read "+shortSpan(now.Sub(at))+" ago"))
			}
			out = append(out, nil)
		}
	}
	facts := [][2]string{{"Access", accessWords(a, plan)}, {"From", sourceWords(a)}, {"Order", orderWords(a)}}
	if len(a.Tags) > 0 {
		facts = append(facts, [2]string{"Tags", strings.Join(a.Tags, ", ")})
	}
	if len(a.OnlyFor) > 0 {
		facts = append(facts, [2]string{"Only for", strings.Join(a.OnlyFor, ", ")})
	}
	if len(a.NotFor) > 0 {
		facts = append(facts, [2]string{"Not for", strings.Join(a.NotFor, ", ")})
	}
	if len(a.GoneKeys) > 0 {
		facts = append(facts, [2]string{"Check", accountview.GoneKeys(a)})
	}
	if a.NotMoved != "" {
		facts = append(facts, [2]string{"Home", a.NotMoved})
	}
	if e := a.LastError; e != nil {
		when := ""
		if a.LastErrorAt != nil {
			when = " (" + clock(*a.LastErrorAt, now) + ")"
		}
		facts = append(facts, [2]string{"Last error", e.Message + when})
	}
	facts = append(facts, [2]string{"ID", a.ID})
	out = append(append(out, factLines(facts, width)...), nil)
	verb := "off"
	if a.Disabled {
		verb = "on"
	}
	next := toned(accent, "pluxy "+verb+" "+quoteArg(name))
	return append(out, next.say(quiet, "   ").say(accent, "pluxy account test "+quoteArg(name)).say(quiet, "   ").say(accent, "pluxy account set "+quoteArg(name)+" …").cut(width))
}

func accessWords(a management.Account, plan string) string {
	switch accountview.Access(a.Kind) {
	case "subscription":
		if plan != "" {
			return "subscription, " + plan
		}
		return "subscription"
	case "key":
		return "API key: each request costs money"
	}
	return accountview.Access(a.Kind)
}

func sourceWords(a management.Account) string {
	switch {
	case a.Source == "home":
		return "your home, which lends it to this computer"
	case a.OnlyHere != nil && *a.OnlyHere:
		return "this computer, and it stays here"
	case a.OnlyHere != nil:
		return "this computer, and it goes to your home"
	case a.Source == "config":
		return "the settings file"
	}
	return "this computer"
}

func orderWords(a management.Account) string {
	out := "priority " + itoa(a.Priority)
	if a.Priority == 0 {
		out = "same as the others"
	}
	if a.Weight != nil {
		out += ", weight " + itoa(*a.Weight)
	}
	return out
}

func eventDeviceNames(events []usage.Event) usageDeviceNames {
	names := usageDeviceNames{}
	for _, e := range events {
		names.record(e.Device, e.DeviceName)
	}
	return names
}

func (o *overview) eventLines(events []usage.Event, width int) []line {
	names := eventDeviceNames(events)
	cols := []column{{head: "No.", right: true, drop: 4}, {head: "When"}, {head: "Model", min: 14}, {head: "Account", min: 8}, {head: "From", min: 8, drop: 1}, {head: "Result", min: 8, wraps: false}, {head: "Took", right: true, drop: 3}, {head: "Tokens", right: true, drop: 2}}
	var rows [][]line
	for _, e := range events {
		result := toned(good, "ok")
		if e.Failed {
			result = toned(bad, failureWords(e))
		} else if e.Attempts > 1 {
			result = result.say(quiet, ", try "+itoa(e.Attempts))
		}
		tokens := ""
		if e.Tokens.Total != nil {
			tokens = shortCount(*e.Tokens.Total)
		}
		from := cmpOr(e.Label, o.keys[e.KeyID])
		if e.Package != "" {
			from = providerTitle(e.Package)
		}
		if e.DeviceName != "" {
			device := names.label(e.Device, e.DeviceName, true)
			if device != e.DeviceName {
				cols[4].wraps = true
			}
			from = strings.TrimPrefix(from+" on "+device, " on ")
		}
		rows = append(rows, []line{toned(quiet, strconv.FormatUint(e.Seq, 10)), toned(quiet, clock(e.Timestamp, o.at)), {swatch(slotOf("provider", cmpOr(e.Provider, "?")), "● "), {text: cmpOr(e.Model, e.Endpoint)}},
			text(cmpOr(e.AccountName, e.Account)), text(from), result, text(tookWords(e.LatencyMS)), text(tokens)})
	}
	return fitGrid(cols, rows, width)
}

func tookWords(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case ms < 1000:
		return itoa(int(ms)) + "ms"
	case d < time.Minute:
		return trimZero(d.Seconds()) + "s"
	}
	return shortSpan(d)
}

func itoa(n int) string { return strconv.Itoa(n) }

func trimZero(v float64) string { return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") }

var failureNames = map[string]string{
	"not_found":             "Model not served",
	"quota":                 "Limit used up",
	"rate_limit":            "Rate limited",
	"auth":                  "Sign-in refused",
	"permission":            "Sign-in refused",
	"account_closed":        "Account closed",
	"upstream":              "Provider error",
	"unavailable":           "Provider unavailable",
	"provider_paused":       "Provider paused",
	"extension_timeout":     "Timed out",
	"cancelled":             "Cancelled",
	"invalid_request":       "Request refused",
	"unsupported":           "Not supported",
	"extension_crashed":     "Provider stopped",
	"extension_protocol":    "Provider stopped",
	"extension_unavailable": "Provider stopped",
	"internal":              "pluxy error",
}

const statusOverloaded = 529

func failureWords(e usage.Event) string {
	return failureWord(e.ErrorCode, e.Status, e.Account != "" || len(e.Tried) > 0)
}

func failureWord(code string, status int, tried bool) string {
	switch {
	case !tried && (code == "auth" || code == "permission"):
		return "Key refused"
	case code == "upstream" && status == statusOverloaded:
		return "Overloaded"
	case failureNames[code] != "":
		return failureNames[code]
	case status > 0:
		return "Failed " + itoa(status)
	}
	return "Failed"
}
