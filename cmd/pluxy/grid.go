package main

import (
	"slices"
	"strings"
)

type column struct {
	head   string
	right  bool
	min    int
	drop   int
	wraps  bool
	middle bool
}

const columnGap = 2

func (x *invocation) grid(cols []column, rows [][]line) {
	s := x.screen()
	for _, l := range fitGrid(cols, rows, s.width) {
		x.printf("%s\n", strings.TrimRight(s.render(l), " "))
	}
}

func emptyCell(l line) bool {
	t := strings.TrimSpace(l.plain())
	return t == "" || t == "-"
}

func fitGrid(cols []column, rows [][]line, width int) []line {
	shown := make([]int, 0, len(cols))
	for i := range cols {
		if slices.ContainsFunc(rows, func(r []line) bool { return i < len(r) && !spansGrid(cols, r) && !emptyCell(r[i]) }) {
			shown = append(shown, i)
		}
	}
	natural := func(i int) int {
		w := textWidth(cols[i].head)
		for _, r := range rows {
			if i < len(r) && !spansGrid(cols, r) {
				w = max(w, r[i].width())
			}
		}
		return w
	}
	least := func(i int) int {
		if m := cols[i].min; m > 0 {
			return min(m, natural(i))
		}
		return natural(i)
	}
	total := func(size func(int) int) int {
		n := columnGap * (len(shown) - 1)
		for _, i := range shown {
			n += size(i)
		}
		return n
	}
	for width > 0 && total(least) > width {
		worst := -1
		for at, i := range shown {
			if cols[i].drop > 0 && (worst < 0 || cols[i].drop > cols[shown[worst]].drop) {
				worst = at
			}
		}
		if worst < 0 {
			break
		}
		shown = slices.Delete(shown, worst, worst+1)
	}
	size := map[int]int{}
	for _, i := range shown {
		size[i] = natural(i)
	}
	fitted := func(i int) int { return size[i] }
	for width > 0 && total(fitted) > width {
		widest := -1
		for _, i := range shown {
			if size[i] > least(i) && (widest < 0 || size[i]-least(i) > size[widest]-least(widest)) {
				widest = i
			}
		}
		if widest < 0 {
			break
		}
		size[widest]--
	}
	var out []line
	if slices.ContainsFunc(shown, func(i int) bool { return cols[i].head != "" }) {
		var head []line
		for _, c := range cols {
			head = append(head, toned(quiet, c.head))
		}
		out = append(out, gridRow(cols, shown, size, head)...)
	}
	for _, r := range rows {
		if spansGrid(cols, r) {
			out = append(out, r[0])
			continue
		}
		out = append(out, gridRow(cols, shown, size, r)...)
	}
	return out
}

func spansGrid(cols []column, row []line) bool { return len(row) == 1 && len(cols) > 1 }

func (l line) cutMiddle(width int) line {
	if l.width() <= width || width < 3 {
		return l.cut(width)
	}
	last := l[len(l)-1]
	suffix := []rune(escapeTableCell(last.text))
	start, used := len(suffix), 0
	for start > 0 {
		w := runeWidth(suffix[start-1])
		if used+w > (width-1)/2 {
			break
		}
		used += w
		start--
	}
	last.text = string(suffix[start:])
	return append(l.cut(width-used), last)
}

func gridRow(cols []column, shown []int, size map[int]int, row []line) []line {
	cells := make([][]line, len(shown))
	high := 1
	for at, i := range shown {
		var cell line
		if i < len(row) {
			cell = row[i]
		}
		if cols[i].wraps {
			cells[at] = cell.wrap(size[i])
		} else if cols[i].middle {
			cells[at] = []line{cell.cutMiddle(size[i])}
		} else {
			cells[at] = []line{cell.cut(size[i])}
		}
		high = max(high, len(cells[at]))
	}
	out := make([]line, high)
	for y := range out {
		for at, i := range shown {
			var cell line
			if y < len(cells[at]) {
				cell = cells[at][y]
			}
			pad := span{text: strings.Repeat(" ", max(0, size[i]-cell.width()))}
			if cols[i].right {
				out[y] = append(append(out[y], pad), cell...)
			} else {
				out[y] = append(append(out[y], cell...), pad)
			}
			if at < len(shown)-1 {
				out[y] = append(out[y], span{text: strings.Repeat(" ", columnGap)})
			}
		}
	}
	return out
}

const readableColumn = 14

func (x *invocation) fittedTable(s screen, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	cols := make([]column, len(rows[0]))
	for i, h := range rows[0] {
		cols[i] = column{head: h, min: max(readableColumn, textWidth(h)), wraps: true}
	}
	body := make([][]line, 0, len(rows)-1)
	for _, r := range rows[1:] {
		cells := make([]line, len(r))
		for i, c := range r {
			cells[i] = line{{text: c, tone: wordTone(c)}}
		}
		body = append(body, cells)
	}
	if pairs := len(rows[0]) == 2 && !isHeading(rows[0]); pairs {
		cols = []column{{}, {min: readableColumn, wraps: true}}
		body = append([][]line{{toned(quiet, rows[0][0]), text(rows[0][1])}}, body...)
		for _, r := range body {
			r[0] = toned(quiet, r[0].plain())
		}
	}
	lines := fitGrid(cols, body, s.width)
	if slices.ContainsFunc(lines, func(l line) bool { return l.width() > s.width }) && len(body) > 0 {
		lines = recordLines(cols, body, s.width)
	}
	if len(body) == 0 {
		x.printf("%s\n", s.render(toned(quiet, "Nothing to show.")))
		return
	}
	for _, l := range lines {
		x.printf("%s\n", strings.TrimRight(s.render(l), " "))
	}
}

func isHeading(cells []string) bool {
	return !slices.ContainsFunc(cells, func(c string) bool { return c == "" || strings.ToUpper(c) != c })
}

func recordLines(cols []column, rows [][]line, width int) []line {
	var out []line
	head := 0
	for _, c := range cols {
		head = max(head, textWidth(c.head))
	}
	for at, r := range rows {
		if at > 0 {
			out = append(out, nil)
		}
		for i, cell := range r {
			if emptyCell(cell) {
				continue
			}
			name := cols[i].head
			for y, part := range cell.wrap(max(readableColumn, width-head-columnGap)) {
				if y > 0 {
					name = ""
				}
				row := toned(quiet, name).with(span{text: strings.Repeat(" ", head-textWidth(name)+columnGap)})
				out = append(out, append(row, part...))
			}
		}
	}
	return out
}

func wordTone(s string) tone {
	word, _, _ := strings.Cut(s, " (")
	switch word {
	case "ok", "active", "connected", "online", "yes", "on":
		return good
	case "needs_login", "banned", "broken", "failed", "crashed", "offline", "refused":
		return bad
	case "exhausted", "cooling", "waiting":
		return warn
	case "-", "no", "off", "disabled", "idle":
		return quiet
	}
	return plainTone
}
