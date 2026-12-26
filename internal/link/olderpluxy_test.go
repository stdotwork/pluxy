package link

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func rewrittenByAnOlderPluxy(t *testing.T, path string, name string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	for _, unknown := range []string{"whole", "open_until", "codes"} {
		delete(file, unknown)
	}
	for _, d := range file["devices"].([]any) {
		d := d.(map[string]any)
		for _, unknown := range []string{"renamed", "code", "limited_to"} {
			delete(d, unknown)
		}
		d["name"] = name
	}
	b, _ = json.Marshal(file)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGoingBackToAnOlderPluxyAndForwardKeepsWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Rename(nodeID, "Kitchen laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.NewCode(3, time.Hour, []string{"http://192.0.2.7:7589"}, nil); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	p.home.Stop()
	path := filepath.Join(p.homeDir, "devices.json")
	restart := func() *Home {
		h := NewHome(path, Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
		t.Cleanup(h.Stop)
		return h
	}

	for range 2 {
		rewrittenByAnOlderPluxy(t, path, "laptop")
		h := restart()
		l := list(t, h)
		if len(l.Devices) != 1 || l.Devices[0].LimitedTo == nil || !slices.Equal(*l.Devices[0].LimitedTo, []string{"work"}) {
			t.Fatalf("back on this version the device limited to work gets %+v", l.Devices)
		}
		if l.Devices[0].Name != "Kitchen laptop" || len(l.Codes) != 1 || l.Codes[0].Computers != 3 {
			t.Fatalf("back on this version: name %q, join codes %+v, want the name it was given and its code", l.Devices[0].Name, l.Codes)
		}
		h.Stop()
	}

	h := restart()
	if _, err := h.Limit(nodeID, nil); err != nil {
		t.Fatal(err)
	}
	h.Stop()
	rewrittenByAnOlderPluxy(t, path, "laptop")
	h = restart()
	if limit, _ := h.LimitOf(nodeID); limit != nil {
		t.Fatalf("a limit lifted before going back came back: %v", *limit)
	}
	h.Stop()

	rewrittenByAnOlderPluxy(t, path, "laptop")
	if err := os.WriteFile(filepath.Join(p.homeDir, "devices-copy.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restart().Limit(nodeID, nil); err == nil {
		t.Fatal("with no way to tell which devices were limited, the home lends to all of them")
	}
}
