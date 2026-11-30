//go:build !linux && !darwin

package host

import "io/fs"

func fileIdentity(fs.FileInfo) (inode uint64, changed int64) { return 0, 0 }
