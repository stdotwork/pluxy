package packages

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/host"
)

const (
	SourceRegistry = "registry"
	SourceURL      = "url"
	SourceGitHub   = "github"
	SourceGit      = "git"
	SourceFolder   = "folder"
	SourceFile     = "file"
)

type Source struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Registry string `json:"registry,omitempty"`
	URL      string `json:"url,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Path     string `json:"path,omitempty"`
}

var (
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	refPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+@-]{0,199}$`)
)

func validRef(ref string) bool {
	return refPattern.MatchString(ref) && !strings.Contains(ref, "..") && !strings.Contains(ref, "@{")
}

func (s Source) Check() error {
	if s.ID != "" && !host.ValidID(s.ID) {
		return fmt.Errorf("source id %q is not a package ID of the form publisher/name", s.ID)
	}
	want := map[string][]string{
		SourceRegistry: {"id", "registry"},
		SourceURL:      {"id", "url"},
		SourceGitHub:   {"id", "repo", "tag"},
		SourceGit:      {"id", "url", "ref"},
		SourceFolder:   {"id", "path"},
	}[s.Kind]
	if want == nil {
		if s.Kind == SourceFile {
			return fmt.Errorf("a package file is sent as the body of POST /packages/upload, not as a source")
		}
		return fmt.Errorf("source kind %q is not one of registry, url, github, git or folder", s.Kind)
	}
	for name, v := range map[string]string{"registry": s.Registry, "url": s.URL, "repo": s.Repo, "tag": s.Tag, "ref": s.Ref, "path": s.Path, "commit": s.Commit} {
		if v != "" && !slices.Contains(want, name) {
			return fmt.Errorf("a %s source takes no %s", s.Kind, name)
		}
	}
	switch s.Kind {
	case SourceRegistry:
		if s.ID == "" {
			return fmt.Errorf("a registry source needs the package's id")
		}
	case SourceURL:
		if s.ID == "" {
			return fmt.Errorf("a url source needs the package's id")
		}
		if err := CheckLocation(s.URL); err != nil {
			return err
		}
	case SourceGitHub:
		if !repoPattern.MatchString(s.Repo) {
			return fmt.Errorf("repo %q is not a GitHub repository of the form owner/name", s.Repo)
		}
		if s.Tag != "" && !validRef(s.Tag) {
			return fmt.Errorf("tag %q is not a release tag", s.Tag)
		}
	case SourceGit:
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme == "" {
			return fmt.Errorf("git URL %q is not a URL", RedactURL(s.URL))
		}
		if s.Ref != "" && !validRef(s.Ref) {
			return fmt.Errorf("ref %q is not a branch or tag name", s.Ref)
		}
	case SourceFolder:
		if !filepath.IsAbs(s.Path) {
			return fmt.Errorf("folder \"%s\" must be an absolute path on core's machine", s.Path)
		}
	}
	return nil
}

func (s Source) Local() bool {
	switch s.Kind {
	case SourceFolder, SourceGit:
		return true
	case SourceURL:
		return !isHTTPS(s.URL)
	}
	return false
}

func (s Source) Same(o Source) bool {
	if s.Kind != o.Kind {
		return false
	}
	switch s.Kind {
	case SourceRegistry:
		return s.Registry == o.Registry
	case SourceURL, SourceGit:
		return s.URL == o.URL
	case SourceGitHub:
		return strings.EqualFold(s.Repo, o.Repo)
	case SourceFolder:
		return filepath.Clean(s.Path) == filepath.Clean(o.Path)
	}
	return true
}

func (s Source) Redacted() Source {
	if s.URL != "" {
		s.URL = redactAnyURL(s.URL)
	}
	return s
}

func redactAnyURL(loc string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Scheme == "" {
		return RedactURL(loc)
	}
	if strings.EqualFold(u.Scheme, "file") {
		return loc
	}
	u.User, u.Fragment = nil, ""
	if u.RawQuery != "" {
		u.RawQuery = "redacted"
	}
	return u.String()
}

func (s Source) String() string {
	r := s.Redacted()
	switch s.Kind {
	case SourceRegistry:
		if s.Registry == "" {
			return "the configured registries"
		}
		return "registry " + s.Registry
	case SourceURL:
		return "registry " + r.URL
	case SourceGitHub:
		if s.Tag != "" {
			return "github:" + s.Repo + "@" + s.Tag
		}
		return "github:" + s.Repo
	case SourceGit:
		if s.Ref != "" {
			return "git+" + r.URL + "#" + s.Ref
		}
		return "git+" + r.URL
	case SourceFolder:
		return "folder " + s.Path
	case SourceFile:
		return "an uploaded package file"
	}
	return s.Kind
}

func (in Installed) From() Source {
	if in.Source.Kind != "" {
		return in.Source
	}
	return Source{Kind: SourceRegistry, ID: in.ID, Registry: in.Registry}
}
