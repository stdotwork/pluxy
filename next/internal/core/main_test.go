package core

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestMain(m *testing.M) {
	if strings.HasPrefix(os.Getenv(protocol.EnvExtensionID), "coretest/") {
		serveSettingsFake()
		return
	}
	home, err := os.MkdirTemp("", "pluxy-core-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for k, v := range homeEnv(home) {
		os.Setenv(k, v)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
