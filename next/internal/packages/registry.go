package packages

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/host"
)

const (
	IndexVersion    = 1
	oldIndexVersion = 0
)

const (
	maxIndex         = 8 << 20
	maxUnpacked      = 512 << 20
	maxEntries       = 10000
	tarEntryOverhead = 4 << 10
	maxArchiveSize   = maxUnpacked
)

var (
	ErrNotFound = errors.New("not found")
	ErrRefused  = errors.New("refused")
	ErrFetch    = errors.New("fetch failed")
	ErrConflict = errors.New("conflict")
	ErrChanged  = errors.New("changed")
)

type Registry struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Bundled bool   `json:"-"`
}

type Index struct {
	RegistryVersion int                `json:"registry_version"`
	KeyID           string             `json:"key_id,omitempty"`
	Revoked         []Revocation       `json:"revoked,omitempty"`
	Packages        map[string]Package `json:"packages"`

	trust Trust
	base  string
}

type Package struct {
	Title       string    `json:"title,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	Kinds       []string  `json:"kinds,omitempty"`
	Tier        string    `json:"tier,omitempty"`
	Suggest     []string  `json:"suggest,omitempty"`
	Slots       []string  `json:"slots,omitempty"`
	Permissions []string  `json:"permissions,omitempty"`
	ReadsPrompt bool      `json:"reads_prompt,omitempty"`
	Categories  []string  `json:"categories,omitempty"`
	Releases    []Release `json:"releases"`
}

type Revocation struct {
	ID       string   `json:"id"`
	Versions []string `json:"versions"`
	Reason   string   `json:"reason"`
}

const AllVersions = "*"

func (r Revocation) covers(id, version string) bool {
	return r.ID == id && (slices.Contains(r.Versions, AllVersions) || slices.Contains(r.Versions, version))
}

const SuggestSetup = "setup"

var SetupPickOrder = []string{
	"pluxy/codex",
	"pluxy/claude",
	"pluxy/openai-compatible",
	"pluxy/gemini",
	"pluxy/xai",
	"pluxy/antigravity",
	"pluxy/kimi",
	"pluxy/secret-guard",
	"pluxy/claude-code",
	"pluxy/codex-setup",
	"pluxy/opencode",
	"pluxy/pi-setup",
	"pluxy/omp-setup",
	"pluxy/claude-desktop",
	"pluxy/grok-setup",
	"pluxy/hermes-setup",
	"pluxy/gemini-setup",
	"pluxy/aider-setup",
	"pluxy/crush-setup",
	"pluxy/kilo-setup",
	"pluxy/cache-keeper",
}

var RedZone = []string{"cloaking", "filter-rewrite"}

func (p Package) Suggests(place string) bool {
	if place == SuggestSetup {
		return slices.Contains(p.Suggest, SuggestSetup) || p.Tier == TierPick
	}
	return slices.Contains(p.Slots, place)
}

func (p Package) claimsVerified() bool {
	return (p.Tier == TierVerified || p.Tier == TierPick) && !slices.ContainsFunc(p.Categories, func(c string) bool { return slices.Contains(RedZone, c) })
}

const (
	KindProvider = host.KindProvider
	KindClient   = host.KindClient
	KindTheme    = host.KindTheme
	KindRules    = host.KindRules
)

const AnyPlatform = "any"

var dataKinds = []string{KindTheme, KindRules, host.KindPiece}

func (p Package) kinds() []string {
	if len(p.Kinds) > 0 {
		return slices.Clone(p.Kinds)
	}
	if p.Kind != "" {
		return []string{p.Kind}
	}
	return nil
}

func (p Package) dataOnly() bool {
	return len(p.Kinds) > 0 && !slices.ContainsFunc(p.Kinds, func(k string) bool { return !slices.Contains(dataKinds, k) })
}

func (p Package) clientOnly() bool {
	kinds := p.kinds()
	return len(kinds) == 1 && kinds[0] == KindClient
}

const (
	TierPick       = "pick"
	TierVerified   = "verified"
	TierBundled    = "bundled"
	TierUnverified = "unverified"
)

const (
	maxTitle   = 80
	maxSummary = 300
)

var (
	wordPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	kindPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	slotPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}(\.[a-z][a-z0-9-]{0,31})?$`)
)

func describedText(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

type Release struct {
	Version   string              `json:"version"`
	Protocol  []int               `json:"protocol"`
	Requires  *Requires           `json:"requires,omitempty"`
	Artifacts map[string]Artifact `json:"artifacts"`
}

type Requires struct {
	Core string `json:"core,omitempty"`
}

func (r Release) NeedsCore() string {
	if r.Requires == nil {
		return ""
	}
	return r.Requires.Core
}

type Artifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

var (
	sha256Pattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	keyIDPattern      = regexp.MustCompile(`^[0-9A-F]{16}$`)
	permissionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}(\.[a-z][a-z0-9_]{0,31}){0,3}$`)
)

func (ix *Index) validate() error {
	if ix.RegistryVersion != IndexVersion && ix.RegistryVersion != oldIndexVersion {
		return fmt.Errorf("registry_version %d is not supported (this core reads %d and %d)", ix.RegistryVersion, oldIndexVersion, IndexVersion)
	}
	if ix.RegistryVersion == oldIndexVersion && (ix.KeyID != "" || len(ix.Revoked) > 0) {
		return fmt.Errorf("key_id and revoked need registry_version %d", IndexVersion)
	}
	if ix.KeyID != "" && !keyIDPattern.MatchString(ix.KeyID) {
		return fmt.Errorf("key_id %q is not 16 upper-case hex digits", ix.KeyID)
	}
	for _, r := range ix.Revoked {
		if !host.ValidID(r.ID) || len(r.Versions) == 0 || !describedText(r.Reason, maxSummary) || r.Reason == "" {
			return fmt.Errorf("revoked entry for %q needs a package ID, versions and a one-line reason", r.ID)
		}
		for _, v := range r.Versions {
			if v != AllVersions && !host.ValidVersion(v) {
				return fmt.Errorf("revoked entry for %s: %q is not a version or %q", r.ID, v, AllVersions)
			}
		}
	}
	for id, p := range ix.Packages {
		if !host.ValidID(id) {
			return fmt.Errorf("package ID %q is not of the form publisher/name", id)
		}
		if !describedText(p.Title, maxTitle) || !describedText(p.Summary, maxSummary) {
			return fmt.Errorf("package %s: title and summary must be one line of at most %d and %d characters", id, maxTitle, maxSummary)
		}
		if p.Kind != "" && !kindPattern.MatchString(p.Kind) {
			return fmt.Errorf("package %s: kind %q is not a lower-case identifier (a letter, then up to 31 of a-z, 0-9, - and _)", id, p.Kind)
		}
		if p.Tier != "" && !wordPattern.MatchString(p.Tier) {
			return fmt.Errorf("package %s: tier %q is not a lower-case word", id, p.Tier)
		}
		for _, k := range p.Kinds {
			if !kindPattern.MatchString(k) {
				return fmt.Errorf("package %s: kinds holds %q, which is not a lower-case identifier (a letter, then up to 31 of a-z, 0-9, - and _)", id, k)
			}
		}
		for name, words := range map[string][]string{"suggest": p.Suggest, "categories": p.Categories} {
			for _, k := range words {
				if !wordPattern.MatchString(k) {
					return fmt.Errorf("package %s: %s holds %q, which is not a lower-case word", id, name, k)
				}
			}
		}
		for _, k := range p.Slots {
			if !slotPattern.MatchString(k) {
				return fmt.Errorf("package %s: slots holds %q, which is not a slot name such as home.card", id, k)
			}
		}
		for _, perm := range p.Permissions {
			if !permissionPattern.MatchString(perm) {
				return fmt.Errorf("package %s: permissions holds %q, which is not a permission name", id, perm)
			}
		}
		if ix.RegistryVersion == oldIndexVersion && (len(p.Suggest) > 0 || len(p.Slots) > 0 || len(p.Permissions) > 0 || len(p.Categories) > 0) {
			return fmt.Errorf("package %s: suggest, slots, permissions and categories need registry_version %d", id, IndexVersion)
		}
		seen := map[string]bool{}
		for _, r := range p.Releases {
			if !host.ValidVersion(r.Version) || seen[r.Version] {
				return fmt.Errorf("package %s: release version %q is not valid or is listed twice", id, r.Version)
			}
			seen[r.Version] = true
			if need := r.NeedsCore(); need != "" && !host.ValidCoreVersion(need) {
				return fmt.Errorf("package %s %s: requires.core %q is not a version of the form 1.2.3", id, r.Version, need)
			}
			for plat, a := range r.Artifacts {
				if !sha256Pattern.MatchString(a.SHA256) {
					return fmt.Errorf("package %s %s for %s: sha256 must be 64 lower-case hex digits", id, r.Version, plat)
				}
				if a.Size <= 0 || a.Size > maxArchiveSize {
					return fmt.Errorf("package %s %s for %s: size must be between 1 and %d bytes", id, r.Version, plat, maxArchiveSize)
				}
				if a.URL == "" {
					return fmt.Errorf("package %s %s for %s: url is required", id, r.Version, plat)
				}
			}
		}
	}
	return nil
}

func (ix *Index) Revocation(id, version string) (string, bool) {
	for _, r := range ix.Revoked {
		if r.covers(id, version) {
			return r.Reason, true
		}
	}
	return "", false
}

func artifactFor(r Release, platform string) (Artifact, string, bool) {
	if a, ok := r.Artifacts[platform]; ok {
		return a, platform, true
	}
	a, ok := r.Artifacts[AnyPlatform]
	return a, AnyPlatform, ok
}

var knownKinds = []string{KindClient, host.KindProvider, host.KindTheme, host.KindRules, host.KindHook, host.KindStrategy, host.KindVirtualModel,
	host.KindListener, host.KindCommand, host.KindPiece, host.KindQuotaReader}

func (p Package) noProgramRefusal(id, version string) string {
	kinds := p.kinds()
	var unknown, programs []string
	for _, k := range kinds {
		switch {
		case !slices.Contains(knownKinds, k):
			unknown = append(unknown, k)
		case k != KindClient && !slices.Contains(dataKinds, k):
			programs = append(programs, k)
		}
	}
	switch {
	case len(unknown) > 0:
		return fmt.Sprintf("%s %s adds %s, which this version of pluxy does not know, so it may need a newer pluxy", id, version, strings.Join(unknown, ", "))
	case len(programs) > 0:
		return fmt.Sprintf("%s %s adds %s, which needs a program, but this release lists no protocol for one", id, version, strings.Join(programs, ", "))
	case slices.Contains(kinds, KindClient):
		return fmt.Sprintf("%s %s adds %s with other kinds: core installs a %s package only when %s is its only kind", id, version, strings.Join(kinds, ", "), KindClient, KindClient)
	}
	return "app-only package: install it in the desktop app (release has no provider protocol)"
}

func (ix *Index) whyNot(id string, p Package, r Release, protocols []int, platform, core string) string {
	if reason, ok := ix.Revocation(id, r.Version); ok {
		return fmt.Sprintf("%s %s is revoked: %s", id, r.Version, reason)
	}
	if need := r.NeedsCore(); !host.CoreSatisfies(core, need) {
		return fmt.Sprintf("%s %s needs core %s or later; this core is %s", id, r.Version, need, core)
	}
	switch {
	case len(r.Protocol) == 0 && !p.dataOnly() && !p.clientOnly():
		return p.noProgramRefusal(id, r.Version)
	case len(r.Protocol) > 0 && !slices.ContainsFunc(r.Protocol, func(v int) bool { return slices.Contains(protocols, v) }):
		return fmt.Sprintf("%s %s speaks protocol %v; this core speaks %v", id, r.Version, r.Protocol, protocols)
	}
	if p.clientOnly() {
		if _, ok := r.Artifacts[platform]; ok {
			return ""
		}
		if _, ok := r.Artifacts[AnyPlatform]; ok {
			return fmt.Sprintf(`app-only package: install it in the desktop app, in its "On this computer" add-ons (%s %s has no archive for %s, which core needs to run it)`, id, r.Version, platform)
		}
		return fmt.Sprintf("%s %s has no archive for %s", id, r.Version, platform)
	}
	if _, _, ok := artifactFor(r, platform); !ok {
		return fmt.Sprintf("%s %s has no archive for %s", id, r.Version, platform)
	}
	return ""
}

func (ix *Index) fits(id string, p Package, r Release, protocols []int, platform, core string) error {
	if why := ix.whyNot(id, p, r, protocols, platform, core); why != "" {
		return fmt.Errorf("%w: %s", ErrRefused, why)
	}
	return nil
}

func (in *Installer) WhyNot(ix *Index, id string, r Release) string {
	if why := ix.whyNot(id, ix.Packages[id], r, in.Protocols, Platform, in.CoreVersion); why != "" {
		return why
	}
	art, _, _ := artifactFor(r, Platform)
	if _, err := resolve(ix.Base(), art.URL); err != nil {
		return fmt.Sprintf("%s %s has an archive core would not download: %s", id, r.Version, strings.TrimPrefix(err.Error(), ErrRefused.Error()+": "))
	}
	return ""
}

func (ix *Index) pick(id, version string, protocols []int, platform, core string) (Release, Artifact, string, error) {
	p, ok := ix.Packages[id]
	if !ok {
		return Release{}, Artifact{}, "", fmt.Errorf("%w: no package %s", ErrNotFound, id)
	}
	if version != "" {
		i := slices.IndexFunc(p.Releases, func(r Release) bool { return r.Version == version })
		if i < 0 {
			return Release{}, Artifact{}, "", fmt.Errorf("%w: no release %s of %s", ErrNotFound, version, id)
		}
		r := p.Releases[i]
		if err := ix.fits(id, p, r, protocols, platform, core); err != nil {
			return Release{}, Artifact{}, "", err
		}
		a, key, _ := artifactFor(r, platform)
		return r, a, key, nil
	}
	var first error
	for _, r := range p.Releases {
		err := ix.fits(id, p, r, protocols, platform, core)
		if err == nil {
			a, key, _ := artifactFor(r, platform)
			return r, a, key, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = fmt.Errorf("%w: %s lists no releases", ErrNotFound, id)
	}
	return Release{}, Artifact{}, "", fmt.Errorf("no release of %s runs here: %w", id, first)
}

func RedactURL(loc string) string {
	if !isHTTPS(loc) {
		return loc
	}
	u, err := url.Parse(loc)
	if err != nil {
		return "(an https:// URL that does not parse)"
	}
	u.User, u.Fragment = nil, ""
	if u.RawQuery != "" {
		u.RawQuery = "redacted"
	}
	return u.String()
}

func isHTTPS(loc string) bool { return strings.HasPrefix(strings.ToLower(loc), "https://") }

func CheckLocation(loc string) error {
	if isHTTPS(loc) {
		u, err := url.Parse(loc)
		if err != nil || u.Host == "" {
			return fmt.Errorf("registry URL %q is not a valid https:// URL", RedactURL(loc))
		}
		return nil
	}
	if u, err := url.Parse(loc); err == nil && u.Scheme != "" && len(u.Scheme) > 1 {
		return fmt.Errorf("registry %s://…: only https:// URLs and local paths are allowed", u.Scheme)
	}
	if !filepath.IsAbs(loc) {
		return fmt.Errorf("registry path \"%s\" must be absolute", loc)
	}
	return nil
}

func resolve(index, ref string) (string, error) {
	u, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("%w: archive url is not valid", ErrRefused)
	}
	if u.Scheme != "" {
		if !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
			return "", fmt.Errorf("%w: archive url %s://…: only https:// URLs or paths relative to the index are allowed", ErrRefused, u.Scheme)
		}
		return u.String(), nil
	}
	if isHTTPS(index) {
		base, err := url.Parse(index)
		if err != nil {
			return "", fmt.Errorf("%w: registry URL %s is not valid", ErrRefused, RedactURL(index))
		}
		out := base.ResolveReference(u)
		if !strings.EqualFold(out.Scheme, "https") {
			return "", fmt.Errorf("%w: archive url %s does not resolve to an https:// URL", ErrRefused, RedactURL(out.String()))
		}
		return out.String(), nil
	}
	if u.Host != "" || u.RawQuery != "" || u.Fragment != "" || !filepath.IsLocal(filepath.FromSlash(u.Path)) || strings.Contains(u.Path, `\`) {
		return "", fmt.Errorf("%w: archive url %q must be a path inside the local registry's folder", ErrRefused, u.Path)
	}
	return filepath.Join(filepath.Dir(index), filepath.FromSlash(u.Path)), nil
}

func DefaultClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = http.ProxyFromEnvironment
	t.DialContext = (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 30 * time.Second
	return &http.Client{Transport: t, CheckRedirect: httpsRedirectsOnly}
}

func httpsRedirectsOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing a redirect to %s: only https:// is allowed", RedactURL("https://"+req.URL.Host+req.URL.Path))
	}
	return nil
}

type Verifier struct {
	Keys          []PublicKey
	BundledDigest string
	Times         *SignedTimes
}

type Trust struct {
	Signer   string
	Official bool
	KeyID    string
	Bundled  bool
	Digest   string
}

func (ix *Index) Trust() Trust { return ix.trust }

func (ix *Index) Verified() bool { return ix.trust.Signer != "" }

func (ix *Index) ReadsPrompt(p Package) bool {
	return p.ReadsPrompt || (ix.RegistryVersion < IndexVersion && slices.Contains(p.kinds(), host.KindVirtualModel))
}

func (ix *Index) TierOf(id string) (tier, signer string) {
	if p, ok := ix.Packages[id]; ok && ix.trust.Signer != "" && p.claimsVerified() {
		return TierVerified, ix.trust.Signer
	}
	if ix.trust.Bundled {
		return TierBundled, ""
	}
	return TierUnverified, ""
}

func signatureLocation(loc string) (string, error) {
	if !isHTTPS(loc) {
		return loc + SignatureSuffix, nil
	}
	u, err := url.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("registry URL %s is not valid", RedactURL(loc))
	}
	u.Path += SignatureSuffix
	if u.RawPath != "" {
		u.RawPath += SignatureSuffix
	}
	return u.String(), nil
}

func ReadIndex(ctx context.Context, client *http.Client, r Registry, v Verifier) (*Index, error) {
	if client == nil {
		client = DefaultClient()
	}
	if err := CheckLocation(r.URL); err != nil {
		return nil, fmt.Errorf("registry %s: %w: %v", r.Name, ErrRefused, err)
	}
	var buf bytes.Buffer
	got, err := fetchTo(ctx, client, r.URL, limits{whole: IndexTimeout, max: maxIndex}, &buf)
	if err != nil {
		return nil, fmt.Errorf("registry %s: %w", r.Name, err)
	}
	var ix Index
	if err := json.Unmarshal(buf.Bytes(), &ix); err != nil {
		return nil, fmt.Errorf("registry %s: %w: the index is not valid JSON: %v", r.Name, ErrRefused, err)
	}
	if err := ix.validate(); err != nil {
		return nil, fmt.Errorf("registry %s: %w: %v", r.Name, ErrRefused, err)
	}
	ix.trust = Trust{Digest: got.sha256, Bundled: r.Bundled && v.BundledDigest != "" && got.sha256 == v.BundledDigest}
	ix.base = cmp.Or(got.url, r.URL)
	if err := ix.checkSignature(ctx, client, r, v, buf.Bytes()); err != nil {
		return nil, fmt.Errorf("registry %s: %w", r.Name, err)
	}
	return &ix, nil
}

func (ix *Index) Base() string { return ix.base }

func signedTimeKey(loc string) string {
	sum := sha256.Sum256([]byte(loc))
	return hex.EncodeToString(sum[:])
}

func (ix *Index) checkSignature(ctx context.Context, client *http.Client, r Registry, v Verifier, body []byte) error {
	times := v.Times
	if ix.trust.Bundled {
		times = nil
	}
	if ix.KeyID == "" {
		return ix.notSignedAsBefore(times, r, v)
	}
	loc, err := signatureLocation(ix.base)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	var sigBuf bytes.Buffer
	_, err = fetchTo(ctx, client, loc, limits{whole: IndexTimeout, max: maxSignature}, &sigBuf)
	switch {
	case errors.Is(err, errMissing):
		return fmt.Errorf("%w: the index names the key %s that signed it, but has no %s beside it", ErrRefused, ix.KeyID, SignatureSuffix)
	case err != nil:
		return fmt.Errorf("reading the index's signature: %w", err)
	}
	sig, err := parseSignature(sigBuf.Bytes())
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrRefused, SignatureSuffix, err)
	}
	if ix.KeyID != sig.keyID() {
		return fmt.Errorf("%w: the index names the key %s, but its signature is by the key %s", ErrRefused, ix.KeyID, sig.keyID())
	}
	ix.trust.KeyID = sig.keyID()
	i := slices.IndexFunc(v.Keys, func(k PublicKey) bool { return k.id == sig.id })
	if i < 0 {
		return ix.notSignedAsBefore(times, r, v)
	}
	if err := sig.verify(v.Keys[i], body); err != nil {
		return fmt.Errorf("%w: %w: it was changed after the key %s (%s) signed it, or the signature is damaged", ErrRefused, err, v.Keys[i].Name, sig.keyID())
	}
	if times != nil {
		signedAt, ok := sig.timestamp()
		if !ok {
			return fmt.Errorf("%w: the signature has no signing time in its trusted comment", ErrRefused)
		}
		if err := times.check(signedTimeKey(r.URL), SignedAt{Time: signedAt, KeyID: sig.keyID()}, v.Keys); err != nil {
			return err
		}
	}
	ix.trust.Signer, ix.trust.Official = v.Keys[i].Name, v.Keys[i].Official
	return nil
}

func (ix *Index) notSignedAsBefore(times *SignedTimes, r Registry, v Verifier) error {
	if times == nil {
		return nil
	}
	last, by, ok := times.pinned(signedTimeKey(r.URL), v.Keys)
	if !ok {
		return nil
	}
	return fmt.Errorf("%w: core read this registry's index signed by the key %s (%s) at %s, and this copy is not signed by a key core trusts; "+
		"such a copy can hide packages revoked since, so core refuses it. If the registry stopped signing on purpose, remove the key (pluxy ext keys remove %s)",
		ErrRefused, by.Name, by.ID(), formatUnix(last.Time), by.Name)
}
