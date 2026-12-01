package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxCommands           = 32
	DefaultTimeoutSeconds = 600
	MaxTimeoutSeconds     = 3600
	maxSummary            = 300
	maxUsage              = 200
)

type Decl struct {
	Name           string `json:"name"`
	Summary        string `json:"summary"`
	Usage          string `json:"usage,omitempty"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
}

func (d *Decl) UnmarshalJSON(b []byte) error {
	type plain Decl
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("a command: %w", err)
	}
	*d = Decl(p)
	return nil
}

func (d Decl) Timeout() time.Duration {
	if d.TimeoutSeconds == nil {
		return DefaultTimeoutSeconds * time.Second
	}
	return time.Duration(*d.TimeoutSeconds) * time.Second
}

var commandName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,62}[a-z0-9])?$`)

func ValidName(name string) bool { return commandName.MatchString(name) }

func Names(decls []Decl) []string {
	names := make([]string, len(decls))
	for i, d := range decls {
		names[i] = d.Name
	}
	return names
}

func Check(decls []Decl) error {
	if len(decls) > MaxCommands {
		return fmt.Errorf("contributes.commands lists more than %d commands", MaxCommands)
	}
	seen := map[string]bool{}
	for i, d := range decls {
		name := fmt.Sprintf("contributes.commands[%d]", i)
		if d.Name != "" {
			name += fmt.Sprintf(" (%s)", d.Name)
		}
		if err := check(d); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if seen[d.Name] {
			return fmt.Errorf("%s: the name %q is used twice", name, d.Name)
		}
		seen[d.Name] = true
	}
	return nil
}

func check(d Decl) error {
	if !ValidName(d.Name) {
		return fmt.Errorf("name must be 1 to 64 characters from a-z, 0-9 and -, starting with a letter and not ending with -")
	}
	if d.Summary == "" || !oneLine(d.Summary, maxSummary) {
		return fmt.Errorf("summary must be one line of 1 to %d characters", maxSummary)
	}
	if d.Usage != "" && !oneLine(d.Usage, maxUsage) {
		return fmt.Errorf("usage must be one line of at most %d characters", maxUsage)
	}
	if d.TimeoutSeconds != nil && (*d.TimeoutSeconds < 1 || *d.TimeoutSeconds > MaxTimeoutSeconds) {
		return fmt.Errorf("timeout_seconds must be 1 to %d", MaxTimeoutSeconds)
	}
	return nil
}

func oneLine(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsFunc(s, unicode.IsControl)
}
