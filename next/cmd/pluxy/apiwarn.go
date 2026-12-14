package main

import (
	"fmt"
	"io"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/management"
)

func apiMismatch(coreAPI int, coreVersion, url string) (string, bool) {
	if coreAPI >= management.OldestAPIVersion && coreAPI <= management.APIVersion {
		return "", false
	}
	mine, _, _ := buildinfo.Get()
	core := fmt.Sprintf("management API %d", coreAPI)
	if coreVersion != "" {
		core = fmt.Sprintf("pluxy %s, management API %d", coreVersion, coreAPI)
	}
	this := fmt.Sprintf("pluxy %s, management API %d", mine, management.APIVersion)
	if coreAPI < management.OldestAPIVersion {
		return fmt.Sprintf("the core at %s (%s) is older than this pluxy (%s), so some commands may not work. Update the core: pluxy update, or the desktop app for the core it runs.", url, core, this), true
	}
	return fmt.Sprintf("the core at %s (%s) is newer than this pluxy (%s), so some commands may not work. Update this pluxy.", url, core, this), true
}

func warnOnOtherAPI(stderr io.Writer, asJSON bool, url string) func(int, string) {
	var once sync.Once
	return func(coreAPI int, coreVersion string) {
		msg, bad := apiMismatch(coreAPI, coreVersion, url)
		if !bad {
			return
		}
		once.Do(func() {
			if asJSON {
				writeErrorJSON(stderr, map[string]any{"warning": map[string]string{"code": "management_api_mismatch", "message": msg}})
				return
			}
			printWarning(stderr, msg)
		})
	}
}

func printWarning(stderr io.Writer, msg string) {
	line := "pluxy: warning: " + msg + "\n"
	if stderrIsTerminal(stderr) {
		_ = writeEscaped(stderr, []byte(line))
		return
	}
	io.WriteString(stderr, line)
}
