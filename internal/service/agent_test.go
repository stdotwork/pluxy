//go:build unix

package service

import (
	"errors"
	"strings"
	"testing"
)

const renderedAgent = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>dev.pluxy.core</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Applications/My Tools/a &amp; b/&lt;pluxy&gt;</string>
		<string>service</string>
		<string>run</string>
		<string>--config</string>
		<string>/Users/Zoë Ünal/Library/Application Support/pluxy &lt;1&gt;/config.json</string>
	</array>
	<key>WorkingDirectory</key>
	<string>/Users/Zoë Ünal/Library/Application Support/pluxy &lt;1&gt;</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/opt/homebrew/bin:/usr/bin:/Users/Zoë Ünal/bin &amp; tools</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ExitTimeOut</key>
	<integer>40</integer>
	<key>StandardOutPath</key>
	<string>/Users/Zoë Ünal/Library/Application Support/pluxy &lt;1&gt;/logs/launchd.log</string>
	<key>StandardErrorPath</key>
	<string>/Users/Zoë Ünal/Library/Application Support/pluxy &lt;1&gt;/logs/launchd.log</string>
	<key>X-Pluxy</key>
	<dict>
		<key>Program</key>
		<string>/Applications/My Tools/a &amp; b/&lt;pluxy&gt;</string>
		<key>Config</key>
		<string>/Users/Zoë Ünal/Library/Application Support/pluxy &lt;1&gt;/config.json</string>
	</dict>
</dict>
</plist>
`

func TestAgentRendersAndParsesBack(t *testing.T) {
	u := Unit{
		Program: "/Applications/My Tools/a & b/<pluxy>",
		Config:  "/Users/Zoë Ünal/Library/Application Support/pluxy <1>/config.json",
		Path:    []string{"/opt/homebrew/bin", "relative/bin", "/usr/bin", "/odd:dir", "/Users/Zoë Ünal/bin & tools"},
	}
	data, err := u.RenderAgent()
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != renderedAgent {
		t.Errorf("rendered\n%s\nwant\n%s", data, renderedAgent)
	}
	got, err := ParseAgent(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Program != u.Program || got.Config != u.Config {
		t.Errorf("parsed %+v, want %+v", got, u)
	}
}

func TestParseAgentReadsAFileLaunchdToolsRewrote(t *testing.T) {
	const rewritten = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Disabled</key>
	<false/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>Label</key>
	<string>dev.pluxy.core</string>
	<key>Nice</key>
	<integer>5</integer>
	<key>ProgramArguments</key>
	<array/>
	<key>X-Pluxy</key>
	<dict>
		<key>Config</key>
		<string>/Users/a/pluxy/config.json</string>
		<key>Program</key>
		<string>/usr/local/bin/pluxy</string>
	</dict>
</dict>
</plist>
`
	got, err := ParseAgent([]byte(rewritten))
	if err != nil || got.Program != "/usr/local/bin/pluxy" || got.Config != "/Users/a/pluxy/config.json" {
		t.Errorf("ParseAgent = %+v, %v", got, err)
	}
}

func TestParseAgentRefusesOtherFiles(t *testing.T) {
	const desktopApp = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>dev.pluxy.desktop</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Applications/pluxy.app/Contents/MacOS/pluxy</string>
		<string>--autostart</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>X-Pluxy-Autostart</key>
	<true/>
</dict>
</plist>
`
	const unmarked = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>dev.pluxy.core</string>
	<key>ProgramArguments</key>
	<array><string>/usr/local/bin/pluxy</string><string>serve</string></array>
</dict>
</plist>
`
	const otherLabel = `<plist version="1.0"><dict>
	<key>Label</key><string>com.example.other</string>
	<key>X-Pluxy</key><dict><key>Program</key><string>/p</string><key>Config</key><string>/c.json</string></dict>
</dict></plist>`
	for name, data := range map[string]string{
		"the desktop app's agent": desktopApp,
		"no X-Pluxy marker":       unmarked,
		"another label":           otherLabel,
		"a binary plist":          "bplist00\xd1\x01\x02ULabel",
		"not a plist":             "<html><body>hi</body></html>",
		"cut short":               unmarked[:len(unmarked)/2],
		"empty":                   "",
	} {
		if u, err := ParseAgent([]byte(data)); !errors.Is(err, ErrNotOurs) {
			t.Errorf("%s: ParseAgent = %+v, %v; want ErrNotOurs", name, u, err)
		}
	}
}

func TestRenderAgentRefusesPathsItCannotCarry(t *testing.T) {
	for _, u := range []Unit{
		{Program: "pluxy", Config: "/c.json"},
		{Program: "/p", Config: "c.json"},
		{Program: "/p\x01", Config: "/c.json"},
		{Program: "/p", Config: "/c\n.json"},
	} {
		if _, err := u.RenderAgent(); err == nil {
			t.Errorf("RenderAgent(%+v) wrote a plist", u)
		}
	}
}

func TestAgentPathKeepsToolFoldersOnly(t *testing.T) {
	t.Setenv("TMPDIR", "/Users/a/scratch")
	u := Unit{Program: "/usr/local/bin/pluxy", Config: "/Users/a/config.json", Path: []string{
		"/var/folders/zz/abc/T/go-build1/b001/exe",
		"/private/var/folders/zz/abc/T/x",
		"/opt/homebrew/bin",
		"/tmp/shell",
		"/Users/a/scratch/run/bin",
		"/usr/bin",
		"/opt/homebrew/bin",
	}}
	data, err := u.RenderAgent()
	if err != nil {
		t.Fatal(err)
	}
	const want = "<key>PATH</key>\n\t\t<string>/opt/homebrew/bin:/Users/a/scratch/run/bin:/usr/bin</string>\n"
	if !strings.Contains(string(data), want) {
		t.Errorf("agent lacks %q:\n%s", want, data)
	}
}
