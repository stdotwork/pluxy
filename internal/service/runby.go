package service

import (
	"path"
	"runtime"
	"strings"

	"github.com/stdotwork/pluxy/internal/private"
)

func RunByAnotherManager(getenv func(string) string) bool {
	cgroup, _ := private.ReadFile("/proc/self/cgroup")
	return runBy(runtime.GOOS, string(cgroup), getenv("XPC_SERVICE_NAME"))
}

func runBy(goos, cgroup, job string) bool {
	switch goos {
	case "linux":
		for line := range strings.Lines(cgroup) {
			if path.Ext(strings.TrimSpace(line)) == ".service" {
				return true
			}
		}
	case "darwin":
		openedApp := job == "0" || strings.HasPrefix(job, "application.")
		return job != "" && !openedApp
	}
	return false
}
