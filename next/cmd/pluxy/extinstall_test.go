package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func TestInstallArgumentIsAPathOnlyWhenItLooksLikeOne(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Join("dist", "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("dist", "acme-1.0.0.tgz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for arg, path := range map[string]bool{
		"acme/foo.tgz":        false,
		"acme/foo.tar.gz":     false,
		"acme/foo@1.0.tgz":    false,
		"acme/themes":         false,
		"dist/acme-1.0.0.tgz": true,
		"dist/acme":           true,
		"./acme/foo.tgz":      true,
		"foo.tar.gz":          true,
		"/abs/acme/foo":       true,
	} {
		if got := isPathArg(arg); got != path {
			t.Errorf("isPathArg(%q) = %v, want %v", arg, got, path)
		}
	}
}

func TestInstallWaitsLongerThanCoresDownloadLimits(t *testing.T) {
	short := &management.Client{URL: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: 2 * time.Minute}}
	long := withInstallTimeout(short)
	for name, limit := range map[string]time.Duration{"download": packages.DownloadTimeout, "clone": packages.GitTimeout} {
		if long.HTTP.Timeout <= limit {
			t.Errorf("ext install waits %s, no longer than core's %s limit of %s", long.HTTP.Timeout, name, limit)
		}
	}
	if short.HTTP.Timeout != 2*time.Minute {
		t.Errorf("the other commands' timeout changed to %s", short.HTTP.Timeout)
	}
}
