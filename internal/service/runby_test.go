package service

import "testing"

func TestRunByAnotherManager(t *testing.T) {
	for _, c := range []struct {
		goos, cgroup, job string
		want              bool
	}{
		{"linux", "0::/user.slice/user-1000.slice/user@1000.service/app.slice/vte-spawn-1.scope\n", "", false},
		{"linux", "0::/user.slice/user-1000.slice/session-3.scope\n", "", false},
		{"linux", "0::/\n", "", false},
		{"linux", "0::/system.slice/my-pluxy.service\n", "", true},
		{"linux", "0::/system.slice/cron.service\n", "", true},
		{"linux", "4:memory:/\n1:name=systemd:/system.slice/supervisor.service\n", "", true},
		{"darwin", "", "", false},
		{"darwin", "", "0", false},
		{"darwin", "", "application.com.apple.Terminal.1234", false},
		{"darwin", "", "homebrew.mxcl.pluxy", true},
		{"windows", "", "", false},
	} {
		if got := runBy(c.goos, c.cgroup, c.job); got != c.want {
			t.Errorf("%s %q %q: %v, want %v", c.goos, c.cgroup, c.job, got, c.want)
		}
	}
}
