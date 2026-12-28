package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

func init() {
	commands = append(commands, command{words: "ask", args: []string{"words"}, optional: true, more: true,
		routes:  []string{"GET /models", "GET /client-keys", "POST /client-keys/{id}/reveal", "GET /usage/events"},
		summary: "send one message through pluxy, as an app does, and print the answer; it uses a little of the account that answers",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.model, "model", "", "the `model` to ask (default: the one asked last, else the first that chats)")
			fs.StringVar(&o.clientKey, "client-key", "", "the client `key` to send, by name or ID (default: the first active key with no account restrictions, or the first active key if all are restricted)")
		},
		run: runAsk})
}

func runAsk(x *invocation) error {
	words := strings.TrimSpace(strings.Join(x.args, " "))
	switch {
	case words == "-" || words == "" && !x.prompts():
		b, err := bounded.ReadAll(x.stdin, 4<<20)
		if err != nil {
			return err
		}
		words = strings.TrimSpace(string(b))
	case words == "" && x.prompts():
		said, err := x.asker()("What do you want to ask? ")
		if err != nil {
			return errors.New("stopped, so nothing was sent")
		}
		words = strings.TrimSpace(said)
	}
	if words == "" {
		return usageError{`say what to ask, such as: pluxy ask "Say hello"`}
	}
	model, err := x.askModel()
	if err != nil {
		return err
	}
	key, err := x.askKey()
	if err != nil {
		return err
	}
	return x.sendAsk(words, model, key)
}

func (x *invocation) askModel() (string, error) {
	if x.opts.model != "" {
		return x.opts.model, nil
	}
	var r management.ModelsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/models", nil, nil, &r); err != nil {
		return "", err
	}
	first := ""
	chats := map[string]bool{}
	for _, m := range r.Models {
		if m.Chat {
			chats[m.ID] = true
			first = cmp.Or(first, m.ID)
		}
	}
	if first == "" {
		return "", withNextStep{notFoundError{"no account here serves a model that chats"}, "pluxy accounts shows what each one needs, and pluxy add signs in to another"}
	}
	last, err := x.pastRequest(url.Values{"failed": {"false"}, "limit": {"20"}}, func(e usage.Event) bool { return chats[e.Model] })
	if err == nil && last != nil {
		return last.Model, nil
	}
	return first, nil
}

func (x *invocation) askKey() (string, error) {
	var r management.ClientKeysReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/client-keys", nil, nil, &r); err != nil {
		return "", err
	}
	usable := func(k management.ClientKey) bool { return !k.Ended && k.Accounts == nil }
	i := slices.IndexFunc(r.Keys, usable)
	if i < 0 {
		i = slices.IndexFunc(r.Keys, func(k management.ClientKey) bool { return !k.Ended })
	}
	if x.opts.clientKey != "" {
		i = slices.IndexFunc(r.Keys, func(k management.ClientKey) bool { return k.ID == x.opts.clientKey })
	}
	if i < 0 {
		return "", withNextStep{notFoundError{"there is no client key to send the message with"}, "make one with: pluxy key add"}
	}
	var whole management.NewClientKeyReply
	if _, err := x.client.Call(x.ctx, http.MethodPost, "/client-keys/"+url.PathEscape(r.Keys[i].ID)+"/reveal", nil, nil, &whole); err != nil {
		return "", err
	}
	return whole.Value, nil
}

func (x *invocation) sendAsk(words, model, key string) error {
	body, err := json.Marshal(map[string]any{"model": model, "stream": !x.json, "messages": []map[string]string{{"role": "user", "content": words}}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(x.ctx, http.MethodPost, strings.TrimSuffix(x.client.URL, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "pluxy-ask")
	began := time.Now()
	client := &http.Client{}
	if x.client.HTTP != nil {
		client.Transport = x.client.HTTP.Transport
	}
	resp, err := client.Do(req)
	if err != nil {
		if x.ctx.Err() != nil {
			return x.ctx.Err()
		}
		return &management.UnreachableError{URL: x.client.URL, Err: err}
	}
	defer resp.Body.Close()
	trace := resp.Header.Get(server.TraceHeader)
	next := "pluxy why " + trace + " tells what happened"
	if resp.StatusCode != http.StatusOK {
		b, _ := bounded.ReadAll(resp.Body, 1<<20)
		return withNextStep{errors.New(cmp.Or(replyError(b), "the request failed with "+resp.Status)), next}
	}
	if x.json {
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		return x.writeBody(b)
	}
	said, err := x.printAnswer(resp.Body)
	switch {
	case x.ctx.Err() != nil:
		return x.ctx.Err()
	case err != nil:
		return withNextStep{err, next}
	case !said:
		x.eprintf("%s answered with no text.\n", x.errCell(model))
	}
	x.askedWho(trace, model, time.Since(began))
	return nil
}

func replyError(b []byte) string {
	var r struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &r)
	return r.Error.Message
}

func (x *invocation) printAnswer(body io.Reader) (said bool, err error) {
	var out io.Writer = x.stdout
	var shown *escapeWriter
	if stdoutIsTerminal(x.stdout) {
		shown = &escapeWriter{w: x.stdout}
		out = shown
	}
	last := ""
	defer func() {
		if shown != nil {
			_ = shown.flush()
		}
		if said && !strings.HasSuffix(last, "\n") {
			fmt.Fprintln(x.stdout)
		}
	}()
	lines := bufio.NewReader(body)
	for {
		l, rerr := lines.ReadBytes('\n')
		data, ok := bytes.CutPrefix(bytes.TrimSpace(l), []byte("data:"))
		data = bytes.TrimSpace(data)
		if ok && string(data) == "[DONE]" {
			return said, nil
		}
		if ok {
			if msg := replyError(data); msg != "" {
				return said, errors.New(msg)
			}
			var part struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
			}
			_ = json.Unmarshal(data, &part)
			for _, c := range part.Choices {
				if c.Delta.Content == "" {
					continue
				}
				if _, err := io.WriteString(out, c.Delta.Content); err != nil {
					return said, err
				}
				said, last = true, c.Delta.Content
			}
		}
		if errors.Is(rerr, io.EOF) {
			return said, nil
		}
		if rerr != nil {
			return said, fmt.Errorf("the answer stopped before its end: %w", rerr)
		}
	}
}

func (x *invocation) askedWho(trace, model string, took time.Duration) {
	who := model
	for range 5 {
		e, err := x.pastRequest(url.Values{"limit": {"20"}}, func(e usage.Event) bool { return e.ID == trace })
		if err != nil {
			break
		}
		if e != nil {
			if name := cmp.Or(e.AccountName, e.Account); name != "" {
				who += " through " + name
			}
			if e.Tokens.Total != nil {
				who += ", " + shortCount(*e.Tokens.Total) + " tokens"
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	s := screenOf(x.stderr, x.getenv)
	note := who + ", " + tookWords(took.Milliseconds())
	if !s.drawn() {
		x.eprintf("%s\n", x.errCell(note))
		return
	}
	fmt.Fprintln(x.stderr, s.render(toned(quiet, note).cut(s.width)))
}

func (x *invocation) firstKey() string {
	var r management.ClientKeysReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/client-keys", nil, nil, &r); err != nil || len(r.Keys) == 0 {
		return " <name>"
	}
	if len(r.Keys) == 1 {
		return ""
	}
	var all []named
	for _, k := range r.Keys {
		all = append(all, named{id: k.ID, name: k.Label})
	}
	return " " + handle(all, all[0].id)
}
