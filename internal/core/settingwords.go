package core

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

const shownModels = 3

type settingChange struct {
	file     string
	path     []string
	kind     string
	from, to string
	edited   bool
}

type settingLabel struct {
	words  string
	plain  bool
	onOff  bool
	tokens bool
}

var settingLabels = map[string]settingLabel{
	"ANTHROPIC_MODEL":                            {words: "Starting model"},
	"model":                                      {words: "Starting model"},
	"defaultModel":                               {words: "Starting model"},
	"GEMINI_MODEL":                               {words: "Starting model"},
	"models.default":                             {words: "Starting model"},
	"model.default":                              {words: "Starting model"},
	"modelRoles.default":                         {words: "Starting model"},
	"models.large.model":                         {words: "Main model"},
	"models.small.model":                         {words: "Small model"},
	"models.session_summary":                     {words: "Model for session titles"},
	"models.web_search":                          {words: "Model for web search"},
	"ANTHROPIC_DEFAULT_OPUS_MODEL":               {words: "Opus model"},
	"ANTHROPIC_DEFAULT_SONNET_MODEL":             {words: "Sonnet model"},
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":              {words: "Haiku model"},
	"ANTHROPIC_DEFAULT_FABLE_MODEL":              {words: "Fable model"},
	"ANTHROPIC_CUSTOM_MODEL_OPTION":              {words: "Extra model in the model list"},
	"CLAUDE_CODE_SUBAGENT_MODEL":                 {words: "Subagent model"},
	"CLAUDE_CODE_MAX_CONTEXT_TOKENS":             {words: "Conversation length before it is compacted", tokens: true},
	"CLAUDE_CODE_AUTO_COMPACT_WINDOW":            {words: "Conversation length before it is compacted", tokens: true},
	"autoCompactWindow":                          {words: "Conversation length before it is compacted", tokens: true},
	"model_context_window":                       {words: "Conversation length", tokens: true},
	"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": {words: "Get the model list from pluxy", onOff: true},
	"CLAUDE_CODE_AUTO_MODE_SERVER":               {words: "Anthropic's server decides in auto mode", onOff: true},
	"API_TIMEOUT_MS":                             {words: "Longest wait for an answer, in milliseconds"},
	"model_catalog_json":                         {words: "Model list file"},
	"models":                                     {words: "Model list", plain: true},
	"inferenceModels":                            {words: "Model list", plain: true},
	"modelConfigs.customOverrides":               {words: "Models for Gemini CLI's own helpers", plain: true},
	"auth_mode":                                  {words: "Sign-in"},
	"security.auth.selectedType":                 {words: "Sign-in"},
}

var addressSettings = []string{"ANTHROPIC_BASE_URL", "GOOGLE_GEMINI_BASE_URL", "baseUrl", "baseURL", "base_url", "openai_base_url", "openai-api-base", "inferenceGatewayBaseUrl"}

var keySettings = []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "apiKey", "api_key", "openai-api-key", "inferenceGatewayApiKey"}

func modelOf(path []string) (model string, rest []string) {
	switch {
	case len(path) > 4 && (path[0] == "provider" || path[0] == "providers") && path[2] == "models":
		return path[3], path[4:]
	case len(path) > 2 && path[0] == "model" && strings.HasPrefix(path[1], "pluxy/"):
		return strings.TrimPrefix(path[1], "pluxy/"), path[2:]
	}
	return "", nil
}

func labelOf(ch settingChange) settingLabel {
	path := ch.path
	if len(path) == 0 {
		return settingLabel{words: ch.file, plain: true}
	}
	if path[0] == "env" && len(path) > 1 {
		path = path[1:]
	}
	last, name := path[len(path)-1], strings.Join(path, ".")
	if l, ok := settingLabels[name]; ok {
		return l
	}
	switch {
	case strings.HasPrefix(path[0], "mcp") || path[0] == "permissions":
		return settingLabel{words: "pluxy's agent tools", plain: true}
	case slices.Contains(addressSettings, last):
		return settingLabel{words: "pluxy's address"}
	case slices.Contains(keySettings, last):
		return settingLabel{words: "Key for pluxy", plain: true}
	case strings.HasPrefix(last, "ANTHROPIC_") && strings.HasSuffix(last, "_NAME"):
		return settingLabel{words: "Names in the model list", plain: true}
	case strings.HasPrefix(last, "ANTHROPIC_") && strings.HasSuffix(last, "_DESCRIPTION"):
		return settingLabel{words: "Notes in the model list", plain: true}
	}
	return settingLabel{words: name}
}

func (l settingLabel) value(v string) string {
	switch {
	case l.onOff && (v == "1" || v == "true"):
		return "on"
	case l.onOff && (v == "0" || v == "false"):
		return "off"
	case l.tokens:
		if n, err := strconv.Atoi(v); err == nil {
			return groupedDigits(n) + " tokens"
		}
	}
	return v
}

func groupedDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (l settingLabel) says(ch settingChange) string {
	from, to := l.value(ch.from), l.value(ch.to)
	switch {
	case l.plain:
		return ch.kind
	case ch.kind == management.ClientSettingChanged && from != "" && to != "":
		return from + " → " + to
	case ch.kind == management.ClientSettingAdded && to != "":
		return to
	case ch.kind == management.ClientSettingRemoved && from != "":
		return "removed, was " + from
	}
	return ch.kind
}

func someModels(models []string) string {
	if len(models) <= shownModels+1 {
		return strings.Join(models, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(models[:shownModels], ", "), len(models)-shownModels)
}

type linesOfChanges struct {
	order []string
	says  map[string][]string
}

func (l *linesOfChanges) add(label, says string) {
	if _, ok := l.says[label]; !ok {
		l.order = append(l.order, label)
	}
	if !slices.Contains(l.says[label], says) {
		l.says[label] = append(l.says[label], says)
	}
}

func (l *linesOfChanges) lines(edited bool) []management.ClientUpdateLine {
	var out []management.ClientUpdateLine
	for _, label := range l.order {
		says := l.says[label]
		text := says[0]
		if len(says) > 1 {
			text = management.ClientSettingChanged
		}
		out = append(out, management.ClientUpdateLine{Text: label + ": " + text, Edited: edited})
	}
	return out
}

func modelLines(changes []settingChange, edited bool, said map[string]bool) []management.ClientUpdateLine {
	whole := map[string]string{}
	for _, ch := range changes {
		if model, rest := modelOf(ch.path); len(rest) == 1 && rest[0] == "name" {
			whole[model] = ch.kind
		}
	}
	lists := map[string][]string{}
	for _, ch := range changes {
		model, _ := modelOf(ch.path)
		if model == "" || said[model] {
			continue
		}
		kind := cmp.Or(whole[model], management.ClientSettingChanged)
		if !slices.Contains(lists[kind], model) {
			lists[kind] = append(lists[kind], model)
		}
	}
	var out []management.ClientUpdateLine
	for _, l := range []struct{ kind, label string }{
		{management.ClientSettingAdded, "New models"},
		{management.ClientSettingRemoved, "Models taken out"},
		{management.ClientSettingChanged, "Model details"},
	} {
		if models := lists[l.kind]; len(models) > 0 {
			for _, model := range models {
				said[model] = true
			}
			out = append(out, management.ClientUpdateLine{Text: l.label + ": " + someModels(models), Edited: edited})
		}
	}
	return out
}

func updateSummary(changes []settingChange) []management.ClientUpdateLine {
	out, said := []management.ClientUpdateLine{}, map[string]bool{}
	for _, edited := range []bool{true, false} {
		group := slices.DeleteFunc(slices.Clone(changes), func(ch settingChange) bool { return ch.edited != edited })
		l := linesOfChanges{says: map[string][]string{}}
		for _, ch := range group {
			if model, _ := modelOf(ch.path); model == "" {
				label := labelOf(ch)
				l.add(label.words, label.says(ch))
			}
		}
		out = append(append(out, l.lines(edited)...), modelLines(group, edited, said)...)
	}
	return out
}
