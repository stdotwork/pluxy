//go:build !unix && !windows

package host

func socketQuiet(uintptr) bool { return true }
