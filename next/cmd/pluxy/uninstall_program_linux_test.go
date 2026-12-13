package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type installedProgram struct {
	dir, program, link string
}

func installedByScript(t *testing.T) installedProgram {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := installedProgram{
		dir:     filepath.Join(root, "share", "pluxy-core"),
		program: filepath.Join(root, "share", "pluxy-core", "pluxy"),
		link:    filepath.Join(root, "bin", "pluxy"),
	}
	writeFile(t, p.program, "program")
	writeFile(t, filepath.Join(p.dir, "bundled", "index.json"), "{}")
	writeFile(t, filepath.Join(p.dir, "THIRD_PARTY_NOTICES.md"), "notices")
	if err := os.MkdirAll(filepath.Dir(p.link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.program, p.link); err != nil {
		t.Fatal(err)
	}
	p.writeReceipt(t, map[string]any{})
	old := executable
	executable = func() (string, error) { return p.link, nil }
	t.Cleanup(func() { executable = old })
	return p
}

func (p installedProgram) writeReceipt(t *testing.T, override map[string]any) {
	t.Helper()
	r := map[string]any{
		"format": 1, "version": "1.2.3", "platform": "linux/amd64",
		"dir": p.dir, "program": p.program, "link": p.link,
		"files": []string{"pluxy", "bundled", "THIRD_PARTY_NOTICES.md"},
	}
	for k, v := range override {
		r[k] = v
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.dir, installReceiptName), string(raw))
}

func TestUninstallRemovesTheProgramInstallShPlaced(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	for _, gone := range []string{p.program, p.link, p.dir, filepath.Join(p.dir, installReceiptName)} {
		if exists0(gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	for _, want := range []string{"Removed the link " + p.link, "Removed the program " + p.program, "Removed the folder " + p.dir} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "The program stays") {
		t.Errorf("it says the program stays:\n%s", out)
	}
}

func TestUninstallKeepDataStillRemovesTheProgram(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes", "--keep-data")
	if code != exitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if exists0(p.dir) || exists0(p.link) || !exists0(config) {
		t.Errorf("program folder there %v, link there %v, config there %v", exists0(p.dir), exists0(p.link), exists0(config))
	}
}

func TestUninstallRemovesTheProgramWhenNoConfigWasEverMade(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || exists0(p.dir) || exists0(p.link) {
		t.Errorf("exit %d, program there %v, link there %v\n%s%s", code, exists0(p.dir), exists0(p.link), out, errOut)
	}
	if strings.Contains(out, "Nothing to uninstall") {
		t.Errorf("it found nothing to do:\n%s", out)
	}
}

func TestUninstallListsTheProgramInItsPlanAndAsksFirst(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, _ := runUninstallCLI(t, "n\n", true, "--config", config)
	if code != exitOK || !exists0(p.program) || !exists0(p.link) {
		t.Errorf("exit %d, program there %v, link there %v", code, exists0(p.program), exists0(p.link))
	}
	if !strings.Contains(out, "remove the program install.sh put in "+p.dir) {
		t.Errorf("the plan does not name the program:\n%s", out)
	}
}

func TestUninstallLeavesALinkThatIsNotInstallShs(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	other := filepath.Join(t.TempDir(), "other-pluxy")
	writeFile(t, other, "another program")
	if err := os.Remove(p.link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, p.link); err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return p.program, nil }
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if !exists0(p.link) || !exists0(other) || exists0(p.dir) || !strings.Contains(out, "Kept "+p.link) {
		t.Errorf("link kept %v, other kept %v, program folder there %v\n%s", exists0(p.link), exists0(other), exists0(p.dir), out)
	}
}

func TestUninstallKeepsFilesInstallShDidNotPlace(t *testing.T) {
	noService(t)
	p := installedByScript(t)
	writeFile(t, filepath.Join(p.dir, "mine.txt"), "mine")
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if !exists0(filepath.Join(p.dir, "mine.txt")) || exists0(p.program) || exists0(filepath.Join(p.dir, "bundled")) || !strings.Contains(out, "Kept "+p.dir) {
		t.Errorf("mine.txt kept %v, program there %v\n%s", exists0(filepath.Join(p.dir, "mine.txt")), exists0(p.program), out)
	}
}

func TestUninstallTrustsOnlyAReceiptWrittenForThisProgram(t *testing.T) {
	for name, override := range map[string]map[string]any{
		"another program":    {"program": "/usr/bin/pluxy"},
		"another folder":     {"dir": "/usr/bin"},
		"a file in a path":   {"files": []string{"../../etc/passwd"}},
		"a nested file":      {"files": []string{"bundled/index.json"}},
		"a relative link":    {"link": "bin/pluxy"},
		"a newer format":     {"format": 2},
		"an empty file name": {"files": []string{""}},
	} {
		t.Run(name, func(t *testing.T) {
			noService(t)
			p := installedByScript(t)
			p.writeReceipt(t, override)
			config := filepath.Join(t.TempDir(), "config.json")
			code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
			if code != exitOK {
				t.Fatalf("exit %d\n%s%s", code, out, errOut)
			}
			for _, path := range []string{p.program, p.link, filepath.Join(p.dir, "bundled", "index.json")} {
				if !exists0(path) {
					t.Errorf("%s was removed on a receipt that is not this program's", path)
				}
			}
			if !strings.Contains(out, "Kept the program") {
				t.Errorf("it does not say the program stays:\n%s", out)
			}
		})
	}
}

func TestUninstallJSONReportsTheProgramOnlyWhenItStays(t *testing.T) {
	noService(t)
	installedByScript(t)
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes", "--json")
	var r uninstallReport
	if err := json.Unmarshal([]byte(out), &r); code != exitOK || err != nil || r.Program != "" || len(r.Done) < 2 {
		t.Errorf("exit %d, report %+v, err %v\n%s%s", code, r, err, out, errOut)
	}
}

func TestUninstallWithoutAReceiptStillNamesTheProgram(t *testing.T) {
	noService(t)
	dir := t.TempDir()
	program := filepath.Join(dir, "pluxy")
	writeFile(t, program, "program")
	old := executable
	executable = func() (string, error) { return program, nil }
	t.Cleanup(func() { executable = old })
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || !exists0(program) || !strings.Contains(out, fmt.Sprintf("The program stays where it is: %s", program)) {
		t.Errorf("exit %d, program there %v\n%s%s", code, exists0(program), out, errOut)
	}
}
