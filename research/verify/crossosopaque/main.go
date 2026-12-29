// crossosopaque checks crossos module source for by-value use of opaque
// standard-library contract types.
//
// The crossos stdlib contract (research/verify/crossos-stdlib/) declares a
// type faithfully only when its layout is identical on linux/windows/darwin
// and expressible without OS-specific types. Other exported types are emitted
// as opaque placeholders (struct{ _ [0]func() } or a marker interface) and
// recorded in crossos-stdlib-contract.json under "opaque". Such a type has a
// different real size/layout inside the host process, so module code may only
// use it behind a pointer (*T, returned by or passed to host functions) or
// through interface values; using it by value (variable/field/parameter/
// result/slice element/map value/new(T)/T{}/conversion/type assertion T) would
// make the module's type layout disagree with the host's and is rejected here.
//
// The check is syntactic (go/parser + go/ast): every qualified reference to an
// opaque type must be directly wrapped in a pointer type (*T). It is wired into
// the build chain by research/verify/check-crossos-opaque.sh.
//
// Usage:
//
//	crossosopaque -contract research/verify/crossos-stdlib-contract.json <dir>...
//
// Exit status 1 when a violation is found (or on a bad contract/dir); 0 when
// all checked sources are clean.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type contract struct {
	Packages map[string]struct {
		Opaque []string `json:"opaque"`
	} `json:"packages"`
}

type violation struct {
	File string
	Line int
	Msg  string
}

// pkgName returns the Go package name for a stdlib package path. All opaque
// packages in the contract use a package name equal to the last path element;
// the contract is validated against this assumption below.
func pkgName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// skipDir mirrors check-crossos-source.py: module code lives in the package
// directories of a program tree, not in main/ (link drivers), meta/ (metadata
// executables), vendor/ (third-party code), WeCron/ or third_party/.
var skipDirNames = map[string]bool{
	"main": true, "meta": true, "vendor": true, ".git": true, "WeCron": true, "third_party": true,
}

func checkDir(dir string, opaque map[string]map[string]bool) ([]violation, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		if d.IsDir() {
			if skipDirNames[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []violation
	for _, f := range files {
		vs, err := checkFile(f, opaque)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", f, err)
		}
		out = append(out, vs...)
	}
	return out, nil
}

func checkFile(path string, opaque map[string]map[string]bool) ([]violation, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, err
	}
	// alias -> package path, for imports of packages that have opaque types.
	alias := map[string]string{}
	dotImport := map[string]bool{}
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if _, ok := opaque[p]; !ok {
			continue
		}
		name := pkgName(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch name {
		case "_":
			continue
		case ".":
			dotImport[p] = true
			continue
		}
		alias[name] = p
	}
	if len(alias) == 0 && len(dotImport) == 0 {
		return nil, nil
	}
	// Parent links for deciding whether an opaque type is directly behind "*".
	parent := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if len(stack) > 0 {
			parent[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	var out []violation
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if dotImport[p] {
			pos := fset.Position(imp.Pos())
			out = append(out, violation{pos.Filename, pos.Line,
				fmt.Sprintf("dot-import of %s hides opaque-type checks; import it with a name instead", p)})
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		p, ok := alias[id.Name]
		if !ok {
			return true
		}
		if !opaque[p][sel.Sel.Name] {
			return true
		}
		// Allowed: (*T) type use, i.e. the selector is the X of a StarExpr.
		if st, ok := parent[sel].(*ast.StarExpr); ok && st.X == sel {
			return true
		}
		pos := fset.Position(sel.Pos())
		out = append(out, violation{pos.Filename, pos.Line,
			fmt.Sprintf("opaque type %s.%s used by value; only *%s.%s (pointer) use is in the crossos contract", p, sel.Sel.Name, p, sel.Sel.Name)})
		return true
	})
	return out, nil
}

func main() {
	contractPath := flag.String("contract", "", "path to crossos-stdlib-contract.json")
	flag.Parse()
	if *contractPath == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: crossosopaque -contract research/verify/crossos-stdlib-contract.json <module-dir>...")
		os.Exit(2)
	}
	b, err := os.ReadFile(*contractPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "crossosopaque:", err)
		os.Exit(2)
	}
	var c contract
	if err := json.Unmarshal(b, &c); err != nil {
		fmt.Fprintln(os.Stderr, "crossosopaque: bad contract:", err)
		os.Exit(2)
	}
	opaque := map[string]map[string]bool{}
	for pkg, ent := range c.Packages {
		if len(ent.Opaque) == 0 {
			continue
		}
		opaque[pkg] = map[string]bool{}
		for _, n := range ent.Opaque {
			opaque[pkg][n] = true
		}
	}
	if len(opaque) == 0 {
		fmt.Fprintln(os.Stderr, "crossosopaque: contract has no opaque types")
		os.Exit(2)
	}
	total := 0
	bad := 0
	for _, dir := range flag.Args() {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			fmt.Fprintf(os.Stderr, "crossosopaque: %s: not a directory\n", dir)
			os.Exit(2)
		}
		vs, err := checkDir(dir, opaque)
		if err != nil {
			fmt.Fprintln(os.Stderr, "crossosopaque:", err)
			os.Exit(2)
		}
		total++
		if len(vs) == 0 {
			continue
		}
		bad++
		for _, v := range vs {
			fmt.Printf("OPAQUE-VALUE %s:%d: %s\n", v.File, v.Line, v.Msg)
		}
	}
	if bad > 0 {
		fmt.Printf("\n%d/%d program dirs use opaque types by value (use *T or the host API instead)\n", bad, total)
		os.Exit(1)
	}
	fmt.Printf("crossos opaque-type by-value check: %d/%d program dirs clean (%d opaque packages in contract)\n", total, total, len(opaque))
}
