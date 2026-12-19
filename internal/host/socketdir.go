package host

import (
	"errors"
	"fmt"
	"os"
	"runtime"
)

func maxSocketPath() int {
	switch runtime.GOOS {
	case "linux", "windows", "android":
		return 107
	}
	return 103
}

func socketFits(dir string) bool {
	return len(dir)+1+len(extSocket) <= maxSocketPath()
}

func socketBases() []string {
	bases := []string{os.TempDir()}
	if b := fallbackBase(); b != "" && b != bases[0] {
		bases = append(bases, b)
	}
	return bases
}

func makeSocketDir() (string, error) {
	var tooLong string
	for i, base := range socketBases() {
		var dir string
		var err error
		if i == 0 {
			dir, err = os.MkdirTemp(base, extDirPrefix)
		} else {
			dir, err = makeFallbackDir(base)
		}
		if err != nil {
			if i == 0 {
				return "", err
			}
			continue
		}
		if socketFits(dir) {
			return dir, nil
		}
		os.RemoveAll(dir)
		if tooLong == "" {
			tooLong = dir
		}
	}
	if tooLong == "" {
		return "", errors.New("no folder is short enough for an extension's socket")
	}
	return "", fmt.Errorf("no folder is short enough for an extension's socket: %s plus %q is over the %d bytes a socket path may have", tooLong, extSocket, maxSocketPath())
}
