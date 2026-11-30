package bounded

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadAllReportsABodyOverTheLimit(t *testing.T) {
	for _, c := range []struct {
		body  string
		limit int64
		want  string
		over  bool
	}{
		{"", 0, "", false},
		{"", 4, "", false},
		{"abcd", 4, "abcd", false},
		{"abc", 4, "abc", false},
		{"abcde", 4, "abcd", true},
		{"a", 0, "", true},
		{"a", -1, "", true},
		{"abc", math.MaxInt64, "abc", false},
	} {
		got, err := ReadAll(iotest.OneByteReader(strings.NewReader(c.body)), c.limit)
		if string(got) != c.want {
			t.Errorf("ReadAll(%q, %d) = %q, want %q", c.body, c.limit, got, c.want)
		}
		var tooLarge *TooLargeError
		if over := errors.As(err, &tooLarge); over != c.over || over != errors.Is(err, ErrTooLarge) {
			t.Errorf("ReadAll(%q, %d) error %v, want over the limit %v", c.body, c.limit, err, c.over)
		} else if over && tooLarge.Limit != max(c.limit, 0) {
			t.Errorf("TooLargeError.Limit = %d, want %d", tooLarge.Limit, c.limit)
		}
		if !c.over && err != nil {
			t.Errorf("ReadAll(%q, %d) error %v", c.body, c.limit, err)
		}
	}
	if _, err := ReadAll(strings.NewReader(strings.Repeat("x", 1<<20+1)), 1<<20); err == nil || err.Error() != "larger than 1048576 bytes" {
		t.Errorf("error = %v, want one that names the limit", err)
	}
}

func TestReadAllPassesOnTheReadersError(t *testing.T) {
	boom := errors.New("boom")
	got, err := ReadAll(io.MultiReader(bytes.NewReader([]byte("ab")), iotest.ErrReader(boom)), 10)
	if !errors.Is(err, boom) || errors.Is(err, ErrTooLarge) || string(got) != "ab" {
		t.Errorf("ReadAll = %q, %v; want ab and boom", got, err)
	}
	got, err = ReadAll(io.MultiReader(bytes.NewReader([]byte("abc")), iotest.ErrReader(boom)), 2)
	if !errors.Is(err, ErrTooLarge) || string(got) != "ab" {
		t.Errorf("ReadAll over the limit before the error = %q, %v", got, err)
	}
}
