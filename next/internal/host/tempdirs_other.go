//go:build !unix && !windows

package host

import "io/fs"

func ownedByMe(string, fs.FileInfo) bool { return false }

func refused(error) bool { return false }
