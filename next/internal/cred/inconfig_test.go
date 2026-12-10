package cred

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
)

func TestAnAccountSetInTheConfigIsInConfigAndAConflict(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{&fakeProvider{}}, Options{Reserved: func(id string) bool { return id == "cfg-1" }})
	t.Cleanup(m.Close)

	_, created := m.Create(Record{ID: "cfg-1", Extension: provID, State: StateActive})
	_, started := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "cfg-1"}, Extension: provID})
	for what, err := range map[string]error{"Create": created, "StartLogin": started} {
		if !errors.Is(err, ErrInConfig) || !errors.Is(err, ErrConflict) {
			t.Errorf("%s of a config account: %v, want ErrInConfig that is also ErrConflict", what, err)
		}
	}
	if errors.Is(ErrConflict, ErrInConfig) {
		t.Error("every conflict counts as in_config")
	}
}
