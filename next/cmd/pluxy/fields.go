package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
			switch {
			case whole:
				out[key] = val
			case len(rest) > 0:
				if sub, ok := f.project(val, rest, depth+1); ok {
					out[key] = sub
				}
			}
		}
		return out, len(out) > 0
	case []any:
		out := make([]any, 0, len(v))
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
	dst    io.Writer
	filter *fieldFilter
	buf    bytes.Buffer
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
	for {
		var doc any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return usageError{"--fields works on JSON, and this command's output is not: " + err.Error()}
		}
		sub, ok := w.filter.project(doc, all, 0)
		if !ok {
			sub = map[string]any{}
		}
		if err := enc.Encode(sub); err != nil {
			return err
		}
	}
	if miss := w.filter.missing(); len(miss) > 0 {
		return usageError{fmt.Sprintf("--fields: no %s in the reply; pluxy <command> --json shows the names it has", strings.Join(miss, ", "))}
	}
	_, err := w.dst.Write(out.Bytes())
	return err
}
