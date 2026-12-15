//go:build unix

package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	AgentLabel     = "dev.pluxy.core"
	AgentOutput    = "launchd.log"
	agentMarker    = "X-Pluxy"
	agentExitAfter = stopWait + 10*time.Second
)

func (u Unit) RenderAgent() ([]byte, error) {
	for _, p := range []string{u.Program, u.Config} {
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("%q is not an absolute path", p)
		}
		if strings.ContainsFunc(p, isControl) {
			return nil, fmt.Errorf("%q holds a control character, which a launch agent cannot carry", p)
		}
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
	key := func(indent, k string) { fmt.Fprintf(&b, "%s<key>%s</key>\n", indent, escapeXML(k)) }
	str := func(indent, v string) { fmt.Fprintf(&b, "%s<string>%s</string>\n", indent, escapeXML(v)) }
	key("\t", "Label")
	str("\t", AgentLabel)
	key("\t", "ProgramArguments")
	b.WriteString("\t<array>\n")
	for _, a := range []string{u.Program, "service", "run", "--config", u.Config} {
		str("\t\t", a)
	}
	b.WriteString("\t</array>\n")
	key("\t", "WorkingDirectory")
	str("\t", filepath.Dir(u.Config))
	if path := cleanPath(u.Path); path != "" {
		key("\t", "EnvironmentVariables")
		b.WriteString("\t<dict>\n")
		key("\t\t", "PATH")
		str("\t\t", path)
		b.WriteString("\t</dict>\n")
	}
	key("\t", "RunAtLoad")
	b.WriteString("\t<true/>\n")
	key("\t", "KeepAlive")
	b.WriteString("\t<true/>\n")
	key("\t", "ExitTimeOut")
	fmt.Fprintf(&b, "\t<integer>%d</integer>\n", int(agentExitAfter.Seconds()))
	output := filepath.Join(LogsDir(u.Config), AgentOutput)
	key("\t", "StandardOutPath")
	str("\t", output)
	key("\t", "StandardErrorPath")
	str("\t", output)
	key("\t", agentMarker)
	b.WriteString("\t<dict>\n")
	key("\t\t", "Program")
	str("\t\t", u.Program)
	key("\t\t", "Config")
	str("\t\t", u.Config)
	b.WriteString("\t</dict>\n")
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes(), nil
}

func escapeXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

var errNotPlist = errors.New("not an XML property list")

func ParseAgent(data []byte) (Unit, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	for {
		tok, err := d.Token()
		if err != nil {
			return Unit{}, fmt.Errorf("%w: %w", ErrNotOurs, errNotPlist)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if se.Name.Local != "plist" {
				return Unit{}, fmt.Errorf("%w: %w", ErrNotOurs, errNotPlist)
			}
			break
		}
	}
	top, err := plistValue(d)
	if err != nil {
		return Unit{}, fmt.Errorf("%w: %w", ErrNotOurs, err)
	}
	root, _ := top.(map[string]any)
	marker, _ := root[agentMarker].(map[string]any)
	program, _ := marker["Program"].(string)
	config, _ := marker["Config"].(string)
	label, _ := root["Label"].(string)
	if label != AgentLabel || program == "" || config == "" {
		return Unit{}, ErrNotOurs
	}
	return Unit{Program: program, Config: config}, nil
}

func plistValue(d *xml.Decoder) (any, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return plistElement(d, t)
		case xml.EndElement:
			return nil, io.EOF
		}
	}
}

func plistElement(d *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		for {
			k, err := plistValue(d)
			if err == io.EOF {
				return m, nil
			}
			if err != nil {
				return nil, err
			}
			name, ok := k.(plistKey)
			if !ok {
				return nil, errNotPlist
			}
			v, err := plistValue(d)
			if err != nil {
				return nil, errNotPlist
			}
			m[string(name)] = v
		}
	case "array":
		var a []any
		for {
			v, err := plistValue(d)
			if err == io.EOF {
				return a, nil
			}
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	}
	var text string
	if err := d.DecodeElement(&text, &se); err != nil {
		return nil, err
	}
	switch se.Name.Local {
	case "key":
		return plistKey(text), nil
	case "string":
		return text, nil
	case "integer":
		return strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	case "real", "date", "data":
		return text, nil
	}
	return nil, errNotPlist
}

type plistKey string
