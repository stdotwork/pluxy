package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/management"
)

func runThemeList(x *invocation) error {
	var r management.ThemesReply
	return x.call(http.MethodGet, "/themes", nil, nil, &r, func() {
		x.printf("current: %s\n", dash(x.cell(r.Current)))
		if len(r.Themes) == 0 {
			return
		}
		rows := [][]string{{"ID", "NAME", "BYTES", "SOURCE"}}
		for _, t := range r.Themes {
			rows = append(rows, []string{t.ID, dash(t.Name), strconv.Itoa(t.Bytes), dash(t.Source)})
		}
		x.table(rows)
	})
}

func runThemeShow(x *invocation) error {
	path, err := themeAPIPath(x.args[0])
	if err != nil {
		return err
	}
	body, err := x.client.Call(x.ctx, http.MethodGet, path, nil, nil, nil)
	if err != nil {
		return err
	}
	if !x.json && stdoutIsTerminal(x.stdout) {
		if err := writeEscapedText(x.stdout, body); err != nil {
			return err
		}
	} else if _, err := x.stdout.Write(body); err != nil {
		return err
	}
	if !x.json && !bytes.HasSuffix(body, []byte("\n")) {
		x.printf("\n")
	}
	return nil
}

func runThemeAdd(x *invocation) error {
	raw, err := private.ReadFile(x.args[0])
	if err != nil {
		return missingFile(err, x.args[0], "a theme JSON file")
	}
	id := resolveThemeID(x.opts.id, x.args[0], raw)
	if err := checkNewThemeID(id); err != nil {
		return err
	}
	var summary management.ThemeSummary
	var out any = &summary
	if x.json {
		out = nil
	}
	body, err := x.client.CallBytes(x.ctx, http.MethodPut, management.ThemePath(id), nil, raw, out)
	if err != nil {
		return err
	}
	if x.json {
		_, err := x.stdout.Write(body)
		return err
	}
	x.printf("%s\n", summary.ID)
	var themes struct {
		Current string `json:"current"`
	}
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/themes", nil, nil, &themes); err == nil && themes.Current != summary.ID {
		x.eprintf("Stored but not turned on. To turn it on, run: pluxy theme set %s\n", summary.ID)
	}
	return nil
}

func runThemeRemove(x *invocation) error {
	path, err := themeAPIPath(x.args[0])
	if err != nil {
		return err
	}
	return x.call(http.MethodDelete, path, nil, nil, nil, func() {
		x.printf("theme %s removed\n", x.args[0])
	})
}

func runThemeSet(x *invocation) error {
	var r management.ThemeSelection
	return x.call(http.MethodPut, "/theme", nil, management.ThemeSelection{ID: x.args[0]}, &r, func() {
		x.printf("theme %s selected\n", r.ID)
	})
}

func runThemeClear(x *invocation) error {
	var r management.ThemeSelection
	return x.call(http.MethodPut, "/theme", nil, management.ThemeSelection{ID: ""}, &r, func() {
		x.printf("theme cleared\n")
	})
}

func resolveThemeID(flagID, filePath string, raw []byte) string {
	if flagID != "" {
		return flagID
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		var id, name string
		if err := json.Unmarshal(fields["id"], &id); err != nil {
			id = ""
		}
		if err := json.Unmarshal(fields["name"], &name); err != nil {
			name = ""
		}
		if _, pluxyFile := fields["theme_version"]; !pluxyFile {
			if validT3ThemeID(id) {
				return "t3/" + id
			}
			if strings.TrimSpace(name) != "" {
				return "t3/" + themeIDFromName(name)
			}
		} else if validThemeID(id) {
			return id
		}
	}
	return themeFileID(filePath)
}

func themeFileID(filePath string) string {
	base := filepath.Base(filePath)
	if len(base) >= 5 && strings.EqualFold(base[len(base)-5:], ".json") {
		base = base[:len(base)-5]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		if b.Len() >= 64 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return "t3/" + b.String()
}

func validT3ThemeID(id string) bool {
	if len(id) < 1 || len(id) > 48 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (i > 0 && c == '-') {
			continue
		}
		return false
	}
	return true
}

func themeIDFromName(name string) string {
	label := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	hyphen := false
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			hyphen = false
		} else if b.Len() > 0 && !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if len(normalized) > 48 {
		normalized = normalized[:48]
	}
	if normalized != "" {
		return normalized
	}
	if label == "" {
		return "custom-theme"
	}

	hash := uint32(2166136261)
	for _, unit := range utf16.Encode([]rune(label)) {
		hash ^= uint32(unit)
		hash *= 16777619
	}
	return "theme-" + strconv.FormatUint(uint64(hash), 36)
}

func validThemeID(id string) bool {
	pub, name, ok := strings.Cut(id, "/")
	if !ok || pub == "current" {
		return false
	}
	return validThemePart(pub) && validThemePart(name)
}

func checkNewThemeID(id string) error {
	if validThemeID(id) {
		return nil
	}
	if pub, name, ok := strings.Cut(id, "/"); ok && pub == "current" && validThemePart(name) {
		return usageError{fmt.Sprintf(`theme ID %q is not valid: "current" cannot be the publisher, so use another, such as my/%s`, id, name)}
	}
	return usageError{fmt.Sprintf("theme ID %q is not valid: write it as publisher/name, such as my/paper, with each part 1 to 64 characters from a-z, 0-9 and -", id)}
}

func themeAPIPath(id string) (string, error) {
	if !validThemeID(id) && !validPackageThemeID(id) {
		return "", usageError{fmt.Sprintf("theme ID %q is not valid: write it as publisher/name, or publisher/name/theme for a package's theme", id)}
	}
	return management.ThemePath(id), nil
}

func validPackageThemeID(id string) bool {
	i := strings.LastIndexByte(id, '/')
	return i > 0 && host.ValidID(id[:i]) && validThemePart(id[i+1:])
}

func validThemePart(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}
