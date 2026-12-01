package conformance

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const unknownCommand = "pluxy-conformance-no-such-command"

func (k *kit) commands(t *testing.T) {
	decls := k.manifest.Contributions().Commands
	if len(decls) == 0 {
		t.Skip("the manifest declares no commands")
	}
	ext := k.start(t)
	info := ext.Info()
	if !host.ServesCommands(info) {
		t.Fatalf("the manifest declares commands, so describe must list %q and report protocol 0.%d or later; it lists %v and reports 0.%d", protocol.OpCommand, protocol.CommandMinor, info.Operations, info.ProtocolMinor)
	}
	for _, d := range decls {
		if !slices.Contains(info.Commands, d.Name) {
			t.Errorf("the manifest declares the command %q, and describe's commands %v lack it", d.Name, info.Commands)
		}
	}
	t.Run("unknown", func(t *testing.T) {
		if err := checkUnknownCommand(ext, wait); err != nil {
			t.Error(err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		if err := checkCommandCancel(ext, wait); err != nil {
			t.Error(err)
		}
	})
}

func checkUnknownCommand(ext *host.Extension, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	s, lerr := ext.StartCommand(ctx, protocol.CommandRun{Name: unknownCommand, Args: []string{}}, limit)
	if lerr != nil {
		return fmt.Errorf("starting a run of the command %q: %s", unknownCommand, jsonString(lerr))
	}
	defer s.Close()
	for {
		ev, ok := s.Next()
		switch {
		case !ok:
			return fmt.Errorf("the run of the command %q ended with no exit and no error", unknownCommand)
		case ev.Type == llm.EventError && (ev.Error.Code == llm.CodeCancelled || ev.Error.Code == llm.CodeExtensionTimeout):
			return fmt.Errorf("the program did not answer the command %q within %s", unknownCommand, limit)
		case ev.Type == llm.EventError:
			return nil
		case ev.Type == protocol.TypeCommandExit && ev.Code != 0:
			return nil
		case ev.Type == protocol.TypeCommandExit:
			return fmt.Errorf("the program ran the command %q, which it does not declare, and exited 0; it must answer an unknown name with an error frame or a non-zero exit", unknownCommand)
		}
	}
}

func checkCommandCancel(ext *host.Extension, limit time.Duration) error {
	before := ext.Info()
	for range 3 {
		s, lerr := ext.StartCommand(context.Background(), protocol.CommandRun{Name: unknownCommand, Args: []string{}}, limit)
		if lerr != nil {
			return fmt.Errorf("starting a run of the command %q: %s", unknownCommand, jsonString(lerr))
		}
		s.Close()
	}
	time.Sleep(50 * time.Millisecond)
	info, err := ext.Describe(limit)
	if err != nil {
		return fmt.Errorf("after runs cancelled by closing their connection, the program does not answer describe: %w", err)
	}
	if !slices.Equal(info.Commands, before.Commands) {
		return fmt.Errorf("describe lists the commands %v after cancelled runs, and listed %v before", info.Commands, before.Commands)
	}
	return nil
}
