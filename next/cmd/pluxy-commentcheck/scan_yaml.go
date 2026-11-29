package main

import (
	"regexp"
	"strings"
)

var blockScalarHeader = regexp.MustCompile(`(?:^|[:\-])\s+[|>][+\-0-9]*$`)

func scanYAML(s string) []comment {
	var out []comment
	var block strings.Builder
	inBlock := false
	blockIndent, blockFirst := 0, 0
	flush := func() {
		if inBlock {
			out = append(out, scanShell(block.String(), blockFirst)...)
		}
		inBlock = false
		block.Reset()
	}
	for idx, raw := range strings.Split(s, "\n") {
		line := strings.TrimRight(raw, "\r")
		if inBlock {
			if strings.TrimSpace(line) == "" || leadingSpaces(line) > blockIndent {
				block.WriteString(line + "\n")
				continue
			}
			flush()
		}
		code := line
		if at := yamlCommentAt(line); at >= 0 {
			code = line[:at]
			out = append(out, comment{
				lang:  "yaml",
				start: idx + 1,
				end:   idx + 1,
				text:  line[at:],
				own:   strings.TrimSpace(code) == "",
			})
		}
		if blockScalarHeader.MatchString(strings.TrimRight(code, " \t")) {
			inBlock = true
			blockIndent = keyIndent(code)
			blockFirst = idx + 2
		}
	}
	flush()
	return out
}

func leadingSpaces(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

func keyIndent(line string) int {
	indent := leadingSpaces(line)
	rest := line[indent:]
	for strings.HasPrefix(rest, "- ") {
		trimmed := strings.TrimLeft(rest[1:], " ")
		indent += len(rest) - len(trimmed)
		rest = trimmed
	}
	return indent
}

func yamlCommentAt(line string) int {
	var quote byte
	var sig byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			switch {
			case quote == '"' && c == '\\':
				i++
			case c == quote && quote == '\'' && i+1 < len(line) && line[i+1] == '\'':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			if strings.IndexByte("\x00:-,[{?", sig) >= 0 {
				quote = c
			}
		case '#':
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return i
			}
		}
		if c != ' ' && c != '\t' {
			sig = c
		}
	}
	return -1
}
