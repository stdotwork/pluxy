package main

import (
	"regexp"
	"strings"
)

type heredoc struct {
	delim string
	strip bool
}

var heredocStart = regexp.MustCompile(`^<<(-?)[ \t]*(?:'([A-Za-z_][A-Za-z0-9_]*)'|"([A-Za-z_][A-Za-z0-9_]*)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)

func scanShell(s string, firstLine int) []comment {
	l := newLexer(s, "sh", firstLine)
	var pending []heredoc
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
			for _, h := range pending {
				l.heredocBody(h)
			}
			pending = nil
		case c == '\\':
			l.to(l.i + 2)
		case c == '\'':
			end := strings.IndexByte(l.s[l.i+1:], '\'')
			if end < 0 {
				l.to(len(l.s))
			} else {
				l.to(l.i + 1 + end + 1)
			}
		case c == '"':
			l.shellDouble()
		case c == '$' && l.at("$'"):
			l.i++
			l.shellAnsiC()
		case c == '#' && (l.i == 0 || strings.IndexByte(" \t\n;&|()", l.s[l.i-1]) >= 0):
			l.lineComment()
		case l.at("<<") && !l.at("<<<"):
			if h, n, ok := l.heredocAt(); ok {
				pending = append(pending, h)
				l.i += n
			} else {
				l.i += 2
			}
		default:
			l.i++
		}
	}
	return l.out
}

func (l *lexer) shellDouble() {
	l.i++
	for l.i < len(l.s) {
		switch l.s[l.i] {
		case '\\':
			l.to(l.i + 2)
		case '"':
			l.i++
			return
		case '\n':
			l.line++
			l.i++
		default:
			l.i++
		}
	}
}

func (l *lexer) shellAnsiC() {
	l.i++
	for l.i < len(l.s) {
		switch l.s[l.i] {
		case '\\':
			l.to(l.i + 2)
		case '\'':
			l.i++
			return
		case '\n':
			l.line++
			l.i++
		default:
			l.i++
		}
	}
}

func (l *lexer) heredocAt() (heredoc, int, bool) {
	m := heredocStart.FindStringSubmatch(l.s[l.i:])
	if m == nil {
		return heredoc{}, 0, false
	}
	h := heredoc{delim: m[2] + m[3] + m[4], strip: m[1] == "-"}
	nl := strings.IndexByte(l.s[l.i:], '\n')
	if nl < 0 {
		return heredoc{}, 0, false
	}
	for _, line := range strings.Split(l.s[l.i+nl+1:], "\n") {
		if h.matches(line) {
			return h, len(m[0]), true
		}
	}
	return heredoc{}, 0, false
}

func (h heredoc) matches(line string) bool {
	line = strings.TrimRight(line, "\r")
	if h.strip {
		line = strings.TrimLeft(line, "\t")
	}
	return line == h.delim
}

func (l *lexer) heredocBody(h heredoc) {
	for l.i < len(l.s) {
		end := strings.IndexByte(l.s[l.i:], '\n')
		next := len(l.s)
		line := l.s[l.i:]
		if end >= 0 {
			next = l.i + end + 1
			line = l.s[l.i : l.i+end]
		}
		l.to(next)
		if h.matches(line) {
			return
		}
	}
}
