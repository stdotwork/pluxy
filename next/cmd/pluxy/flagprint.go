package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

func printFlagDefaults(w io.Writer, fs *flag.FlagSet) {
	fs.VisitAll(func(f *flag.Flag) {
		name, usage := flag.UnquoteUsage(f)
		var b strings.Builder
		fmt.Fprintf(&b, "  --%s", f.Name)
		if name != "" {
			b.WriteString(" " + name)
		}
		if b.Len() <= 4 {
			b.WriteString("\t")
		} else {
			b.WriteString("\n    \t")
		}
		b.WriteString(strings.ReplaceAll(usage, "\n", "\n    \t"))
		switch f.DefValue {
		case "", "false", "0", "0s":
		default:
			fmt.Fprintf(&b, " (default %s)", f.DefValue)
		}
		fmt.Fprintln(w, b.String())
	})
}

func ifMatchHeader(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case v == "", v == "*", strings.HasPrefix(v, `"`), strings.HasPrefix(v, "W/"):
		return v
	}
	return `"` + v + `"`
}
