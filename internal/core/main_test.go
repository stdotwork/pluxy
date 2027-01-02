package core

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func cheapHash(key string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.MinCost)
	return string(b), err
}

func TestMain(m *testing.M) {
	tailscaletest.MainIfRunAsFake()
	hashKey = cheapHash
	testenv.ApplyProgramEnv()
	if _, ok := os.LookupEnv("CORETEST_TOOL_SAYS"); ok {
		serveToolFake()
	}
	if program := os.Getenv(stoppableAddonProgram); program != "" {
		serveStoppableAddon(program)
	}
	switch id := os.Getenv(protocol.EnvExtensionID); {
	case id == "coretest/listen-76":
		testenv.ServeListener(76, []string{protocol.OpAttach})
		return
	case id == "coretest/listen-current":
		testenv.ServeListener(protocol.Minor, []string{protocol.OpAttach})
		return
	case id == echoFakeID:
		serveEchoFake()
		return
	case strings.HasPrefix(id, "coretest/"), id == settingsMovedToPackages[0].pkg:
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
	code := testenv.Run(m)
	os.RemoveAll(home)
	os.Exit(code)
}
