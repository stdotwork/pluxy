package windowstart

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

type Config struct {
	Enabled           bool
	StartHour         *int
	EndHour           *int
	EndGraceMS        *int64
	GraceMS           *int64
	RetryMS           *int64
	BackoffMultiplier *float64
	MaxFailures       *int
	HoldMS            *int64
	Chosen            bool
	Extensions        map[string]Extension
	Accounts          map[string]Account
}

type Choices struct {
	Extensions map[string]Extension `json:"extensions,omitempty"`
	Accounts   map[string]Account   `json:"accounts,omitempty"`
}

type Extension struct {
	Enabled *bool             `json:"enabled,omitempty"`
	Model   string            `json:"model,omitempty"`
	Windows map[string]string `json:"windows,omitempty"`
}

type Account struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Model   string `json:"model,omitempty"`
}

const (
	DefaultStartHour         = 7
	DefaultEndHour           = 22
	DefaultEndGrace          = 30 * time.Minute
	DefaultGrace             = 3 * time.Second
	DefaultRetry             = 5 * time.Minute
	DefaultBackoffMultiplier = 3.0
	DefaultMaxFailures       = 3
	DefaultHold              = time.Minute
)

const day = 24 * time.Hour

const choicesShape = `it must be one JSON object such as {"extensions": {"pluxy/claude": {}}, "accounts": {"my-account": {"enabled": false}}}`

func ParseChoices(text string) (Choices, error) {
	var c Choices
	if strings.TrimSpace(text) == "" {
		return c, nil
	}
	var top struct {
		Extensions map[string]json.RawMessage `json:"extensions"`
		Accounts   map[string]json.RawMessage `json:"accounts"`
	}
	if err := decodeAt([]byte(text), "", &top); err != nil {
		return Choices{}, err
	}
	for id, raw := range top.Extensions {
		if id == "" {
			return Choices{}, errors.New("extensions: an extension ID must not be empty")
		}
		var e struct {
			Enabled *bool                      `json:"enabled"`
			Model   string                     `json:"model"`
			Windows map[string]json.RawMessage `json:"windows"`
		}
		at := "extensions." + id
		if err := decodeAt(raw, at, &e); err != nil {
			return Choices{}, err
		}
		ext := Extension{Enabled: e.Enabled, Model: e.Model}
		for w, rawModel := range e.Windows {
			if w == "" {
				return Choices{}, fmt.Errorf("%s.windows: a window ID must not be empty", at)
			}
			var model string
			if err := decodeAt(rawModel, at+".windows."+w, &model); err != nil {
				return Choices{}, err
			}
			if ext.Windows == nil {
				ext.Windows = map[string]string{}
			}
			ext.Windows[w] = model
		}
		if c.Extensions == nil {
			c.Extensions = map[string]Extension{}
		}
		c.Extensions[id] = ext
	}
	for id, raw := range top.Accounts {
		if id == "" {
			return Choices{}, errors.New("accounts: an account ID must not be empty")
		}
		var a Account
		if err := decodeAt(raw, "accounts."+id, &a); err != nil {
			return Choices{}, err
		}
		if c.Accounts == nil {
			c.Accounts = map[string]Account{}
		}
		c.Accounts[id] = a
	}
	return c, nil
}

func decodeAt(raw []byte, at string, v any) error {
	err := json.Unmarshal(raw, v)
	if err == nil {
		return nil
	}
	var te *json.UnmarshalTypeError
	if !errors.As(err, &te) {
		return errors.New(choicesShape)
	}
	path := at
	switch {
	case te.Field == "":
	case path == "":
		path = te.Field
	default:
		path += "." + te.Field
	}
	if path == "" {
		return errors.New(choicesShape)
	}
	return fmt.Errorf("%s must be %s", path, kind(te.Type))
}

func kind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Pointer:
		return kind(t.Elem())
	}
	return "an object"
}

func (c *Config) On() bool { return c != nil && c.Enabled }

func intOr(v *int, d int) int {
	if v == nil {
		return d
	}
	return *v
}

func msOr(v *int64, d time.Duration) time.Duration {
	if v == nil {
		return d
	}
	return time.Duration(*v) * time.Millisecond
}

func (c *Config) startHour() int          { return intOr(c.StartHour, DefaultStartHour) }
func (c *Config) endHour() int            { return intOr(c.EndHour, DefaultEndHour) }
func (c *Config) endGrace() time.Duration { return msOr(c.EndGraceMS, DefaultEndGrace) }
func (c *Config) grace() time.Duration    { return msOr(c.GraceMS, DefaultGrace) }
func (c *Config) retry() time.Duration    { return msOr(c.RetryMS, DefaultRetry) }
func (c *Config) hold() time.Duration {
	return msOr(c.HoldMS, DefaultHold) / time.Duration(protocol.TimeScale())
}
func (c *Config) maxFailures() int { return intOr(c.MaxFailures, DefaultMaxFailures) }
func (c *Config) backoffMultiplier() float64 {
	if c.BackoffMultiplier == nil {
		return DefaultBackoffMultiplier
	}
	return *c.BackoffMultiplier
}

func (c *Config) AccountOn(id, ext string) bool {
	if !c.On() {
		return false
	}
	if !c.Chosen {
		return true
	}
	if a, ok := c.Accounts[id]; ok && a.Enabled != nil {
		return *a.Enabled
	}
	e, ok := c.Extensions[ext]
	return ok && (e.Enabled == nil || *e.Enabled)
}

func (c *Config) windowOn(ext string, w Window) bool {
	if !c.Chosen {
		return w.FiveHours
	}
	e := c.Extensions[ext]
	if len(e.Windows) == 0 {
		return true
	}
	_, ok := e.Windows[w.ID]
	return ok
}

func (c *Config) Model(id, ext, w string) string {
	e := c.Extensions[ext]
	if m := e.Windows[w]; m != "" {
		return m
	}
	if m := c.Accounts[id].Model; m != "" {
		return m
	}
	return e.Model
}

func (c *Config) span(t time.Time) (start, end time.Time, all bool) {
	loc := t.Location()
	y, m, d := t.Date()
	sh, eh, g := c.startHour(), c.endHour(), c.endGrace()
	hours := eh - sh
	if hours <= 0 {
		hours += 24
	}
	if time.Duration(hours)*time.Hour+g >= day {
		return t, t, true
	}
	for dd := -1; dd <= 1; dd++ {
		s := clock(y, m, d+dd, sh, loc)
		over := 0
		if eh <= sh {
			over = 1
		}
		e := clock(y, m, d+dd+over, eh, loc).Add(g)
		if !t.Before(s) && t.Before(e) || t.Before(s) {
			return s, e, false
		}
	}
	return t, t, true
}

func clock(y int, m time.Month, d, hour int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, hour, 0, 0, 0, loc)
	if t.Hour() != hour {
		// The hour does not exist: time.Date gave a time an hour off it; the jump is at hour+1.
		return time.Date(y, m, d, hour+1, 0, 0, 0, loc)
	}
	if u := t.Add(-time.Hour); u.Hour() == hour && u.Minute() == 0 {
		return u
	}
	return t
}

func (c *Config) InHours(t time.Time) time.Time {
	s, _, all := c.span(t)
	if all || !t.Before(s) {
		return t
	}
	return s
}

func (c *Config) nextStart(t time.Time) time.Time {
	y, m, d := t.Date()
	s := clock(y, m, d, c.startHour(), t.Location())
	if !s.After(t) {
		s = clock(y, m, d+1, c.startHour(), t.Location())
	}
	return s
}
