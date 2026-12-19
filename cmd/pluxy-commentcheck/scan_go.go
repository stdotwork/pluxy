package main

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
)

func scanGo(path, s string) []comment {
	fset := token.NewFileSet()
	f := fset.AddFile(path, fset.Base(), len(s))
	var sc scanner.Scanner
	sc.Init(f, []byte(s), nil, scanner.ScanComments)
	var out []comment
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			return out
		}
		if tok != token.COMMENT {
			continue
		}
		p := fset.Position(pos)
		lineStart := strings.LastIndexByte(s[:f.Offset(pos)], '\n') + 1
		out = append(out, comment{
			lang:  "go",
			start: p.Line,
			end:   p.Line + strings.Count(lit, "\n"),
			text:  lit,
			own:   strings.TrimSpace(s[lineStart:f.Offset(pos)]) == "",
		})
	}
}

func goDocTargets(path, s string) map[int]bool {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, path, s, parser.SkipObjectResolution)
	targets := map[int]bool{}
	if file == nil {
		return targets
	}
	line := func(p token.Pos) int { return fset.Position(p).Line }
	if file.Name.Name == "main" {
		return targets
	}
	targets[line(file.Package)] = true
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() && (d.Recv == nil || exportedReceiver(d.Recv)) {
				targets[line(d.Pos())] = true
			}
		case *ast.GenDecl:
			anyExported := false
			for _, spec := range d.Specs {
				exported := false
				switch sp := spec.(type) {
				case *ast.TypeSpec:
					exported = sp.Name.IsExported()
					if exported {
						markMembers(sp.Type, line, targets)
					}
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						exported = exported || n.IsExported()
					}
				}
				if exported {
					anyExported = true
					targets[line(spec.Pos())] = true
				}
			}
			if anyExported {
				targets[line(d.Pos())] = true
			}
		}
	}
	return targets
}

func exportedReceiver(recv *ast.FieldList) bool {
	if len(recv.List) == 0 {
		return false
	}
	t := recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.IsExported()
		default:
			return false
		}
	}
}

func markMembers(t ast.Expr, line func(token.Pos) int, targets map[int]bool) {
	var fields *ast.FieldList
	switch x := t.(type) {
	case *ast.StructType:
		fields = x.Fields
	case *ast.InterfaceType:
		fields = x.Methods
	}
	if fields == nil {
		return
	}
	for _, f := range fields.List {
		for _, n := range f.Names {
			if n.IsExported() {
				targets[line(f.Pos())] = true
			}
		}
	}
}
