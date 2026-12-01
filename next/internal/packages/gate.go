package packages

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

const UnverifiedNotice = "No key pluxy trusts vouches for this package. If it runs a program, that program runs on this computer as you: " +
	"it can read your files, including pluxy's management key and every account's sign-in, and it sees the requests pluxy sends it. " +
	"Install it only if you trust where it comes from."

var ErrUnverified = errors.New("unverified")

type Gate struct {
	ID          string   `json:"id,omitempty"`
	Version     string   `json:"version,omitempty"`
	Source      Source   `json:"source"`
	Title       string   `json:"title,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Kinds       []string `json:"kinds,omitempty"`
	Permissions []string `json:"permissions"`
	Tier        string   `json:"tier"`
	KeyID       string   `json:"key_id,omitempty"`
	Notice      string   `json:"notice"`
}

type UnverifiedError struct {
	Gate Gate
}

func (e *UnverifiedError) Error() string {
	what := cmp.Or(e.Gate.ID, "the package")
	if e.Gate.Version != "" {
		what += " " + e.Gate.Version
	}
	why := "no key core trusts signed it"
	if e.Gate.KeyID != "" {
		why = "it is signed by the key " + e.Gate.KeyID + ", which core does not trust"
	}
	return fmt.Sprintf("%s from %s is unverified (%s): install it only with allow_unverified. %s", what, e.Gate.Source.String(), why, e.Gate.Notice)
}

func (e *UnverifiedError) Is(target error) bool { return target == ErrUnverified }

func unverified(src Source, id, version string) *UnverifiedError {
	return &UnverifiedError{Gate: Gate{ID: id, Version: version, Source: src.Redacted(), Permissions: []string{}, Tier: TierUnverified, Notice: UnverifiedNotice}}
}

func (s Source) FromIndex() bool {
	return s.Kind == SourceRegistry || s.Kind == SourceURL || s.Kind == SourceGitHub
}

func missingPermissions(asked, listed []string) []string {
	var out []string
	for _, p := range asked {
		if !slices.Contains(listed, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
