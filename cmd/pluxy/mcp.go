package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/internal/mcpserver"
	"github.com/stdotwork/pluxy/management"
)

func defineMCPFlags(fs *flag.FlagSet, configPath, addr, key *string, changes *bool) {
	fs.BoolVar(changes, "allow-changes", false, "allow account pauses, session pins and starting model changes with the management key")
	fs.StringVar(configPath, "config", "", "the config file to read core's address from, and the management key for a core on this computer (default: the config in pluxy's home)")
	fs.StringVar(addr, "url", "", "core's address, such as http://127.0.0.1:7589 (default: $PLUXY_URL, else from the config)")
	fs.StringVar(key, "key", "", "the management key (default: $PLUXY_MANAGEMENT_KEY, else, for a core on this computer, core's local key)")
}

const mcpUsage = "usage: pluxy mcp [--allow-changes] [--config file | --url address --key key]  serve pluxy's tools to a coding agent over MCP on standard input and output"

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	var configPath, addr, key string
	var changes bool
	fs := flag.NewFlagSet("pluxy mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	defineMCPFlags(fs, &configPath, &addr, &key, &changes)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, mcpUsage)
			fmt.Fprintln(stdout, "\nflags:")
			printFlagDefaults(stdout, fs)
			return exitOK
		}
		fmt.Fprintf(stderr, "pluxy: %v. See pluxy help mcp.\n", err)
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "pluxy: mcp takes no argument %q. See pluxy help mcp.\n", fs.Arg(0))
		return exitUsage
	}
	core := coreOf{configFlag: configPath, urlFlag: addr, keyFlag: key, getenv: getenv}
	server := &mcpserver.Server{
		Management:   core,
		FollowAlerts: core.followAlerts,
		Failure:      mcpFailure,
		Now:          time.Now,
		Getenv:       getenv,
	}
	if !changes {
		server.Offer = agenttools.IsReadOnly
	}
	server.Serve(context.Background(), stdin, stdout)
	return exitOK
}

type coreOf struct {
	configFlag, urlFlag, keyFlag string
	getenv                       func(string) string
}

func (c coreOf) Call(ctx context.Context, method, path string, query url.Values, in, out any) ([]byte, error) {
	client, err := c.client(mcpserver.CommandOf(ctx))
	if err != nil {
		return nil, err
	}
	return client.Call(ctx, method, path, query, in, out)
}

func (c coreOf) client(command mcpserver.Command) (*management.Client, error) {
	var args []string
	if slices.ContainsFunc(command.Args, func(a string) bool { return strings.HasPrefix(a, "-") }) {
		args = append(args, "--")
	}
	t, err := findCore(where{
		command:    commandWords{words: command.Words, args: append(args, command.Args...)},
		configFlag: c.configFlag, urlFlag: c.urlFlag, keyFlag: c.keyFlag,
		urlSet: c.urlFlag != "", keySet: c.keyFlag != "",
		getenv: c.getenv,
		useApp: c.urlFlag == "" && c.getenv("PLUXY_URL") == "",
	})
	if err == nil {
		err = t.missingKey()
	}
	if err != nil {
		return nil, err
	}
	return &management.Client{URL: t.url, Key: t.key, HTTP: t.http}, nil
}

func (c coreOf) followAlerts(ctx context.Context, show func(string)) {
	for ctx.Err() == nil {
		client, err := c.client(mcpserver.Command{Words: "events"})
		if err == nil {
			err = client.Events(ctx, []string{management.EventNotification}, func(e management.Event) error {
				var n management.Notification
				if e.Type == management.EventNotification && json.Unmarshal(e.Data, &n) == nil && n.Alert && n.Package == "pluxy" && n.Title != "" {
					show(n.Title)
				}
				return nil
			})
			var refused *management.APIError
			if errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500 {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}

func mcpFailure(command mcpserver.Command, err error) string {
	readOnly := true
	if cmd, _ := find(strings.Fields(command.Words)); cmd != nil {
		readOnly = cmd.changesNothing()
	}
	_, message := errorCode(err)
	return fmt.Sprintf("pluxy %s failed (exit %d): %s", command, exitCode(err, readOnly), message)
}
