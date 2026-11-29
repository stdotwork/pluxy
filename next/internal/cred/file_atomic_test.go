package cred

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSaveNeverShowsAPartRecord(t *testing.T) {
	dir := t.TempDir()
	f := FileBackend{Dir: dir}
	r := recordFor("acct")
	r.Credential.Data = json.RawMessage(`{"pad":"` + strings.Repeat("x", 1<<20) + `"}`)
	if err := f.Save(r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "acct"+ext)
	stop := make(chan struct{})
	done := make(chan struct{})
	var reads, torn atomic.Int32
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(path)
			reads.Add(1)
			if err != nil || !json.Valid(b) {
				torn.Add(1)
			}
		}
	}()
	saved := 0
	for i := range 100 {
		r.Credential.AccessToken = fmt.Sprint("access-", i)
		if f.Save(r) == nil {
			saved++
		}
	}
	close(stop)
	<-done
	if saved == 0 {
		t.Fatal("no save succeeded while the record was being read")
	}
	if n := torn.Load(); n > 0 {
		t.Errorf("%d of %d reads during %d saves found the record missing or cut short, want every read to see a whole record", n, reads.Load(), saved)
	}
	r.Credential.AccessToken = "access-last"
	if err := f.Save(r); err != nil {
		t.Fatal(err)
	}
	var got Record
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil || got.Credential.AccessToken != "access-last" {
		t.Errorf("record after the last save: access token %q (%v), want access-last", got.Credential.AccessToken, err)
	}
}
