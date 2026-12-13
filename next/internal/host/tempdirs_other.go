//go:build !unix && !windows

package host

import (
	"errors"
	"io/fs"
)

func ownedByMe(string, fs.FileInfo) bool { return false }

func refused(error) bool { return false }

func fallbackBase() string { return "" }

func makeFallbackDir(string) (string, error) { return "", errors.New("no fallback folder") }
