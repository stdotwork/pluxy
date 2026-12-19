package service

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

const storedTask = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Keeps pluxy running in the background.</Description>
    <URI>\pluxy-S-1-5-21-1111111111-2222222222-3333333333-1001</URI>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>S-1-5-21-1111111111-2222222222-3333333333-1001</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-21-1111111111-2222222222-3333333333-1001</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>
    <Enabled>ENABLED</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%SystemRoot%\System32\conhost.exe</Command>
      <Arguments>--headless "C:\Users\Zoë Ünal\AppData\Local\Programs\pluxy\pluxy.exe" service run --config "C:\Users\Zoë Ünal\AppData\Local\pluxy\config.json"</Arguments>
      <WorkingDirectory>C:\Users\Zoë Ünal\AppData\Local\pluxy</WorkingDirectory>
    </Exec>
  </Actions>
</Task>`

func utf16File(text string) []byte {
	var b bytes.Buffer
	b.Write([]byte{0xff, 0xfe})
	for _, u := range utf16.Encode([]rune(strings.ReplaceAll(text, "\n", "\r\n"))) {
		_ = binary.Write(&b, binary.LittleEndian, u)
	}
	return b.Bytes()
}

func TestParseTaskAsTaskSchedulerStoresIt(t *testing.T) {
	for setting, enabled := range map[string]bool{"": true, "<Enabled>true</Enabled>": true, "<Enabled>false</Enabled>": false} {
		info, err := ParseTask(utf16File(strings.Replace(storedTask, "<Enabled>ENABLED</Enabled>", setting, 1)))
		if err != nil {
			t.Fatal(err)
		}
		want := Unit{Program: `C:\Users\Zoë Ünal\AppData\Local\Programs\pluxy\pluxy.exe`, Config: `C:\Users\Zoë Ünal\AppData\Local\pluxy\config.json`}
		if info.Unit.Program != want.Program || info.Unit.Config != want.Config || info.Enabled != enabled {
			t.Errorf("parsed %+v, want %+v enabled %v", info, want, enabled)
		}
	}
}

func TestRenderedTaskParsesBack(t *testing.T) {
	u := Unit{Program: `D:\tools\pluxy.exe`, Config: `C:\Users\Sam\pluxy data\config.json`}
	data, err := RenderTask(u, "S-1-5-21-1-2-3-1001")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0xff, 0xfe}) {
		t.Fatalf("the task file starts %x, not a UTF-16 byte order mark", data[:2])
	}
	info, err := ParseTask(data)
	if err != nil {
		t.Fatal(err)
	}
	if info.Unit.Program != u.Program || info.Unit.Config != u.Config || !info.Enabled {
		t.Errorf("parsed back %+v", info)
	}
	text, _ := decodeTaskText(data)
	for _, want := range []string{
		`<UserId>S-1-5-21-1-2-3-1001</UserId>`,
		`<LogonType>InteractiveToken</LogonType>`,
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>`,
		`<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>`,
		`<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`,
		`<Command>%SystemRoot%\System32\conhost.exe</Command>`,
		`<Arguments>--headless &#34;D:\tools\pluxy.exe&#34; service run --config &#34;C:\Users\Sam\pluxy data\config.json&#34;</Arguments>`,
		`<WorkingDirectory>C:\Users\Sam\pluxy data</WorkingDirectory>`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("task lacks %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, "BootTrigger") || strings.Contains(text, "S4U") {
		t.Errorf("a task a user without administrator rights may not register:\n%s", text)
	}
}

func TestRenderTaskRefusesPathsATaskCannotCarry(t *testing.T) {
	for _, p := range []string{`pluxy.exe`, `C:\100%\pluxy.exe`, `C:\a"b\pluxy.exe`, "C:\\a\nb\\pluxy.exe"} {
		if _, err := RenderTask(Unit{Program: p, Config: `C:\c\config.json`}, "S-1"); err == nil {
			t.Errorf("rendered a task for program %q", p)
		}
	}
}

func TestParseTaskRefusesOtherTasks(t *testing.T) {
	stored := strings.Replace(storedTask, "ENABLED", "true", 1)
	other := strings.Replace(stored, `%SystemRoot%\System32\conhost.exe`, `C:\other\tool.exe`, 1)
	if _, err := ParseTask(utf16File(other)); !errors.Is(err, errNotOurTask) {
		t.Errorf("another program's task: %v", err)
	}
	odd := strings.Replace(stored, ` service run --config `, ` serve -config `, 1)
	if _, err := ParseTask(utf16File(odd)); !errors.Is(err, errNotOurTask) {
		t.Errorf("other arguments: %v", err)
	}
}
