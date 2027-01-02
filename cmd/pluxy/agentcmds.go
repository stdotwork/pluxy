package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
)

func runAccountShow(x *invocation) error {
	var r struct {
		management.AccountReply
		management.ReplyInfo
	}
	return x.call(http.MethodGet, accountPath(x.args[0]), nil, nil, &r, func() {
		a := r.Account
		if x.draw(func(width int) []line {
			o := x.around(true, false)
			o.status.SafeMode = r.SafeMode
			return o.accountDetail(a, width)
		}) {
			return
		}
		if r.SafeMode {
			x.printf("%s\n", safeModeNotice)
		}
		health := dash(a.Health.State)
		if a.Health.Source == management.SourceUnverified {
			health += " (unverified)"
		}
		if a.QuotaOnly {
			health += " (" + leftOutWords[route.LeftQuotaOnly] + ")"
		}
		if a.Moving != nil {
			health += " (" + movingWords + ")"
		}
		rows := [][]string{
			{"ID", a.ID},
			{"NAME", dash(a.Name)},
			{"LABEL", dash(a.Label)},
			{"PUBLIC ID", dash(a.PublicID)},
			{"EXTENSION", dash(a.Extension)},
			{"ACCESS", accountview.Access(a.Kind)},
			{"SOURCE", accountSource(a)},
			{"DISABLED", yesNo(a.Disabled)},
			{"HEALTH", health},
			{"WHY", accountview.HealthWhy(a.Health)},
			{"FIX", accountview.HealthFix(a.ID, a.Extension, a.Health)},
			{"QUOTA", quotaCell(a.Quota)},
			{"PRIORITY", strconv.Itoa(a.Priority)},
			{"ACTIVE REQUESTS", strconv.Itoa(a.ActiveRequests)},
		}
		if len(a.Tags) > 0 {
			rows = append(rows, []string{"TAGS", strings.Join(a.Tags, ", ")})
		}
		if len(a.GoneKeys) > 0 {
			rows = append(rows, []string{"WHO MAY USE IT", accountview.GoneKeys(a)})
		}
		if a.NotMoved != "" {
			rows = append(rows, []string{"NOT AT HOME YET", a.NotMoved})
		}
		if a.Moving != nil {
			rows = append(rows, []string{"MOVING", "to home " + a.Moving.Home + " since " + a.Moving.Since.Local().Format(time.DateTime)})
		}
		switch {
		case a.Health.Until != nil:
			rows = append(rows, []string{"UNTIL", a.Health.Until.Local().Format(time.DateTime)})
		case a.Health.NextCheck != nil:
			rows = append(rows, []string{"UNTIL", "tries again " + a.Health.NextCheck.Local().Format(time.DateTime)})
		}
		x.table(rows)
	})
}

func printNotices(x *invocation, notices []string) {
	for _, n := range notices {
		x.printf("%s\n", x.cell(n))
	}
}

func runGlance(x *invocation) error {
	var r struct {
		management.GlanceReply
		management.ReplyInfo
	}
	if s := x.screen(); s.drawn() {
		return x.showOverview(s)
	}
	return x.call(http.MethodGet, "/glance", nil, nil, &r, func() {
		switch {
		case r.SafeMode:
			x.printf("%s\n", safeModeNotice)
		case r.NeedsYou == 1:
			x.printf("1 account needs you\n")
		case r.NeedsYou > 0:
			x.printf("%d accounts need you\n", r.NeedsYou)
		case len(r.LinkRequests) == 0 && len(r.Notices) == 0:
			x.printf("Nothing needs you\n")
		}
		printNotices(x, r.Notices)
		printLinkRequests(x, r.LinkRequests)
		if len(r.Pools) == 0 {
			return
		}
		rows := [][]string{{"PROVIDER", "ACCOUNTS", "LIMIT", "LEFT", "NEXT RESET"}}
		var averaged, grouped bool
		for _, p := range r.Pools {
			averaged = averaged || p.Accounts > 1
			for _, l := range p.Limits {
				resets := "-"
				if l.ResetsAt > 0 {
					resets = time.Unix(l.ResetsAt, 0).Local().Format(time.DateTime)
				}
				label := l.Label
				if seconds, ok := strings.CutPrefix(l.ID, "window_"); ok {
					if n, err := strconv.ParseInt(seconds, 10, 64); err == nil && n > 0 {
						label += "*"
						grouped = true
					}
				}
				rows = append(rows, []string{p.Title, strconv.Itoa(p.Accounts), label, fmt.Sprintf("%d%% left", l.LeftPercent), resets})
			}
		}
		x.table(rows)
		if averaged {
			x.printf("Each account reporting a limit counts equally in the average.\n")
		}
		if grouped {
			x.printf("* Only the model group with the least left counts for each account.\n")
		}
	})
}
