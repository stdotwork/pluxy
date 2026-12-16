package cpa

import (
	"path/filepath"
	"strings"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/private"
)

const maxUnitBytes = 1 << 20

func readSmall(path string) (string, bool) {
	file, err := private.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	b, err := bounded.ReadAll(file, maxUnitBytes)
	if err != nil {
		return "", false
	}
	return string(b), true
}

type keyValue struct{ key, value string }

func sectionEntries(text, section string) []keyValue {
	var out []keyValue
	var joined []string
	pending := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if cont, ok := strings.CutSuffix(line, "\\"); ok {
			pending += cont + " "
			continue
		}
		joined = append(joined, pending+line)
		pending = ""
	}
	if pending != "" {
		joined = append(joined, pending)
	}
	in := false
	for _, line := range joined {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			in = line == "["+section+"]"
		case in:
			if key, value, ok := strings.Cut(line, "="); ok {
				out = append(out, keyValue{strings.TrimSpace(key), strings.TrimSpace(value)})
			}
		}
	}
	return out
}

func splitWords(s string) []string {
	var words []string
	var cur strings.Builder
	var quote rune
	inWord := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

type starter struct {
	name   string
	config string
}

func userUnitConfigs(home string) []starter {
	files, _ := filepath.Glob(filepath.Join(home, ".config", "systemd", "user", "*.service"))
	var out []starter
	for _, file := range files {
		text, ok := readSmall(file)
		if !ok {
			continue
		}
		if path, ok := unitConfig(home, text); ok {
			out = append(out, starter{filepath.Base(file), path})
		}
	}
	return out
}

func unitConfig(home, text string) (string, bool) {
	workDir := ""
	var starts []string
	for _, kv := range sectionEntries(text, "Service") {
		switch kv.key {
		case "WorkingDirectory":
			workDir = unitDir(home, kv.value)
		case "ExecStart":
			if kv.value == "" {
				starts = nil
			} else {
				starts = append(starts, kv.value)
			}
		}
	}
	for _, start := range starts {
		words := splitWords(strings.ReplaceAll(start, "%h", home))
		if len(words) == 0 {
			continue
		}
		if !isProgram(filepath.Base(strings.TrimLeft(words[0], "-@:+!"))) {
			continue
		}
		if config, ok := starterConfig(words[1:], workDir); ok {
			return config, true
		}
	}
	return "", false
}

func starterConfig(args []string, workDir string) (string, bool) {
	config, _ := configFlag(args)
	switch {
	case config == "" && workDir != "":
		return filepath.Join(workDir, "config.yaml"), true
	case config == "":
	case filepath.IsAbs(config):
		return filepath.Clean(config), true
	case workDir != "":
		return filepath.Join(workDir, config), true
	}
	return "", false
}

func unitDir(home, value string) string {
	value = strings.TrimPrefix(strings.ReplaceAll(value, "%h", home), "-")
	switch {
	case value == "~":
		return home
	case strings.HasPrefix(value, "~/"):
		return filepath.Join(home, value[2:])
	case filepath.IsAbs(value):
		return filepath.Clean(value)
	default:
		return ""
	}
}

func autostartConfigs(home string) []starter {
	files, _ := filepath.Glob(filepath.Join(home, ".config", "autostart", "*.desktop"))
	var out []starter
	for _, file := range files {
		text, ok := readSmall(file)
		if !ok {
			continue
		}
		for _, kv := range sectionEntries(text, "Desktop Entry") {
			if kv.key != "Exec" {
				continue
			}
			words := splitWords(kv.value)
			if len(words) > 0 && filepath.IsAbs(words[0]) && strings.Contains(strings.ToLower(filepath.Base(words[0])), "easycli") {
				out = append(out, starter{file, filepath.Join(filepath.Dir(words[0]), "cpa-core", "config.yaml")})
			}
			break
		}
	}
	return out
}
