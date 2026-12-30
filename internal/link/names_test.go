package link

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestARenamedDeviceKeepsItsNameAndLearnsIt(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Rename(nodeID, "Server-X"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("the home's own name: %v, want %v", err, ErrNameTaken)
	}
	if _, err := p.home.Rename(nodeID, " \n"); !errors.Is(err, ErrNoName) {
		t.Fatalf("a blank name: %v, want %v", err, ErrNoName)
	}
	if d, err := p.home.Rename(nodeID, "Studio"); err != nil || d.Name != "Studio" {
		t.Fatalf("Rename = %+v, %v", d, err)
	}
	eventually(t, "the device knows its new name", func() bool { return p.node.Status().Name == "Studio" })
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(list(t, p.home).Devices); n != 0 {
		t.Fatalf("%d devices after unlinking", n)
	}
}

func TestComputersWithOneHostNameGetNamesOfTheirOwn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "devices.json")
	h := NewHome(file, Self{CoreID: homeID, Name: "box"})
	t.Cleanup(h.Stop)
	for _, id := range []string{nodeID, "33333333333333333333333333333333"} {
		made, err := h.NewCode(1, 0, []string{"http://192.168.1.20:7589"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		code, err := parseJoinCode(made.Join)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.join(code.secret, askBody{CoreID: id, Name: "Box"}, "192.168.1.21"); err != nil {
			t.Fatal(err)
		}
	}
	names := func(h *Home) [2]string {
		l := list(t, h).Devices
		return [2]string{l[0].Name, l[1].Name}
	}
	if got := names(h); got != [2]string{"Box-2", "Box-3"} {
		t.Fatalf("names %v, want Box-2 and Box-3 beside the home box", got)
	}
	devices := h.devices.list
	devices[0].Name, devices[1].Name = "Box", "Box"
	if err := h.putDevices(devices); err != nil {
		t.Fatal(err)
	}
	again := NewHome(file, Self{CoreID: homeID, Name: "box"})
	t.Cleanup(again.Stop)
	if got := names(again); got != [2]string{"Box-2", "Box-3"} {
		t.Fatalf("names after a start on an older file: %v", got)
	}
}

func TestTheHomeShowsWhatADeviceIsServingWhileItIsOnline(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.SetRunning(p.node.LinkGeneration(), []management.ComputerRequest{{ID: "r1", Model: "m", Label: "Claude\u202e Code"}})
	eventually(t, "the home sees the running request", func() bool {
		r := p.home.Running()[nodeID]
		return len(r) == 1 && r[0].ID == "r1" && r[0].Label == "Claude Code"
	})
	p.node.Stop()
	eventually(t, "nothing runs on an offline device", func() bool { return len(p.home.Running()) == 0 })
}
