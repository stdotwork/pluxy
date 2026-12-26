//go:build !linux && !darwin && !windows

package procmem

func read([]int, map[int]int64) {}
