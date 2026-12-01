package management

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"
)

// Commands lists the commands of the packages that are turned on (GET /extensions/commands).
func (c *Client) Commands(ctx context.Context) ([]Command, error) {
	var r CommandsReply
	if err := c.get(ctx, "/extensions/commands", nil, &r); err != nil {
		return nil, err
	}
	return r.Commands, nil
}

// RunCommand runs a package's command on core's machine (POST /extensions/commands/run) and
// hands each line of its streamed reply to each, in order, ending with the line of type
// CommandExit or CommandError. Cancelling ctx closes the request, which cancels the run. A
// refusal before the run starts is an *APIError.
func (c *Client) RunCommand(ctx context.Context, req CommandRunRequest, each func(CommandOutput) error) error {
	for i, a := range req.Args {
		if !utf8.ValidString(a) {
			return fmt.Errorf("argument %d is not valid UTF-8, which a command cannot take", i+1)
		}
	}
	req.Stream = true
	resp, done, err := c.openWith(ctx, http.MethodPost, "/extensions/commands/run", nil, req)
	if err != nil {
		return err
	}
	defer done()
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, err := c.readReply(resp.Body, http.MethodPost, "/extensions/commands/run")
		if err != nil {
			return err
		}
		return apiError(resp, b)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), MaxCommandLine)
	for sc.Scan() {
		var line CommandOutput
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			return fmt.Errorf("reading the reply of POST /extensions/commands/run: %w", err)
		}
		if err := each(line); err != nil {
			return err
		}
		if line.Type == CommandExit || line.Type == CommandError {
			return nil
		}
	}
	err = sc.Err()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	if errors.Is(err, bufio.ErrTooLong) {
		return fmt.Errorf("reading the reply of POST /extensions/commands/run: a line is over %d bytes", MaxCommandLine)
	}
	return &UnreachableError{URL: c.URL, Err: err}
}
