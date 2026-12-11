package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/resources"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func TestResourceBindingsSurviveARestart(t *testing.T) {
	r := startEchoCore(t, nil)
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	r.core.Bindings().BindUntil("file", "file-abc", resources.Owner{Account: "acc_0123abcd", Model: "m"}, expires)
	r.core.Bindings().BindUntil("upload", "upload-gone", resources.Owner{Account: "acc_0123abcd"}, time.Now().Add(50*time.Millisecond))
	r.core.Bindings().Bind("batch", "batch-forgotten", resources.Owner{Account: "acc_0123abcd"})
	r.core.Bindings().Forget("batch", "batch-forgotten")
	r.core.Stop()

	file := filepath.Join(StateDir(r.core.opts.ConfigPath), bindingsFile)
	if private, err := testenv.PrivateFile(file); err != nil || !private {
		t.Fatalf("%s: private %v, %v", file, private, err)
	}
	time.Sleep(100 * time.Millisecond)
	c, err := Start(Options{ConfigPath: r.core.opts.ConfigPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	if o, ok := c.Bindings().Lookup("file", "file-abc"); !ok || o != (resources.Owner{Account: "acc_0123abcd", Model: "m"}) {
		t.Errorf("after a restart file-abc = %+v %v, want account acc_0123abcd with model m", o, ok)
	}
	for kind, id := range map[string]string{"upload": "upload-gone", "batch": "batch-forgotten"} {
		if o, ok := c.Bindings().Lookup(kind, id); ok {
			t.Errorf("after a restart %s %s = %+v, want it gone", kind, id, o)
		}
	}
	saved := c.Bindings().Saved()
	if len(saved) != 1 || !saved[0].Expires.Equal(expires) {
		t.Errorf("after a restart the store holds %+v, want file-abc expiring at %v", saved, expires)
	}
}

func TestResourceBindingsAreSavedWhileCoreRuns(t *testing.T) {
	r := startEchoCore(t, nil)
	file := filepath.Join(StateDir(r.core.opts.ConfigPath), bindingsFile)
	r.core.Bindings().Bind("batch", "batch-running", resources.Owner{Account: "acc_0123abcd"})
	deadline := time.Now().Add(4 * bindingsSaveDelay)
	for {
		b, _ := os.ReadFile(file)
		if strings.Contains(string(b), `"batch-running"`) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s holds %q %v after binding, want batch-running saved without a stop", file, b, 4*bindingsSaveDelay)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
