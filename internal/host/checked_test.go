package host

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func checkedFake(t *testing.T) (manifest string, known *Checked) {
	t.Helper()
	g, dir := prepareFake(t, "serve", 0)
	known = g.Checked()
	g.Stop()
	return filepath.Join(dir, ManifestFile), known
}

func readyFake(t *testing.T, manifest string, known *Checked) *Managed {
	t.Helper()
	c, err := Inspect(manifest, known)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := Ready(c, known, 1, DefaultPolicy(), Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if !ok {
		t.Fatal("Ready refused a record made from the same files")
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	return g
}

func TestReadyRunsNothingUntilTheFirstCall(t *testing.T) {
	manifest, known := checkedFake(t)
	g := readyFake(t, manifest, known)
	if s := g.Status(); s.State != StateIdle || s.PID != 0 || hasProgram(g) {
		t.Fatalf("a generation made from its kept check = %+v, running %v; want idle with no program", s, hasProgram(g))
	}
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	defer g.Release()
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("the first call failed: %s", ev.Error.Message)
	}
	if s := g.Status(); s.State != StateActive || !testenv.ProcessExists(s.PID) {
		t.Fatalf("after the first call = %+v; want the program running", s)
	}
}

func TestAStartHashesNoFileWhoseStampIsUnchanged(t *testing.T) {
	manifest, known := checkedFake(t)
	stale := *known
	stale.Fingerprint = "sha256:kept"
	c, err := Inspect(manifest, &stale)
	if err != nil {
		t.Fatal(err)
	}
	if c.Fingerprint != "sha256:kept" {
		t.Fatalf("Inspect with every stamp unchanged gave %s; want the kept fingerprint, read from no file", c.Fingerprint)
	}
	g := readyFake(t, manifest, &stale)
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	defer g.Release()
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("a start with unchanged stamps hashed the files again: %s", ev.Error.Message)
	}

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(manifest, later, later); err != nil {
		t.Fatal(err)
	}
	c, err = Inspect(manifest, &stale)
	if err != nil {
		t.Fatal(err)
	}
	if c.Fingerprint != known.Fingerprint {
		t.Fatalf("Inspect after the manifest's mtime changed gave %s; want the files hashed again (%s)", c.Fingerprint, known.Fingerprint)
	}
}

func TestReadyRefusesARecordThatDoesNotMatch(t *testing.T) {
	manifest, known := checkedFake(t)
	c, err := Inspect(manifest, known)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Log: io.Discard}
	otherFP, otherVersions, noInfo := *known, *known, *known
	otherFP.Fingerprint = "sha256:other"
	otherVersions.Versions = []int{99}
	noInfo.Info = nil
	for name, k := range map[string]*Checked{"nil": nil, "another fingerprint": &otherFP, "other protocol versions": &otherVersions, "no describe": &noInfo} {
		if g, ok := Ready(c, k, 1, DefaultPolicy(), opts); ok {
			g.Stop()
			t.Errorf("Ready with %s = ok; want a check", name)
		}
	}
}

func TestParkStopsTheProgramStartedForTheCheck(t *testing.T) {
	g, _ := prepareFake(t, "serve", 0)
	pid := g.Status().PID
	if !testenv.ProcessExists(pid) {
		t.Fatalf("the check's program (pid %d) is not running", pid)
	}
	g.Park()
	if s := g.Status(); s.State != StateIdle || s.PID != 0 {
		t.Fatalf("after Park = %+v; want idle with no program", s)
	}
	for deadline := time.Now().Add(5 * time.Second); testenv.ProcessExists(pid); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the check's program (pid %d) still runs after Park", pid)
		}
	}
}

func TestALazyStartRefusesAProgramThatDescribesItselfDifferently(t *testing.T) {
	manifest, known := checkedFake(t)
	info := *known.Info
	info.Operations = append([]string{"extra"}, info.Operations...)
	changed := *known
	changed.Info = &info
	g := readyFake(t, manifest, &changed)
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	defer g.Release()
	if ev := generateOnce(g); ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "describes itself differently") {
		t.Fatalf("first event = %+v; want an error saying the program describes itself differently", ev)
	}
	time.Sleep(2 * DefaultPolicy().RestartBackoff)
	if s := g.Status(); s.RetryAt != nil || s.Restarts != 0 || s.PID != 0 || !g.Refused() {
		t.Fatalf("after the refusal = %+v; want no program and no start scheduled", s)
	}
	if ev := generateOnce(g); ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "describes itself differently") {
		t.Fatalf("a later call = %+v; want the same refusal, with no new start", ev)
	}
}

func TestAnEditThatKeepsSizeModTimeAndInodeIsStillHashed(t *testing.T) {
	manifest, known := checkedFake(t)
	if known.Stamps[0].Changed == 0 {
		t.Skip("this platform gives no change time")
	}
	before, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), `"version":"0.0.0"`, `"version":"0.0.1"`, 1)
	if edited == string(b) {
		t.Fatalf("the fake manifest has no version to edit: %s", b)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(manifest, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manifest, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	c, err := Inspect(manifest, known)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Stamps[0]; got.Size != known.Stamps[0].Size || got.ModTime != known.Stamps[0].ModTime || got.Inode != known.Stamps[0].Inode {
		t.Fatalf("the edit changed size, mtime or inode (%+v, was %+v); the test needs all three kept", got, known.Stamps[0])
	}
	if c.Fingerprint == known.Fingerprint {
		t.Fatal("Inspect kept the old fingerprint for a manifest edited with its size, mtime and inode restored")
	}
}

func TestFirstCallAfterCoreLearnsANewDescribeField(t *testing.T) {
	old, dir := prepareFake(t, "late-headers", 0)
	check := old.Checked()
	old.Stop()
	info := *check.Info
	info.HeadersWithReply = false
	legacy := &Checked{Fingerprint: check.Fingerprint, Stamps: check.Stamps, Versions: check.Versions, Info: &info}
	c, err := Inspect(filepath.Join(dir, ManifestFile), legacy)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Log: io.Discard}
	g, ok := Ready(c, legacy, 1, DefaultPolicy(), opts)
	if !ok {
		g, err = Check(c, 1, DefaultPolicy(), opts)
		if err != nil {
			t.Fatal(err)
		}
		g.Park()
	}
	t.Cleanup(g.Stop)
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	defer g.Release()
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("first call after upgrade failed: %s", ev.Error.Message)
	}
	if !g.Info().HeadersWithReply {
		t.Fatal("the new core kept the old core's incomplete description")
	}
}
