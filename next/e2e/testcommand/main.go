package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/sdk"
)

type settings struct {
	Token string `json:"token"`
}

var current atomic.Pointer[settings]

func main() {
	current.Store(&settings{})
	err := sdk.Serve(sdk.Extension{
		ID:      "pluxy-test/commands",
		Version: "0.1.0",
		Configure: func(_ context.Context, raw json.RawMessage) error {
			var s settings
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			current.Store(&s)
			return nil
		},
		Commands: map[string]sdk.CommandHandler{"test-sleep": sleep, "test-token": token, "test-exit": exit},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func sleep(ctx context.Context, cmd *sdk.Command) error {
	fmt.Fprintln(cmd.Stdout, "sleeping")
	<-ctx.Done()
	return ctx.Err()
}

func token(_ context.Context, cmd *sdk.Command) error {
	t := current.Load().Token
	half := len(t) / 2
	if _, err := io.WriteString(cmd.Stdout, "token="+t[:half]); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	_, err := io.WriteString(cmd.Stdout, t[half:]+"\n")
	return err
}

func exit(_ context.Context, cmd *sdk.Command) error {
	if len(cmd.Args) != 1 {
		return fmt.Errorf("usage: test-exit <code>")
	}
	n, err := strconv.Atoi(cmd.Args[0])
	if err != nil {
		return err
	}
	return sdk.Exit(n)
}
