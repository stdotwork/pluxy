//go:build unix

package testenv

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

func TestProgramStartsRightAfterItIsWritten(t *testing.T) {
	program := append([]byte("#!/bin/sh\nexit 0\n"), bytes.Repeat([]byte("#"), 4<<20)...)
	dir := t.TempDir()
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			path := filepath.Join(dir, strconv.Itoa(w))
			for range 25 {
				if err := WriteProgram(path, program); err != nil {
					t.Error(err)
					return
				}
				if err := exec.Command(path).Run(); err != nil {
					t.Error(err)
					return
				}
				os.Remove(path)
			}
		})
	}
	wg.Wait()
}
