package packages

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func askingManifest() string {
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Asking", "summary": "Asks for a lot.",
		"protocol": []int{0}, "programs": map[string]string{Platform: "bin/ext"},
		"permissions": []string{"usage.read", "notify"},
		"ui": map[string]any{"version": 0, "dir": "ui", "permissions": []string{"config.write", "config.read"},
			"pages": []any{map[string]any{"id": "main", "title": "Main", "short": "Main", "path": "index.html"}}},
	})
	return string(b)
}

func askingFolder(t *testing.T) string {
	return writeFolder(t, map[string]string{"pluxy-extension.json": askingManifest(), "bin/ext": "#!/bin/sh\n", "ui/index.html": "<p>hi</p>"})
}

func gateOf(t *testing.T, err error) Gate {
	t.Helper()
	var u *UnverifiedError
	if !errors.As(err, &u) {
		t.Fatalf("error = %v, want an UnverifiedError", err)
	}
	return u.Gate
}

func stagingIsEmpty(t *testing.T, root string) {
	t.Helper()
	if left, err := os.ReadDir(filepath.Join(root, stagingDir)); err == nil && len(left) != 0 {
		t.Errorf("staging folder not cleaned: %v", left)
	}
}

func TestFolderGateSaysWhatTheManifestAsksFor(t *testing.T) {
	in, root := installer(t, "")
	dir := askingFolder(t)
	_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
	g := gateOf(t, err)
	if g.ID != "test/ext" || g.Version != "1.0.0" || g.Title != "Asking" || g.Summary != "Asks for a lot." ||
		!slices.Equal(g.Kinds, []string{KindProvider}) || !slices.Equal(g.Permissions, []string{"config.read", "config.write", "notify", "usage.read"}) {
		t.Errorf("gate = %+v", g)
	}
	if g.Source.Kind != SourceFolder || g.Source.Path != dir || g.Tier != TierUnverified || g.Notice != UnverifiedNotice || g.SHA256 != folderDigest(t, dir) {
		t.Errorf("gate = %+v, want the folder source, unverified, and the digest of the folder's contents", g)
	}
	if g.SHA256 == digest([]byte(askingManifest())) {
		t.Errorf("gate sha256 = %q is the manifest's digest, want the folder's", g.SHA256)
	}
	nothingInstalled(t, root)
}

func virtualModelManifest(needs ...string) string {
	model := map[string]any{"id": "auto", "title": "Auto", "summary": "Picks."}
	if len(needs) > 0 {
		model["needs"] = needs
	}
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Router", "summary": "Routes requests.",
		"protocol": []int{0}, "programs": map[string]string{Platform: "bin/ext"},
		"contributes": map[string]any{"routing": map[string]any{"models": []any{model}}},
	})
	return string(b)
}

func TestFolderGateSaysWhetherAModelReadsPrompts(t *testing.T) {
	for name, c := range map[string]struct {
		needs []string
		want  bool
	}{
		"with needs prompt":    {[]string{"prompt"}, true},
		"without needs prompt": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeFolder(t, map[string]string{
				"pluxy-extension.json": virtualModelManifest(c.needs...),
				"bin/ext":              "#!/bin/sh\n",
			})
			in, root := installer(t, "")
			_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
			g := gateOf(t, err)
			if g.ReadsPrompt != c.want {
				t.Errorf("gate ReadsPrompt = %v, want %v", g.ReadsPrompt, c.want)
			}
			nothingInstalled(t, root)
		})
	}
}

func folderDigest(t *testing.T, dir string) string {
	t.Helper()
	sum, err := copyPackage(dir, dir, filepath.Join(t.TempDir(), "copy"))
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func TestHashPackageGivesTheDigestOfCopyPackage(t *testing.T) {
	dir := askingFolder(t)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	copied, err := copyPackage(dir, dir, dst)
	if err != nil {
		t.Fatal(err)
	}
	hashed, err := hashPackage(dir, dir)
	if err != nil || hashed != copied {
		t.Fatalf("hashPackage = %q, %v; copyPackage = %q", hashed, err, copied)
	}
	if _, err := os.Lstat(filepath.Join(dst, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git was copied: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "ext"), []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if changed, err := hashPackage(dir, dir); err != nil || changed == hashed {
		t.Errorf("after changing a program: %q, %v, want another digest than %q", changed, err, hashed)
	}
}

func TestFolderInstallRefusesAFolderThatIsNotTheOneAgreedTo(t *testing.T) {
	for name, change := range map[string]struct{ file, body string }{
		"the program":  {"bin/ext", "#!/bin/sh\necho changed\n"},
		"a page":       {"ui/index.html", "<p>changed</p>"},
		"the manifest": {"pluxy-extension.json", strings.Replace(askingManifest(), `"notify"`, `"notify","accounts.read"`, 1)},
		"a new file":   {"extra.txt", "new"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := askingFolder(t)
			in, root := installer(t, "")
			_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
			agreed := gateOf(t, err).SHA256
			original, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(change.file)))
			if string(original) == change.body {
				t.Fatal("the file was not changed")
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(change.file)), []byte(change.body), 0o755); err != nil {
				t.Fatal(err)
			}
			_, err = in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}, AllowUnverified: true, ExpectSHA256: agreed})
			if !errors.Is(err, ErrChanged) || !errors.Is(err, ErrConflict) {
				t.Fatalf("a changed folder: %v, want ErrChanged", err)
			}
			if msg := err.Error(); strings.Contains(msg, agreed) || !strings.Contains(msg, "Nothing was installed") || !strings.Contains(msg, dir) {
				t.Errorf("message = %q, want plain words naming the folder and no digest", msg)
			}
			nothingInstalled(t, root)

			if original == nil {
				os.Remove(filepath.Join(dir, filepath.FromSlash(change.file)))
			} else if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(change.file)), original, 0o755); err != nil {
				t.Fatal(err)
			}
			s, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}, AllowUnverified: true, ExpectSHA256: agreed})
			if err != nil {
				t.Fatalf("the folder the gate showed: %v", err)
			}
			defer s.Discard()
			if s.SHA256 != agreed {
				t.Errorf("staged sha256 = %q, the gate showed %q", s.SHA256, agreed)
			}
		})
	}
}

func TestFolderGateIsRefusedForAFolderThatCannotBeInstalled(t *testing.T) {
	linked := t.TempDir()
	if err := os.WriteFile(filepath.Join(linked, "real.json"), []byte(askingManifest()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(linked, "real.json"), filepath.Join(linked, "pluxy-extension.json")); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	leaving := askingFolder(t)
	if err := os.Symlink(filepath.Join(t.TempDir(), "nowhere"), filepath.Join(leaving, "out")); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	cases := map[string]string{
		"no manifest":               writeFolder(t, map[string]string{"bin/ext": "x"}),
		"a manifest that is a link": linked,
		"a link that leaves it":     leaving,
		"not a folder":              filepath.Join(t.TempDir(), "missing"),
	}
	for name, dir := range cases {
		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
		var gate *UnverifiedError
		if errors.As(err, &gate) || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want the refusal and no gate", name, err)
		}
		nothingInstalled(t, root)
	}
}

func TestFolderGateRefusesAFolderWithTooManyEntries(t *testing.T) {
	dir := askingFolder(t)
	for i := 0; i <= maxEntries; i++ {
		if err := os.WriteFile(filepath.Join(dir, "f"+strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in, root := installer(t, "")
	_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
	var gate *UnverifiedError
	if errors.As(err, &gate) || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("a folder with %d entries: %v, want the refusal and no gate", maxEntries+3, err)
	}
	nothingInstalled(t, root)
}

func TestFolderGateStaysBareWhenTheManifestCannotBeRead(t *testing.T) {
	huge := `{"manifest_version": 0, "id": "test/ext", "version": "1.0.0", "protocol": [0], "programs": {"` + Platform + `": "bin/ext"}}` + strings.Repeat(" ", maxGateManifest)
	cases := map[string]string{
		"not JSON":         writeFolder(t, map[string]string{"pluxy-extension.json": "{nope"}),
		"invalid manifest": writeFolder(t, map[string]string{"pluxy-extension.json": `{"manifest_version": 2, "id": "test/ext", "version": "1.0.0"}`}),
		"over 1 MiB":       writeFolder(t, map[string]string{"pluxy-extension.json": huge}),
	}
	for name, dir := range cases {
		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}})
		g := gateOf(t, err)
		if g.ID != "" || g.Version != "" || g.Title != "" || g.Summary != "" || len(g.Kinds) != 0 || g.Permissions == nil || len(g.Permissions) != 0 {
			t.Errorf("%s: gate = %+v, want only what the call gave", name, g)
		}
		nothingInstalled(t, root)
	}
}

func uploadOf(t *testing.T, in *Installer, arc []byte) *Upload {
	t.Helper()
	up, err := in.Receive(bytes.NewReader(arc))
	if err != nil {
		t.Fatal(err)
	}
	return up
}

func TestUploadGateReadsOnlyTheTopLevelManifest(t *testing.T) {
	other := manifest("test/nested", "9.9.9", "bin/ext")
	arc := archive(t, []entry{
		{name: "bin/ext", body: strings.Repeat("x", 1<<16)},
		{name: "nested/pluxy-extension.json", body: other},
		{name: "./pluxy-extension.json", body: askingManifest()},
	})
	in, root := installer(t, "")
	up := uploadOf(t, in, arc)
	_, err := in.Fetch(context.Background(), Request{Upload: up})
	g := gateOf(t, err)
	if g.ID != "test/ext" || g.Title != "Asking" || !slices.Equal(g.Permissions, []string{"config.read", "config.write", "notify", "usage.read"}) {
		t.Errorf("gate = %+v, want the top-level manifest", g)
	}
	if g.SHA256 != digest(arc) || g.Size != int64(len(arc)) || g.Source.Kind != SourceFile {
		t.Errorf("gate = %+v, want the file's digest %s and size %d", g, digest(arc), len(arc))
	}
	if _, err := os.Stat(up.dir); !os.IsNotExist(err) {
		t.Errorf("the upload was kept: %v", err)
	}
	nothingInstalled(t, root)
	stagingIsEmpty(t, root)
}

func TestGateAndUnpackerNameArchiveEntriesTheSameWay(t *testing.T) {
	rest := []entry{{name: "bin/ext", body: "#!/bin/sh\n"}, {name: "ui/index.html", body: "<p>hi</p>"}}
	aliases := []string{
		"pluxy-extension.json", "./pluxy-extension.json", "././pluxy-extension.json", "./././pluxy-extension.json",
		"sub/../pluxy-extension.json", "./sub/./../pluxy-extension.json",
		"a//../pluxy-extension.json",
	}
	for _, alias := range aliases {
		arc := archive(t, append([]entry{{name: alias, body: askingManifest()}}, rest...))

		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc)})
		if g := gateOf(t, err); g.ID != "test/ext" || g.Title != "Asking" || !slices.Equal(g.Permissions, []string{"config.read", "config.write", "notify", "usage.read"}) {
			t.Errorf("%q: gate = %+v, want the facts of the manifest the unpacker installs", alias, g)
		}
		nothingInstalled(t, root)

		s, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc), AllowUnverified: true})
		if err != nil {
			t.Errorf("%q: install: %v, want the unpacker to take what the gate described", alias, err)
			continue
		}
		s.Discard()
	}

	for _, alias := range []string{"../pluxy-extension.json", "/pluxy-extension.json", "sub/../../pluxy-extension.json", "sub\\..\\pluxy-extension.json"} {
		arc := archive(t, append([]entry{{name: alias, body: askingManifest()}}, rest...))
		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc)})
		var gate *UnverifiedError
		if errors.As(err, &gate) || !errors.Is(err, ErrRefused) {
			t.Errorf("%q: gate: %v, want the refusal and no gate", alias, err)
		}
		_, err = in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc), AllowUnverified: true})
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%q: install: %v, want the unpacker to refuse it", alias, err)
		}
		nothingInstalled(t, root)
	}
}

func TestAManifestSpelledInOtherLettersIsRefused(t *testing.T) {
	for _, alias := range []string{"PLUXY-EXTENSION.JSON", "Pluxy-Extension.json", "./pluxy-extension.JSON"} {
		arc := archive(t, []entry{{name: alias, body: askingManifest()}, {name: "bin/ext", body: "#!/bin/sh\n"}})
		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc)})
		var gate *UnverifiedError
		if errors.As(err, &gate) || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "only in case") {
			t.Errorf("%q: gate: %v, want it refused for the case alias, with no gate", alias, err)
		}
		s, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc), AllowUnverified: true})
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "only in case") {
			t.Errorf("%q: install = %v, want it refused for the case alias", alias, err)
		}
		if s != nil {
			s.Discard()
		}
		nothingInstalled(t, root)
	}
}

func TestArchiveEntryNames(t *testing.T) {
	cases := map[string]string{
		"pluxy-extension.json": "pluxy-extension.json", "./pluxy-extension.json": "pluxy-extension.json", "././pluxy-extension.json": "pluxy-extension.json",
		"pluxy-extension.json/": "pluxy-extension.json", "./pluxy-extension.json/": "pluxy-extension.json", "sub/../pluxy-extension.json": "pluxy-extension.json",
		"bin//ext": "bin/ext", "./": ".", "": ".", ".": ".",
		"../x": "", "/x": "", "sub/../../x": "", `a\\b`: "",
	}
	for raw, want := range cases {
		if got, _ := archiveEntryName(raw); got != want {
			t.Errorf("archiveEntryName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestGateScanStopsWhenTheRequestEnds(t *testing.T) {
	arc := archive(t, []entry{{name: "bin/ext", body: strings.Repeat("x", 1<<20)}, {name: "pluxy-extension.json", body: askingManifest()}})
	in, root := installer(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	up := uploadOf(t, in, arc)
	cancel()
	s, err := in.Fetch(ctx, Request{Upload: up})
	if !errors.Is(err, context.Canceled) || s != nil {
		t.Fatalf("Fetch with an ended request: %v, want context.Canceled", err)
	}
	var u *UnverifiedError
	if errors.As(err, &u) {
		t.Errorf("an ended request got a gate: %+v", u.Gate)
	}
	if _, err := os.Stat(up.dir); !os.IsNotExist(err) {
		t.Errorf("the upload was kept: %v", err)
	}
	nothingInstalled(t, root)
	stagingIsEmpty(t, root)
}

func TestContextReaderStopsReadingOnceTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := ctxReader{ctx, bytes.NewReader(make([]byte, 100))}
	buf := make([]byte, 10)
	if n, err := r.Read(buf); n != 10 || err != nil {
		t.Fatalf("first read: %d, %v", n, err)
	}
	cancel()
	if n, err := r.Read(buf); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel: %d, %v, want context.Canceled", n, err)
	}
}

func TestUploadGateStaysBareWhenTheManifestCannotBeRead(t *testing.T) {
	huge := `{"manifest_version": 0, "id": "test/ext", "version": "1.0.0", "protocol": [0]}` + strings.Repeat(" ", maxGateManifest)
	cases := map[string][]byte{
		"not JSON":   archive(t, []entry{{name: "pluxy-extension.json", body: "{nope"}}),
		"over 1 MiB": archive(t, []entry{{name: "pluxy-extension.json", body: huge}}),
	}
	for name, arc := range cases {
		in, root := installer(t, "")
		_, err := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc)})
		g := gateOf(t, err)
		if g.ID != "" || g.Title != "" || len(g.Kinds) != 0 || g.Permissions == nil || len(g.Permissions) != 0 || g.SHA256 != digest(arc) || g.Size != int64(len(arc)) {
			t.Errorf("%s: gate = %+v, want only the file's digest and size", name, g)
		}
		nothingInstalled(t, root)
		stagingIsEmpty(t, root)
	}
}

func TestUploadGateRefusesAPackageFileInstallRefuses(t *testing.T) {
	asking := askingManifest()
	cases := map[string][]byte{
		"not an archive":         []byte("plain text"),
		"no manifest":            archive(t, []entry{{name: "bin/ext", body: "x"}}),
		"only a nested manifest": archive(t, []entry{{name: "nested/pluxy-extension.json", body: manifest("test/ext", "1.0.0", "bin/ext")}}),
		"manifest is a link":     archive(t, []entry{{name: "pluxy-extension.json", typ: tar.TypeSymlink, link: "bin/ext"}}),
		"two manifests":          archive(t, []entry{{name: "./pluxy-extension.json", body: asking}, {name: "pluxy-extension.json", body: asking}}),
		"an entry that leaves":   archive(t, []entry{{name: "pluxy-extension.json", body: asking}, {name: "../escape", body: "x"}}),
		"a link after the manifest": archive(t, []entry{
			{name: "pluxy-extension.json", body: asking}, {name: "bin/ext", typ: tar.TypeSymlink, link: "/bin/sh"},
		}),
	}
	for name, arc := range cases {
		in, root := installer(t, "")
		up := uploadOf(t, in, arc)
		_, gateErr := in.Fetch(context.Background(), Request{Upload: up})
		var gate *UnverifiedError
		if errors.As(gateErr, &gate) || !errors.Is(gateErr, ErrRefused) {
			t.Errorf("%s: gate: %v, want the refusal and no gate", name, gateErr)
			continue
		}
		if _, err := os.Stat(up.dir); !os.IsNotExist(err) {
			t.Errorf("%s: the upload was kept: %v", name, err)
		}
		_, installErr := in.Fetch(context.Background(), Request{Upload: uploadOf(t, in, arc), AllowUnverified: true})
		if installErr == nil || installErr.Error() != gateErr.Error() {
			t.Errorf("%s: gate refused with %q, install with %v; want the same refusal", name, gateErr, installErr)
		}
		nothingInstalled(t, root)
		stagingIsEmpty(t, root)
	}
}

func TestRefusalsNameTheSourceNotTheStagingFolder(t *testing.T) {
	broken := map[string]string{
		"a rule with no literal start": rulesManifest(map[string]any{"id": "open", "phase": "request", "match": "sk-[a-z]+", "replace": "[x]", "on_error": "pass"}),
		"no summary":                   `{"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "T"}`,
		"not JSON":                     "{nope",
	}
	for name, body := range broken {
		dir := writeFolder(t, map[string]string{"pluxy-extension.json": body})
		s, root, err := fetchFolder(t, dir)
		if err == nil {
			s.Discard()
			t.Fatalf("%s: installed", name)
		}
		msg := err.Error()
		if !errors.Is(err, ErrRefused) || !strings.Contains(msg, "folder "+dir) || !strings.Contains(msg, "pluxy-extension.json") ||
			strings.Contains(msg, stagingDir) || strings.Contains(msg, root) {
			t.Errorf("%s: %q, want a refusal that names the folder and the manifest, not core's staging path", name, msg)
		}
		nothingInstalled(t, root)
	}

	in, root := installer(t, "")
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: "{nope"}})
	_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Upload: uploadOf(t, in, arc)})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "an uploaded package file") || strings.Contains(err.Error(), stagingDir) || strings.Contains(err.Error(), root) {
		t.Errorf("upload: %v, want a refusal that names the uploaded file, not core's staging path", err)
	}
	nothingInstalled(t, root)
}

func TestWhyNotGivesTheReasonARegistryReleaseDoesNotRunHere(t *testing.T) {
	art := map[string]Artifact{Platform: {URL: "a.tar.gz", SHA256: digest([]byte("a")), Size: 1}}
	ix := &Index{
		Revoked: []Revocation{{ID: "test/ext", Versions: []string{"1.0.0"}, Reason: "it leaks keys"}},
		Packages: map[string]Package{"test/ext": {Kinds: []string{KindProvider}, Releases: []Release{
			{Version: "1.0.0", Protocol: []int{0}, Artifacts: art},
			{Version: "2.0.0", Protocol: []int{0}, Requires: &Requires{Core: "9.0.0"}, Artifacts: art},
			{Version: "3.0.0", Protocol: []int{7}, Artifacts: art},
			{Version: "4.0.0", Protocol: []int{0}, Artifacts: map[string]Artifact{"plan9/arm": art[Platform]}},
			{Version: "5.0.0", Protocol: []int{0}, Artifacts: art},
		}}},
	}
	in := &Installer{Protocols: []int{0}, CoreVersion: "1.0.0"}
	want := map[string]string{
		"1.0.0": "test/ext 1.0.0 is revoked: it leaks keys",
		"2.0.0": "test/ext 2.0.0 needs core 9.0.0 or later; this core is 1.0.0",
		"3.0.0": "test/ext 3.0.0 speaks protocol [7]; this core speaks [0]",
		"4.0.0": "test/ext 4.0.0 has no archive for " + Platform,
		"5.0.0": "",
	}
	for _, r := range ix.Packages["test/ext"].Releases {
		why := in.WhyNot(ix, "test/ext", r)
		if why != want[r.Version] {
			t.Errorf("%s: WhyNot = %q, want %q", r.Version, why, want[r.Version])
		}
		_, _, _, err := ix.pick("test/ext", r.Version, in.Protocols, Platform, in.CoreVersion)
		if (err == nil) != (why == "") || (err != nil && (!errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), why))) {
			t.Errorf("%s: pick says %v, WhyNot says %q; they must agree", r.Version, err, why)
		}
	}
}

func TestWhyNotRefusesAnArchiveAddressAnInstallWouldRefuse(t *testing.T) {
	cases := []struct {
		url     string
		refused bool
	}{
		{"ext.tar.gz", false},
		{"https://example.com/ext.tar.gz", false},
		{"http://example.com/ext.tar.gz", true},
		{"ftp://example.com/ext.tar.gz", true},
		{"file:///etc/passwd", true},
		{"../ext.tar.gz", true},
	}
	for _, c := range cases {
		arc := archive(t, good())
		index := localRegistry(t, arc, func(r *Release) {
			a := r.Artifacts[Platform]
			a.URL = c.url
			r.Artifacts[Platform] = a
		})
		in, root := installer(t, index)
		ix, err := ReadIndex(context.Background(), nil, in.Registries[0], Verifier{})
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		why := in.WhyNot(ix, "test/ext", ix.Packages["test/ext"].Releases[0])
		if (why != "") != c.refused {
			t.Errorf("%s: WhyNot = %q, want refused %v", c.url, why, c.refused)
		}
		if !c.refused {
			continue
		}
		if !strings.Contains(why, "test/ext 1.0.0") || strings.Contains(why, ErrRefused.Error()+":") {
			t.Errorf("%s: WhyNot = %q, want a plain reason naming the release", c.url, why)
		}
		_, err = in.Fetch(context.Background(), Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, AllowUnverified: true})
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: install: %v, want it refused as WhyNot says", c.url, err)
		}
		nothingInstalled(t, root)
	}
}

func TestProgramlessReleaseRefusalSaysWhatThePackageIs(t *testing.T) {
	art := map[string]Artifact{AnyPlatform: {URL: "a.tar.gz", SHA256: digest([]byte("a")), Size: 1}}
	in := &Installer{Protocols: []int{0}, CoreVersion: "1.0.0"}
	for name, c := range map[string]struct {
		pkg  Package
		want []string
		not  []string
	}{
		"a coding-tool add-on with only any": {Package{Kinds: []string{KindClient}}, []string{"app-only package: install it in the desktop app", "has no archive for " + Platform}, []string{"newer pluxy"}},
		"a client mixed with data":           {Package{Kinds: []string{KindClient, KindTheme}}, []string{"core installs a client package only when client is its only kind"}, []string{"desktop app", "newer pluxy"}},
		"a kind core does not know":          {Package{Kinds: []string{KindClient, "widget", "gadget"}}, []string{"adds widget, gadget, which this version of pluxy does not know", "may need a newer pluxy"}, []string{"desktop app"}},
		"a kind that needs a program":        {Package{Kinds: []string{KindProvider, KindTheme}}, []string{"adds provider, which needs a program"}, []string{"desktop app", "newer pluxy"}},
		"no kinds listed":                    {Package{}, []string{"app-only package: install it in the desktop app"}, []string{"newer pluxy"}},
	} {
		c.pkg.Releases = []Release{{Version: "1.0.0", Artifacts: art}}
		ix := &Index{Packages: map[string]Package{"test/ext": c.pkg}}
		_, _, _, err := ix.pick("test/ext", "1.0.0", in.Protocols, Platform, in.CoreVersion)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want a refusal", name, err)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q does not say %q", name, err, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q says %q", name, err, w)
			}
		}
	}

	platArt := map[string]Artifact{Platform: {URL: "a.tar.gz", SHA256: digest([]byte("a")), Size: 1}}
	for name, pkg := range map[string]Package{
		"kinds client": {Kinds: []string{KindClient}, Releases: []Release{{Version: "1.0.0", Artifacts: platArt}}},
		"kind client":  {Kind: KindClient, Releases: []Release{{Version: "1.0.0", Artifacts: platArt}}},
	} {
		ix := &Index{Packages: map[string]Package{"test/ext": pkg}}
		if _, _, plat, err := ix.pick("test/ext", "1.0.0", in.Protocols, Platform, in.CoreVersion); err != nil || plat != Platform {
			t.Errorf("%s: pick = %q, %v; want %q, nil", name, plat, err, Platform)
		}
	}
}
