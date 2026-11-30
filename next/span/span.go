// Package span holds the durations a person sets (timeouts, cooldowns, waits, intervals) as
// types that are range-checked once, where they are parsed, so a huge or negative value is
// refused instead of wrapping into a different meaning.
package span

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// Max is the longest duration a setting may hold: 30 days.
const Max = 30 * 24 * time.Hour

// ErrRange is the error every out-of-range value matches with errors.Is.
var ErrRange = errors.New("must be between 0 and 2592000 seconds (30 days)")

func outOfRange(v string) error { return fmt.Errorf("%s %w", v, ErrRange) }

// FromMillis returns ms milliseconds, or an error matching ErrRange when ms is negative or more
// than Max.
func FromMillis(ms int64) (time.Duration, error) {
	if ms < 0 || ms > Max.Milliseconds() {
		return 0, outOfRange(strconv.FormatInt(ms, 10) + " ms")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// FromSeconds returns s seconds rounded to the millisecond, or an error matching ErrRange when
// s is not a number, negative or more than Max.
func FromSeconds(s float64) (time.Duration, error) {
	if math.IsNaN(s) || s < 0 || s > Max.Seconds() {
		return 0, outOfRange(strconv.FormatFloat(s, 'g', -1, 64) + " s")
	}
	return time.Duration(math.Round(s*1000)) * time.Millisecond, nil
}

// Millis is a duration that JSON carries as a whole number of milliseconds, from 0 to Max.
type Millis time.Duration

func (m Millis) MarshalJSON() ([]byte, error) {
	return strconv.AppendInt(nil, time.Duration(m).Milliseconds(), 10), nil
}

func (m *Millis) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	ms, err := wholeNumber(b)
	if err != nil {
		return err
	}
	d, err := FromMillis(ms)
	if err != nil {
		return err
	}
	*m = Millis(d)
	return nil
}

// Seconds is a duration that JSON carries as a number of seconds, fractions allowed, from 0 to
// Max, kept to the millisecond.
type Seconds time.Duration

func (s Seconds) MarshalJSON() ([]byte, error) {
	return strconv.AppendFloat(nil, time.Duration(s).Seconds(), 'f', -1, 64), nil
}

func (s *Seconds) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s is not a number of seconds", b)
	}
	d, err := FromSeconds(f)
	if err != nil {
		return err
	}
	*s = Seconds(d)
	return nil
}

// Setting is a duration a person may leave to the default, turn off, or set. Its zero value is
// Default. JSON carries it as null or absent (Default), 0 (Off) or a whole number of
// milliseconds up to Max; anything else is refused when it is decoded.
type Setting struct {
	state uint8
	d     time.Duration
}

const (
	stateDefault uint8 = iota
	stateOff
	stateFor
)

var (
	Default = Setting{}
	Off     = Setting{state: stateOff}
)

// For returns a setting of d: Off when d is 0 or less, and Max when d is more than Max.
func For(d time.Duration) Setting {
	if d <= 0 {
		return Off
	}
	return Setting{state: stateFor, d: min(d, Max)}
}

// Or returns the duration s sets, def for Default, and on false for Off.
func (s Setting) Or(def time.Duration) (d time.Duration, on bool) {
	switch s.state {
	case stateOff:
		return 0, false
	case stateFor:
		return s.d, true
	}
	return def, true
}

func (s Setting) IsDefault() bool { return s.state == stateDefault }

func (s Setting) IsOff() bool { return s.state == stateOff }

func (s Setting) MarshalJSON() ([]byte, error) {
	switch s.state {
	case stateOff:
		return []byte("0"), nil
	case stateFor:
		return strconv.AppendInt(nil, s.d.Milliseconds(), 10), nil
	}
	return []byte("null"), nil
}

func (s *Setting) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*s = Default
		return nil
	}
	ms, err := wholeNumber(b)
	if err != nil {
		return err
	}
	d, err := FromMillis(ms)
	if err != nil {
		return err
	}
	*s = For(d)
	return nil
}

func wholeNumber(b []byte) (int64, error) {
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
			return 0, outOfRange(string(b) + " ms")
		}
		return 0, fmt.Errorf("%s is not a whole number of milliseconds", b)
	}
	return n, nil
}
