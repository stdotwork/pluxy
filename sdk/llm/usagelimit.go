package llm

import (
	"fmt"
	"strconv"
	"time"
)

// UsageLimit is what core's usage-limit reply says: every account ("credential") for Model is out
// of quota until ResetsAt, so the client should stop until then rather than retry.
type UsageLimit struct {
	Model  string
	Pinned bool
	// Provider is the provider every account for the request belongs to; empty when they
	// belong to several.
	Provider string
	ResetsAt time.Time
	// WindowMinutes is the length of the usage window that ran out; 0 when not known.
	WindowMinutes int64
	// LastError summarises the last upstream failure, as "code: message".
	LastError string
	// Until is what the person can do before the reset, as a sentence; empty when nothing.
	Until string
	// At is when the limit was found: the reset's countdown starts there.
	At time.Time
}

const longWindowMinutes = 24 * 60

func (u *UsageLimit) Message() string {
	who, limit := "Every account", "usage limit"
	if u.Pinned {
		who = "The pinned account"
	} else if u.Provider != "" {
		who = "Every " + u.Provider + " account"
	}
	if u.Model != "" {
		who += " for " + u.Model
	}
	switch {
	case u.WindowMinutes == longWindowMinutes*7:
		limit = "weekly limit"
	case u.WindowMinutes > 0 && u.WindowMinutes < longWindowMinutes && u.WindowMinutes%60 == 0:
		limit = fmt.Sprintf("%d-hour limit", u.WindowMinutes/60)
	}
	at := "15:04 MST"
	if u.resetIn() > 12*time.Hour {
		at = "Monday 2 January, 15:04 MST"
	}
	msg := fmt.Sprintf("%s has reached its %s. It resets in %s, at %s", who, limit, u.countdown(), u.ResetsAt.Local().Format(at))
	if u.WindowMinutes == 0 && u.LastError != "" {
		msg += fmt.Sprintf(" (last error: %s)", u.LastError)
	}
	if u.Until != "" {
		msg += ". " + u.Until
	}
	return msg
}

func (u *UsageLimit) countdown() string {
	in := u.ResetAfter()
	days, hours, minutes := int(in.Hours())/24, int(in.Hours())%24, int(in.Minutes())%60
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	}
	return in.String()
}

func (u *UsageLimit) resetIn() time.Duration { return max(u.ResetsAt.Sub(u.At), 0) }

// ErrorObject is the error object of the reply's JSON body ({"error": ...}) for OpenAI, Responses
// and Gemini clients.
func (u *UsageLimit) ErrorObject() map[string]any {
	in := u.resetIn()
	shown := WholeSeconds(in)
	o := map[string]any{
		"code":          "model_cooldown",
		"message":       u.Message(),
		"model":         u.Model,
		"reset_time":    shown.String(),
		"reset_seconds": int64(shown / time.Second),
		"type":          "usage_limit_reached",
		"resets_at":     u.ResetsAt.Unix(),
		"retryable":     false,
	}
	if u.WindowMinutes > 0 {
		o["limit_window_minutes"] = u.WindowMinutes
	}
	if u.Provider != "" {
		o["provider"] = u.Provider
	}
	if u.LastError != "" {
		o["last_upstream_error"] = u.LastError
	}
	return o
}

// ResetAfter is the time left until the reset: whole seconds, at least one.
func (u *UsageLimit) ResetAfter() time.Duration {
	return max(WholeSeconds(u.resetIn()), time.Second)
}

// Headers are the reply's headers, in place of Retry-After (a client that honours Retry-After
// would sleep through the whole window instead of stopping): X-Should-Retry false, which
// OpenAI's and Anthropic's SDKs honour ahead of the status, and, when the window is known, the
// rate-limit headers Codex reads with a usage limit (the primary slot for a window shorter
// than a day, the secondary for a longer one).
func (u *UsageLimit) Headers() [][2]string {
	h := [][2]string{{"X-Should-Retry", "false"}}
	if u.WindowMinutes > 0 {
		prefix := "X-Codex-Primary-"
		if u.WindowMinutes >= longWindowMinutes {
			prefix = "X-Codex-Secondary-"
		}
		h = append(h, [2]string{prefix + "Used-Percent", "100"},
			[2]string{prefix + "Window-Minutes", strconv.FormatInt(u.WindowMinutes, 10)},
			[2]string{prefix + "Reset-At", strconv.FormatInt(u.ResetsAt.Unix(), 10)})
	}
	return h
}

// AnthropicHeaders are the headers a Messages reply carries besides Headers: Anthropic's unified
// rate-limit headers for a refused subscription, naming the five-hour or weekly window only when
// the window's length is known.
func (u *UsageLimit) AnthropicHeaders() [][2]string {
	const prefix = "Anthropic-Ratelimit-Unified-"
	reset := strconv.FormatInt(u.ResetsAt.Unix(), 10)
	h := [][2]string{{prefix + "Status", "rejected"}, {prefix + "Reset", reset}, {prefix + "Overage-Status", "rejected"}}
	if u.WindowMinutes > 0 {
		claim, window := "five_hour", "5h"
		if u.WindowMinutes >= longWindowMinutes {
			claim, window = "seven_day", "7d"
		}
		h = append(h, [2]string{prefix + "Representative-Claim", claim},
			[2]string{prefix + window + "-Status", "rejected"},
			[2]string{prefix + window + "-Reset", reset})
	}
	return h
}
