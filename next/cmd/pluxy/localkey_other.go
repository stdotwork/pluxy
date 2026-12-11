//go:build !unix

package main

import (
	"os"

	"github.com/stdotwork/pluxy/next/internal/private"
)

func openNoFollow(path string) (*os.File, error) { return private.Open(path) }

func notPrivate(os.FileInfo) string { return "" }
