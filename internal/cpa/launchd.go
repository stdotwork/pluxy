package cpa

import (
	"encoding/xml"
	"path/filepath"
	"strings"
)

func serviceConfigs(home string) []starter {
	return append(userUnitConfigs(home), launchAgentConfigs(home)...)
}

type launchAgent struct {
	label   string
	program string
	args    []string
	workDir string
}

func launchAgentConfigs(home string) []starter {
	files, _ := filepath.Glob(filepath.Join(home, "Library", "LaunchAgents", "*.plist"))
	var out []starter
	for _, file := range files {
		text, ok := readSmall(file)
		if !ok {
			continue
		}
		agent, ok := parseLaunchAgent(text)
		if !ok {
			continue
		}
		if config, ok := agentConfig(agent); ok {
			out = append(out, starter{agentName(agent, file), config})
		}
	}
	return out
}

func agentName(a launchAgent, file string) string {
	if a.label != "" {
		return a.label
	}
	return strings.TrimSuffix(filepath.Base(file), ".plist")
}

func agentConfig(a launchAgent) (string, bool) {
	program, args := a.program, a.args
	if len(args) > 0 {
		if program == "" {
			program = args[0]
		}
		args = args[1:]
	}
	if program == "" || !isProgram(filepath.Base(program)) {
		return "", false
	}
	workDir := ""
	if filepath.IsAbs(a.workDir) {
		workDir = filepath.Clean(a.workDir)
	}
	return starterConfig(args, workDir)
}

func parseLaunchAgent(text string) (launchAgent, bool) {
	d := xml.NewDecoder(strings.NewReader(text))
	for {
		tok, err := d.Token()
		if err != nil {
			return launchAgent{}, false
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "dict" {
			break
		}
	}
	var a launchAgent
	key := ""
	for {
		tok, err := d.Token()
		if err != nil {
			return launchAgent{}, false
		}
		switch el := tok.(type) {
		case xml.EndElement:
			return a, true
		case xml.StartElement:
			if el.Name.Local == "key" {
				if d.DecodeElement(&key, &el) != nil {
					return launchAgent{}, false
				}
				key = strings.TrimSpace(key)
				continue
			}
			var err error
			switch {
			case el.Name.Local == "string" && key == "Label":
				err = d.DecodeElement(&a.label, &el)
			case el.Name.Local == "string" && key == "Program":
				err = d.DecodeElement(&a.program, &el)
			case el.Name.Local == "string" && key == "WorkingDirectory":
				err = d.DecodeElement(&a.workDir, &el)
			case el.Name.Local == "array" && key == "ProgramArguments":
				var list struct {
					Strings []string `xml:"string"`
				}
				err = d.DecodeElement(&list, &el)
				a.args = list.Strings
			default:
				err = d.Skip()
			}
			if err != nil {
				return launchAgent{}, false
			}
			key = ""
		}
	}
}
