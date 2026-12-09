package service

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

const (
	taskNamespace = "http://schemas.microsoft.com/windows/2004/02/mit/task"
	taskPrefix    = "pluxy-"
	// A console program started by a sign-in task opens a window (in Windows Terminal where that is the
	// default terminal); conhost's --headless, the mode ConPTY runs it in, gives it a console without one:
	// https://github.com/microsoft/terminal/blob/main/src/host/ConsoleArguments.cpp
	taskHost        = `%SystemRoot%\System32\conhost.exe`
	taskDescription = "Keeps pluxy running in the background: it starts when you sign in, and again within seconds if it stops. " +
		"Written by pluxy service install; pluxy service remove takes it out."
)

type taskXML struct {
	XMLName     xml.Name      `xml:"Task"`
	Namespace   string        `xml:"xmlns,attr"`
	Version     string        `xml:"version,attr"`
	Description string        `xml:"RegistrationInfo>Description"`
	Logon       logonXML      `xml:"Triggers>LogonTrigger"`
	Principal   principalXML  `xml:"Principals>Principal"`
	Settings    taskSettings  `xml:"Settings"`
	Actions     taskActionXML `xml:"Actions"`
}

type logonXML struct {
	Enabled bool   `xml:"Enabled"`
	UserID  string `xml:"UserId"`
}

type principalXML struct {
	ID        string `xml:"id,attr"`
	UserID    string `xml:"UserId"`
	LogonType string `xml:"LogonType"`
	RunLevel  string `xml:"RunLevel"`
}

type taskSettings struct {
	MultipleInstancesPolicy    string `xml:"MultipleInstancesPolicy"`
	DisallowStartIfOnBatteries bool   `xml:"DisallowStartIfOnBatteries"`
	StopIfGoingOnBatteries     bool   `xml:"StopIfGoingOnBatteries"`
	AllowHardTerminate         bool   `xml:"AllowHardTerminate"`
	StartWhenAvailable         bool   `xml:"StartWhenAvailable"`
	RunOnlyIfNetworkAvailable  bool   `xml:"RunOnlyIfNetworkAvailable"`
	StopOnIdleEnd              bool   `xml:"IdleSettings>StopOnIdleEnd"`
	RestartOnIdle              bool   `xml:"IdleSettings>RestartOnIdle"`
	AllowStartOnDemand         bool   `xml:"AllowStartOnDemand"`
	Enabled                    *bool  `xml:"Enabled"`
	Hidden                     bool   `xml:"Hidden"`
	RunOnlyIfIdle              bool   `xml:"RunOnlyIfIdle"`
	WakeToRun                  bool   `xml:"WakeToRun"`
	ExecutionTimeLimit         string `xml:"ExecutionTimeLimit"`
	Priority                   int    `xml:"Priority"`
}

type taskActionXML struct {
	Context string  `xml:"Context,attr"`
	Exec    execXML `xml:"Exec"`
}

type execXML struct {
	Command          string `xml:"Command"`
	Arguments        string `xml:"Arguments"`
	WorkingDirectory string `xml:"WorkingDirectory,omitempty"`
}

type TaskInfo struct {
	Unit    Unit
	Enabled bool
}

func checkTaskPath(p string) error {
	if !isWindowsAbs(p) {
		return fmt.Errorf("%q is not an absolute path", p)
	}
	if strings.ContainsFunc(p, isControl) || strings.ContainsAny(p, `"%`) {
		return fmt.Errorf("%q holds a control character, a quote or a %%, which a sign-in task cannot carry", p)
	}
	return nil
}

func isWindowsAbs(p string) bool {
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') ||
		strings.HasPrefix(p, `\\`)
}

func taskArguments(u Unit) string {
	return `--headless "` + u.Program + `" service run --config "` + u.Config + `"`
}

func RenderTask(u Unit, sid string) ([]byte, error) {
	for _, p := range []string{u.Program, u.Config} {
		if err := checkTaskPath(p); err != nil {
			return nil, err
		}
	}
	t := taskXML{
		Namespace:   taskNamespace,
		Version:     "1.2",
		Description: taskDescription,
		Logon:       logonXML{Enabled: true, UserID: sid},
		Principal:   principalXML{ID: "Author", UserID: sid, LogonType: "InteractiveToken", RunLevel: "LeastPrivilege"},
		Settings: taskSettings{
			MultipleInstancesPolicy: "Parallel",
			AllowHardTerminate:      true,
			AllowStartOnDemand:      true,
			Enabled:                 new(true),
			ExecutionTimeLimit:      "PT0S",
			Priority:                5,
		},
		Actions: taskActionXML{Context: "Author", Exec: execXML{
			Command:          taskHost,
			Arguments:        taskArguments(u),
			WorkingDirectory: windowsDir(u.Config),
		}},
	}
	body, err := xml.MarshalIndent(t, "", "  ")
	if err != nil {
		return nil, err
	}
	text := `<?xml version="1.0" encoding="UTF-16"?>` + "\n" + string(body) + "\n"
	var b bytes.Buffer
	b.Write([]byte{0xff, 0xfe})
	for _, r := range utf16.Encode([]rune(text)) {
		_ = binary.Write(&b, binary.LittleEndian, r)
	}
	return b.Bytes(), nil
}

func windowsDir(p string) string {
	i := strings.LastIndexAny(p, `\/`)
	if i <= 2 {
		return p[:i+1]
	}
	return p[:i]
}

var errNotOurTask = errors.New("the sign-in task was not written by pluxy service install")

func ParseTask(data []byte) (TaskInfo, error) {
	text, err := decodeTaskText(data)
	if err != nil {
		return TaskInfo{}, err
	}
	var t taskXML
	d := xml.NewDecoder(strings.NewReader(text))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&t); err != nil {
		return TaskInfo{}, fmt.Errorf("reading the sign-in task: %w", err)
	}
	if !strings.EqualFold(t.Actions.Exec.Command, taskHost) {
		return TaskInfo{}, errNotOurTask
	}
	program, config, ok := splitTaskArguments(t.Actions.Exec.Arguments)
	if !ok {
		return TaskInfo{}, errNotOurTask
	}
	enabled := t.Settings.Enabled == nil || *t.Settings.Enabled
	return TaskInfo{Unit: Unit{Program: program, Config: config}, Enabled: enabled}, nil
}

func splitTaskArguments(args string) (program, config string, ok bool) {
	rest, ok := strings.CutPrefix(args, `--headless "`)
	if !ok {
		return "", "", false
	}
	program, rest, ok = strings.Cut(rest, `"`)
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutPrefix(rest, ` service run --config "`)
	if !ok {
		return "", "", false
	}
	config, ok = strings.CutSuffix(rest, `"`)
	if !ok || strings.Contains(config, `"`) {
		return "", "", false
	}
	return program, config, program != "" && config != ""
}

func decodeTaskText(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		data = data[2:]
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		return string(data[3:]), nil
	case len(data) >= 2 && data[1] == 0:
	default:
		return string(data), nil
	}
	if len(data)%2 != 0 {
		return "", errors.New("the sign-in task's file is cut short")
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	return string(utf16.Decode(units)), nil
}
