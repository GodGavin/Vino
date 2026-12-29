package main

// Generic functions and methods in the crossos stdlib contract.
//
// The compiler rejects bodyless generic functions ("generic function is missing
// function body"): generics are instantiated at the call site, so the module
// needs a real body. For the crossos contract we therefore copy the real
// implementation of exported generic functions and of methods on generic types
// from the reference (linux) standard library source, together with the
// unexported generic helpers they need.
//
// Non-generic helpers referenced by the copied code are emitted as bodyless
// declarations instead of copying their bodies: like every other non-generic
// stdlib function they are resolved to the host's own stdlib symbols at load
// time (the host manifest carries all defined stdlib symbols). Unexported
// types referenced by the copied code are emitted with their real definition
// so field layouts match the host.
//
// A generic item is only included when its source is identical on
// linux/windows/darwin; OS-specific generic items stay omitted with a reason.
// If a package's generic source does not compile in the stub (e.g. it depends
// on assembly or //go:linkname internals that cannot be expressed), the item
// stays omitted with the reason recorded in the contract.

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

type srcDecl struct {
	kind string // func | method | type | var | const
	name string // for methods: "RecvBase.Method"
	file *ast.File
	decl ast.Decl
	spec ast.Spec // for GenDecl-based decls (type/var/const)
}

type srcPkg struct {
	fset    *token.FileSet
	files   []*ast.File
	funcs   map[string]*srcDecl
	methods map[string]*srcDecl
	types   map[string]*srcDecl
	values  map[string]*srcDecl
	imports map[*ast.File]map[string]string
}

func lastPathElem(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

func recvBaseName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	t := fl.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// recvGeneric reports whether a method receiver is a generic type instantiation
// (e.g. *HashTrieMap[K, V]).
func recvGeneric(fl *ast.FieldList) bool {
	if fl == nil || len(fl.List) == 0 {
		return false
	}
	t := fl.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.IndexExpr, *ast.IndexListExpr:
			return true
		default:
			return false
		}
	}
}

// loadSrcPkg parses the Go files of importPath that are selected for goos.
func loadSrcPkg(goroot, importPath, goos string) (*srcPkg, error) {
	dir := filepath.Join(goroot, "src", filepath.FromSlash(importPath))
	ctx := build.Default
	ctx.GOROOT = goroot
	ctx.GOOS = goos
	ctx.GOARCH = "amd64"
	ctx.CgoEnabled = false
	ctx.Compiler = "gc"
	bp, err := ctx.ImportDir(dir, 0)
	if err != nil {
		return nil, err
	}
	p := &srcPkg{
		fset:    token.NewFileSet(),
		funcs:   map[string]*srcDecl{},
		methods: map[string]*srcDecl{},
		types:   map[string]*srcDecl{},
		values:  map[string]*srcDecl{},
		imports: map[*ast.File]map[string]string{},
	}
	names := append([]string(nil), bp.GoFiles...)
	sort.Strings(names)
	for _, n := range names {
		f, err := parser.ParseFile(p.fset, filepath.Join(dir, n), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		p.files = append(p.files, f)
		imp := map[string]string{}
		for _, is := range f.Imports {
			path := strings.Trim(is.Path.Value, `"`)
			name := lastPathElem(path)
			if is.Name != nil {
				name = is.Name.Name
			}
			if name == "_" || name == "." || name == "" {
				continue
			}
			imp[name] = path
		}
		p.imports[f] = imp
		for _, d := range f.Decls {
			switch dd := d.(type) {
			case *ast.FuncDecl:
				if dd.Recv == nil {
					p.funcs[dd.Name.Name] = &srcDecl{kind: "func", name: dd.Name.Name, file: f, decl: dd}
					continue
				}
				base := recvBaseName(dd.Recv)
				if base != "" {
					key := base + "." + dd.Name.Name
					p.methods[key] = &srcDecl{kind: "method", name: key, file: f, decl: dd}
				}
			case *ast.GenDecl:
				for _, s := range dd.Specs {
					switch sp := s.(type) {
					case *ast.TypeSpec:
						p.types[sp.Name.Name] = &srcDecl{kind: "type", name: sp.Name.Name, file: f, decl: dd, spec: sp}
					case *ast.ValueSpec:
						kind := "var"
						if dd.Tok == token.CONST {
							kind = "const"
						}
						for _, nm := range sp.Names {
							if nm.Name == "_" {
								continue
							}
							p.values[nm.Name] = &srcDecl{kind: kind, name: nm.Name, file: f, decl: dd, spec: sp}
						}
					}
				}
			}
		}
	}
	return p, nil
}

// declPrint returns the printed source of a declaration with import
// qualifiers normalized (package names replaced by their import paths), so the
// text can be compared across GOOS builds.
func (p *srcPkg) declPrint(d *srcDecl) string {
	if d == nil {
		return ""
	}
	cp := copyDecl(d.decl, d.spec)
	normalizeImports(cp, p.imports[d.file])
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, p.fset, cp)
	return buf.String()
}

// copyDecl returns a copy of a declaration so that import rewriting does not
// mutate the parsed tree shared with other lookups.
func copyDecl(d ast.Decl, spec ast.Spec) ast.Decl {
	switch dd := d.(type) {
	case *ast.FuncDecl:
		cp := *dd
		cp.Doc = nil
		if dd.Body != nil {
			cp.Body = cloneBlock(dd.Body)
		} else {
			cp.Body = nil
		}
		if dd.Recv != nil {
			cp.Recv = cloneFieldList(dd.Recv)
		}
		if dd.Type != nil {
			cp.Type = cloneNode(dd.Type).(*ast.FuncType)
		}
		return &cp
	case *ast.GenDecl:
		gd := &ast.GenDecl{Tok: dd.Tok, Lparen: dd.Lparen, Rparen: dd.Rparen}
		if spec != nil {
			gd.Specs = []ast.Spec{cloneNode(spec).(ast.Spec)}
		} else {
			for _, sp := range dd.Specs {
				gd.Specs = append(gd.Specs, cloneNode(sp).(ast.Spec))
			}
		}
		return gd
	}
	return d
}

func cloneBlock(b *ast.BlockStmt) *ast.BlockStmt {
	if b == nil {
		return nil
	}
	return cloneNode(b).(*ast.BlockStmt)
}

// cloneNode is a recursive clone of the AST node kinds used in declarations.
func cloneNode(n ast.Node) ast.Node {
	if n == nil {
		return nil
	}
	if v := reflect.ValueOf(n); v.Kind() == reflect.Ptr && v.IsNil() {
		return nil
	}
	switch x := n.(type) {
	case *ast.BlockStmt:
		c := &ast.BlockStmt{Lbrace: x.Lbrace, Rbrace: x.Rbrace}
		for _, s := range x.List {
			if s == nil {
				continue
			}
			c.List = append(c.List, cloneNode(s).(ast.Stmt))
		}
		return c
	case *ast.ExprStmt:
		return &ast.ExprStmt{X: cloneNode(x.X).(ast.Expr)}
	case *ast.AssignStmt:
		c := &ast.AssignStmt{TokPos: x.TokPos, Tok: x.Tok}
		for _, e := range x.Lhs {
			if e == nil {
				continue
			}
			c.Lhs = append(c.Lhs, cloneNode(e).(ast.Expr))
		}
		for _, e := range x.Rhs {
			if e == nil {
				continue
			}
			c.Rhs = append(c.Rhs, cloneNode(e).(ast.Expr))
		}
		return c
	case *ast.ReturnStmt:
		c := &ast.ReturnStmt{Return: x.Return}
		for _, e := range x.Results {
			if e == nil {
				continue
			}
			c.Results = append(c.Results, cloneNode(e).(ast.Expr))
		}
		return c
	case *ast.IfStmt:
		c := &ast.IfStmt{If: x.If, Init: cloneStmt(x.Init), Cond: cloneExpr(x.Cond), Body: cloneBlock(x.Body)}
		if x.Else != nil {
			c.Else = cloneNode(x.Else).(ast.Stmt)
		}
		return c
	case *ast.ForStmt:
		return &ast.ForStmt{For: x.For, Init: cloneStmt(x.Init), Cond: cloneExpr(x.Cond), Post: cloneStmt(x.Post), Body: cloneBlock(x.Body)}
	case *ast.RangeStmt:
		return &ast.RangeStmt{For: x.For, Key: cloneExpr(x.Key), Value: cloneExpr(x.Value), TokPos: x.TokPos, Tok: x.Tok, X: cloneNode(x.X).(ast.Expr), Body: cloneBlock(x.Body)}
	case *ast.SwitchStmt:
		return &ast.SwitchStmt{Switch: x.Switch, Init: cloneStmt(x.Init), Tag: cloneExpr(x.Tag), Body: cloneBlock(x.Body)}
	case *ast.TypeSwitchStmt:
		return &ast.TypeSwitchStmt{Switch: x.Switch, Init: cloneStmt(x.Init), Assign: cloneStmt(x.Assign), Body: cloneBlock(x.Body)}
	case *ast.CaseClause:
		c := &ast.CaseClause{Case: x.Case, Colon: x.Colon}
		for _, e := range x.List {
			if e == nil {
				continue
			}
			c.List = append(c.List, cloneNode(e).(ast.Expr))
		}
		for _, s := range x.Body {
			if s == nil {
				continue
			}
			c.Body = append(c.Body, cloneNode(s).(ast.Stmt))
		}
		return c
	case *ast.BranchStmt:
		c := *x
		return &c
	case *ast.LabeledStmt:
		return &ast.LabeledStmt{Label: cloneNode(x.Label).(*ast.Ident), Colon: x.Colon, Stmt: cloneStmt(x.Stmt)}
	case *ast.DeclStmt:
		return &ast.DeclStmt{Decl: copyDecl(x.Decl, nil)}
	case *ast.GoStmt:
		return &ast.GoStmt{Go: x.Go, Call: cloneNode(x.Call).(*ast.CallExpr)}
	case *ast.DeferStmt:
		return &ast.DeferStmt{Defer: x.Defer, Call: cloneNode(x.Call).(*ast.CallExpr)}
	case *ast.SendStmt:
		return &ast.SendStmt{Chan: cloneNode(x.Chan).(ast.Expr), Arrow: x.Arrow, Value: cloneNode(x.Value).(ast.Expr)}
	case *ast.IncDecStmt:
		return &ast.IncDecStmt{X: cloneNode(x.X).(ast.Expr), TokPos: x.TokPos, Tok: x.Tok}
	case *ast.EmptyStmt:
		return &ast.EmptyStmt{Semicolon: x.Semicolon}
	case *ast.BasicLit:
		c := *x
		return &c
	case *ast.Ident:
		c := *x
		return &c
	case *ast.SelectorExpr:
		return &ast.SelectorExpr{X: cloneNode(x.X).(ast.Expr), Sel: cloneNode(x.Sel).(*ast.Ident)}
	case *ast.CallExpr:
		c := &ast.CallExpr{Fun: cloneNode(x.Fun).(ast.Expr), Ellipsis: x.Ellipsis}
		for _, a := range x.Args {
			if a == nil {
				continue
			}
			c.Args = append(c.Args, cloneNode(a).(ast.Expr))
		}
		return c
	case *ast.StarExpr:
		return &ast.StarExpr{Star: x.Star, X: cloneNode(x.X).(ast.Expr)}
	case *ast.UnaryExpr:
		return &ast.UnaryExpr{OpPos: x.OpPos, Op: x.Op, X: cloneNode(x.X).(ast.Expr)}
	case *ast.BinaryExpr:
		return &ast.BinaryExpr{X: cloneNode(x.X).(ast.Expr), OpPos: x.OpPos, Op: x.Op, Y: cloneNode(x.Y).(ast.Expr)}
	case *ast.ParenExpr:
		return &ast.ParenExpr{Lparen: x.Lparen, X: cloneNode(x.X).(ast.Expr), Rparen: x.Rparen}
	case *ast.IndexExpr:
		return &ast.IndexExpr{X: cloneNode(x.X).(ast.Expr), Lbrack: x.Lbrack, Index: cloneNode(x.Index).(ast.Expr), Rbrack: x.Rbrack}
	case *ast.IndexListExpr:
		c := &ast.IndexListExpr{X: cloneNode(x.X).(ast.Expr), Lbrack: x.Lbrack, Rbrack: x.Rbrack}
		for _, e := range x.Indices {
			c.Indices = append(c.Indices, cloneNode(e).(ast.Expr))
		}
		return c
	case *ast.SliceExpr:
		return &ast.SliceExpr{X: cloneNode(x.X).(ast.Expr), Lbrack: x.Lbrack, Low: cloneExpr(x.Low), High: cloneExpr(x.High), Max: cloneExpr(x.Max), Slice3: x.Slice3, Rbrack: x.Rbrack}
	case *ast.TypeAssertExpr:
		return &ast.TypeAssertExpr{X: cloneNode(x.X).(ast.Expr), Lparen: x.Lparen, Type: cloneExpr(x.Type), Rparen: x.Rparen}
	case *ast.CompositeLit:
		c := &ast.CompositeLit{Type: cloneExpr(x.Type), Lbrace: x.Lbrace, Rbrace: x.Rbrace}
		for _, e := range x.Elts {
			if e == nil {
				continue
			}
			c.Elts = append(c.Elts, cloneNode(e).(ast.Expr))
		}
		return c
	case *ast.KeyValueExpr:
		return &ast.KeyValueExpr{Key: cloneNode(x.Key).(ast.Expr), Colon: x.Colon, Value: cloneNode(x.Value).(ast.Expr)}
	case *ast.FuncLit:
		return &ast.FuncLit{Type: cloneNode(x.Type).(*ast.FuncType), Body: cloneBlock(x.Body)}
	case *ast.FuncType:
		return &ast.FuncType{Func: x.Func, TypeParams: cloneFieldList(x.TypeParams), Params: cloneFieldList(x.Params), Results: cloneFieldList(x.Results)}
	case *ast.FieldList:
		return cloneFieldList(x)
	case *ast.Field:
		c := &ast.Field{Type: cloneExpr(x.Type), Tag: x.Tag}
		for _, n := range x.Names {
			c.Names = append(c.Names, cloneNode(n).(*ast.Ident))
		}
		return c
	case *ast.ArrayType:
		return &ast.ArrayType{Lbrack: x.Lbrack, Len: cloneExpr(x.Len), Elt: cloneNode(x.Elt).(ast.Expr)}
	case *ast.MapType:
		return &ast.MapType{Map: x.Map, Key: cloneNode(x.Key).(ast.Expr), Value: cloneNode(x.Value).(ast.Expr)}
	case *ast.ChanType:
		return &ast.ChanType{Begin: x.Begin, Arrow: x.Arrow, Dir: x.Dir, Value: cloneNode(x.Value).(ast.Expr)}
	case *ast.Ellipsis:
		return &ast.Ellipsis{Ellipsis: x.Ellipsis, Elt: cloneExpr(x.Elt)}
	case *ast.InterfaceType:
		return &ast.InterfaceType{Interface: x.Interface, Methods: cloneFieldList(x.Methods)}
	case *ast.StructType:
		return &ast.StructType{Struct: x.Struct, Fields: cloneFieldList(x.Fields)}
	case *ast.ValueSpec:
		c := &ast.ValueSpec{Type: cloneExpr(x.Type)}
		for _, n := range x.Names {
			c.Names = append(c.Names, cloneNode(n).(*ast.Ident))
		}
		for _, v := range x.Values {
			c.Values = append(c.Values, cloneNode(v).(ast.Expr))
		}
		return c
	case *ast.TypeSpec:
		return &ast.TypeSpec{Name: cloneNode(x.Name).(*ast.Ident), TypeParams: cloneFieldList(x.TypeParams), Assign: x.Assign, Type: cloneNode(x.Type).(ast.Expr)}
	}
	return n
}

func cloneExpr(e ast.Expr) ast.Expr {
	if e == nil {
		return nil
	}
	return cloneNode(e).(ast.Expr)
}

func cloneStmt(s ast.Stmt) ast.Stmt {
	if s == nil {
		return nil
	}
	return cloneNode(s).(ast.Stmt)
}

func cloneFieldList(fl *ast.FieldList) *ast.FieldList {
	if fl == nil {
		return nil
	}
	c := &ast.FieldList{Opening: fl.Opening, Closing: fl.Closing}
	for _, f := range fl.List {
		c.List = append(c.List, cloneNode(f).(*ast.Field))
	}
	return c
}

// normalizeImports rewrites selectors X.Sel where X is an imported package name
// into "<importpath>.Sel", so declarations compare equal across GOOS builds
// regardless of local import aliases.
func normalizeImports(n ast.Node, imps map[string]string) {
	ast.Inspect(n, func(nd ast.Node) bool {
		sel, ok := nd.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if path, ok := imps[id.Name]; ok {
			id.Name = path
		}
		return true
	})
}

// rewriteImportsForStub rewrites selectors X.Sel where X is an imported package
// name into the stub's import alias for that package (registering the import).
func (g *pkgGen) rewriteImportsForStub(n ast.Node, imps map[string]string) {
	ast.Inspect(n, func(nd ast.Node) bool {
		sel, ok := nd.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		path, ok := imps[id.Name]
		if !ok {
			return true
		}
		if path == g.path {
			return true
		}
		id.Name = g.importAlias(path)
		return true
	})
}

// importAlias returns (registering if needed) the stub import alias for path.
func (g *pkgGen) importAlias(path string) string {
	if a, ok := g.imports[path]; ok {
		return a
	}
	base := "p_" + strings.NewReplacer("/", "_", "-", "_", ".", "_").Replace(path)
	a := base
	for i := 1; ; i++ {
		if _, used := g.aliases[a]; !used {
			break
		}
		a = base + "_" + itoa(i)
	}
	g.imports[path] = a
	g.aliases[a] = path
	return a
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// linknameOf returns the //go:linkname directive lines in a function's doc
// comment (the directive must be preserved when the body is not copied, so the
// bodyless declaration refers to the real symbol).
func linknameOf(fd *ast.FuncDecl) []string {
	if fd == nil || fd.Doc == nil {
		return nil
	}
	var out []string
	for _, c := range fd.Doc.List {
		t := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if strings.HasPrefix(t, "go:linkname ") {
			out = append(out, "//"+t)
		}
	}
	return out
}

// emitGenericsFromSource copies real bodies for exported generic functions and
// methods on exported generic types (plus the generic helpers they need), and
// emits bodyless declarations for the non-generic helpers they reference.
// skipGeneric lists packages whose generic items stay omitted (their real
// source cannot be expressed in the cross-OS contract: OS-dependent constants,
// runtime/assembly internals, ...). Set with -skipgeneric.
var skipGeneric = map[string]bool{}

// emptyPkgs maps packages without export data (test-only or data-only) to the
// package name used for an empty stub. Set with -emptypkgs.
var emptyPkgs = map[string]string{}

// emitRuntimeAddCleanup writes the crossos-contract body of runtime.AddCleanup.
//
// AddCleanup is generic (it must be instantiated in the module), but its real
// source walks runtime-internal structures (mspan, gcCleanups, ...) whose type
// graph depends on OS-specific constants, so it cannot be copied verbatim into
// a cross-OS stub. The contract body keeps the runtime's core: it boxes the
// argument, passes the cleanup closure through the same cleanupFn layout the
// host runtime expects, and registers it with the host's own non-generic
// runtime.addCleanup (resolved through the host manifest). The debug/overlap
// validations of the native implementation are runtime-internal and are not
// part of the crossos contract.
func (g *pkgGen) emitRuntimeAddCleanup(ent *pkgEntry) {
	abi := g.importAlias("internal/abi")
	uns := g.importAlias("unsafe")
	var b strings.Builder
	if !g.declared["funcval"] {
		g.declared["funcval"] = true
		b.WriteString("type funcval struct {\n\tfn uintptr\n}\n\n")
	}
	if !g.declared["cleanupFn"] {
		g.declared["cleanupFn"] = true
		b.WriteString("type cleanupFn struct {\n\tcall func(*funcval, " + uns + ".Pointer)\n\tfn   *funcval\n\targ  " + uns + ".Pointer\n}\n\n")
	}
	if !g.funcsDeclared["callCleanup"] {
		g.funcsDeclared["callCleanup"] = true
		b.WriteString("func callCleanup[T any](fn *funcval, arg " + uns + ".Pointer) {\n\tcleanup := *(*func(T))(" + uns + ".Pointer(&fn))\n\tcleanup(*(*T)(arg))\n}\n\n")
	}
	if !g.funcsDeclared["addCleanup"] {
		g.funcsDeclared["addCleanup"] = true
		b.WriteString("func addCleanup(p " + uns + ".Pointer, c cleanupFn) uint64\n\n")
	}
	b.WriteString("func AddCleanup[T, S any](ptr *T, cleanup func(S), arg S) Cleanup {\n")
	b.WriteString("\tif ptr == nil {\n\t\tpanic(\"runtime.AddCleanup: ptr is nil\")\n\t}\n")
	b.WriteString("\tptr = " + abi + ".Escape(ptr)\n")
	b.WriteString("\tcleanup = " + abi + ".Escape(cleanup)\n")
	b.WriteString("\targv := new(S)\n\t*argv = arg\n")
	b.WriteString("\tid := addCleanup(" + uns + ".Pointer(ptr), cleanupFn{\n")
	b.WriteString("\t\tcall: callCleanup[S],\n")
	b.WriteString("\t\tfn:   *(**funcval)(" + uns + ".Pointer(&cleanup)),\n")
	b.WriteString("\t\targ:  " + uns + ".Pointer(argv),\n")
	b.WriteString("\t})\n")
	b.WriteString("\treturn Cleanup{id: id, ptr: uintptr(" + uns + ".Pointer(ptr))}\n}")
	g.decls = append(g.decls, b.String())
	g.funcsDeclared["AddCleanup"] = true
	ent.GenericBodies = append(ent.GenericBodies, "AddCleanup")
	delete(ent.OmitReason, "AddCleanup")
}

func (g *pkgGen) emitGenericsFromSource(goroot string, ent *pkgEntry) {
	if len(g.genericFuncs) == 0 && len(g.genericTypeMethods) == 0 {
		return
	}
	if skipGeneric[g.path] {
		g.failGenerics("generic items require OS-dependent or runtime-internal source and stay omitted")
		return
	}
	if g.path == "runtime" && len(g.genericFuncs) == 1 && g.genericFuncs[0] == "AddCleanup" && len(g.genericTypeMethods) == 0 {
		g.emitRuntimeAddCleanup(ent)
		return
	}
	linux, err := loadSrcPkg(goroot, g.path, "linux")
	if err != nil {
		g.failGenerics("source not readable: " + err.Error())
		return
	}
	windows, _ := loadSrcPkg(goroot, g.path, "windows")
	darwin, _ := loadSrcPkg(goroot, g.path, "darwin")

	type item struct {
		key  string
		decl *srcDecl
	}
	var items []item
	var omitFuncs, omitMethods []string
	for _, name := range g.genericFuncs {
		d := linux.funcs[name]
		if d == nil {
			omitFuncs = append(omitFuncs, name)
			continue
		}
		text := linux.declPrint(d)
		if windows == nil || darwin == nil || windows.declPrint(windows.funcs[name]) != text || darwin.declPrint(darwin.funcs[name]) != text {
			omitFuncs = append(omitFuncs, name)
			continue
		}
		items = append(items, item{key: name, decl: d})
	}
	for _, typeName := range sortedKeys(g.genericTypeMethods) {
		okAll := true
		var methods []item
		for _, m := range g.genericTypeMethods[typeName] {
			key := typeName + "." + m
			d := linux.methods[key]
			if d == nil {
				okAll = false
				continue
			}
			text := linux.declPrint(d)
			if windows == nil || darwin == nil || windows.declPrint(windows.methods[key]) != text || darwin.declPrint(darwin.methods[key]) != text {
				okAll = false
				continue
			}
			methods = append(methods, item{key: key, decl: d})
		}
		if okAll && len(methods) == len(g.genericTypeMethods[typeName]) {
			items = append(items, methods...)
		} else {
			omitMethods = append(omitMethods, typeName)
		}
	}

	// Collect declarations.
	body := map[string]*srcDecl{} // key -> copied with body
	types := map[string]*srcDecl{} // type name -> real definition from source
	values := map[string]*srcDecl{} // var/const name -> source declaration
	decls := map[string]*srcDecl{} // key -> bodyless declaration
	bodyless := map[*srcDecl]bool{} // decls emitted without body (signature only)
	selNames := map[string]bool{}
	var queue []*srcDecl

	addBody := func(key string, d *srcDecl) {
		if d == nil {
			return
		}
		if _, ok := body[key]; ok {
			return
		}
		body[key] = d
		queue = append(queue, d)
	}
	addDecl := func(key string, d *srcDecl) {
		if d == nil {
			return
		}
		if _, ok := decls[key]; ok {
			return
		}
		if _, ok := body[key]; ok {
			return
		}
		decls[key] = d
		bodyless[d] = true
		queue = append(queue, d)
	}
	addType := func(name string, d *srcDecl) {
		if d == nil {
			return
		}
		if _, ok := types[name]; ok {
			return
		}
		types[name] = d
		queue = append(queue, d)
	}
	addValue := func(name string, d *srcDecl) {
		if d == nil {
			return
		}
		if _, ok := values[name]; ok {
			return
		}
		values[name] = d
		queue = append(queue, d)
	}

	// Process the queue: collect names and selectors referenced by copied code.
	// Bodyless declarations contribute only their signature's type names (their
	// body is not emitted); copied bodies contribute everything they reference.
	process := func() {
		for len(queue) > 0 {
			d := queue[0]
			queue = queue[1:]
			imps := linux.imports[d.file]
			visit := func(nd ast.Node) bool {
				switch x := nd.(type) {
				case *ast.SelectorExpr:
					if id, ok := x.X.(*ast.Ident); ok {
						if _, isImp := imps[id.Name]; isImp {
							return true
						}
					}
					selNames[x.Sel.Name] = true
				case *ast.Ident:
					name := x.Name
					if name == "" || name == "_" {
						return true
					}
					if _, isImp := imps[name]; isImp {
						return true
					}
					if f, ok := linux.funcs[name]; ok {
						if isGenericDecl(f) {
							addBody("func:"+name, f)
						} else {
							addDecl("func:"+name, f)
						}
						return true
					}
					if t, ok := linux.types[name]; ok {
						addType(name, t)
						return true
					}
					if v, ok := linux.values[name]; ok {
						addValue(name, v)
						return true
					}
				}
				return true
			}
			if fd, ok := d.decl.(*ast.FuncDecl); ok && bodyless[d] {
				if fd.Recv != nil {
					ast.Inspect(fd.Recv, visit)
				}
				ast.Inspect(fd.Type, visit)
				continue
			}
			if d.spec != nil {
				ast.Inspect(d.spec, visit)
				continue
			}
			ast.Inspect(d.decl, visit)
		}
	}

	for _, it := range items {
		addBody(it.key, it.decl)
	}
	// All methods on generic types (exported or unexported): generic methods are
	// instantiated at the call site, so they need real bodies.
	for k, d := range linux.methods {
		if isGenericDecl(d) {
			if fd, ok := d.decl.(*ast.FuncDecl); ok && fd.Body != nil {
				addBody(k, d)
			}
		}
	}
	process()
	for {
		changed := false
		for k, d := range linux.methods {
			recv := k[:strings.LastIndexByte(k, '.')]
			mname := k[strings.LastIndexByte(k, '.')+1:]
			if _, ok := body[k]; ok {
				continue
			}
			if _, ok := decls[k]; ok {
				continue
			}
			genericRecv := g.isGenericType(recv) || isGenericDecl(d)
			if !genericRecv {
				// Include all methods of unexported types referenced by the
				// copied code (an included type may need its methods to satisfy
				// an interface, or a method call may not name the receiver type).
				_, typeIncluded := types[recv]
				if !typeIncluded && !selNames[mname] {
					continue
				}
				if !typeIncluded {
					continue
				}
			}
			if genericRecv {
				if fd, ok := d.decl.(*ast.FuncDecl); ok && fd.Body != nil {
					addBody(k, d)
					changed = true
				}
				continue
			}
			addDecl(k, d)
			changed = true
		}
		process()
		if !changed {
			break
		}
	}

	// Emit: types first (so copied code sees them), then copied bodies, then
	// bodyless declarations, then values. Skip names the stub already declares.
	emit := func(d *srcDecl, withBody bool) bool {
		cp := copyDecl(d.decl, d.spec)
		if fd, ok := cp.(*ast.FuncDecl); ok && !withBody {
			// bodyless declaration: the function is resolved to the host's own
			// stdlib symbol at load time (generic functions must keep their body)
			fd.Body = nil
		}
		g.rewriteImportsForStub(cp, linux.imports[d.file])
		var buf bytes.Buffer
		if err := printer.Fprint(&buf, linux.fset, cp); err != nil {
			return false
		}
		text := buf.String()
		if fd, ok := cp.(*ast.FuncDecl); ok && !withBody {
			// keep the //go:linkname directive so the bodyless declaration
			// refers to the real symbol; otherwise it is a plain host-resolved
			// declaration like any other non-generic stdlib function.
			if ln := linknameOf(d.decl.(*ast.FuncDecl)); len(ln) > 0 {
				g.blankUnsafe = true
				text = strings.Join(ln, "\n") + "\n" + text
			}
			_ = fd
		}
		g.decls = append(g.decls, text)
		return true
	}

	var typeNames []string
	for n := range types {
		typeNames = append(typeNames, n)
	}
	sort.Strings(typeNames)
	for _, n := range typeNames {
		if g.declared[n] {
			continue
		}
		if !emit(types[n], true) {
			g.failGenerics("print error")
			return
		}
		g.declared[n] = true
	}
	var bodyKeys []string
	for k := range body {
		bodyKeys = append(bodyKeys, k)
	}
	sort.Strings(bodyKeys)
	emittedBodies := 0
	for _, k := range bodyKeys {
		d := body[k]
		if d.kind == "method" {
			if g.methodsDeclared[k] {
				continue
			}
			g.methodsDeclared[k] = true
		} else if d.kind == "func" {
			if g.funcsDeclared[d.name] {
				continue
			}
			g.funcsDeclared[d.name] = true
		}
		if !emit(d, true) {
			g.failGenerics("print error")
			return
		}
		emittedBodies++
	}
	var declKeys []string
	for k := range decls {
		declKeys = append(declKeys, k)
	}
	sort.Strings(declKeys)
	for _, k := range declKeys {
		d := decls[k]
		if d.kind == "method" {
			if g.methodsDeclared[k] {
				continue
			}
			g.methodsDeclared[k] = true
		} else if d.kind == "func" {
			if g.funcsDeclared[d.name] {
				continue
			}
			g.funcsDeclared[d.name] = true
		}
		if !emit(d, false) {
			g.failGenerics("print error")
			return
		}
	}
	var valueNames []string
	for n := range values {
		valueNames = append(valueNames, n)
	}
	sort.Strings(valueNames)
	for _, n := range valueNames {
		if g.valuesDeclared[n] {
			continue
		}
		d := values[n]
		if vs, ok := d.spec.(*ast.ValueSpec); ok && d.kind == "const" && len(vs.Values) == 0 {
			// Implicit (iota) constant: a single spec cannot be copied in
			// isolation; copy the whole const block if none of its names is
			// already declared in the stub.
			gd, ok := d.decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			conflict := false
			var blockNames []string
			for _, sp := range gd.Specs {
				vs2, ok := sp.(*ast.ValueSpec)
				if !ok {
					conflict = true
					break
				}
				for _, nm := range vs2.Names {
					if nm.Name == "_" {
						continue
					}
					if g.valuesDeclared[nm.Name] || g.declared[nm.Name] || g.funcsDeclared[nm.Name] {
						conflict = true
					}
					blockNames = append(blockNames, nm.Name)
				}
			}
			if conflict {
				continue
			}
			cp := copyDecl(d.decl, nil)
			g.rewriteImportsForStub(cp, linux.imports[d.file])
			var buf bytes.Buffer
			if err := printer.Fprint(&buf, linux.fset, cp); err != nil {
				g.failGenerics("print error")
				return
			}
			g.decls = append(g.decls, buf.String())
			for _, nm := range blockNames {
				g.valuesDeclared[nm] = true
			}
			continue
		}
		if !emit(d, true) {
			g.failGenerics("print error")
			return
		}
		g.valuesDeclared[n] = true
	}
	if emittedBodies == 0 {
		g.failGenerics("no generic source emitted")
		return
	}
	// Record in the contract: generic items now carry real bodies.
	for _, name := range g.genericFuncs {
		if _, ok := body[name]; ok {
			ent.GenericBodies = append(ent.GenericBodies, name)
			delete(ent.OmitReason, name)
		}
	}
	for _, typeName := range sortedKeys(g.genericTypeMethods) {
		okAll := true
		for _, m := range g.genericTypeMethods[typeName] {
			if _, ok := body[typeName+"."+m]; !ok {
				okAll = false
			}
		}
		if okAll {
			for _, m := range g.genericTypeMethods[typeName] {
				ent.GenericBodies = append(ent.GenericBodies, typeName+"."+m)
			}
			delete(ent.OmitReason, "methods of "+typeName)
		}
	}
	for _, name := range omitFuncs {
		g.fail(name, "generic function source differs across OS or is missing")
		ent.Omitted = append(ent.Omitted, name)
	}
	for _, typeName := range omitMethods {
		g.fail("methods of "+typeName, "generic method source differs across OS or is missing")
	}
}

func (g *pkgGen) failGenerics(reason string) {
	for _, name := range g.genericFuncs {
		g.fail(name, "generic: "+reason)
	}
	for _, typeName := range sortedKeys(g.genericTypeMethods) {
		g.fail("methods of "+typeName, "generic: "+reason)
	}
}

func (g *pkgGen) isGenericType(name string) bool {
	if g.genericTypes[name] {
		return true
	}
	if g.ref != nil {
		if obj := g.ref.Scope().Lookup(name); obj != nil {
			if tn, ok := obj.(*types.TypeName); ok {
				if n, ok := tn.Type().(*types.Named); ok {
					if tp := n.TypeParams(); tp != nil && tp.Len() > 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

// isGenericDecl reports whether a source declaration is generic (type params on
// the function or on its receiver type).
func isGenericDecl(d *srcDecl) bool {
	fd, ok := d.decl.(*ast.FuncDecl)
	if !ok {
		return false
	}
	if fd.Type.TypeParams != nil && len(fd.Type.TypeParams.List) > 0 {
		return true
	}
	if fd.Recv != nil {
		return recvGeneric(fd.Recv)
	}
	return false
}

func sortedKeys(m map[string][]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
