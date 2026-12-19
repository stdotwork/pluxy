package main

import (
	"strings"
	"unicode/utf8"
)

type lexer struct {
	s    string
	i    int
	line int
	lang string
	out  []comment
}

func newLexer(s, lang string, line int) *lexer {
	return &lexer{s: s, line: line, lang: lang}
}

func (l *lexer) to(j int) {
	j = min(j, len(l.s))
	if j <= l.i {
		return
	}
	l.line += strings.Count(l.s[l.i:j], "\n")
	l.i = j
}

func (l *lexer) at(p string) bool {
	return strings.HasPrefix(l.s[l.i:], p)
}

func (l *lexer) emit(from, startLine int) {
	text := strings.TrimRight(l.s[from:l.i], "\r")
	lineStart := strings.LastIndexByte(l.s[:from], '\n') + 1
	l.out = append(l.out, comment{
		lang:  l.lang,
		start: startLine,
		end:   l.line,
		text:  text,
		own:   strings.TrimSpace(l.s[lineStart:from]) == "",
	})
}

func (l *lexer) lineComment() {
	from, line := l.i, l.line
	end := strings.IndexByte(l.s[l.i:], '\n')
	if end < 0 {
		end = len(l.s) - l.i
	}
	l.i += end
	l.emit(from, line)
}

func (l *lexer) blockComment(nested bool) {
	from, line := l.i, l.line
	l.i += 2
	depth := 1
	for l.i < len(l.s) && depth > 0 {
		switch {
		case nested && l.at("/*"):
			depth++
			l.i += 2
		case l.at("*/"):
			depth--
			l.i += 2
		case l.s[l.i] == '\n':
			l.line++
			l.i++
		default:
			l.i++
		}
	}
	l.emit(from, line)
}

func (l *lexer) quoted(q byte) {
	l.i++
	for l.i < len(l.s) {
		switch c := l.s[l.i]; {
		case c == '\\':
			l.to(l.i + 2)
		case c == q:
			l.i++
			return
		case c == '\n':
			return
		default:
			l.i++
		}
	}
}

func (l *lexer) word() string {
	from := l.i
	for l.i < len(l.s) && isIdent(l.s[l.i]) {
		l.i++
	}
	return l.s[from:l.i]
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentStart(c byte) bool {
	return isIdent(c) && !(c >= '0' && c <= '9')
}

var regexKeywords = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true,
	"delete": true, "void": true, "throw": true, "case": true, "do": true, "else": true,
	"yield": true, "await": true,
}

func regexAllowed(last byte, word string) bool {
	switch last {
	case 0:
		return true
	case 'a':
		return regexKeywords[word]
	case '0', '"', ')', ']', '}', '<':
		return false
	}
	return true
}

func scanTS(s string) []comment {
	l := newLexer(s, "ts", 1)
	l.tsCode(false)
	return l.out
}

func (l *lexer) tsCode(inTemplate bool) {
	depth := 0
	var last byte
	word := ""
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
		case l.at("//"):
			if l.i >= 2 && l.s[l.i-1] == ':' && isIdent(l.s[l.i-2]) {
				l.i += 2
				last = '/'
				continue
			}
			l.lineComment()
		case l.at("/*"):
			l.blockComment(false)
		case c == '/':
			if regexAllowed(last, word) {
				l.regex()
				last = '0'
			} else {
				l.i++
				last = '/'
			}
		case c == '"' || c == '\'':
			l.quoted(c)
			last = '"'
		case c == '`':
			l.template()
			last = '"'
		case isIdentStart(c):
			word = l.word()
			last = 'a'
		case c >= '0' && c <= '9':
			l.word()
			last = '0'
		case c == '{':
			depth++
			l.i++
			last = c
		case c == '}':
			if inTemplate && depth == 0 {
				return
			}
			depth--
			l.i++
			last = c
		default:
			l.i++
			last = c
		}
		if last != 'a' {
			word = ""
		}
	}
}

func (l *lexer) regex() {
	l.i++
	inClass := false
	for l.i < len(l.s) {
		switch c := l.s[l.i]; {
		case c == '\\':
			l.to(l.i + 2)
		case c == '[':
			inClass = true
			l.i++
		case c == ']':
			inClass = false
			l.i++
		case c == '/' && !inClass:
			l.i++
			return
		case c == '\n':
			return
		default:
			l.i++
		}
	}
}

func (l *lexer) template() {
	l.i++
	for l.i < len(l.s) {
		switch {
		case l.s[l.i] == '\\':
			l.to(l.i + 2)
		case l.s[l.i] == '`':
			l.i++
			return
		case l.at("${"):
			l.i += 2
			l.tsCode(true)
			if l.i < len(l.s) && l.s[l.i] == '}' {
				l.i++
			}
		case l.s[l.i] == '\n':
			l.line++
			l.i++
		default:
			l.i++
		}
	}
}

func scanRust(s string) []comment {
	l := newLexer(s, "rust", 1)
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
		case l.at("//"):
			l.lineComment()
		case l.at("/*"):
			l.blockComment(true)
		case c == '"':
			l.rustString()
		case c == '\'':
			l.rustQuote()
		case isIdentStart(c):
			l.rustWord()
		default:
			l.i++
		}
	}
	return l.out
}

func (l *lexer) rustString() {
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

func (l *lexer) rustWord() {
	w := l.word()
	if w != "r" && w != "br" && w != "cr" {
		return
	}
	j := l.i
	for j < len(l.s) && l.s[j] == '#' {
		j++
	}
	if j >= len(l.s) || l.s[j] != '"' {
		return
	}
	closing := "\"" + l.s[l.i:j]
	end := strings.Index(l.s[j+1:], closing)
	if end < 0 {
		l.to(len(l.s))
		return
	}
	l.to(j + 1 + end + len(closing))
}

func (l *lexer) rustQuote() {
	i := l.i
	if i+1 < len(l.s) && l.s[i+1] == '\\' {
		if i+3 < len(l.s) {
			if end := strings.IndexByte(l.s[i+3:], '\''); end >= 0 && !strings.Contains(l.s[i+3:i+3+end], "\n") {
				l.to(i + 3 + end + 1)
				return
			}
		}
		l.i++
		return
	}
	r, size := utf8.DecodeRuneInString(l.s[min(i+1, len(l.s)):])
	if r != utf8.RuneError && r != '\n' && i+1+size < len(l.s) && l.s[i+1+size] == '\'' {
		l.to(i + 1 + size + 1)
		return
	}
	l.i++
}

func scanCSS(s string) []comment {
	l := newLexer(s, "css", 1)
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
		case l.at("/*"):
			l.blockComment(false)
		case c == '"' || c == '\'':
			l.quoted(c)
		case isIdentStart(c):
			if strings.EqualFold(l.word(), "url") && l.i < len(l.s) && l.s[l.i] == '(' {
				l.cssURL()
			}
		default:
			l.i++
		}
	}
	return l.out
}

func (l *lexer) cssURL() {
	j := l.i + 1
	for j < len(l.s) && (l.s[j] == ' ' || l.s[j] == '\t') {
		j++
	}
	if j >= len(l.s) || l.s[j] == '"' || l.s[j] == '\'' {
		l.i++
		return
	}
	end := strings.IndexByte(l.s[j:], ')')
	if end < 0 {
		l.to(len(l.s))
		return
	}
	l.to(j + end + 1)
}
