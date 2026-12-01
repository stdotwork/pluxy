package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	name         = "example-count"
	defaultCount = 5
	maxCount     = 1000000
)

type counter struct {
	pause time.Duration
	log   io.Writer
}

func main() {
	c := counter{pause: time.Second, log: os.Stderr}
	err := sdk.Serve(sdk.Extension{
		ID:       os.Getenv(protocol.EnvExtensionID),
		Version:  "0.1.0",
		Commands: map[string]sdk.CommandHandler{name: c.count},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, name+":", err)
		os.Exit(1)
	}
}

func (c counter) count(ctx context.Context, cmd *sdk.Command) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(cmd.Stderr)
	flags.Usage = func() {
		fmt.Fprintf(cmd.Stderr, "Usage: %s [--slow] [--json] [n]\n\nCounts from 1 to n, one line each. n is 5 when left out.\n\n", name)
		flags.PrintDefaults()
	}
	slow := flags.Bool("slow", false, "wait one second between lines")
	asJSON := flags.Bool("json", false, "print each count as a JSON object")
	if err := flags.Parse(cmd.Args); err != nil {
		return sdk.Exit(2)
	}
	n, err := target(flags.Args())
	if err != nil {
		fmt.Fprintf(cmd.Stderr, "%s: %v\n", name, err)
		return sdk.Exit(2)
	}
	if cmd.TTY && !*asJSON {
		if _, err := fmt.Fprintf(cmd.Stdout, "Counting to %d\n", n); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(cmd.Stdout)
	for i := 1; i <= n; i++ {
		if *asJSON {
			err = enc.Encode(struct {
				Count int `json:"count"`
			}{i})
		} else {
			_, err = fmt.Fprintln(cmd.Stdout, i)
		}
		if err != nil {
			return err
		}
		if *slow && i < n && !c.wait(ctx) {
			fmt.Fprintf(c.log, "%s: cancelled after %d of %d\n", name, i, n)
			return sdk.Exit(130)
		}
	}
	return nil
}

func (c counter) wait(ctx context.Context) bool {
	t := time.NewTimer(c.pause)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func target(args []string) (int, error) {
	switch len(args) {
	case 0:
		return defaultCount, nil
	case 1:
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 || n > maxCount {
			return 0, fmt.Errorf("n must be a whole number from 0 to %d, not %q", maxCount, args[0])
		}
		return n, nil
	}
	return 0, errors.New("it takes at most one number")
}
