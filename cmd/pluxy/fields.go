package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

type fieldFilter struct {
	paths [][]string
	hit   []bool
}

func parseFields(spec string) (*fieldFilter, error) {
	f := &fieldFilter{}
	for _, p := range strings.Split(spec, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, usageError{"--fields takes names separated by commas, such as id,health.state: a name is empty"}
		}
		segs := strings.Split(p, ".")
		if slicesContainsEmpty(segs) {
			return nil, usageError{fmt.Sprintf("--fields name %q has an empty part: write the path as a.b.c", p)}
		}
		f.paths = append(f.paths, segs)
	}
	f.hit = make([]bool, len(f.paths))
	return f, nil
}

func slicesContainsEmpty(s []string) bool {
	for _, v := range s {
		if v == "" {
			return true
		}
	}
	return false
}

func (f *fieldFilter) project(v any, active []int, depth int) (any, bool) {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, val := range v {
			var rest []int
			whole := false
			for _, i := range active {
				p := f.paths[i]
				if p[depth] != key {
					continue
				}
				if len(p) == depth+1 {
					whole = true
					f.hit[i] = true
					continue
				}
				rest = append(rest, i)
			}
			if whole {
				out[key] = val
			}
			if len(rest) > 0 {
				if sub, ok := f.project(val, rest, depth+1); ok && !whole {
					out[key] = sub
				}
			}
		}
		return out, len(out) > 0
	case []any:
		out := make([]any, 0, len(v))
		if len(v) == 0 {
			for _, i := range active {
				f.hit[i] = true
			}
			return out, true
		}
		matched := false
		for _, e := range v {
			sub, ok := f.project(e, active, depth)
			matched = matched || ok
			if ok || isObject(e) {
				out = append(out, sub)
			}
		}
		return out, matched
	}
	return nil, false
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func (f *fieldFilter) missing() []string {
	var out []string
	for i, h := range f.hit {
		if !h {
			out = append(out, strings.Join(f.paths[i], "."))
		}
	}
	return out
}

type fieldWriter struct {
	dst     io.Writer
	filter  *fieldFilter
	command string
	buf     bytes.Buffer
}

func (w *fieldWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }

func (w *fieldWriter) settle(runErr error) error {
	if runErr != nil {
		_ = w.flushRaw()
		return runErr
	}
	return w.finish()
}

func (w *fieldWriter) flushRaw() error {
	_, err := w.dst.Write(w.buf.Bytes())
	return err
}

func (w *fieldWriter) finish() error {
	dec := json.NewDecoder(bytes.NewReader(w.buf.Bytes()))
	dec.UseNumber()
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	all := make([]int, len(w.filter.paths))
	for i := range all {
		all[i] = i
	}
	var docs []any
	for {
		var doc any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return usageError{"--fields works on JSON, and this command's output is not: " + err.Error()}
		}
		docs = append(docs, doc)
		sub, ok := w.filter.project(doc, all, 0)
		if !ok {
			sub = map[string]any{}
		}
		if err := enc.Encode(sub); err != nil {
			return err
		}
	}
	if miss := w.filter.missing(); len(miss) > 0 {
		return usageError{w.missingMessage(miss, docs)}
	}
	_, err := w.dst.Write(out.Bytes())
	return err
}

func (w *fieldWriter) missingMessage(miss []string, docs []any) string {
	parts := make([]string, 0, len(miss))
	for _, name := range miss {
		segs := strings.Split(name, ".")
		hint := fieldsHint(docs, segs)
		if hint == "" {
			hint = "run " + w.showCommand() + " to see the names it has"
		}
		parts = append(parts, fmt.Sprintf("no %s in the reply (%s)", name, hint))
	}
	return "--fields: " + strings.Join(parts, "; ")
}

func (w *fieldWriter) showCommand() string {
	if w.command == "" {
		return "the command with --json"
	}
	return w.command
}

func fieldsHint(docs []any, path []string) string {
	var found []string
	for _, d := range docs {
		collectEndings(d, nil, path, &found)
	}
	slices.Sort(found)
	found = slices.Compact(found)
	slices.SortStableFunc(found, func(a, b string) int { return strings.Count(a, ".") - strings.Count(b, ".") })
	if len(found) > 0 {
		if len(found) > 3 {
			found = found[:3]
		}
		return "did you mean " + strings.Join(found, " or ") + "?"
	}
	prefix, names := levelNames(docs, path)
	if len(names) == 0 {
		return ""
	}
	where := "the reply has: "
	if len(prefix) > 0 {
		where = strings.Join(prefix, ".") + " has: "
	}
	return where + strings.Join(names, ", ")
}

func collectEndings(v any, at, path []string, found *[]string) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			collectEndings(e, at, path, found)
		}
	case map[string]any:
		for key, val := range v {
			here := append(slices.Clone(at), key)
			if len(here) > len(path) && slices.Equal(here[len(here)-len(path):], path) {
				*found = append(*found, strings.Join(here, "."))
			}
			collectEndings(val, here, path, found)
		}
	}
}

func levelNames(docs []any, path []string) ([]string, []string) {
	nodes := docs
	for depth := 0; ; depth++ {
		var objects []map[string]any
		for _, n := range nodes {
			objects = appendObjects(objects, n)
		}
		var next []any
		for _, o := range objects {
			if val, ok := o[path[depth]]; ok {
				next = append(next, val)
			}
		}
		if len(next) == 0 || depth == len(path)-1 {
			var names []string
			for _, o := range objects {
				for key := range o {
					names = append(names, key)
				}
			}
			slices.Sort(names)
			return path[:depth], slices.Compact(names)
		}
		nodes = next
	}
}

func appendObjects(objects []map[string]any, v any) []map[string]any {
	switch v := v.(type) {
	case map[string]any:
		return append(objects, v)
	case []any:
		for _, e := range v {
			objects = appendObjects(objects, e)
		}
	}
	return objects
}

func showJSONCommand(cmd *command, pos []string) string {
	switch cmd.words {
	case "":
		return ""
	case "link switch":
		return "pluxy link status --json"
	}
	line := "pluxy " + cmd.words + " --json"
	for _, a := range commandLine(cmd, pos).args {
		line += " " + quoteArg(a)
	}
	return line
}
