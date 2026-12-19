package untar

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestEntryNames(t *testing.T) {
	cases := map[string]string{
		"pluxy-extension.json": "pluxy-extension.json", "./pluxy-extension.json": "pluxy-extension.json", "././pluxy-extension.json": "pluxy-extension.json",
		"pluxy-extension.json/": "pluxy-extension.json", "./pluxy-extension.json/": "pluxy-extension.json", "sub/../pluxy-extension.json": "pluxy-extension.json",
		"bin//ext": "bin/ext", "./": ".", "": ".", ".": ".",
		"../x": "", "/x": "", "sub/../../x": "", `a\\b`: "",
	}
	for raw, want := range cases {
		if got := entryName(raw); got != want {
			t.Errorf("entryName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestContextReaderStopsReadingOnceTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := ctxReader{ctx, bytes.NewReader(make([]byte, 100))}
	buf := make([]byte, 10)
	if n, err := r.Read(buf); n != 10 || err != nil {
		t.Fatalf("first read: %d, %v", n, err)
	}
	cancel()
	if n, err := r.Read(buf); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel: %d, %v, want context.Canceled", n, err)
	}
}
