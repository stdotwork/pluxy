package link

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

const sumA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type keysLog struct {
	mu   sync.Mutex
	sets []HomeKeys
}

func (l *keysLog) record(k HomeKeys) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sets = append(l.sets, k)
}

func (l *keysLog) last() (HomeKeys, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sets) == 0 {
		return HomeKeys{}, 0
	}
	return l.sets[len(l.sets)-1], len(l.sets)
}

func clientIDs(k HomeKeys) []string {
	var ids []string
	for _, c := range k.Client {
		ids = append(ids, c.ID)
	}
	return ids
}

func TestTheHomeSendsItsKeysAndTheDeviceKeepsThemUntilTheLinkEnds(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got keysLog
	p.node.OnKeys(got.record)
	p.home.ShareKeys(HomeKeys{
		Client: []HomeKey{
			{ID: "k1", SHA256: sumA, Masked: "sk******ab", Label: "laptop tools"},
			{ID: "bad id", SHA256: sumA},
			{ID: "k2", SHA256: "not hex"},
			{ID: "k1", SHA256: sumA},
		},
		Quota: []HomeKey{{ID: "q1", SHA256: strings.ToUpper(sumA), Masked: "pq******cd"}},
	})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device gets the home's keys on connect", func() bool {
		k, _ := got.last()
		return slices.Equal(clientIDs(k), []string{"k1"}) && len(k.Quota) == 1
	})
	k, _ := got.last()
	if k.Client[0].Label != "laptop tools" || k.Client[0].Masked != "sk******ab" || k.Quota[0].SHA256 != sumA {
		t.Errorf("the device kept %+v, want the valid keys as sent, hashes in lower case", k)
	}

	path := filepath.Join(p.nodeDir, HomeKeysFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%s has mode %v, want 0600", HomeKeysFile, info.Mode().Perm())
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), homeID) {
		t.Errorf("%s does not name the home it came from:\n%s", HomeKeysFile, b)
	}

	p.home.ShareKeys(HomeKeys{Client: []HomeKey{{ID: "k3", SHA256: sumA}}, Quota: []HomeKey{}})
	eventually(t, "the device gets the change", func() bool {
		k, _ := got.last()
		return slices.Equal(clientIDs(k), []string{"k3"}) && len(k.Quota) == 0
	})

	p.node.Stop()
	p.home.Stop()
	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	if ids := clientIDs(n.HomeKeys()); !slices.Equal(ids, []string{"k3"}) {
		t.Fatalf("a device restarted while its home is away has keys %q, want [k3]", ids)
	}

	n.OnKeys(got.record)
	if _, err := n.Unlink(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k := n.HomeKeys(); len(k.Client) != 0 || len(k.Quota) != 0 {
		t.Errorf("after unlinking the device keeps keys %+v", k)
	}
	if k, _ := got.last(); len(k.Client) != 0 {
		t.Errorf("after unlinking the device was last told of keys %+v, want none", k)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s stays after unlinking: %v", HomeKeysFile, err)
	}
}

func TestKeysOfAnotherHomeAreDroppedAtStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, HomeKeysFile)
	if err := os.WriteFile(path, []byte(`{"home_id":"`+homeID+`","client":[{"id":"k1","sha256":"`+sumA+`"}],"quota":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n := newNodeIn(dir, Self{CoreID: nodeID, Name: "laptop"})
	if k := n.HomeKeys(); len(k.Client) != 0 {
		t.Errorf("a device linked to no home keeps keys %+v", k)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s stays on a device linked to no home: %v", HomeKeysFile, err)
	}
}
