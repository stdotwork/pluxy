//go:build !linux && !darwin

package sdk

import "syscall"

func limitUnsent(_, _ string, _ syscall.RawConn) error { return nil }
