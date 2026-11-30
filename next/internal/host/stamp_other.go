//go:build !unix

package host

import "io/fs"

func inode(fs.FileInfo) uint64 { return 0 }
