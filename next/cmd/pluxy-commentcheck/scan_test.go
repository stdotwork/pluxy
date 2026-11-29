package main

import (
	"reflect"
	"testing"
)

type scanCase struct {
	name string
	lang string
	src  string
	want []string
}

func texts(cs []comment) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.text)
	}
	return out
}

func TestScanFindsOnlyComments(t *testing.T) {
	cases := []scanCase{
		{"go string and raw string", "go", "x := \"// no\"\ny := \"`// no`\"\nz := `// no` // yes\n", []string{"// yes"}},
		{"go rune and block", "go", "r := '/'\n/* a\nb */\nvar x int // c\n", []string{"/* a\nb */", "// c"}},
		{"ts url in string", "ts", "const a = \"http://x\"; // real\n", []string{"// real"}},
		{"ts quotes hold comment markers", "ts", "const a = \"// no\"; const b = '/* no */';\n", nil},
		{"ts template text and expression", "ts", "const a = `x // y ${b /* in */ + `n // z`} // w`;\n", []string{"/* in */"}},
		{"ts regex with slashes", "ts", "const r = /\\/\\//; // after\n", []string{"// after"}},
		{"ts regex class", "ts", "const r = /[/*]/; // c\n", []string{"// c"}},
		{"ts division", "ts", "const a = b / 2 / c; // c\n", []string{"// c"}},
		{"ts bare url in jsx text", "ts", "const a = <p>see http://x.y</p>;\n", nil},
		{"ts jsx apostrophe", "ts", "const a = <p>Don't</p>;\n// c\n", []string{"// c"}},
		{"ts jsx closing tag", "ts", "const a = <p>x</p>; // c\n", []string{"// c"}},
		{"ts jsx comment", "ts", "const a = <p>{/* c */}</p>;\n", []string{"/* c */"}},
		{"css url unquoted", "css", "a { background: url(http://x/y.png); } /* c */\n", []string{"/* c */"}},
		{"css string", "css", "a { content: \"/* no */\"; }\n", nil},
		{"rust raw string", "rust", "let a = r#\"// no \" // still\"#; // c\n", []string{"// c"}},
		{"rust byte string and char", "rust", "let a = b\"//\"; let q = '\"'; let s = '/'; // c\n", []string{"// c"}},
		{"rust lifetime", "rust", "fn f<'a>(x: &'a str) {} // c\n", []string{"// c"}},
		{"rust escaped quote", "rust", "let a = \"\\\" // no\"; // c\n", []string{"// c"}},
		{"rust nested block", "rust", "/* a /* b */ c */ let x = 1;\n", []string{"/* a /* b */ c */"}},
		{"rust doc", "rust", "/// d\npub fn f() {}\n", []string{"/// d"}},
		{"sh quotes", "sh", "echo \"a # b\" 'c # d' # e\n", []string{"# e"}},
		{"sh expansions", "sh", "echo ${#arr[@]} $# a#b\n", nil},
		{"sh escaped hash", "sh", "echo a\\#b # c\n", []string{"# c"}},
		{"sh ansi-c", "sh", "x=$'a\\'#b' # c\n", []string{"# c"}},
		{"sh heredoc body", "sh", "cat <<EOF\n# not\nEOF\n# c\n", []string{"# c"}},
		{"sh quoted indented heredoc", "sh", "cat <<-'EOF'\n\t# not\n\tEOF\n# c\n", []string{"# c"}},
		{"sh unterminated heredoc", "sh", "cat <<EOF\n# c\n", []string{"# c"}},
		{"sh shift", "sh", "echo $(( 1 << 2 ))\n# c\n", []string{"# c"}},
		{"yaml quoted hash", "yaml", "name: \"a # b\" # c\n", []string{"# c"}},
		{"yaml hash inside word", "yaml", "run: echo a#b\n", nil},
		{"yaml single quote escape", "yaml", "a: 'it''s # x'\n", nil},
		{"yaml apostrophe in plain scalar", "yaml", "msg: don't # c\n", []string{"# c"}},
		{"yaml block scalar is shell", "yaml", "run: |\n  echo \"#x\" # c\n  # d\nnext: 1 # e\n", []string{"# c", "# d", "# e"}},
		{"yaml list block scalar", "yaml", "steps:\n  - run: |\n      echo ${#x}\n    name: y # c\n", []string{"# c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := texts(scanComments(tc.lang, "f", tc.src))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("comments = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestScanLines(t *testing.T) {
	cs := scanComments("ts", "f.ts", "a;\n/* x\ny */\nb; // c\n// d\n")
	want := []comment{
		{lang: "ts", start: 2, end: 3, text: "/* x\ny */", own: true},
		{lang: "ts", start: 4, end: 4, text: "// c", own: false},
		{lang: "ts", start: 5, end: 5, text: "// d", own: true},
	}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("comments = %+v, want %+v", cs, want)
	}
	sh := scanComments("yaml", ".github/x.yml", "a: 1\nrun: |\n  x\n  # in block\nb: 2 # after\n")
	if len(sh) != 2 || sh[0].start != 4 || sh[1].start != 5 && sh[0].start != 5 {
		t.Fatalf("yaml block line numbers wrong: %+v", sh)
	}
}

func TestGroupsJoinAdjacentOwnLineComments(t *testing.T) {
	cs := scanComments("go", "x.go", "package x\n\n// a\n// b\n\n// c\nvar x int // d\n// e\n")
	var sizes []int
	for _, g := range groupComments(cs) {
		sizes = append(sizes, len(g.comments))
	}
	if !reflect.DeepEqual(sizes, []int{2, 1, 1, 1}) {
		t.Fatalf("group sizes = %v, want [2 1 1 1]", sizes)
	}
}
