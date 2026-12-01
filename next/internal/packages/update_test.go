package packages

import (
	"testing"
)

func TestUpdateIsTheFirstReleaseListedBeforeTheInstalledOneThatRunsHere(t *testing.T) {
	needsProtocol9 := testRelease("3.0.0", "")
	needsProtocol9.Protocol = []int{9}
	ix := &Index{RegistryVersion: 1,
		Revoked: []Revocation{{ID: "acme/x", Versions: []string{"2.1.0"}, Reason: "broken"}},
		Packages: map[string]Package{
			"acme/x": {Releases: []Release{needsProtocol9, testRelease("2.1.0", ""), testRelease("2.0.0", ""), testRelease("1.5.0", "9.0.0"), testRelease("1.0.0", ""), testRelease("0.9.0", "")}},
			"acme/y": {Releases: []Release{testRelease("1.0.0", ""), testRelease("2.0.0", "")}},
			"acme/w": {Releases: []Release{testRelease("1.0.0", ""), testRelease("2.5.0", ""), testRelease("2.0.0", "")}},
			"acme/r": {Releases: []Release{testRelease("2.0.0", ""), testRelease("2.0.0-rc.2", ""), testRelease("2.0.0-rc.10", ""), testRelease("2.0.0-rc.1", "")}},
			"acme/n": {Releases: []Release{testRelease("build-9", ""), testRelease("2.0.0", ""), testRelease("build-8", "")}},
		}}
	for _, c := range []struct {
		id, installed, want string
	}{
		{"acme/x", "1.0.0", "2.0.0"},
		{"acme/x", "0.9.0", "2.0.0"},
		{"acme/x", "2.0.0", ""},
		{"acme/x", "3.0.0", ""},
		{"acme/x", "1.2.0", ""},
		{"acme/y", "1.0.0", ""},
		{"acme/y", "2.0.0", ""},
		{"acme/w", "2.0.0", "2.5.0"},
		{"acme/w", "2.5.0", ""},
		{"acme/r", "2.0.0-rc.1", "2.0.0"},
		{"acme/r", "2.0.0-rc.10", "2.0.0"},
		{"acme/r", "2.0.0-rc.2", "2.0.0"},
		{"acme/n", "build-8", ""},
		{"acme/n", "2.0.0", ""},
		{"acme/z", "1.0.0", ""},
	} {
		got, ok := ix.Newer(c.id, c.installed, []int{0}, "linux/amd64", "1.0.0")
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s at %s: offered %q (%v), want %q", c.id, c.installed, got, ok, c.want)
		}
	}
}

func TestOnlyIndexSourcesAreCheckedAndGitHubAtItsLatestRelease(t *testing.T) {
	for kind, want := range map[string]bool{SourceRegistry: true, SourceURL: true, SourceGitHub: true, SourceGit: false, SourceFolder: false, SourceFile: false} {
		if got := (Source{Kind: kind}).Updates(); got != want {
			t.Errorf("%s source checked for updates: %v, want %v", kind, got, want)
		}
	}
	if got := (Source{Kind: SourceGitHub, Repo: "acme/x", Tag: "v1"}).Latest(); got.Tag != "" || got.Repo != "acme/x" {
		t.Errorf("latest of a tagged GitHub source = %+v", got)
	}
	if got := (Source{Kind: SourceRegistry, Registry: "home"}).Latest(); got.Registry != "home" {
		t.Errorf("latest of a registry source = %+v", got)
	}
}
