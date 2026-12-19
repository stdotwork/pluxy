package logfile

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func messageIDs(t *testing.T, l *Files) []int {
	t.Helper()
	out, err := l.Read(0, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int, 0, len(out.Lines))
	for _, line := range out.Lines {
		var id int
		if _, err := fmt.Sscanf(line[strings.Index(line, "] [")+len("] ["):], "info ] msg %d", &id); err != nil {
			t.Fatalf("log line %.60q does not hold a message id: %v", line, err)
		}
		ids = append(ids, id)
	}
	return ids
}

func TestRotationAndTrimmingKeepTheNewestLinesWithinTheLimits(t *testing.T) {
	for seed := range uint64(8) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 99))
			l, c := newFiles(t)
			rotations := 0
			prev := beforeRotate
			t.Cleanup(func() { beforeRotate = prev })
			beforeRotate = func(dir string) {
				rotations++
				at := c.t.Add(time.Duration(rotations) * time.Minute)
				if err := os.Chtimes(filepath.Join(dir, Main), at, at); err != nil {
					t.Fatal(err)
				}
			}

			capMB := 0
			capped := false
			on := false
			var written []int
			next := 0
			configure := func(turnOn bool, mb int) {
				t.Helper()
				if err := l.Configure(turnOn, mb); err != nil {
					t.Fatal(err)
				}
				on, capMB = turnOn, mb
				capped = capped || turnOn && mb > 0
			}
			check := func(step int) {
				t.Helper()
				entries, err := os.ReadDir(l.Dir())
				if err != nil {
					t.Fatal(err)
				}
				var rotated int64
				rotatedCount := 0
				for _, e := range entries {
					info, err := e.Info()
					if err != nil {
						t.Fatal(err)
					}
					if info.Size() > MaxFileSize {
						t.Fatalf("step %d: %s is %d bytes, over %d", step, e.Name(), info.Size(), MaxFileSize)
					}
					if e.Name() != Main {
						rotated += info.Size()
						rotatedCount++
					}
				}
				if capMB > 0 && rotatedCount > 0 && rotated > int64(capMB)<<20 {
					t.Fatalf("step %d: %d rotated files hold %d bytes, over the %d MB cap", step, rotatedCount, rotated, capMB)
				}
				if !on {
					return
				}
				got := messageIDs(t, l)
				if capped {
					if len(got) > len(written) || !slices.Equal(got, written[len(written)-len(got):]) {
						t.Fatalf("step %d: read %d lines that are not the newest of the %d written", step, len(got), len(written))
					}
				} else if !slices.Equal(got, written) {
					t.Fatalf("step %d: read %d lines, want the %d written, in order", step, len(got), len(written))
				}
			}

			configure(true, []int{0, 22, 12, 25}[r.IntN(4)])
			for step := range 260 {
				c.t = c.t.Add(time.Duration(r.IntN(3)) * time.Second)
				switch op := r.IntN(100); {
				case op < 92:
					size := r.IntN(200)
					if r.IntN(10) < 6 {
						size = 400<<10 + r.IntN(600<<10)
					}
					text := fmt.Sprintf("msg %d %s", next, strings.Repeat("x", size))
					if _, err := l.Write([]byte("pluxy: " + text + "\n")); err != nil {
						t.Fatal(err)
					}
					if on {
						written = append(written, next)
					}
					next++
				case op < 95:
					configure(true, []int{0, 22, 25, 12}[r.IntN(4)])
				case op < 97:
					configure(false, capMB)
				default:
					if on {
						if _, err := l.Clear(); err != nil {
							t.Fatal(err)
						}
						written = nil
					}
				}
				if step%20 == 19 {
					check(step)
				}
			}
			configure(true, capMB)
			check(-1)
			if rotations == 0 {
				t.Fatal("the sequence never rotated main.log, so it checked nothing about rotation")
			}
			t.Logf("rotated %d times, wrote %d messages, cap %d MB", rotations, next, capMB)
		})
	}
}

func rotatedBytes(t *testing.T, dir string) int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.Name() != Main {
			total += info.Size()
		}
	}
	return total
}

func TestTrimRemovesTheOldestRotatedFilesFirst(t *testing.T) {
	l, c := newFiles(t)
	rotations := 0
	prev := beforeRotate
	t.Cleanup(func() { beforeRotate = prev })
	beforeRotate = func(dir string) {
		rotations++
		at := c.t.Add(time.Duration(rotations) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, Main), at, at); err != nil {
			t.Fatal(err)
		}
	}
	const writtenCapMB = 25
	if err := l.Configure(true, writtenCapMB); err != nil {
		t.Fatal(err)
	}
	var written []int
	for next := 0; rotations < 5; next++ {
		c.t = c.t.Add(time.Second)
		if _, err := l.Write([]byte(fmt.Sprintf("pluxy: msg %d %s\n", next, strings.Repeat("x", 900<<10)))); err != nil {
			t.Fatal(err)
		}
		written = append(written, next)
		if rotated := rotatedBytes(t, l.Dir()); rotated > int64(writtenCapMB)<<20 {
			t.Fatalf("after %d rotations %d bytes of rotated files are kept under a %d MB cap", rotations, rotated, writtenCapMB)
		}
	}
	for _, capMB := range []int{45, 30, 21, 11} {
		if err := l.Configure(true, capMB); err != nil {
			t.Fatal(err)
		}
		got := messageIDs(t, l)
		if len(got) == 0 || len(got) > len(written) || !slices.Equal(got, written[len(written)-len(got):]) {
			t.Fatalf("after a %d MB cap the log holds %d lines that are not the newest of the %d written", capMB, len(got), len(written))
		}
		if rotated := rotatedBytes(t, l.Dir()); rotated > int64(capMB)<<20 {
			t.Fatalf("after a %d MB cap %d bytes of rotated files remain", capMB, rotated)
		}
	}
}
