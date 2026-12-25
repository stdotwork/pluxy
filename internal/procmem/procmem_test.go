package procmem

import (
	"os"
	"runtime"
	"testing"
)

func TestResident(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		t.Skip("not read on this system")
	}
	const gone = 1 << 30
	got := Resident([]int{os.Getpid(), gone})
	if n := got[os.Getpid()]; n < 1<<20 || n > 4<<30 {
		t.Errorf("this process holds %d bytes, want between 1 MiB and 4 GiB", n)
	}
	if n, ok := got[gone]; ok {
		t.Errorf("a process that is not running holds %d bytes", n)
	}
	if len(Resident(nil)) != 0 {
		t.Error("no process asked, but some answered")
	}
}
