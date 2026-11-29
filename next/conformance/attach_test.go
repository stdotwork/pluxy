package conformance

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakeAttach() {
	var watch sync.Once
	in, out := int64(InputTokens), int64(OutputTokens)
	err := sdk.Serve(sdk.Extension{ID: "test/cap", Version: "0.1.0",
		Generate: func(ctx context.Context, call sdk.Call, s *sdk.Stream) error {
			if err := s.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
				return err
			}
			i, err := s.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
			if err != nil {
				return err
			}
			if err := s.Text(i, ReplyText); err != nil {
				return err
			}
			if err := s.EndItem(i); err != nil {
				return err
			}
			return s.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: &in, OutputTokens: &out})
		},
		Configure: func(ctx context.Context, settings json.RawMessage) error {
			watch.Do(func() {
				_ = os.Remove("closed.tmp")
				go func() {
					<-ctx.Done()
					_ = os.WriteFile("closed.tmp", nil, 0o644)
				}()
			})
			return os.WriteFile("configured.tmp", settings, 0o644)
		},
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAttachCheck(t *testing.T) {
	manifest := fakeCapabilitiesManifest(t, "attach")
	dir := filepath.Dir(manifest)
	var seen []string
	k := &kit{target: Target{
		Manifest: manifest,
		Prepare:  func(*testing.T, Scenario) Setup { return Setup{} },
		Settings: []json.RawMessage{json.RawMessage(`{"n":0}`), json.RawMessage(`{"n":1}`), json.RawMessage(`{"n": 2}`)},
		Closed: func(*testing.T) bool {
			_, err := os.Stat(filepath.Join(dir, "closed.tmp"))
			return err == nil
		},
		Configured: func(t *testing.T) json.RawMessage {
			b, _ := os.ReadFile(filepath.Join(dir, "configured.tmp"))
			seen = append(seen, string(b))
			return b
		},
	}}
	var err error
	if k.manifest, err = host.LoadManifest(manifest); err != nil {
		t.Fatal(err)
	}
	t.Run("attach", k.attach)
	if len(seen) == 0 || seen[len(seen)-1] != `{"n":2}` {
		t.Errorf("the configure check read %q; want it to end on the last settings sent", seen)
	}
}

func TestAttachCloseCheckSkipsWithoutClosed(t *testing.T) {
	manifest := fakeCapabilitiesManifest(t, "attach")
	k := &kit{target: Target{Manifest: manifest, Prepare: func(*testing.T, Scenario) Setup { return Setup{} }}}
	var err error
	if k.manifest, err = host.LoadManifest(manifest); err != nil {
		t.Fatal(err)
	}
	t.Run("close", func(t *testing.T) {
		t.Cleanup(func() {
			if !t.Skipped() {
				t.Error("the close check ran without Target.Closed, which it cannot see the close without; want it skipped")
			}
		})
		k.attachClose(t)
	})
}
