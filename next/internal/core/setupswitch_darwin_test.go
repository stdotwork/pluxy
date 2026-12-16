package core

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/cpa"
)

func TestStopLeavesCLIProxyAPIToThePersonOnMacOS(t *testing.T) {
	env := cpa.Env{Home: t.TempDir(), Proc: t.TempDir(), UID: os.Getuid()}
	for _, tc := range []struct {
		runner cpa.Runner
		want   string
	}{
		{cpa.Runner{PID: 999999, Unit: "homebrew.mxcl.cliproxyapi"}, fmt.Sprintf("launchctl bootout gui/%d/homebrew.mxcl.cliproxyapi", os.Getuid())},
		{cpa.Runner{PID: 999999, Exe: "/opt/cpa/cli-proxy-api", Started: 1}, "stop CLIProxyAPI (PID 999999) yourself"},
	} {
		st, err := systemCPA{}.stop(context.Background(), env, &tc.runner)
		if err == nil || !strings.Contains(err.Error(), tc.want) || st.Exe != "" || st.Unit != "" {
			t.Errorf("stop %+v = %+v, %v; want an error naming %q", tc.runner, st, err, tc.want)
		}
	}
}
