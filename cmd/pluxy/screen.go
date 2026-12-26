package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type screen struct {
	width, height int
	colours       int
}

const (
	noColours   = 0
	colours256  = 256
	trueColours = 1 << 24
)

var screenOf = func(w io.Writer, getenv func(string) string) screen {
	f, ok := w.(*os.File)
	if !ok || !stdoutIsTerminal(w) {
		return screen{}
	}
	width, height := terminalSize(f)
	if width < 1 {
		return screen{}
	}
	s := screen{width: width, height: height}
	switch {
	case getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" || !terminalTakesColour(f):
	case getenv("COLORTERM") == "truecolor" || getenv("COLORTERM") == "24bit" || getenv("WT_SESSION") != "":
		s.colours = trueColours
	default:
		s.colours = colours256
	}
	return s
}

func (x *invocation) screen() screen {
	if x.json {
		return screen{}
	}
	return screenOf(x.stdout, x.getenv)
}

func (s screen) drawn() bool { return s.width > 0 }

type tone int

const (
	plainTone tone = iota
	quiet
	strong
	good
	warn
	bad
	accent
	picked
)

var toneCodes = map[tone]string{quiet: "2", strong: "1", good: "32", warn: "33", bad: "31", accent: "36", picked: "7"}

type span struct {
	text string
	tone tone
	slot int
}

type line []span

func text(s string) line                 { return line{{text: s}} }
func toned(t tone, s string) line        { return line{{text: s, tone: t}} }
func swatch(slot int, s string) span     { return span{text: s, slot: slot} }
func (l line) with(more ...span) line    { return append(slices.Clone(l), more...) }
func (l line) say(t tone, s string) line { return l.with(span{text: s, tone: t}) }

func (l line) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(escapeTableCell(s.text))
	}
	return b.String()
}

func (l line) width() int {
	n := 0
	for _, s := range l {
		n += textWidth(escapeTableCell(s.text))
	}
	return n
}

var slotColours = [...][3]int{{0xd0, 0x5f, 0x34}, {0x64, 0x72, 0xfe}, {0xe0, 0x4f, 0xa2}, {}, {0x0c, 0x9e, 0x83}, {0xb0, 0x4a, 0xc4}, {0x3f, 0xa6, 0xfd}, {0x8f, 0xa8, 0x2f}}

const plainSlot = 4

func (s screen) paint(p span) string {
	shown := escapeTableCell(p.text)
	if s.colours == noColours || shown == "" {
		return shown
	}
	if p.slot > 0 && p.slot <= len(slotColours) && p.slot != plainSlot {
		c := slotColours[p.slot-1]
		if s.colours == trueColours {
			return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", c[0], c[1], c[2], shown)
		}
		return "\x1b[38;5;" + strconv.Itoa(cubeColour(c)) + "m" + shown + "\x1b[0m"
	}
	if code := toneCodes[p.tone]; code != "" {
		return "\x1b[" + code + "m" + shown + "\x1b[0m"
	}
	return shown
}

func cubeColour(c [3]int) int {
	levels := [...]int{0, 95, 135, 175, 215, 255}
	at := 16
	for i, step := range [...]int{36, 6, 1} {
		best := 0
		for j, l := range levels {
			if abs(l-c[i]) < abs(levels[best]-c[i]) {
				best = j
			}
		}
		at += best * step
	}
	return at
}

func abs(n int) int { return max(n, -n) }

func (s screen) render(l line) string {
	var b strings.Builder
	for _, p := range l {
		b.WriteString(s.paint(p))
	}
	return b.String()
}

func (l line) cut(width int) line {
	if l.width() <= width {
		return l
	}
	if width < 1 {
		return nil
	}
	var out line
	room := width - 1
	for _, s := range l {
		shown := escapeTableCell(s.text)
		if w := textWidth(shown); w <= room {
			out, room = append(out, s), room-w
			continue
		}
		head := cutText(shown, room)
		return append(out, span{text: strings.TrimRight(head, " ") + "…", tone: s.tone, slot: s.slot})
	}
	return out
}

func cutText(s string, width int) string {
	n := 0
	for i, r := range s {
		if n += runeWidth(r); n > width {
			return s[:i]
		}
	}
	return s
}

func (l line) wrap(width int) []line {
	if width < 1 || l.width() <= width {
		return []line{l}
	}
	var out []line
	var row line
	room := width
	put := func(word string, s span) {
		for {
			w := textWidth(word)
			if w <= room {
				row, room = append(row, span{text: word, tone: s.tone, slot: s.slot}), room-w
				return
			}
			if room < width {
				out, row, room = append(out, row), nil, width
				if word = strings.TrimLeft(word, " "); word == "" {
					return
				}
				continue
			}
			head := cutText(word, width)
			if head == "" {
				head = word[:len(string([]rune(word)[:1]))]
			}
			out = append(out, line{{text: head, tone: s.tone, slot: s.slot}})
			if word = word[len(head):]; word == "" {
				return
			}
		}
	}
	for _, s := range l {
		words := breakable(escapeTableCell(s.text))
		if s.tone == accent && textWidth(s.text) <= width {
			words = []string{escapeTableCell(s.text)}
		}
		for _, word := range words {
			put(word, s)
		}
	}
	if len(row) > 0 {
		out = append(out, row)
	}
	return out
}

func breakable(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' && s[i-1] != ' ' || (s[i-1] == ',' || s[i-1] == '/') && s[i] != ' ' {
			out, start = append(out, s[start:i]), i
		}
	}
	return append(out, s[start:])
}

func textWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

var wideRunes = [][2]rune{
	{0x1100, 0x115f}, {0x231a, 0x231b}, {0x2329, 0x232a}, {0x23e9, 0x23ec}, {0x25fd, 0x25fe}, {0x2614, 0x2615}, {0x2648, 0x2653},
	{0x26a1, 0x26a1}, {0x26aa, 0x26ab}, {0x26bd, 0x26be}, {0x26ce, 0x26ce}, {0x26d4, 0x26d4}, {0x2705, 0x2705}, {0x274c, 0x274c},
	{0x2753, 0x2755}, {0x2757, 0x2757}, {0x2b1b, 0x2b1c}, {0x2b50, 0x2b50}, {0x2e80, 0x303e}, {0x3041, 0x33ff}, {0x3400, 0x4dbf},
	{0x4e00, 0x9fff}, {0xa000, 0xa4cf}, {0xa960, 0xa97f}, {0xac00, 0xd7a3}, {0xf900, 0xfaff}, {0xfe30, 0xfe6f}, {0xff00, 0xff60},
	{0xffe0, 0xffe6}, {0x1f300, 0x1f64f}, {0x1f680, 0x1f6ff}, {0x1f900, 0x1faff}, {0x20000, 0x3fffd},
}

func runeWidth(r rune) int {
	switch {
	case r < 0x300:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	}
	if slices.ContainsFunc(wideRunes, func(w [2]rune) bool { return r >= w[0] && r <= w[1] }) {
		return 2
	}
	return 1
}
