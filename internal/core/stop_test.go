package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStopEndsWhileSettingsFromTheHomeArrive(t *testing.T) {
	const starts = 12
	for i := range starts {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := Start(Options{ConfigPath: path, SafeMode: true})
			if err != nil {
				t.Fatal(err)
			}
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				c.Stop()
			}()
			gaveUp := time.After(20 * time.Second)
			for {
				select {
				case c.homeApply <- struct{}{}:
				case <-stopped:
					return
				case <-gaveUp:
					t.Fatal("core did not stop while settings from its home kept arriving")
				}
			}
		})
	}
}
