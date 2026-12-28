package accountview

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func Access(kind string) string {
	switch kind {
	case protocol.CredentialOAuth:
		return protocol.AccessSubscription
	case protocol.CredentialAPIKey:
		return protocol.AccessKey
	}
	return dash(kind)
}

func HealthWhy(h management.Health) string {
	why := dash(h.Why)
	f := h.Failures
	if f == nil || f.Count == 0 {
		return why
	}
	if f.Said != "" && h.Why == "" {
		why = f.Said
	}
	times := "once"
	if f.Count > 1 {
		times = fmt.Sprintf("%d times in a row", f.Count)
	}
	return fmt.Sprintf("%s (failed %s, since %s)", why, times, f.Since.Local().Format(time.DateTime))
}

func HealthFix(id, extension string, h management.Health) string {
	switch h.Action {
	case management.ActionInstallExtension:
		return "pluxy ext install " + extension
	case management.ActionEnableExtension:
		return "pluxy ext enable " + extension
	case management.ActionCheckExtension:
		return "pluxy ext list shows why " + extension + " does not run"
	case management.ActionSignIn:
		return "sign in again: pluxy account login " + id
	case management.ActionNewKey:
		return "enter a new key: pluxy account login " + id
	case management.ActionEditConfig:
		return "change its key in the config file"
	case management.ActionCheckProvider:
		return "fix it with the provider, then: pluxy account enable " + id
	case management.ActionTurnOn:
		return "pluxy account enable " + id
	case management.ActionWait:
		if h.State == management.HealthNoProvider {
			return "wait until pluxy has installed " + extension
		}
		return "wait, or: pluxy account clear " + id
	case management.ActionCheckHome:
		return "check that your home is online: pluxy link status"
	case management.ActionAllowPaid:
		return "wait for the plan to reset, or let it spend paid usage: pluxy account set " + id + " spend_paid_usage=true"
	}
	return "-"
}

func GoneKeys(a management.Account) string {
	const kept = "kept from a key that no longer exists here: check who may use it"
	if a.EditInFile != "" {
		return kept + " (not_for, in " + a.EditInFile + ")"
	}
	left := slices.DeleteFunc(slices.Clone(a.NotFor), func(name string) bool { return slices.Contains(a.GoneKeys, name) })
	if len(left) == 0 {
		return kept + " (pluxy account set " + a.ID + " not_for=null opens it to every key, and pluxy key list shows the ones to name instead)"
	}
	return kept + " (pluxy account set " + a.ID + " not_for=" + strings.Join(left, ",") + " takes the missing key out, and pluxy key list shows the ones to add)"
}

func LeftPercent(l protocol.QuotaLimit) (int, bool) {
	used, ok := UsedPercent(l)
	if !ok {
		return 0, false
	}
	return WholeLeft(100 - used), true
}

func UsedPercent(l protocol.QuotaLimit) (float64, bool) {
	switch {
	case l.Unlimited:
		return 0, false
	case l.UsedPercent != nil && !math.IsNaN(*l.UsedPercent) && !math.IsInf(*l.UsedPercent, 0):
		return *l.UsedPercent, true
	case l.Used != nil && l.Limit != nil && *l.Limit > 0:
		return *l.Used / *l.Limit * 100, true
	case l.Remaining != nil && l.Limit != nil && *l.Limit > 0:
		return (*l.Limit - *l.Remaining) / *l.Limit * 100, true
	default:
		return 0, false
	}
}

func WholeLeft(left float64) int {
	left = math.Min(100, math.Max(0, left))
	if left <= 0 {
		return 0
	}
	return int(math.Max(1, math.Round(left)))
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
