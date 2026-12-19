package testenv

import (
	"path/filepath"
	"runtime"
)

func DataHome(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(home, "data")
}
