package service

import (
	"errors"
	"testing"
)

func TestExecArgQuotes(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b":       "/a/b",
		"/a b":       `"/a b"`,
		`/a"b`:       `"/a\"b"`,
		`/a\b`:       `"/a\\b"`,
		"/a;":        `"/a;"`,
		"/50%":       "/50%%",
		"/$x":        "/$$x",
		"/it's here": `"/it's here"`,
	} {
		if got := execArg(in); got != want {
			t.Errorf("execArg(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestParseRefusesAForeignUnit(t *testing.T) {
	_, err := Parse([]byte("[Unit]\nDescription=someone else's\n[Service]\nExecStart=/usr/bin/pluxy\n"))
	if !errors.Is(err, ErrNotOurs) {
		t.Fatalf("err = %v, want ErrNotOurs", err)
	}
}
