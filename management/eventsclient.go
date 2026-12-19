package management

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

var ErrEventsEnded = errors.New("core ended the event stream")

const maxEventLine = 1 << 20

func (c *Client) Events(ctx context.Context, types []string, fn func(Event) error) error {
	return c.EventsAbout(ctx, types, "", fn)
}

func (c *Client) EventsAbout(ctx context.Context, types []string, pkg string, fn func(Event) error) error {
	q := url.Values{}
	if len(types) > 0 {
		q.Set("types", strings.Join(types, ","))
	}
	if pkg != "" {
		q.Set("package", pkg)
	}
	if len(q) == 0 {
		q = nil
	}
	resp, done, err := c.open(ctx, http.MethodGet, "/events", q)
	if err != nil {
		return err
	}
	defer done()
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, err := c.readReply(resp.Body, http.MethodGet, "/events")
		if err != nil {
			return err
		}
		return apiError(resp, b)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxEventLine)
	var data []string
	for sc.Scan() {
		line := sc.Text()
		if line != "" {
			if field, v, _ := strings.Cut(line, ":"); field == "data" {
				data = append(data, strings.TrimPrefix(v, " "))
			}
			continue
		}
		if len(data) == 0 {
			continue
		}
		var ev Event
		err := json.Unmarshal([]byte(strings.Join(data, "\n")), &ev)
		data = data[:0]
		if err != nil {
			return fmt.Errorf("reading an event from core: %w", err)
		}
		if err := fn(ev); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("an event from core is over %s", formatLimit(maxEventLine))
		}
		return &UnreachableError{URL: c.URL, Err: err}
	}
	return ErrEventsEnded
}
