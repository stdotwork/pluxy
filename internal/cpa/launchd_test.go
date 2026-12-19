package cpa

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func plist(entries ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
` + strings.Join(entries, "\n") + `
</dict>
</plist>
`
}

func args(words ...string) string {
	return "<key>ProgramArguments</key><array><string>" + strings.Join(words, "</string><string>") + "</string></array>"
}

func TestLaunchAgentShapes(t *testing.T) {
	h := filepath.Join(absRoot(t), "h")
	w := filepath.Join(h, "w")
	cases := map[string]struct {
		plist string
		want  string
	}{
		"config flag absolute":     {plist(args("/bin/cliproxyapi", "-config", filepath.Join(h, "c.yaml"))), filepath.Join(h, "c.yaml")},
		"relative to workdir":      {plist("<key>WorkingDirectory</key><string>"+w+"</string>", args("/bin/cliproxyapi", "--config=c.yaml")), filepath.Join(w, "c.yaml")},
		"workdir default":          {plist(args("/bin/cli-proxy-api"), "<key>WorkingDirectory</key><string>"+w+"</string>"), filepath.Join(w, "config.yaml")},
		"program key":              {plist("<key>Program</key><string>/bin/cliproxyapi</string>", args("cpa", "-config", filepath.Join(h, "c.yaml"))), filepath.Join(h, "c.yaml")},
		"path with a space":        {plist(args("/bin/cliproxyapi", "-config", filepath.Join(h, "a b", "c.yaml"))), filepath.Join(h, "a b", "c.yaml")},
		"escaped text":             {plist(args("/bin/cliproxyapi", "-config", filepath.Join(h, "a&amp;b", "c.yaml"))), filepath.Join(h, "a&b", "c.yaml")},
		"other keys around":        {plist("<key>KeepAlive</key><true/>", "<key>EnvironmentVariables</key><dict><key>Program</key><string>/bin/x</string></dict>", args("/bin/cliproxyapi", "-config", filepath.Join(h, "c.yaml")), "<key>RunAtLoad</key><true/>"), filepath.Join(h, "c.yaml")},
		"relative without workdir": {plist(args("/bin/cliproxyapi", "-config", "c.yaml")), ""},
		"homebrew service":         {plist("<key>KeepAlive</key><true/>", "<key>Label</key><string>homebrew.mxcl.cliproxyapi</string>", args("/opt/homebrew/opt/cliproxyapi/bin/cliproxyapi")), ""},
		"relative workdir":         {plist("<key>WorkingDirectory</key><string>w</string>", args("/bin/cliproxyapi")), ""},
		"other program":            {plist("<key>WorkingDirectory</key><string>"+w+"</string>", args("/bin/cpa")), ""},
		"binary plist":             {"bplist00\xd1\x01\x02", ""},
		"not a plist":              {"[Service]\nExecStart=/bin/cliproxyapi -config " + filepath.Join(h, "c.yaml") + "\n", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := ""
			if a, ok := parseLaunchAgent(tc.plist); ok {
				got, _ = agentConfig(a)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLaunchAgentNotRunning(t *testing.T) {
	f := newFixture(t)
	config := f.write("cliproxyapi/config.yaml", "port: 8318\n")
	f.write("Library/LaunchAgents/com.example.cpa.plist", plist("<key>Label</key><string>com.example.cpa</string>", args(filepath.Join(f.home, "cliproxyapi", "cli-proxy-api"), "-config", config)))
	f.write("Library/LaunchAgents/unlabelled.plist", plist(args("/bin/cliproxyapi", "-config", f.write("other/config.yaml", ""))))
	f.write("Library/LaunchAgents/outside.plist", plist(args("/bin/cliproxyapi", "-config", filepath.Join(filepath.Dir(f.home), "outside", "config.yaml"))))
	f.write(filepath.Join(filepath.Dir(f.home), "outside", "config.yaml"), "")
	f.write("Library/LaunchAgents/notes.txt", plist(args("/bin/cliproxyapi", "-config", f.write("notes/config.yaml", ""))))
	got := Find(f.tableEnv(fakeTable{}))
	units := map[string]string{}
	for _, s := range got {
		if s.Runner != nil {
			t.Fatalf("setup %+v has a runner", s)
		}
		units[s.Config] = s.Unit + " " + s.Found
	}
	want := map[string]string{
		config: "com.example.cpa service",
		filepath.Join(f.home, "other", "config.yaml"): "unlabelled service",
	}
	if !reflect.DeepEqual(units, want) {
		t.Fatalf("got %v, want %v", units, want)
	}
	loaded, err := Load(f.tableEnv(fakeTable{}), config)
	if err != nil || loaded.Unit != "com.example.cpa" || loaded.Found != "service" || loaded.Address != ":8318" {
		t.Fatalf("Load: %+v, %v", loaded, err)
	}
}
