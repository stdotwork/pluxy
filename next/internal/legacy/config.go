package legacy

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/next/internal/proxyurl"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/llm"
)

type Result struct {
	Config     map[string]any
	Notices    []string
	AuthDir    string
	Import     ImportOptions
	Ledger     *Ledger
	OldListen  string
	ListenKeys []string
	Accounts   map[string]string
}

type ImportOptions struct {
	CodexIdentity           bool   `json:"codex_identity"`
	ImageGenerationTool     bool   `json:"image_generation_tool"`
	Images                  bool   `json:"images"`
	InjectXSearch           bool   `json:"inject_x_search"`
	SIWCIdentifier          string `json:"signin_with_chatgpt_identifier,omitempty"`
	ClaudeModelLevelCooling bool   `json:"model_level_cooling,omitempty"`
	CodexModelLevelCooling  bool   `json:"codex_model_level_cooling,omitempty"`
}

var DefaultImportOptions = ImportOptions{CodexIdentity: true, ImageGenerationTool: true, Images: true}

const (
	Antigravity      = "pluxy/antigravity"
	Codex            = "pluxy/codex"
	Claude           = "pluxy/claude"
	Gemini           = "pluxy/gemini"
	Kimi             = "pluxy/kimi"
	XAI              = "pluxy/xai"
	Meta             = "pluxy/meta"
	Devin            = "pluxy/devin"
	OpenAICompatible = "pluxy/openai-compatible"
)

var channels = map[string]string{
	"codex": Codex, "claude": Claude, "antigravity": Antigravity, "vertex": Gemini, "kimi": Kimi, "kimi-ai": Kimi, "kimi.ai": Kimi,
	"kimi.com": Kimi, "xai": XAI, "meta": Meta, "devin": Devin,
}

var newKeys = []string{"packages", "extensions", "extension", "extension_pages", "drop_policy", "token_count_estimate", "credentials_dir", "cors", "client_key_labels", "quota_keys"}

var moves = [][2]string{
	{"host", "server.host"}, {"port", "server.port"},
	{"max-request-body-bytes", "server.max-request-body-bytes"}, {"trusted-proxies", "server.trusted-proxies"},
	{"github-token", "server.github-token"}, {"tls", "server.tls"}, {"commercial-mode", "server.commercial-mode"},
	{"discovery", "server.discovery"}, {"response-compression", "server.response-compression"},
	{"remote-management", "management"},
	{"credential-concurrency", "credentials.concurrency"}, {"credential-in-flight", "credentials.in-flight"},
	{"force-model-prefix", "routing.force-model-prefix"},
	{"request-retry", "routing.retry.request-retry"}, {"max-retry-credentials", "routing.retry.max-retry-credentials"},
	{"max-retry-interval", "routing.retry.max-retry-interval"},
	{"disable-cooling", "routing.cooldown.disable-cooling"}, {"save-cooldown-status", "routing.cooldown.save-cooldown-status"},
	{"transient-error-cooldown-seconds", "routing.cooldown.transient-error-cooldown-seconds"},
	{"quota-cooldown-response-mode", "routing.cooldown.quota-response-mode"},
	{"proxy-url", "requests.proxy-url"}, {"tls-handshake-timeout-seconds", "requests.tls-handshake-timeout-seconds"},
	{"passthrough-headers", "requests.passthrough-headers"}, {"nonstream-keepalive-interval", "requests.nonstream-keepalive-interval"},
	{"streaming", "requests.streaming"}, {"payload", "requests.payload"},
	{"auth-dir", "oauth.auth-dir"}, {"auth-auto-refresh-workers", "oauth.auth-auto-refresh-workers"},
	{"oauth-model-alias", "oauth.model-alias"}, {"oauth-excluded-models", "oauth.excluded-models"},
	{"oauth-request-scoped-errors", "oauth.request-scoped-errors"}, {"oauth-settings", "oauth.settings"},
	{"ws-auth", "oauth.providers.aistudio.ws-auth"},
	{"oauth.providers.codex.optimize-multi-agent-v2", "client.codex.optimize-multi-agent-v2"},
	{"providers.codex.optimize-multi-agent-v2", "client.codex.optimize-multi-agent-v2"},
	{"codex.optimize-multi-agent-v2", "client.codex.optimize-multi-agent-v2"},
	{"oauth.providers.codex.disable-codex-cloaking", "upstream.codex.disable-codex-cloaking"},
	{"oauth.providers.codex.stream-bootstrap-buffering", "upstream.codex.stream-bootstrap-buffering"},
	{"oauth.providers.codex.stream-bootstrap-timeout", "upstream.codex.stream-bootstrap-timeout"},
	{"oauth.providers.codex.orphan-delegation-compatibility", "upstream.codex.orphan-delegation-compatibility"},
	{"oauth.providers.codex.model-level-cooling", "upstream.codex.model-level-cooling"},
	{"oauth.providers.codex.response-steering", "upstream.codex.response-steering"},
	{"oauth.providers.codex.upstream-request-compression", "upstream.codex.upstream-request-compression"},
	{"oauth.providers.codex.upstream-request-compression-min-bytes", "upstream.codex.upstream-request-compression-min-bytes"},
	{"oauth.providers.codex.websocket-compression", "upstream.codex.websocket-compression"},
	{"oauth.providers.claude.claude-code.disable-cloaking-model-list", "upstream.claude.disable-cloaking-model-list"},
	{"oauth.providers.claude", "upstream.claude"}, {"oauth.providers.xai", "upstream.xai"},
	{"codex.disable-codex-cloaking", "upstream.codex.disable-codex-cloaking"},
	{"codex.stream-bootstrap-buffering", "upstream.codex.stream-bootstrap-buffering"},
	{"codex.stream-bootstrap-timeout", "upstream.codex.stream-bootstrap-timeout"},
	{"codex.orphan-delegation-compatibility", "upstream.codex.orphan-delegation-compatibility"},
	{"codex.model-level-cooling", "upstream.codex.model-level-cooling"},
	{"codex.response-steering", "upstream.codex.response-steering"},
	{"codex.upstream-request-compression", "upstream.codex.upstream-request-compression"},
	{"codex.upstream-request-compression-min-bytes", "upstream.codex.upstream-request-compression-min-bytes"},
	{"codex.websocket-compression", "upstream.codex.websocket-compression"},
	{"codex-header-defaults", "oauth.providers.codex.header-defaults"}, {"codex", "oauth.providers.codex"},
	{"claude-header-defaults", "upstream.claude.header-defaults"},
	{"disable-claude-cloak-mode", "upstream.claude.disable-claude-cloak-mode"},
	{"claude-code", "upstream.claude"}, {"claude", "upstream.claude"},
	{"antigravity-signature-cache-enabled", "oauth.providers.antigravity.signature-cache-enabled"},
	{"antigravity-signature-bypass-strict", "oauth.providers.antigravity.signature-bypass-strict"},
	{"quota-exceeded.antigravity-credits", "oauth.providers.antigravity.antigravity-credits"},
	{"antigravity", "oauth.providers.antigravity"},
	{"xai", "upstream.xai"}, {"devin", "oauth.providers.devin"},
	{"disable-image-generation", "multimedia.disable-image-generation"},
	{"gpt-image-2-base-model", "multimedia.gpt-image-2-base-model"},
	{"video-result-auth-cache-ttl", "multimedia.video-result-auth-cache-ttl"},
	{"debug", "observability.logs.debug"}, {"logging-to-file", "observability.logs.logging-to-file"},
	{"logs-max-total-size-mb", "observability.logs.logs-max-total-size-mb"}, {"request-log", "observability.logs.request-log"},
	{"error-logs-max-files", "observability.logs.error-logs-max-files"},
	{"usage-statistics-enabled", "observability.usage.usage-statistics-enabled"},
	{"redis-usage-queue-retention-seconds", "observability.usage.redis-usage-queue-retention-seconds"},
	{"pprof", "observability.pprof"},
}

type family struct {
	v8, old, extension string
}

var families = []family{
	{"codex", "codex-api-key", Codex},
	{"claude", "claude-api-key", Claude},
	{"gemini", "gemini-api-key", Gemini},
	{"vertex", "vertex-api-key", Gemini},
	{"xai", "xai-api-key", XAI},
	{"openai-compatibility", "openai-compatibility", OpenAICompatible},
	{"meta", "meta-api-key", ""},
	{"interactions", "interactions-api-key", Gemini},
}

func SectionLists() []string {
	var out []string
	for _, f := range families {
		out = append(out, f.old)
	}
	return out
}

func SectionNames() []string {
	var out []string
	for _, f := range families {
		out = append(out, f.v8)
	}
	return out
}

const (
	supported = iota
	later
	dropped
	dead
)

type rule struct {
	status int
	note   string
}

var rules = map[string]rule{
	"config-version": {supported, ""},
	"server.host":    {supported, ""}, "server.port": {supported, ""},
	"access.api-keys":                       {supported, ""},
	"management.secret-key":                 {supported, ""},
	"management.allow-remote":               {supported, ""},
	"management.disable-control-panel":      {dropped, "the panel is always served, and signing in takes the management key"},
	"management.disable-auto-update-panel":  {dropped, "the panel is built into core"},
	"management.panel-github-repository":    {dropped, "the panel is built into core"},
	"server.github-token":                   {dropped, "the panel is built into core"},
	"management.base-url":                   {dropped, "no terminal UI"},
	"server.max-request-body-bytes":         {dropped, "requests are capped at 24 MiB"},
	"server.response-compression":           {dropped, "a reverse proxy compresses replies"},
	"server.trusted-proxies":                {supported, ""},
	"server.tls":                            {supported, ""},
	"server.commercial-mode":                {dropped, "it turns off features this core does not have"},
	"server.discovery":                      {dropped, "no client here reads the advertisement"},
	"server.discovery.advertise-management": {dead, ""},

	"routing.strategy":                                  {supported, ""},
	"routing.session-affinity":                          {supported, ""},
	"routing.session-affinity-ttl":                      {supported, ""},
	"routing.session-affinity-subagents":                {dropped, "Claude Code, Codex and OpenCode subagents send their parent's session ID, so they stay on its account for the same model; no need was found to spread them over the pool"},
	"routing.session-affinity-rebind-on":                {dropped, "no need found"},
	"routing.force-model-prefix":                        {supported, ""},
	"routing.retry.max-retry-credentials":               {supported, ""},
	"routing.retry.max-retry-interval":                  {supported, ""},
	"routing.retry.request-retry":                       {supported, ""},
	"routing.cooldown.disable-cooling":                  {supported, ""},
	"routing.cooldown.transient-error-cooldown-seconds": {supported, ""},
	"routing.cooldown.quota-response-mode":              {supported, ""},
	"routing.cooldown.save-cooldown-status":             {dropped, "no need found"},
	"quota-exceeded.switch-project":                     {dead, ""},
	"quota-exceeded.switch-preview-model":               {dead, ""},

	"requests.proxy-url":                     {supported, ""},
	"requests.payload":                       {supported, ""},
	"requests.tls-handshake-timeout-seconds": {dropped, "off by default and no need found"},
	"requests.passthrough-headers":           {dropped, "off by default and no need found"},
	"requests.nonstream-keepalive-interval":  {supported, ""},
	"requests.streaming":                     {dropped, "off by default and no need found"},

	"client.codex.enable-apply-patch":      {later, "built when someone uses a non-Codex model through the Codex client and needs apply_patch on it"},
	"client.codex.optimize-multi-agent-v2": {dropped, "pluxy always lets a non-OpenAI model picked in the Codex client start and message sub-agents"},
	"client.codex.web-search-result-cache": {dropped, "off by default and no need found"},
	"client.claude.show-codex-commentary":  {dropped, "off by default and no need found"},

	"upstream.codex.disable-codex-cloaking":                 {supported, ""},
	"upstream.codex.websocket-compression":                  {supported, ""},
	"upstream.codex.model-level-cooling":                    {supported, ""},
	"upstream.claude.model-level-cooling":                   {supported, ""},
	"upstream.codex.upstream-request-compression":           {dropped, "it needs a compression library this core does not carry, for an off-by-default saving no one has measured"},
	"upstream.codex.upstream-request-compression-min-bytes": {dropped, "it needs a compression library this core does not carry, for an off-by-default saving no one has measured"},
	"upstream.codex.stream-bootstrap-buffering":             {dropped, "pluxy's Codex provider always holds a stream's start until its first content, so a refusal before it moves to another account"},
	"upstream.codex.stream-bootstrap-timeout":               {dropped, "pluxy's Codex provider holds a stream's start for at most 5 seconds"},
	"upstream.codex.response-steering":                      {dropped, "experimental, no need found"},
	"upstream.codex.orphan-delegation-compatibility":        {dropped, "off by default and no need found"},
	"oauth.providers.codex.header-defaults":                 {dropped, "no need found"},
	"upstream.claude":                                       {dropped, "making other clients look like Claude Code is out of scope"},
	"upstream.claude.tool-search":                           {dropped, "Codex's tool search on Claude accounts: off by default, with no panel or app control"},
	"upstream.claude.header-defaults":                       {dropped, "making other clients look like Claude Code is out of scope"},
	"upstream.xai.inject-x-search":                          {supported, ""},

	"oauth.auth-dir":                                       {supported, ""},
	"oauth.auth-auto-refresh-workers":                      {dropped, "each account is renewed shortly before it expires"},
	"oauth.model-alias":                                    {supported, ""},
	"oauth.excluded-models":                                {supported, ""},
	"oauth.settings":                                       {dropped, "needs a model catalog, and no page uses it"},
	"oauth.request-scoped-errors":                          {dropped, "a request-scoped error is already not the account's fault"},
	"oauth.providers.aistudio.ws-auth":                     {dropped, "the AI Studio relay needs a long-lived listener the extension protocol does not have"},
	"oauth.providers.codex.live-media-relay":               {dropped, "realtime and WebRTC are out of scope"},
	"oauth.providers.codex.signin-with-chatgpt-identifier": {supported, ""},
	"oauth.providers.antigravity":                          {dropped, "the Antigravity extension does not read these settings"},
	"oauth.providers.devin":                                {dropped, "rewriting words to get past a content filter is out of scope"},

	"multimedia.disable-image-generation":                     {supported, ""},
	"multimedia.gpt-image-2-base-model":                       {dropped, "it names the model of the Responses-based image path, which is not built; images use the Images API"},
	"multimedia.video-result-auth-cache-ttl":                  {dropped, "it applies to video routes, which are not built"},
	"observability.logs.logging-to-file":                      {supported, ""},
	"observability.logs.logs-max-total-size-mb":               {supported, ""},
	"observability.logs.debug":                                {dropped, "this core writes no debug-level log lines"},
	"observability.logs.request-log":                          {supported, ""},
	"observability.logs.error-logs-max-files":                 {supported, ""},
	"observability.usage.usage-statistics-enabled":            {supported, ""},
	"observability.usage.redis-usage-queue-retention-seconds": {dropped, "reading usage no longer removes it; the record keeps requests by usage.max_events and usage.max_age_ms"},
	"observability.pprof.enable":                              {supported, ""},
	"observability.pprof.addr":                                {supported, ""},
	"models.catalog":                                          {dropped, "this core has no remote model catalog; each extension carries its model list"},
	"models.codex-catalog":                                    {dropped, "this core has no remote model catalog; each extension carries its model list"},
	"models.devin-catalog":                                    {dropped, "this core has no remote model catalog; each extension carries its model list"},
	"plugins":                                                 {dropped, "replaced by packages"},
	"credentials":                                             {dropped, "only the Home control plane used them"},

	"api-keys.*[].name":                                                  {supported, ""},
	"api-keys.*[].base-url":                                              {supported, ""},
	"api-keys.*[].priority":                                              {supported, ""},
	"api-keys.*[].api-key":                                               {supported, ""},
	"api-keys.*[].weight":                                                {supported, ""},
	"api-keys.*[].models[].name":                                         {supported, ""},
	"api-keys.*[].models[].alias":                                        {supported, ""},
	"api-keys.*[].models[].display-name":                                 {supported, ""},
	"api-keys.*[].models[].max-context-length":                           {dropped, "list metadata only, no need found"},
	"api-keys.*[].models[].force-mapping":                                {supported, ""},
	"api-keys.*[].models[].is-compat":                                    {dropped, "a single-provider quirk, no need found"},
	"api-keys.*[].models[].thinking":                                     {dropped, "the thinking suffix and extensions cover it"},
	"api-keys.*[].models[].image":                                        {dropped, "a Chat or Responses OpenAI-compatible account serves the Images API for any model it lists"},
	"api-keys.*[].models[].input-modalities":                             {dropped, "list metadata only, no need found"},
	"api-keys.*[].models[].output-modalities":                            {dropped, "list metadata only, no need found"},
	"api-keys.*[].models[].use-max-completion-tokens":                    {dropped, "a model setting of OpenAI-compatible entries only"},
	"api-keys.openai-compatibility[].models[].use-max-completion-tokens": {supported, ""},
	"api-keys.*[].models[].support-configuration-update":                 {dropped, "an off-by-default prompt-cache saving for one kind of relay, no need found"},
	"api-keys.*[].models[].openapi":                                      {later, "built when someone calls Vertex partner models (Claude, Llama, Mistral) through a key"},
	"api-keys.*[].prefix":                                                {supported, ""},
	"api-keys.*[].excluded-models":                                       {supported, ""},
	"api-keys.*[].headers":                                               {supported, ""},
	"api-keys.*[].proxy-url":                                             {supported, ""},
	"api-keys.*[].connection-pool":                                       {dropped, "extensions own their connections"},
	"api-keys.*[].request-scoped-errors":                                 {dropped, "a request-scoped error is already not the account's fault"},
	"api-keys.*[].disable-cooling":                                       {supported, ""},
	"api-keys.*[].request-retry":                                         {supported, ""},
	"api-keys.codex[].websockets":                                        {supported, ""},
	"api-keys.codex[].disable-codex-cloaking":                            {supported, ""},
	"api-keys.codex[].alpha-search":                                      {supported, ""},
	"api-keys.xai[].websockets":                                          {dropped, "xAI is served over HTTP, which gives the same replies"},
	"api-keys.vertex[].interactions":                                     {supported, ""},
	"api-keys.vertex[].openapi":                                          {later, "built when someone calls Vertex partner models (Claude, Llama, Mistral) through a key"},
	"api-keys.vertex[].openapi-location":                                 {later, "built when someone calls Vertex partner models (Claude, Llama, Mistral) through a key"},
	"api-keys.openai-compatibility[].disabled":                           {supported, ""},
	"api-keys.openai-compatibility[].support-prompt-cache-key":           {dropped, "no need found: a payload rule can set a fixed key"},
	"api-keys.openai-compatibility[].excluded-models":                    {dead, ""},
	"api-keys.claude[].cloak":                                            {dropped, "making other clients look like Claude Code is out of scope"},
	"api-keys.claude[].fingerprint-profile":                              {dropped, "making other clients look like Claude Code is out of scope"},
	"api-keys.claude[].native-tool-search":                               {dropped, "Codex's tool search on Claude accounts: off by default, with no panel or app control"},
	"api-keys.claude[].rebuild-mid-system-message":                       {supported, ""},
	"api-keys.claude[].experimental-cch-signing":                         {dead, ""},
	"api-keys.meta":                                                      {dropped, "the login is built; no need for a bare key"},
}

const openAPILater = "built when someone calls Vertex partner models (Claude, Llama, Mistral) through a key"

const alsoAPIKeys = "pluxy applies it to the service's API keys too, where CLIProxyAPI applied it to sign-ins only"

type tree = map[string]any

type literal struct {
	value any
	text  string
}

type node struct{ v any }

func (d *node) UnmarshalYAML(n *yaml.Node) error {
	switch {
	case n.Kind == yaml.MappingNode && stringMap(n):
		var m map[string]node
		if err := n.Decode(&m); err != nil {
			return err
		}
		t := make(tree, len(m))
		for k, e := range m {
			t[k] = e.v
		}
		d.v = t
	case n.Kind == yaml.SequenceNode:
		var list []node
		if err := n.Decode(&list); err != nil {
			return err
		}
		out := make([]any, len(list))
		for i, e := range list {
			out[i] = e.v
		}
		d.v = out
	case n.Kind == yaml.ScalarNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return err
		}
		if _, isText := v.(string); isText || v == nil {
			d.v = v
		} else {
			d.v = literal{value: v, text: n.Value}
		}
	default:
		return n.Decode(&d.v)
	}
	return nil
}

// stringMap reports whether yaml.v3 decodes the mapping n into a map with text keys
// (yaml.v3's isStringMap).
func stringMap(n *yaml.Node) bool {
	for i := 0; i < len(n.Content); i += 2 {
		if t := n.Content[i].ShortTag(); t != "!!str" && t != "!!merge" {
			return false
		}
	}
	return true
}

func value(v any) any {
	if l, ok := v.(literal); ok {
		return l.value
	}
	return v
}

func plain(v any) any {
	switch v := v.(type) {
	case literal:
		return v.value
	case tree:
		out := make(tree, len(v))
		for k, c := range v {
			out[k] = plain(c)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, c := range v {
			out[i] = plain(c)
		}
		return out
	}
	return v
}

func asText(v any) any {
	if l, ok := v.(literal); ok {
		return l.text
	}
	return plain(v)
}

func each(v any, f func(any) any) any {
	list, ok := v.([]any)
	if !ok {
		return plain(v)
	}
	out := make([]any, len(list))
	for i, e := range list {
		out[i] = f(e)
	}
	return out
}

var (
	payloadLists     = []string{"default", "default-raw", "override", "override-raw", "filter"}
	payloadRuleKeys  = []string{"models", "params"}
	payloadModelKeys = []string{"name", "protocol", "headers", "from-protocol", "match", "not-match", "exist", "not-exist"}
)

func (x *translator) payloadRules(rules tree) (tree, error) {
	const base = "requests.payload"
	var ignored, dropped []string
	keep := func(where string, m tree, known []string) tree {
		out := tree{}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			switch i := slices.IndexFunc(known, func(n string) bool { return strings.EqualFold(n, k) }); {
			case i >= 0 && known[i] == k:
				out[k] = m[k]
			case i >= 0:
				ignored = append(ignored, fmt.Sprintf("%s.%s (CLIProxyAPI reads %s)", where, k, known[i]))
			default:
				ignored = append(ignored, fmt.Sprintf("%s.%s (not a payload key)", where, k))
			}
		}
		return out
	}
	drop := func(where, why string) { dropped = append(dropped, where+": "+why) }
	items := func(v any, f func(i int, e any) (any, bool)) any {
		list, ok := v.([]any)
		if !ok {
			return plain(v)
		}
		out := make([]any, 0, len(list))
		for i, e := range list {
			if r, keepIt := f(i, e); keepIt {
				out = append(out, r)
			}
		}
		return out
	}
	model := func(where string) func(int, any) (any, bool) {
		return func(i int, v any) (any, bool) {
			at := fmt.Sprintf("%s[%d]", where, i)
			m, ok := v.(tree)
			if !ok {
				return plain(v), true
			}
			kept := keep(at, m, payloadModelKeys)
			out := tree{}
			for _, k := range slices.Sorted(maps.Keys(kept)) {
				f := kept[k]
				switch h, isMap := f.(tree); {
				case k == "name", k == "protocol", k == "from-protocol":
					out[k] = asText(f)
				case k == "exist", k == "not-exist":
					out[k] = each(f, asText)
				case k == "headers" && isMap:
					hs := tree{}
					for name, val := range h {
						hs[name] = asText(val)
					}
					out[k] = hs
				case k == "match":
					for c, cond := range conditions(f) {
						for _, path := range slices.Sorted(maps.Keys(cond)) {
							if why := notJSON(cond[path]); why != "" {
								drop(at, fmt.Sprintf("match[%d][%q] is not JSON (%s), model dropped: CLIProxyAPI never matched it", c, path, why))
								return nil, false
							}
						}
					}
					out[k] = plain(f)
				case k == "not-match":
					conds, isList := f.([]any)
					if !isList {
						out[k] = plain(f)
						break
					}
					kept := make([]any, 0, len(conds))
					for c, e := range conds {
						cond, isCond := e.(tree)
						if !isCond {
							kept = append(kept, plain(e))
							continue
						}
						nm := tree{}
						for _, path := range slices.Sorted(maps.Keys(cond)) {
							if why := notJSON(cond[path]); why != "" {
								drop(at, fmt.Sprintf("not-match[%d][%q] is not JSON (%s), condition dropped: in CLIProxyAPI it never equalled a value, so it never excluded a request", c, path, why))
								continue
							}
							nm[path] = plain(cond[path])
						}
						kept = append(kept, nm)
					}
					out[k] = kept
				default:
					out[k] = plain(f)
				}
			}
			return out, true
		}
	}
	rule := func(list string) func(int, any) (any, bool) {
		raw := strings.HasSuffix(list, "-raw")
		return func(i int, e any) (any, bool) {
			at := fmt.Sprintf("%s.%s[%d]", base, list, i)
			r, ok := e.(tree)
			if !ok {
				return plain(e), true
			}
			kept := keep(at, r, payloadRuleKeys)
			params, _ := kept["params"].(tree)
			if raw {
				for _, name := range slices.Sorted(maps.Keys(params)) {
					if s, isText := plain(params[name]).(string); isText && !rawText(s) {
						drop(at, fmt.Sprintf("param %q is a string that is not JSON, rule dropped: CLIProxyAPI dropped the whole rule and logged a warning", name))
						return nil, false
					}
				}
			}
			o := tree{}
			for _, k := range slices.Sorted(maps.Keys(kept)) {
				f := kept[k]
				switch {
				case k == "models":
					o[k] = items(f, model(at+".models"))
				case k == "params" && list == "filter":
					o[k] = each(f, asText)
				case k == "params" && params != nil:
					ps := tree{}
					for _, name := range slices.Sorted(maps.Keys(params)) {
						v, why := paramValue(raw, params[name])
						if why != "" {
							drop(fmt.Sprintf("%s.params[%q]", at, name), why)
							continue
						}
						ps[name] = v
					}
					o[k] = ps
				default:
					o[k] = plain(f)
				}
			}
			return o, true
		}
	}
	out := tree{}
	lists := keep(base, rules, payloadLists)
	for _, list := range slices.Sorted(maps.Keys(lists)) {
		out[list] = items(lists[list], rule(list))
	}
	if len(ignored) > 0 {
		x.notes = append(x.notes, "config.yaml: payload keys ignored, as CLIProxyAPI ignores them (it matches key names exactly): "+strings.Join(dedupe(ignored), ", "))
	}
	for _, d := range dedupe(dropped) {
		x.notes = append(x.notes, "config.yaml: "+d)
	}
	if _, err := json.Marshal(out); err != nil {
		return nil, fmt.Errorf("requests.payload: a value is not JSON where CLIProxyAPI reads another type: %w", err)
	}
	return out, nil
}

func conditions(v any) []tree {
	var out []tree
	list, _ := v.([]any)
	for _, e := range list {
		if m, ok := e.(tree); ok {
			out = append(out, m)
		}
	}
	return out
}

func notJSON(v any) string {
	if _, err := json.Marshal(plain(v)); err != nil {
		return err.Error()
	}
	return ""
}

func rawText(s string) bool {
	t := bytes.TrimSpace([]byte(s))
	return len(t) > 0 && json.Valid(t)
}

func paramValue(raw bool, v any) (any, string) {
	v = plain(v)
	if raw {
		switch v := v.(type) {
		case nil:
			return nil, "null, dropped: CLIProxyAPI skipped the param"
		case string:
			return v, ""
		case time.Time:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Sprintf("not JSON (%v), dropped: CLIProxyAPI skipped the param", err)
			}
			return string(b), ""
		}
	}
	if why := notJSON(v); why != "" {
		if raw {
			return nil, fmt.Sprintf("not JSON (%s), dropped: CLIProxyAPI skipped the param", why)
		}
		return nil, fmt.Sprintf("not JSON (%s), dropped: CLIProxyAPI skipped the param or wrote invalid JSON into the body", why)
	}
	return v, ""
}

func Translate(b []byte) (*Result, error) { return translateFile(b, "", false) }

func ImportConfig(b []byte, dir string) (*Result, error) {
	res, err := translateFile(b, dir, true)
	if err != nil {
		return nil, err
	}
	if err := res.Ledger.Check(); err != nil {
		return nil, err
	}
	return res, nil
}

func translateFile(b []byte, dir string, importing bool) (*Result, error) {
	// The first decode refuses what yaml.v3 refuses (an alias that contains itself,
	// excessive aliasing) with its own errors, before the second, which decodes each
	// mapping and list on its own and so does not see those limits.
	var check any
	if err := yaml.Unmarshal(b, &check); err != nil {
		return nil, err
	}
	var doc node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	root := doc.v
	t, ok := root.(tree)
	if !ok {
		if root == nil {
			t = tree{}
		} else {
			return nil, errors.New("the config must be a mapping")
		}
	}
	x := &translator{t: t, out: map[string]any{}, res: &Result{Import: DefaultImportOptions, Ledger: &Ledger{}, Accounts: map[string]string{}},
		importing: importing, dir: dir, origin: map[string]string{}, whyFor: map[string][]string{}, poolsAt: map[string][]string{}}
	leaves("", t, func(p string) { x.res.Ledger.Expect(ConfigItem(p)) })
	if err := x.run(); err != nil {
		return nil, err
	}
	x.res.Config = x.out
	return x.res, nil
}

type translator struct {
	t   tree
	out map[string]any
	res *Result

	laterKeys, droppedKeys, unknownKeys []string
	item                                string
	notes                               []string

	importing bool
	dir       string
	origin    map[string]string
	why       *[]string
	whyFor    map[string][]string
	poolsAt   map[string][]string
	pending   []Entry
	served    []served
}

type served struct {
	ext, account, item string
	names              []string
}

func (x *translator) fileKey(path string) string {
	if o, ok := x.origin[path]; ok {
		return o
	}
	return path
}

func (x *translator) mark(list int, path string, row Row) {
	k := x.fileKey(path)
	if row.What == "" {
		row.What = k
	}
	x.res.Ledger.Add(list, ConfigItem(k), row)
}

func (x *translator) markAll(list int, path string, v any, row Row) {
	leaves(path, v, func(p string) { x.mark(list, p, row) })
}

func (x *translator) fill(path string, v any) {
	leaves(path, v, func(p string) {
		if !x.res.Ledger.Has(ConfigItem(x.fileKey(p))) {
			x.mark(Brought, p, Row{})
		}
	})
}

func (x *translator) note(notice, why string) {
	x.notes = append(x.notes, notice)
	if x.why != nil {
		*x.why = append(*x.why, why)
	}
}

func (x *translator) move(from, to string) {
	v, ok := get(x.t, from)
	if !ok {
		return
	}
	cur, has := get(x.t, to)
	leaves(from, v, func(p string) {
		rest := trail(p, from)
		if has && occupied(cur, rest) {
			x.mark(NotBrought, p, Row{Why: "the file sets " + display(to+rest) + " too, and CLIProxyAPI reads that one"})
			return
		}
		x.origin[to+rest] = x.fileKey(p)
	})
	if has {
		set(x.t, to, merge(cur, v))
	} else {
		set(x.t, to, v)
	}
	del(x.t, from)
}

func occupied(cur any, rest string) bool {
	if rest == "" {
		return true
	}
	m, ok := cur.(tree)
	if !ok {
		return true
	}
	k, more, _ := strings.Cut(rest[1:], ".")
	c, has := m[k]
	if !has {
		return false
	}
	if more != "" {
		more = "." + more
	}
	return occupied(c, more)
}

func (x *translator) run() error {
	if v, ok := get(x.t, "config-version"); ok {
		if n, isInt := value(v).(int); !isInt || n != 8 {
			return errors.New("unsupported config-version (expected 8)")
		}
	}
	if v, ok := x.t["config-version"]; ok {
		x.mark(NotBrought, "config-version", Row{Why: "pluxy's config has no version number; the file is read as version 8"})
		delete(x.t, "config-version")
		_ = v
	}
	for _, k := range newKeys {
		if v, ok := x.t[k]; ok {
			if x.importing && !slices.Contains([]string{"extensions", "cors", "drop_policy", "token_count_estimate"}, k) {
				x.mark(NotBrought, k, Row{Why: "core keeps its own " + k})
			} else {
				x.out[k] = plain(v)
				x.mark(Brought, k, Row{As: k})
			}
			delete(x.t, k)
		}
	}
	var providers tree
	switch v := x.t["api-keys"].(type) {
	case []any:
		if _, ok := get(x.t, "access.api-keys"); !ok {
			set(x.t, "access.api-keys", v)
			x.origin["access.api-keys"] = "api-keys"
		} else {
			x.mark(NotBrought, "api-keys", Row{Why: "the file sets access.api-keys too, and CLIProxyAPI reads that one"})
		}
		delete(x.t, "api-keys")
	case tree:
		providers = v
		delete(x.t, "api-keys")
	case nil:
		if _, ok := x.t["api-keys"]; ok {
			x.mark(NotBrought, "api-keys", Row{Why: "empty"})
		}
		delete(x.t, "api-keys")
	default:
		return errors.New("api-keys must be a list of client keys or a mapping of provider sections")
	}
	for _, m := range moves {
		x.move(m[0], m[1])
	}

	for _, p := range readPaths {
		if err := mappingsOn(x.t, p); err != nil {
			return err
		}
	}
	if err := x.server(); err != nil {
		return err
	}
	if err := x.routing(); err != nil {
		return err
	}
	x.lamplighter()
	if err := x.options(); err != nil {
		return err
	}
	if err := x.observability(); err != nil {
		return err
	}
	if err := x.providers(providers); err != nil {
		return err
	}
	if err := x.oauthModels(); err != nil {
		return err
	}
	if err := x.chains(); err != nil {
		return err
	}
	for _, e := range x.pending {
		path := e.Item
		if why := x.whyFor[path]; len(why) > 0 {
			if e.List == Brought {
				e.List = Changed
			}
			e.Row.Why = joinWhy(append(splitWhy(e.Row.Why), why...))
		}
		x.mark(e.List, path, e.Row)
	}
	x.classify("", x.t, nil, x.markRule)

	n := &x.res.Notices
	if len(x.laterKeys) > 0 {
		*n = append(*n, "config.yaml: not supported yet, ignored: "+strings.Join(dedupe(x.laterKeys), ", "))
	}
	if len(x.droppedKeys) > 0 {
		*n = append(*n, "config.yaml: dropped, ignored: "+strings.Join(dedupe(x.droppedKeys), ", "))
	}
	if len(x.unknownKeys) > 0 {
		*n = append(*n, "config.yaml: unknown keys, ignored: "+strings.Join(dedupe(x.unknownKeys), ", "))
	}
	*n = append(*n, x.notes...)
	return nil
}

var readPaths = []string{
	"server.host", "server.port", "access.api-keys", "management.secret-key", "management.allow-remote",
	"server.tls.enable", "server.tls.cert", "server.tls.key", "server.trusted-proxies",
	"routing.strategy", "routing.session-affinity", "routing.session-affinity-ttl",
	"routing.retry.max-retry-credentials", "routing.retry.max-retry-interval", "routing.retry.request-retry",
	"routing.force-model-prefix", "oauth.model-alias", "oauth.excluded-models",
	"upstream.codex.disable-codex-cloaking", "upstream.codex.websocket-compression",
	"upstream.xai.inject-x-search", "requests.proxy-url", "requests.payload",
	"oauth.providers.codex.signin-with-chatgpt-identifier",
	"multimedia.disable-image-generation", "oauth.auth-dir", "observability.usage.usage-statistics-enabled",
	"observability.logs.logging-to-file", "observability.logs.logs-max-total-size-mb",
	"observability.logs.request-log", "observability.logs.error-logs-max-files",
	"observability.pprof.enable", "observability.pprof.addr",
}

func mappingsOn(t tree, path string) error {
	parts := strings.Split(path, ".")
	var cur any = t
	for i, k := range parts[:len(parts)-1] {
		v, ok := cur.(tree)[k]
		if !ok || v == nil {
			return nil
		}
		if _, isMap := v.(tree); !isMap {
			return fmt.Errorf("%s must be a mapping", strings.Join(parts[:i+1], "."))
		}
		cur = v
	}
	return nil
}

const managementKeyWhy = "pluxy keeps its own management key: it guards every client of core, and an import does not change it; change it with POST /v0/management/management-key/rotate"

func (x *translator) server() error {
	host, err := str(x.t, "server.host")
	if err != nil {
		return err
	}
	port, err := integer(x.t, "server.port")
	if err != nil {
		return err
	}
	if port == 0 {
		port = 8317
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("server.port %d is not a port", port)
	}
	host = strings.TrimSpace(host)
	x.res.OldListen = net.JoinHostPort(cmp.Or(host, "0.0.0.0"), strconv.Itoa(port))
	if x.importing && host == "" {
		from := "(not set: every interface)"
		if _, set := get(x.t, "server.host"); set {
			from = "\"\" (every interface)"
		}
		host = "127.0.0.1"
		x.mark(Changed, "server.host", Row{From: from, To: host,
			Why:      "pluxy listens on this machine only unless told otherwise",
			KeepWith: fmt.Sprintf(`"listen": %q in pluxy's config file, then restart core`, x.res.OldListen)})
		if _, set := get(x.t, "server.host"); !set {
			x.res.ListenKeys = append(x.res.ListenKeys, ConfigItem(x.fileKey("server.host")))
		}
	}
	x.out["listen"] = net.JoinHostPort(host, strconv.Itoa(port))
	for _, p := range []string{"server.host", "server.port"} {
		if _, ok := get(x.t, p); ok {
			x.res.ListenKeys = append(x.res.ListenKeys, ConfigItem(x.fileKey(p)))
		}
	}

	if on, err := flag(x.t, "server.tls.enable"); err != nil {
		return err
	} else if on {
		cert, err := str(x.t, "server.tls.cert")
		if err != nil {
			return err
		}
		key, err := str(x.t, "server.tls.key")
		if err != nil {
			return err
		}
		cert, key = strings.TrimSpace(cert), strings.TrimSpace(key)
		if x.importing {
			for _, p := range []*string{&cert, &key} {
				if *p != "" && !filepath.IsAbs(*p) {
					*p = filepath.Join(x.dir, *p)
				}
			}
		}
		x.out["tls"] = map[string]any{"enable": true, "cert": cert, "key": key}
	} else {
		for _, p := range []string{"server.tls.cert", "server.tls.key"} {
			if _, set := get(x.t, p); set {
				x.mark(NotBrought, p, Row{Why: "it does nothing while server.tls.enable is off, so nothing is lost"})
			}
		}
	}

	if v, ok := get(x.t, "server.trusted-proxies"); ok && v != nil {
		proxies, err := stringList(v, "server.trusted-proxies")
		if err != nil {
			return err
		}
		if len(proxies) > 0 {
			x.out["trusted_proxies"] = proxies
		}
	}

	if v, ok := get(x.t, "access.api-keys"); ok && v != nil {
		keys, err := stringList(v, "access.api-keys")
		if err != nil {
			return err
		}
		var examples []string
		if x.importing {
			keys = slices.DeleteFunc(keys, func(k string) bool {
				if slices.Contains(ExampleClientKeys, k) {
					examples = append(examples, k)
					return true
				}
				return false
			})
		}
		as := fmt.Sprintf("%d client keys", len(keys))
		if len(keys) == 1 {
			as = "1 client key"
		}
		if len(examples) > 0 {
			x.mark(Changed, "access.api-keys", Row{As: as, Why: "left out the example config's public keys " + quoteAll(examples) + ", which anyone can read"})
		} else if x.importing && len(keys) == 0 {
			x.mark(NotBrought, "access.api-keys", Row{Why: "it lists no client keys, and an import keeps the ones core has"})
		} else {
			x.mark(Brought, "access.api-keys", Row{As: as})
		}
		if len(keys) > 0 || !x.importing {
			x.out["client_keys"] = keys
		}
	}

	secret, err := str(x.t, "management.secret-key")
	if err != nil {
		return err
	}
	switch {
	case x.importing && secret != "":
		x.mark(NotBrought, "management.secret-key", Row{Why: managementKeyWhy})
	case secret != "":
		x.out["management_key"] = secret
	}
	if remote, err := flag(x.t, "management.allow-remote"); err != nil {
		return err
	} else if remote {
		x.out["management_allow_remote"] = true
	}
	return nil
}

func (x *translator) routing() error {
	r := map[string]any{}
	s, err := str(x.t, "routing.strategy")
	if err != nil {
		return err
	}
	switch name := strings.TrimSpace(s); strings.ToLower(name) {
	case "":
	case "round-robin":
		if !x.importing {
			r["strategy"] = "round-robin"
			break
		}
		x.mark(Changed, "routing.strategy", Row{From: s, To: route.DefaultStrategy, Why: "pluxy's default spends the account whose usage window resets soonest first; set routing.strategy to round-robin in pluxy to take turns as CLIProxyAPI does"})
	case "weighted-round-robin", "weightedroundrobin", "wrr", "weighted":
		r["strategy"] = "weighted"
	case "fill-first", "fillfirst", "ff":
		r["strategy"] = "fill-first"
	case "least-active":
		r["strategy"] = "least-active"
	case "soonest-reset":
		r["strategy"] = "soonest-reset"
	default:
		if route.ExtensionStrategy(name) && !x.importing {
			r["strategy"] = name
			break
		}
		x.notes = append(x.notes, fmt.Sprintf("config.yaml: routing.strategy %q is not known: using pluxy's default, %s", s, route.DefaultStrategy))
		x.mark(Changed, "routing.strategy", Row{From: s, To: route.DefaultStrategy, Why: "CLIProxyAPI does not know the name either, and takes turns (round-robin); pluxy uses its default"})
	}
	if on, err := flag(x.t, "routing.session-affinity"); err != nil {
		return err
	} else if on {
		ttl := time.Hour
		_, ttlSet := get(x.t, "routing.session-affinity-ttl")
		if s, err := str(x.t, "routing.session-affinity-ttl"); err != nil {
			return err
		} else if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil && d > 0 {
			ttl = max(d, time.Second)
		}
		aff := map[string]any{}
		if ttlSet || !x.importing {
			aff["ttl_ms"] = ttl.Milliseconds()
		}
		if x.importing {
			aff["enabled"] = true
		}
		r["session_affinity"] = aff
	} else if _, set := get(x.t, "routing.session-affinity"); set || !x.importing {
		r["session_affinity"] = map[string]any{"enabled": false}
	}
	if on, err := flag(x.t, "routing.force-model-prefix"); err != nil {
		return err
	} else if on {
		r["force_model_prefix"] = true
	}
	if n, err := integer(x.t, "routing.retry.max-retry-credentials"); err != nil {
		return err
	} else if n > 0 {
		r["max_accounts"] = n
	}
	retry, err := integer(x.t, "routing.retry.request-retry")
	if err != nil {
		return err
	}
	if _, set := get(x.t, "routing.retry.request-retry"); set || !x.importing {
		r["request_retry"] = max(retry, 0)
	}
	if wait, err := milliseconds(x.t, "routing.retry.max-retry-interval"); err != nil {
		return err
	} else if wait > 0 {
		r["max_wait_ms"] = wait
	}
	if on, err := flag(x.t, "routing.cooldown.disable-cooling"); err != nil {
		return err
	} else if on {
		r["disable_cooling"] = true
	}
	if ms, err := milliseconds(x.t, "routing.cooldown.transient-error-cooldown-seconds"); err != nil {
		return err
	} else if ms > 0 {
		r["transient_error_cooldown_ms"] = ms
	} else if ms < 0 {
		r["transient_error_cooldown_ms"] = -1
	}
	if ms, err := milliseconds(x.t, "requests.nonstream-keepalive-interval"); err != nil {
		return err
	} else if ms > 0 {
		r["nonstream_keepalive_ms"] = ms
	} else if v, set := get(x.t, "requests.nonstream-keepalive-interval"); set && v != nil {
		x.mark(Changed, "requests.nonstream-keepalive-interval", Row{From: strconv.FormatInt(ms/1000, 10), To: "15",
			Why: "pluxy keeps replies that are not streamed open by default, every 15 seconds; set routing.nonstream_keepalive_ms to 0 in pluxy to send nothing until the answer, as CLIProxyAPI does"})
	}
	if s, err := str(x.t, "routing.cooldown.quota-response-mode"); err != nil {
		return err
	} else if mode := strings.ToLower(strings.TrimSpace(s)); mode == "usage-limit" || mode == "retryable" {
		r["quota_response_mode"] = mode
	} else if mode != "" {
		return fmt.Errorf("invalid routing.cooldown.quota-response-mode %q: want \"retryable\" or \"usage-limit\"", s)
	}
	if len(r) > 0 {
		x.out["routing"] = r
	}
	return nil
}

func (x *translator) options() error {
	if off, err := flag(x.t, "upstream.codex.disable-codex-cloaking"); err != nil {
		return err
	} else if off {
		x.res.Import.CodexIdentity = false
	}
	if on, err := flag(x.t, "upstream.xai.inject-x-search"); err != nil {
		return err
	} else if on {
		x.res.Import.InjectXSearch = true
	}
	switch v, _ := get(x.t, "multimedia.disable-image-generation"); value(v) {
	case nil, false, "false", "":
	case true, "true":
		x.res.Import.ImageGenerationTool = false
		x.res.Import.Images = false
	case "chat", "passthrough":
		x.res.Import.ImageGenerationTool = false
	default:
		return fmt.Errorf("multimedia.disable-image-generation must be false, true, \"chat\" or \"passthrough\"")
	}
	if on, err := flag(x.t, "upstream.claude.model-level-cooling"); err != nil {
		return err
	} else if on {
		x.res.Import.ClaudeModelLevelCooling = true
	}
	if on, err := flag(x.t, "upstream.codex.model-level-cooling"); err != nil {
		return err
	} else if on {
		x.res.Import.CodexModelLevelCooling = true
	}
	if v, ok := get(x.t, "upstream.codex.websocket-compression"); ok && v != nil {
		if on, err := flag(x.t, "upstream.codex.websocket-compression"); err != nil {
			return err
		} else if !on {
			x.notes = append(x.notes, "config.yaml: upstream.codex.websocket-compression: false is not supported: compression stays on")
			x.mark(Changed, "upstream.codex.websocket-compression", Row{From: "false", To: "true", Why: "pluxy always compresses Codex WebSocket messages"})
		}
	}
	id, err := str(x.t, "oauth.providers.codex.signin-with-chatgpt-identifier")
	if err != nil {
		return err
	}
	x.res.Import.SIWCIdentifier = strings.TrimSpace(id)
	dir, err := str(x.t, "oauth.auth-dir")
	if err != nil {
		return err
	}
	x.res.AuthDir = strings.TrimSpace(dir)
	proxy, err := str(x.t, "requests.proxy-url")
	if err != nil {
		return err
	}
	if proxy = strings.TrimSpace(proxy); proxy != "" {
		if err := proxyurl.Check("requests.proxy-url", proxy); err != nil {
			return err
		}
		x.out["proxy_url"] = proxy
	}
	if rules, _ := get(x.t, "requests.payload"); rules != nil {
		m, isMap := rules.(tree)
		if !isMap {
			return errors.New("requests.payload must be a mapping")
		}
		n := len(x.notes)
		payload, err := x.payloadRules(m)
		if err != nil {
			return err
		}
		x.out["payload"] = payload
		if len(x.notes) > n {
			var why []string
			for _, s := range x.notes[n:] {
				why = append(why, strings.TrimPrefix(s, "config.yaml: "))
			}
			x.mark(Changed, "requests.payload", Row{As: "payload", Why: joinWhy(why)})
		}
	}
	return nil
}

func (x *translator) observability() error {
	logs := tree{}
	if on, err := flag(x.t, "observability.logs.logging-to-file"); err != nil {
		return err
	} else if on {
		logs["to_file"] = true
	}
	if n, err := integer(x.t, "observability.logs.logs-max-total-size-mb"); err != nil {
		return err
	} else if n > 0 {
		logs["max_total_size_mb"] = n
	}
	if on, err := flag(x.t, "observability.logs.request-log"); err != nil {
		return err
	} else if on {
		logs["request_log"] = true
	}
	if v, ok := get(x.t, "observability.logs.error-logs-max-files"); ok && v != nil {
		n, err := integer(x.t, "observability.logs.error-logs-max-files")
		if err != nil {
			return err
		}
		if n >= 0 && n != 10 {
			logs["error_logs_max_files"] = n
		}
	}
	if len(logs) > 0 {
		x.out["logs"] = logs
	}
	if v, ok := get(x.t, "observability.usage.usage-statistics-enabled"); ok && v != nil {
		on, err := boolean_(v, "observability.usage.usage-statistics-enabled")
		if err != nil {
			return err
		}
		x.out["usage"] = tree{"enabled": on}
	}
	if on, err := flag(x.t, "observability.pprof.enable"); err != nil {
		return err
	} else if on {
		pprof := tree{"enable": true}
		addr, err := str(x.t, "observability.pprof.addr")
		if err != nil {
			return err
		}
		if addr != "" && addr != "127.0.0.1:8316" {
			pprof["addr"] = addr
		}
		x.out["pprof"] = pprof
	}
	return nil
}

func (x *translator) providers(v8 tree) error {
	var accounts = map[string][]any{}
	used := map[string]bool{}
	for _, f := range families {
		var groups []any
		path := "api-keys." + f.v8
		v8v, inV8 := v8[f.v8]
		oldv, inOld := x.t[f.old]
		chosen := ""
		if inV8 && v8v != nil {
			chosen = path
			list, isList := v8v.([]any)
			if !isList {
				return fmt.Errorf("api-keys.%s must be a list", f.v8)
			}
			groups = list
			if inOld {
				x.markAll(NotBrought, f.old, oldv, Row{Why: "the file sets " + path + " too, and CLIProxyAPI reads that one"})
			}
		} else if inOld && oldv != nil {
			list, isList := oldv.([]any)
			if !isList {
				return fmt.Errorf("%s must be a list", f.old)
			}
			chosen = f.old
			for i, e := range list {
				g, isMap := e.(tree)
				if !isMap {
					return fmt.Errorf("%s entries must be mappings", f.old)
				}
				groups = append(groups, oldGroup(g, f.v8 == "openai-compatibility"))
				x.origin[fmt.Sprintf("%s[%d]", path, i)] = fmt.Sprintf("%s[%d]", f.old, i)
			}
			if inV8 {
				x.mark(NotBrought, path, Row{Why: "empty"})
			}
		} else {
			if inV8 {
				x.markAll(NotBrought, path, v8v, Row{Why: "empty"})
			}
			if inOld {
				x.markAll(NotBrought, f.old, oldv, Row{Why: "empty"})
			}
		}
		delete(v8, f.v8)
		delete(x.t, f.old)
		if len(groups) == 0 {
			if chosen != "" {
				x.mark(NotBrought, chosen, Row{Why: "empty"})
			}
			continue
		}
		if f.extension == "" {
			x.classify(path, groups, nil, x.markRule)
			continue
		}
		n := 0
		for gi, gv := range groups {
			g, ok := gv.(tree)
			if !ok {
				return fmt.Errorf("%s[%d] must be a mapping", path, gi)
			}
			gpath := fmt.Sprintf("%s[%d]", path, gi)
			var why, made []string
			x.why = &why
			keys, _ := g["keys"].([]any)
			if g["keys"] != nil && keys == nil {
				return fmt.Errorf("%s[%d].keys must be a list", path, gi)
			}
			name, err := scalar(g["name"], path+".name")
			if err != nil {
				return err
			}
			disabled, err := boolean_(g["disabled"], path+".disabled")
			if err != nil {
				return err
			}
			keyless := f.v8 == "openai-compatibility"
			if len(keys) == 0 && !disabled {
				if keyless {
					keys = []any{tree{}}
				} else {
					x.keyless(path)
					why = append(why, "it has no keys")
				}
			}
			for ki, kv := range keys {
				k, ok := kv.(tree)
				if !ok {
					return fmt.Errorf("%s[%d].keys[%d] must be a mapping", path, gi, ki)
				}
				n++
				if disabled {
					continue
				}
				if key, err := scalar(field(g, k, "api-key"), path+".keys.api-key"); err != nil {
					return err
				} else if strings.TrimSpace(key) == "" && !keyless {
					x.keyless(path)
					why = append(why, fmt.Sprintf("keys[%d] has no api-key", ki))
					continue
				}
				id := f.old + "-" + strconv.Itoa(n)
				if name != "" {
					id = name
					if len(keys) > 1 {
						id = name + "-" + strconv.Itoa(ki+1)
					}
				}
				x.item = gpath
				a, err := x.account(f, g, k, accountID(id, used), path)
				if err != nil {
					return err
				}
				if st, _ := a["settings"].(map[string]any); f.v8 == "codex" && st["base_url"] == nil {
					x.note(fmt.Sprintf("config.yaml: %s key %s has no base-url: dropped, as CLIProxyAPI drops a Codex API key without one", display(path), id),
						fmt.Sprintf("keys[%d] has no base-url: CLIProxyAPI drops a Codex API key without one too", ki))
					continue
				}
				accounts[f.extension] = append(accounts[f.extension], a)
				aid := a["id"].(string)
				made = append(made, aid)
				x.res.Accounts[aid] = ConfigItem(x.fileKey(gpath))
			}
			rest := tree{}
			for k, v := range g {
				if k != "keys" {
					rest[k] = v
				}
			}
			collect := func(p string, v any, status int, note string, quiet bool) {
				if quiet || status == supported {
					return
				}
				field := display(trail(p, path+"[]")[1:])
				if status == partly {
					why = append(why, field+": "+note+" not brought")
					return
				}
				why = append(why, field+" not brought ("+cmp.Or(note, statusWhy(status))+")")
			}
			x.classify(path+"[]", rest, nil, collect)
			for _, kv := range keys {
				x.classify(path+"[]", kv, nil, collect)
			}
			x.why = nil
			row := Row{Name: name}
			list := Brought
			switch {
			case disabled:
				list, why = NotBrought, []string{"disabled: true, so CLIProxyAPI did not use it either"}
			case len(made) == 0:
				list = NotBrought
			default:
				row.As = f.extension + " " + plural(len(made), "account", "accounts") + " " + strings.Join(made, ", ")
				if pools := x.poolsAt[gpath]; len(pools) > 0 {
					row.As += ", " + plural(len(pools), "model pool", "model pools") + " " + strings.Join(pools, ", ")
				}
				if len(why) > 0 {
					list = Changed
				}
			}
			row.Why = joinWhy(why)
			x.pending = append(x.pending, Entry{List: list, Item: gpath, Row: row})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(v8)) {
		x.unknownKeys = append(x.unknownKeys, "api-keys."+k)
		x.markAll(NotBrought, "api-keys."+k, v8[k], Row{Why: statusWhy(unknown)})
	}
	if len(accounts) == 0 {
		return nil
	}
	exts, _ := x.out["extensions"].(tree)
	if x.out["extensions"] != nil && exts == nil {
		return errors.New("extensions must be a mapping")
	}
	if exts == nil {
		exts = tree{}
	}
	for id, list := range accounts {
		e, _ := exts[id].(tree)
		if exts[id] != nil && e == nil {
			return fmt.Errorf("extensions[%q] must be a mapping", id)
		}
		if e == nil {
			e = tree{}
		}
		have, _ := e["accounts"].([]any)
		e["accounts"] = append(have, list...)
		exts[id] = e
	}
	x.out["extensions"] = exts
	return nil
}

func oldGroup(e tree, compat bool) tree {
	g := tree{}
	for k, v := range e {
		g[k] = v
	}
	if compat {
		g["keys"] = g["api-key-entries"]
		delete(g, "api-key-entries")
		return g
	}
	key := tree{}
	for _, k := range []string{"api-key", "weight", "websockets", "disable-codex-cloaking", "alpha-search", "interactions", "openapi", "openapi-location"} {
		if v, ok := g[k]; ok {
			key[k] = v
			delete(g, k)
		}
	}
	g["keys"] = []any{key}
	return g
}

func field(g, k tree, name string) any {
	if v, ok := k[name]; ok && v != nil {
		return v
	}
	return g[name]
}

func (x *translator) account(f family, g, k tree, id, path string) (map[string]any, error) {
	key, _ := scalar(field(g, k, "api-key"), path)
	key = strings.TrimSpace(key)
	cred := map[string]any{"kind": "api_key", "api_key": key}
	if key == "" && f.v8 == "openai-compatibility" {
		cred = map[string]any{"kind": "none"}
	}
	if f.extension == Claude && strings.HasPrefix(key, "sk-ant-oat") {
		cred = map[string]any{"kind": "oauth", "access_token": key}
	}
	a := map[string]any{"id": id, "credential": cred}
	if p := field(g, k, "priority"); p != nil {
		n, ok := value(p).(int)
		if !ok {
			return nil, fmt.Errorf("%s.priority must be a whole number", path)
		}
		a["priority"] = n
	}
	if d := field(g, k, "disable-cooling"); d != nil {
		on, ok := value(d).(bool)
		if !ok {
			return nil, fmt.Errorf("%s.disable-cooling must be true or false", path)
		}
		a["disable_cooling"] = on
	}
	rr := field(g, k, "request-retry")
	if f.v8 == "openai-compatibility" {
		rr = g["request-retry"]
	}
	if rr != nil {
		n, ok := value(rr).(int)
		if !ok {
			return nil, fmt.Errorf("%s.request-retry must be a whole number", path)
		}
		if n >= 0 {
			a["request_retry"] = n
		}
	}
	if w := k["weight"]; w != nil {
		n, ok := value(w).(int)
		if !ok || n < 0 || n > 1_000_000 {
			return nil, fmt.Errorf("%s: weight must be a whole number from 0 to 1000000", path)
		}
		a["weight"] = n
	}
	maxCompletion, modelCount := 0, 0
	if mv := field(g, k, "models"); mv != nil {
		list, ok := mv.([]any)
		if !ok {
			return nil, fmt.Errorf("%s.models must be a list", path)
		}
		var models []any
		public := map[string][]string{}
		var pooled []string
		aliasedBy := map[string][]string{}
		sentTo, forcedBy, published := map[string]string{}, map[string]bool{}, map[string]bool{}
		for _, m := range list {
			e, _ := m.(tree)
			name, _ := scalar(e["name"], "")
			alias, _ := scalar(e["alias"], "")
			force, _ := boolean_(e["force-mapping"], "")
			if name, alias = strings.TrimSpace(name), strings.TrimSpace(alias); name != "" {
				published[cmp.Or(alias, name)] = true
			}
			if name != "" && alias != "" {
				aliasedBy[strings.ToLower(alias)] = append(aliasedBy[strings.ToLower(alias)], name)
				for _, k := range []string{alias, unsuffixed(alias), name, unsuffixed(name)} {
					if _, ok := sentTo[strings.ToLower(k)]; !ok && k != "" {
						sentTo[strings.ToLower(k)] = name
					}
				}
				if _, ok := forcedBy[strings.ToLower(alias)]; !ok {
					forcedBy[strings.ToLower(alias)] = force
				}
			}
		}
		for _, m := range list {
			e, ok := m.(tree)
			if !ok {
				return nil, fmt.Errorf("%s.models entries must be mappings", path)
			}
			name, err := scalar(e["name"], path+".models.name")
			if err != nil {
				return nil, err
			}
			alias, err := scalar(e["alias"], path+".models.alias")
			if err != nil {
				return nil, err
			}
			force, err := boolean_(e["force-mapping"], path+".models.force-mapping")
			if err != nil {
				return nil, err
			}
			label, err := scalar(e["display-name"], path+".models.display-name")
			if err != nil {
				return nil, err
			}
			name, alias, label = strings.TrimSpace(name), strings.TrimSpace(alias), strings.TrimSpace(label)
			if name == "" {
				continue
			}
			modelCount++
			if f.v8 == "openai-compatibility" {
				if on, err := boolean_(e["use-max-completion-tokens"], path+".models.use-max-completion-tokens"); err != nil {
					return nil, err
				} else if on {
					maxCompletion++
				}
			}
			claimed, by := "it", aliasedBy[strings.ToLower(name)]
			if base := unsuffixed(name); len(by) == 0 && base != name {
				claimed, by = strconv.Quote(base), aliasedBy[strings.ToLower(base)]
			}
			if f.v8 == "openai-compatibility" && alias == "" && len(by) > 0 {
				if !slices.ContainsFunc(by, func(n string) bool { return strings.EqualFold(n, name) }) {
					why := fmt.Sprintf("%q left out: CLIProxyAPI sends a request for %q to the entries that carry %s as an alias (%s), never to this one", name, name, claimed, quoteAll(by))
					x.notes = append(x.notes, fmt.Sprintf("config.yaml: %s key %s: models: %s", display(path), id, why))
					x.whyFor[x.item] = append(x.whyFor[x.item], why)
				}
				continue
			}
			pub := cmp.Or(alias, name)
			_, direct := sentTo[strings.ToLower(pub)]
			if base, level := llm.SplitThinkingSuffix(pub); f.v8 != "openai-compatibility" && alias == "" && !direct && level != "" && published[base] {
				if to, ok := firstOf(sentTo, pub); ok && to != name {
					why := fmt.Sprintf("%q left out: CLIProxyAPI sends a request for %q to %q, as pluxy does through %q with its thinking suffix", name, name, to, base)
					x.notes = append(x.notes, fmt.Sprintf("config.yaml: %s key %s: models: %s", display(path), id, why))
					x.whyFor[x.item] = append(x.whyFor[x.item], why)
					continue
				}
			}
			if to, ok := firstOf(sentTo, pub); ok && to != name && f.v8 != "openai-compatibility" && public[pub] == nil {
				why := fmt.Sprintf("%s sent as %q: CLIProxyAPI sends a request for %q to %q here", modelEntry(name, alias), to, pub, to)
				x.notes = append(x.notes, fmt.Sprintf("config.yaml: %s key %s: models: %s", display(path), id, why))
				x.whyFor[x.item] = append(x.whyFor[x.item], why)
				name, alias = to, pub
				force, _ = firstOf(forcedBy, pub)
			}
			if kept, seen := public[pub]; seen {
				if slices.ContainsFunc(kept, func(k string) bool { return strings.EqualFold(k, name) }) {
					continue
				}
				if f.v8 != "openai-compatibility" {
					why := fmt.Sprintf("%s left out: CLIProxyAPI serves a repeated name from its first entry (%q) here, and pools models only under openai-compatibility", modelEntry(name, alias), kept[0])
					x.notes = append(x.notes, fmt.Sprintf("config.yaml: %s key %s: models: %s", display(path), id, why))
					x.whyFor[x.item] = append(x.whyFor[x.item], why)
					continue
				}
				if len(kept) == 1 {
					pooled = append(pooled, pub)
				}
			}
			public[pub] = append(public[pub], name)
			entry := map[string]any{"name": name}
			if alias != "" && alias != name {
				entry["alias"] = alias
			}
			if force {
				entry["force_mapping"] = true
			}
			if label != "" {
				entry["display_name"] = label
			}
			if len(entry) == 1 {
				models = append(models, name)
			} else {
				models = append(models, entry)
			}
		}
		var names []string
		for pub := range public {
			names = append(names, pub)
		}
		slices.Sort(names)
		for _, pub := range pooled {
			x.notes = append(x.notes, fmt.Sprintf("config.yaml: %s key %s: models: the alias %q lists %d upstream models, which CLIProxyAPI rotates over as a pool; pluxy brings them as a model pool on the account, taking turns and failing over in the same way",
				display(path), id, pub, len(public[pub])))
			pool := fmt.Sprintf("%s (%d models)", pub, len(public[pub]))
			if !slices.Contains(x.poolsAt[x.item], pool) {
				x.poolsAt[x.item] = append(x.poolsAt[x.item], pool)
			}
		}
		if len(models) > 0 {
			a["models"] = models
		}
		x.served = append(x.served, served{ext: f.extension, account: id, item: x.item, names: names})
	}
	if p, err := scalar(field(g, k, "prefix"), path+".prefix"); err != nil {
		return nil, err
	} else if p = modelPrefix(p); p != "" {
		a["prefix"] = p
	}
	if p, err := scalar(field(g, k, "proxy-url"), path+".proxy-url"); err != nil {
		return nil, err
	} else if p = strings.TrimSpace(p); p != "" {
		if err := proxyurl.Check(display(path)+" key "+id+" proxy-url", p); err != nil {
			return nil, err
		}
		a["proxy_url"] = p
	}
	hv := field(g, k, "headers")
	if f.v8 == "openai-compatibility" {
		hv = g["headers"]
	}
	if h, left, err := headers(hv, path+".headers"); err != nil {
		return nil, err
	} else if len(h) > 0 || len(left) > 0 {
		if err := upheader.Check(display(path)+" key "+id+" headers", h); err != nil {
			return nil, err
		}
		if len(h) > 0 {
			a["headers"] = h
		}
		for _, l := range left {
			x.note(fmt.Sprintf("config.yaml: %s key %s header %s not imported: %s", display(path), id, l.Name, l.Why),
				"header "+l.Name+" not brought ("+l.Why+")")
		}
	}
	if f.v8 != "openai-compatibility" {
		if v := field(g, k, "excluded-models"); v != nil {
			list, err := stringList(v, path+".excluded-models")
			if err != nil {
				return nil, err
			}
			if pats := patterns(list); len(pats) > 0 {
				a["excluded_models"] = pats
			}
		}
	}
	settings := map[string]any{}
	u, err := scalar(field(g, k, "base-url"), path+".base-url")
	if err != nil {
		return nil, err
	}
	if u = strings.TrimSpace(u); u != "" {
		settings["base_url"] = u
	}
	switch f.v8 {
	case "openai-compatibility":
		if maxCompletion > 0 {
			settings["max_tokens_field"] = "max_completion_tokens"
		}
		if maxCompletion > 0 && maxCompletion < modelCount {
			x.note(fmt.Sprintf("config.yaml: %s key %s: use-max-completion-tokens is set on %d of %d models; max_tokens_field: max_completion_tokens now applies to all of the entry's models", display(path), id, maxCompletion, modelCount),
				fmt.Sprintf("use-max-completion-tokens on %d of %d models: it now applies to all of them", maxCompletion, modelCount))
		}
	case "codex":
		if v := field(g, k, "websockets"); value(v) != nil {
			ws, err := boolean_(v, path+".websockets")
			if err != nil {
				return nil, err
			}
			settings["websockets"] = ws
		}
		search, err := boolean_(field(g, k, "alpha-search"), path+".alpha-search")
		if err != nil {
			return nil, err
		}
		if search {
			settings["alpha_search"] = true
		}
		off, err := boolean_(field(g, k, "disable-codex-cloaking"), path+".disable-codex-cloaking")
		if err != nil {
			return nil, err
		}
		if off {
			settings["codex_identity"] = false
		}
		if !x.res.Import.ImageGenerationTool {
			settings["image_generation_tool"] = false
		}
		if !x.res.Import.Images {
			settings["images"] = false
		}
		if x.res.Import.CodexModelLevelCooling {
			settings["model_level_cooling"] = true
		}
	case "claude":
		rebuild, err := boolean_(field(g, k, "rebuild-mid-system-message"), path+".rebuild-mid-system-message")
		if err != nil {
			return nil, err
		}
		if rebuild {
			settings["rebuild_mid_system_message"] = true
		}
		if x.res.Import.ClaudeModelLevelCooling {
			settings["model_level_cooling"] = true
		}
	case "xai":
		if x.res.Import.InjectXSearch {
			settings["inject_x_search"] = true
		}
	case "vertex":
		settings["vertex"] = map[string]any{}
		on, err := boolean_(field(g, k, "interactions"), path+".interactions")
		if err != nil {
			return nil, err
		}
		if on {
			settings["interactions"] = true
		}
	case "interactions":
		settings["interactions"] = true
	}
	if len(settings) > 0 {
		a["settings"] = settings
	}
	return a, nil
}

func modelPrefix(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if strings.Contains(p, "/") {
		return ""
	}
	return p
}

func patterns(list []string) []string {
	var out []string
	for _, p := range list {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (x *translator) oauthModels() error {
	exts, _ := x.out["extensions"].(tree)
	if x.out["extensions"] != nil && exts == nil {
		return errors.New("extensions must be a mapping")
	}
	if exts == nil {
		exts = tree{}
	}
	section := func(pkg string) (tree, error) {
		e, _ := exts[pkg].(tree)
		if exts[pkg] != nil && e == nil {
			return nil, fmt.Errorf("extensions[%q] must be a mapping", pkg)
		}
		if e == nil {
			e = tree{}
			exts[pkg] = e
		}
		return e, nil
	}
	read := func(path string) (tree, []string, error) {
		v, present := get(x.t, path)
		del(x.t, path)
		if v == nil {
			if present {
				x.mark(NotBrought, path, Row{Why: "empty"})
			}
			return nil, nil, nil
		}
		m, ok := v.(tree)
		if !ok {
			return nil, nil, fmt.Errorf("%s must be a mapping of channels", path)
		}
		if len(m) == 0 {
			x.mark(NotBrought, path, Row{Why: "empty"})
		}
		var names []string
		for ch := range m {
			names = append(names, ch)
		}
		slices.Sort(names)
		return m, names, nil
	}

	aliases, names, err := read("oauth.model-alias")
	if err != nil {
		return err
	}
	for _, ch := range names {
		list, ok := aliases[ch].([]any)
		if aliases[ch] != nil && !ok {
			return fmt.Errorf("oauth.model-alias.%s must be a list", ch)
		}
		var rules []any
		var why, repeated []string
		item := "oauth.model-alias." + ch
		for _, v := range list {
			e, ok := v.(tree)
			if !ok {
				return fmt.Errorf("oauth.model-alias.%s entries must be mappings", ch)
			}
			name, err := scalar(e["name"], "oauth.model-alias."+ch+".name")
			if err != nil {
				return err
			}
			alias, err := scalar(e["alias"], "oauth.model-alias."+ch+".alias")
			if err != nil {
				return err
			}
			display, err := scalar(e["display-name"], "oauth.model-alias."+ch+".display-name")
			if err != nil {
				return err
			}
			fork, err := boolean_(e["fork"], "oauth.model-alias."+ch+".fork")
			if err != nil {
				return err
			}
			force, err := boolean_(e["force-mapping"], "oauth.model-alias."+ch+".force-mapping")
			if err != nil {
				return err
			}
			for k, v := range e {
				switch k {
				case "name", "alias", "display-name", "fork", "force-mapping":
				case "openapi":
					if !isZero(v) {
						x.laterKeys = append(x.laterKeys, "oauth.model-alias."+k+" ("+openAPILater+")")
						why = append(why, k+" not brought (not supported yet: "+openAPILater+")")
					}
				default:
					x.unknownKeys = append(x.unknownKeys, "oauth.model-alias."+k)
					why = append(why, k+" not brought ("+statusWhy(unknown)+")")
				}
			}
			name, alias = strings.TrimSpace(name), strings.TrimSpace(alias)
			if name == "" || alias == "" || strings.EqualFold(name, alias) {
				continue
			}
			if i := slices.IndexFunc(rules, func(r any) bool { return strings.EqualFold(r.(map[string]any)["alias"].(string), alias) }); i >= 0 {
				if kept := rules[i].(map[string]any)["name"].(string); !strings.EqualFold(kept, name) {
					repeated = append(repeated, fmt.Sprintf("%q under the alias %q left out: CLIProxyAPI keeps a channel's first entry for an alias (%q)", name, alias, kept))
				}
				continue
			}
			r := map[string]any{"name": name, "alias": alias}
			if fork {
				r["fork"] = true
			}
			if force {
				r["force_mapping"] = true
			}
			if d := strings.TrimSpace(display); d != "" {
				r["display_name"] = d
			}
			rules = append(rules, r)
		}
		if len(rules) == 0 {
			x.mark(NotBrought, item, Row{Why: "no entry maps a name to another, so it asks for nothing"})
			continue
		}
		pkg, ok := channels[strings.ToLower(strings.TrimSpace(ch))]
		if !ok {
			x.notes = append(x.notes, fmt.Sprintf("config.yaml: oauth.model-alias.%s: no pluxy extension serves CLIProxyAPI's %s accounts; ignored", ch, ch))
			x.mark(NotBrought, item, Row{Why: "no pluxy extension serves CLIProxyAPI's " + ch + " accounts"})
			continue
		}
		e, err := section(pkg)
		if err != nil {
			return err
		}
		for _, w := range repeated {
			x.notes = append(x.notes, "config.yaml: "+item+": "+w)
		}
		why = append(why, repeated...)
		why = append(why, alsoAPIKeys)
		have, _ := e["model_alias"].([]any)
		e["model_alias"] = append(have, rules...)
		var names []string
		for _, r := range rules {
			names = append(names, r.(map[string]any)["alias"].(string))
		}
		x.served = append(x.served, served{ext: pkg, item: item, names: names})
		l := Brought
		if len(why) > 0 {
			l = Changed
		}
		x.pending = append(x.pending, Entry{List: l, Item: item, Row: Row{As: pkg + " model_alias (" + plural(len(rules), "1 alias", fmt.Sprintf("%d aliases", len(rules))) + ") for every account", Why: joinWhy(why)}})
	}

	excluded, names, err := read("oauth.excluded-models")
	if err != nil {
		return err
	}
	for _, ch := range names {
		item := "oauth.excluded-models." + ch
		if excluded[ch] == nil {
			x.mark(NotBrought, item, Row{Why: "empty"})
			continue
		}
		list, err := stringList(excluded[ch], "oauth.excluded-models."+ch)
		if err != nil {
			return err
		}
		pats := patterns(list)
		if len(pats) == 0 {
			x.mark(NotBrought, item, Row{Why: "empty"})
			continue
		}
		pkg, ok := channels[strings.ToLower(strings.TrimSpace(ch))]
		if !ok {
			x.notes = append(x.notes, fmt.Sprintf("config.yaml: oauth.excluded-models.%s: no pluxy extension serves CLIProxyAPI's %s accounts; ignored", ch, ch))
			x.mark(NotBrought, item, Row{Why: "no pluxy extension serves CLIProxyAPI's " + ch + " accounts"})
			continue
		}
		x.mark(Changed, item, Row{As: pkg + " excluded_models for every account", Why: alsoAPIKeys})
		e, err := section(pkg)
		if err != nil {
			return err
		}
		have, _ := e["excluded_models"].([]any)
		for _, p := range pats {
			if !slices.Contains(have, any(p)) {
				have = append(have, p)
			}
		}
		e["excluded_models"] = have
	}
	if len(exts) > 0 {
		x.out["extensions"] = exts
	}
	return nil
}

var notIDChar = regexp.MustCompile(`[^A-Za-z0-9._-]`)

const maxAccountID = 128

func accountID(id string, used map[string]bool) string {
	base := AccountID(id)
	id = base
	for i := 2; used[strings.ToLower(id)]; i++ {
		id = suffixedID(base, "-"+strconv.Itoa(i))
	}
	used[strings.ToLower(id)] = true
	return id
}

func suffixedID(base, suffix string) string {
	return AccountID(base[:min(len(base), maxAccountID-len(suffix))]) + suffix
}

func AccountID(s string) string {
	s = notIDChar.ReplaceAllString(s, "-")
	s = strings.TrimLeft(s, "._-")
	if len(s) > maxAccountID {
		s = s[:maxAccountID]
	}
	s = strings.TrimRight(s, ".")
	if s == "" {
		s = "account"
	}
	return s
}

var defaults = map[string]any{
	"server.response-compression.enabled":                     true,
	"server.response-compression.min-bytes":                   1024,
	"management.panel-github-repository":                      "https://github.com/router-for-me/Cli-Proxy-API-Management-Center",
	"routing.session-affinity-subagents":                      true,
	"routing.session-affinity-rebind-on":                      "any",
	"upstream.codex.upstream-request-compression-min-bytes":   1024,
	"upstream.claude.session-date-pin-days":                   7,
	"oauth.providers.aistudio.ws-auth":                        true,
	"oauth.providers.antigravity.antigravity-credits":         true,
	"oauth.providers.antigravity.signature-cache-enabled":     true,
	"multimedia.gpt-image-2-base-model":                       "gpt-5.4-mini",
	"multimedia.video-result-auth-cache-ttl":                  "3h",
	"observability.logs.error-logs-max-files":                 10,
	"observability.usage.redis-usage-queue-retention-seconds": 60,
}

var falseAsks = map[string]bool{
	"routing.session-affinity-subagents": true,
}

type sink func(path string, v any, status int, note string, quiet bool)

const (
	unknown = dead + 1
	partly  = dead + 2
)

func statusWhy(status int) string {
	switch status {
	case dead:
		return "it did nothing in CLIProxyAPI either"
	case unknown:
		return "not a key CLIProxyAPI or pluxy reads"
	}
	return ""
}

func (x *translator) markRule(path string, v any, status int, note string, quiet bool) {
	why := cmp.Or(note, statusWhy(status))
	switch status {
	case supported:
		x.fill(path, v)
		return
	case later:
		why = "not supported yet: " + why
	case partly:
		x.markAll(Changed, path, v, Row{Why: "not brought from its entries: " + why})
		return
	}
	if quiet && status != dead {
		why += "; it is off, empty or at CLIProxyAPI's default here, so nothing is lost"
	}
	x.markAll(NotBrought, path, v, Row{Why: why})
}

func (x *translator) classify(path string, v any, inherited *rule, sink sink) {
	r, ok := lookup(path)
	if !ok && inherited != nil {
		r, ok = *inherited, true
	}
	if ok {
		if m, isMap := v.(tree); isMap && len(m) > 0 && rulesBelow(path) && !switchedOff(m) {
			for _, k := range slices.Sorted(maps.Keys(m)) {
				x.classify(path+"."+k, m[k], &r, sink)
			}
			return
		}
		quiet := asksNothing(path, v)
		sink(path, v, r.status, r.note, quiet)
		if quiet {
			return
		}
		name := display(path)
		switch r.status {
		case later:
			if r.note != "" {
				name += " (" + r.note + ")"
			}
			x.laterKeys = append(x.laterKeys, name)
		case dropped:
			x.droppedKeys = append(x.droppedKeys, name+" ("+r.note+")")
		}
		return
	}
	switch v := v.(type) {
	case tree:
		if path != "" && (len(v) == 0 || switchedOff(v)) {
			sink(path, v, unknown, "", true)
			return
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			p := k
			if path != "" {
				p = path + "." + k
			}
			x.classify(p, v[k], nil, sink)
		}
	case []any:
		var scalars bool
		var part []string
		for _, c := range v {
			if _, isMap := c.(tree); isMap {
				p := path
				if !strings.HasSuffix(p, "[]") {
					p += "[]"
				}
				x.classify(p, c, nil, func(cp string, _ any, st int, note string, quiet bool) {
					if !quiet && st != supported {
						part = append(part, display(strings.TrimPrefix(trail(cp, p), "."))+" ("+cmp.Or(note, statusWhy(st))+")")
					}
				})
			} else if !isZero(c) {
				x.unknownKeys = append(x.unknownKeys, display(path))
				scalars = true
			}
		}
		switch {
		case scalars:
			sink(path, v, unknown, "", false)
		case len(part) > 0:
			sink(path, v, partly, joinWhy(part), false)
		case rulesBelow(path + "[]"):
			sink(path, v, supported, "", len(v) == 0)
		default:
			sink(path, v, unknown, "", true)
		}
	default:
		quiet := asksNothing(path, v)
		sink(path, v, unknown, "", quiet)
		if !quiet {
			x.unknownKeys = append(x.unknownKeys, display(path))
		}
	}
}

func (x *translator) chains() error {
	var order []string
	exts := map[string][]string{}
	items := map[string][]string{}
	addItem := func(name, item string) {
		if !slices.Contains(items[name], item) {
			items[name] = append(items[name], item)
		}
	}
	var spellings []string
	spelled := func(n string) string {
		if i := slices.IndexFunc(spellings, func(s string) bool { return route.SameModel(s, n) }); i >= 0 {
			return spellings[i]
		}
		spellings = append(spellings, n)
		return n
	}
	for _, s := range x.served {
		for _, n := range s.names {
			n = spelled(n)
			if !slices.Contains(exts[n], s.ext) {
				exts[n] = append(exts[n], s.ext)
			}
		}
	}
	for _, s := range x.served {
		for _, n := range s.names {
			n = spelled(n)
			if len(exts[n]) < 2 {
				continue
			}
			if !slices.Contains(order, n) {
				order = append(order, n)
			}
			addItem(n, s.item)
		}
	}
	if len(order) == 0 {
		return nil
	}
	out := map[string][]route.Step{}
	for _, n := range order {
		var st []route.Step
		for _, e := range exts[n] {
			st = append(st, route.Step{Model: n, Provider: e})
		}
		var cut []string
		if len(st) > route.MaxChainSteps {
			for _, s := range st[route.MaxChainSteps:] {
				cut = append(cut, s.String())
			}
			st = st[:route.MaxChainSteps]
		}
		var text []string
		for _, s := range st {
			text = append(text, s.String())
		}
		why := fmt.Sprintf("CLIProxyAPI shared %q among %s in turn; pluxy tries them in this order as the fallback chain routing.chains.%s", n, strings.Join(text, ", "), n)
		if len(cut) > 0 {
			why += fmt.Sprintf(" (a chain has at most %d steps: %s left out)", route.MaxChainSteps, strings.Join(cut, ", "))
		}
		out[n] = st
		for _, it := range items[n] {
			x.whyFor[it] = append(x.whyFor[it], why)
		}
		x.notes = append(x.notes, "config.yaml: "+why)
	}
	if err := route.ValidateChains(out); err != nil {
		if x.importing {
			var at []string
			for _, n := range order {
				at = append(at, items[n]...)
			}
			return fmt.Errorf("%s: the names %s, served by several providers, cannot become fallback chains: %v",
				strings.Join(dedupe(at), ", "), quoteAll(order), err)
		}
		x.notes = append(x.notes, "config.yaml: the fallback chains for names served by several providers are left out: "+err.Error())
		for _, n := range order {
			for _, it := range items[n] {
				x.whyFor[it] = append(x.whyFor[it], "its names served by several providers could not become a chain: "+err.Error())
			}
		}
		return nil
	}
	r, _ := x.out["routing"].(map[string]any)
	if r == nil {
		r = map[string]any{}
		x.out["routing"] = r
	}
	r["chains"] = out
	return nil
}

func joinWhy(why []string) string {
	var out []string
	for _, w := range why {
		if w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return strings.Join(out, "; ")
}

func splitWhy(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "; ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func rulesBelow(path string) bool {
	star := ""
	if rest, ok := strings.CutPrefix(path, "api-keys."); ok {
		if section, tail, _ := strings.Cut(rest, "."); strings.HasSuffix(section, "[]") && tail != "" {
			star = "api-keys.*[]." + tail + "."
		}
	}
	for k := range rules {
		if strings.HasPrefix(k, path+".") || star != "" && strings.HasPrefix(k, star) {
			return true
		}
	}
	return false
}

func switchedOff(m tree) bool {
	for _, k := range []string{"enabled", "enable"} {
		if v, ok := m[k]; ok {
			on, _ := boolean_(v, k)
			return !on
		}
	}
	return false
}

func asksNothing(path string, v any) bool {
	switch v := v.(type) {
	case tree:
		if switchedOff(v) {
			return true
		}
		for k, c := range v {
			if !asksNothing(path+"."+k, c) {
				return false
			}
		}
		return true
	case []any:
		return len(v) == 0
	}
	if value(v) == false && falseAsks[path] {
		return false
	}
	if d, ok := defaults[path]; ok && d == value(v) {
		return true
	}
	return isZero(v)
}

func lookup(path string) (rule, bool) {
	if r, ok := rules[path]; ok {
		return r, true
	}
	if rest, ok := strings.CutPrefix(path, "api-keys."); ok {
		section, tail, _ := strings.Cut(rest, ".")
		if strings.HasSuffix(section, "[]") && tail != "" {
			if r, ok := rules["api-keys.*[]."+tail]; ok {
				return r, true
			}
		}
	}
	return rule{}, false
}

func display(path string) string { return strings.ReplaceAll(path, "[]", "") }

func quoteAll(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	return strings.Join(q, ", ")
}

func unsuffixed(name string) string {
	if i := strings.LastIndexByte(name, '('); i >= 0 && strings.HasSuffix(name, ")") {
		return strings.TrimSpace(name[:i])
	}
	return name
}

func firstOf[V any](byName map[string]V, name string) (V, bool) {
	if v, ok := byName[strings.ToLower(name)]; ok {
		return v, true
	}
	v, ok := byName[strings.ToLower(unsuffixed(name))]
	return v, ok
}

func modelEntry(name, alias string) string {
	if alias == "" {
		return strconv.Quote(name)
	}
	return fmt.Sprintf("%q under the name %q", name, alias)
}

func isZero(v any) bool {
	switch v := value(v).(type) {
	case nil:
		return true
	case bool:
		return !v
	case int:
		return v == 0
	case float64:
		return v == 0
	case string:
		s := strings.TrimSpace(v)
		return s == "" || s == "0"
	case []any:
		return len(v) == 0
	case tree:
		for _, c := range v {
			if !isZero(c) {
				return false
			}
		}
		return true
	}
	return false
}

func dedupe(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}

func get(t tree, path string) (any, bool) {
	var cur any = t
	for _, k := range strings.Split(path, ".") {
		m, ok := cur.(tree)
		if !ok {
			return nil, false
		}
		if cur, ok = m[k]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func set(t tree, path string, v any) {
	parts := strings.Split(path, ".")
	for _, k := range parts[:len(parts)-1] {
		m, ok := t[k].(tree)
		if !ok {
			m = tree{}
			t[k] = m
		}
		t = m
	}
	t[parts[len(parts)-1]] = v
}

func del(t tree, path string) {
	parts := strings.Split(path, ".")
	if len(parts) == 1 {
		delete(t, path)
		return
	}
	m, ok := t[parts[0]].(tree)
	if !ok {
		return
	}
	del(m, strings.Join(parts[1:], "."))
	if len(m) == 0 {
		delete(t, parts[0])
	}
}

func merge(cur, old any) any {
	c, ok1 := cur.(tree)
	o, ok2 := old.(tree)
	if !ok1 || !ok2 {
		return cur
	}
	for k, v := range o {
		if have, ok := c[k]; ok {
			c[k] = merge(have, v)
		} else {
			c[k] = v
		}
	}
	return c
}

func str(t tree, path string) (string, error) {
	v, _ := get(t, path)
	return scalar(v, path)
}

func integer(t tree, path string) (int, error) {
	v, ok := get(t, path)
	if !ok || v == nil {
		return 0, nil
	}
	if n, ok := wholeNumber(v); ok {
		return n, nil
	}
	return 0, fmt.Errorf("%s must be a whole number", path)
}

func wholeNumber(v any) (int, bool) {
	switch v := value(v).(type) {
	case int:
		return v, true
	case float64:
		if v >= math.MinInt && v < math.MaxInt {
			return int(v), true
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	return 0, false
}

func milliseconds(t tree, path string) (int64, error) {
	n, err := integer(t, path)
	if err != nil {
		return 0, err
	}
	if n > math.MaxInt64/1000 || n < math.MinInt64/1000 {
		return 0, fmt.Errorf("%s is too large: at most %d seconds", path, math.MaxInt64/1000)
	}
	return int64(n) * 1000, nil
}

func stringList(v any, path string) ([]string, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list", path)
	}
	out := []string{}
	for _, e := range list {
		s, err := scalar(e, path)
		if err != nil {
			return nil, err
		}
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// a scalar is its text as written, whatever YAML reads it as (api-key: 0123 is "0123", true is
// "true")
func scalar(v any, path string) (string, error) {
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case literal:
		return v.text, nil
	}
	return "", fmt.Errorf("%s must be text", path)
}

func headers(v any, path string) (map[string]string, []upheader.Left, error) {
	if v == nil {
		return nil, nil, nil
	}
	m, ok := v.(tree)
	if !ok {
		return nil, nil, fmt.Errorf("%s must be a mapping", path)
	}
	text := map[string]string{}
	for k, val := range m {
		s, err := scalar(val, path+"."+k)
		if err != nil {
			return nil, nil, err
		}
		text[k] = s
	}
	h, left, err := upheader.Import(text)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return h, left, nil
}

func HeaderText(n *yaml.Node) (text string, ok bool) {
	var d node
	if n.Decode(&d) != nil {
		return "", false
	}
	s, err := scalar(d.v, "")
	return upheader.ImportValue(s), err == nil
}

// As gopkg.in/yaml.v3 reads a setting it decodes into a true-or-false field, the YAML 1.1 words
// y, yes, on, n, no and off (in lower, title or upper case) are true or false too.
func boolean_(v any, path string) (bool, error) {
	switch v := value(v).(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	case string:
		switch v {
		case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
			return true, nil
		case "n", "N", "no", "No", "NO", "off", "Off", "OFF":
			return false, nil
		}
	}
	return false, fmt.Errorf("%s must be true or false", path)
}

func flag(t tree, path string) (bool, error) {
	v, _ := get(t, path)
	return boolean_(v, path)
}

var ExampleClientKeys = []string{"your-api-key-1", "your-api-key-2", "your-api-key-3"}

func (x *translator) keyless(path string) {
	x.laterKeys = append(x.laterKeys, display(path)+" keys without an api-key (an upstream that needs no key)")
}
