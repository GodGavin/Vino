// myosstdgen generates the crossos standard-library contract stubs for
// GOOS=myos from the real stdlib export data of linux/windows/darwin.
//
// A stub package contains only declarations: bodyless functions/methods (an
// empty .s file lets the compiler accept them), exported types (full struct
// definitions when their layout is identical on all reference OSes, opaque
// placeholders otherwise), constants that have the same value on all reference
// OSes, and vars. Module code compiled against the stubs emits ordinary
// imports for every stdlib symbol it uses, which the MyOS loader binds to the
// host's own stdlib exports at load time.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var gooses = []string{"linux", "windows", "darwin"}

type exporter struct {
	name  string
	files map[string]string
	imp   types.Importer
}

type contract struct {
	Packages map[string]*pkgEntry `json:"packages"`
}

type pkgEntry struct {
	Present    []string `json:"present_on"`
	Emitted    []string `json:"emitted"`
	Opaque     []string `json:"opaque"`
	Omitted    []string `json:"omitted"`
	Vars       []string `json:"vars"`
	Consts     []string `json:"consts"`
	Funcs      []string `json:"funcs"`
	// Note records special cases (e.g. packages with no export data that get an
	// empty stub, such as time/tzdata or test-only helper packages).
	Note string `json:"note,omitempty"`
	// GenericBodies lists exported generic functions and methods on exported
	// generic types that the stub carries with their real implementation
	// (generics cannot be declared bodyless and resolved to host exports).
	GenericBodies []string `json:"generic_bodies,omitempty"`
	OmitReason map[string]string `json:"omit_reason,omitempty"`
}

var contractOut = &contract{Packages: map[string]*pkgEntry{}}

// ---- classification helpers ------------------------------------------------

func pathQual(p *types.Package) string {
	if p == nil {
		return ""
	}
	return p.Path()
}

func key(t types.Type) string {
	if t == nil {
		return "<nil>"
	}
	return types.TypeString(t, pathQual)
}

func identicalType(views []*types.Package, name string, ref *types.Package) bool {
	// compare the named type's definition across the OS packages that have it
	var want string
	first := true
	for _, pkg := range views {
		if pkg == nil {
			continue
		}
		obj := pkg.Scope().Lookup(name)
		if obj == nil {
			return false
		}
		tn, ok := obj.(*types.TypeName)
		if !ok {
			return false
		}
		k := defKey(tn)
		if first {
			want, first = k, false
		} else if k != want {
			return false
		}
	}
	_ = ref
	return true
}

func defKey(tn *types.TypeName) string {
	if tn.IsAlias() {
		return "alias:" + key(types.Unalias(tn.Type()))
	}
	named, ok := tn.Type().(*types.Named)
	if !ok {
		return "raw:" + key(tn.Type())
	}
	// underlying + type parameter names/constraints (generic definitions).
	var b strings.Builder
	b.WriteString("defined:")
	b.WriteString(key(named.Underlying()))
	if tp := named.TypeParams(); tp != nil && tp.Len() > 0 {
		b.WriteString("|tp:")
		for i := 0; i < tp.Len(); i++ {
			t := tp.At(i)
			b.WriteString(t.Obj().Name() + " " + key(t.Constraint()) + ";")
		}
	}
	return b.String()
}

// walk visits every type reachable from t; cb may return an error to abort.
func walkType(t types.Type, visited map[types.Type]bool, cb func(types.Type) error) error {
	if t == nil || visited[t] {
		return nil
	}
	visited[t] = true
	if err := cb(t); err != nil {
		return err
	}
	switch u := t.(type) {
	case *types.Alias:
		return walkType(types.Unalias(u), visited, cb)
	case *types.Named:
		// A named type is written by name (plus type arguments); its underlying
		// layout and methods are emitted/checked when the defining package is
		// processed. Walking into them here would pull unrelated internals (and
		// cross-package unexported fields) into every signature that mentions the
		// type (e.g. time.Time -> *time.Location -> time.zone).
		if ta := u.TypeArgs(); ta != nil {
			for i := 0; i < ta.Len(); i++ {
				if err := walkType(ta.At(i), visited, cb); err != nil {
					return err
				}
			}
		}
		return nil
	case *types.Pointer:
		return walkType(u.Elem(), visited, cb)
	case *types.Slice:
		return walkType(u.Elem(), visited, cb)
	case *types.Array:
		return walkType(u.Elem(), visited, cb)
	case *types.Map:
		if err := walkType(u.Key(), visited, cb); err != nil {
			return err
		}
		return walkType(u.Elem(), visited, cb)
	case *types.Chan:
		return walkType(u.Elem(), visited, cb)
	case *types.Signature:
		if err := walkType(u.Params(), visited, cb); err != nil {
			return err
		}
		if err := walkType(u.Results(), visited, cb); err != nil {
			return err
		}
		if tp := u.TypeParams(); tp != nil {
			for i := 0; i < tp.Len(); i++ {
				if err := walkType(tp.At(i).Constraint(), visited, cb); err != nil {
					return err
				}
			}
		}
		return nil
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			if err := walkType(u.At(i).Type(), visited, cb); err != nil {
				return err
			}
		}
		return nil
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if err := walkType(u.Field(i).Type(), visited, cb); err != nil {
				return err
			}
		}
		return nil
	case *types.Interface:
		for i := 0; i < u.NumMethods(); i++ {
			if err := walkType(u.Method(i).Type(), visited, cb); err != nil {
				return err
			}
		}
		for i := 0; i < u.NumEmbeddeds(); i++ {
			if err := walkType(u.EmbeddedType(i), visited, cb); err != nil {
				return err
			}
		}
		return nil
	case *types.Union:
		for i := 0; i < u.Len(); i++ {
			if err := walkType(u.Term(i).Type(), visited, cb); err != nil {
				return err
			}
		}
		return nil
	case *types.TypeParam:
		return walkType(u.Constraint(), visited, cb)
	}
	return nil
}

// ---- generator per package -------------------------------------------------

type pkgGen struct {
	path    string
	name    string
	views   []*types.Package // per goos (nil when absent)
	ref     *types.Package
	imports map[string]string // pkg path -> alias
	aliases map[string]string
	decls   []string
	declared map[string]bool // type names already emitted (incl. placeholders)
	needed  map[string]*types.TypeName // same-pkg unexported types to declare
	entry   *pkgEntry
	omitted map[string]bool // "path.Name" of omitted types (global)
	opaqueSet map[string]bool // "path.Name" of opaque types (global)
	all     map[string]bool // crossos stub package set

	// generic source emission state
	genericFuncs       []string            // exported generic funcs deferred to the source pass
	genericTypeMethods map[string][]string // exported generic type -> exported methods
	genericTypes       map[string]bool     // exported generic type names
	methodsDeclared    map[string]bool     // "Recv.Method" already declared in the stub
	funcsDeclared      map[string]bool     // func names already declared
	valuesDeclared     map[string]bool     // var/const names already declared
	blankUnsafe        bool                // add a blank `_ "unsafe"` import (//go:linkname)
}

func (g *pkgGen) fail(name, reason string) {
	if g.entry.OmitReason == nil {
		g.entry.OmitReason = map[string]string{}
	}
	g.entry.OmitReason[name] = reason
}

func (g *pkgGen) qual(p *types.Package) string {
	if p == nil || p.Path() == g.path {
		return ""
	}
	path := p.Path()
	if a, ok := g.imports[path]; ok {
		return a
	}
	base := "p_" + strings.NewReplacer("/", "_", "-", "_", ".", "_").Replace(path)
	a := base
	for i := 2; ; i++ {
		if _, used := g.aliases[a]; !used {
			break
		}
		a = fmt.Sprintf("%s_%d", base, i)
	}
	g.imports[path] = a
	g.aliases[a] = path
	return a
}

// sprint renders a type for emission.
func (g *pkgGen) sprint(t types.Type) string { return types.TypeString(t, g.qual) }


// sigTail prints "(param types) result" without parameter names. The export
// data can carry synthetic names such as "#rv1" for unnamed results, which are
// not valid Go source, so names are dropped (type identity does not include
// parameter names).
func (g *pkgGen) sigTail(sig *types.Signature) string {
	tupl := func(t *types.Tuple, variadic bool) string {
		var parts []string
		n := t.Len()
		for i := 0; i < n; i++ {
			v := t.At(i)
			if variadic && i == n-1 {
				if sl, ok := v.Type().(*types.Slice); ok {
					parts = append(parts, "..."+g.sprint(sl.Elem()))
					continue
				}
			}
			parts = append(parts, g.sprint(v.Type()))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	out := tupl(sig.Params(), sig.Variadic())
	switch sig.Results().Len() {
	case 0:
	case 1:
		out += " " + g.sprint(sig.Results().At(0).Type())
	default:
		out += " " + tupl(sig.Results(), false)
	}
	return out
}

// ifaceBody prints an interface literal. Ordinary method-set interfaces are
// printed method by method with sigTail; constraint interfaces fall back to
// TypeString.
func (g *pkgGen) ifaceBody(iface *types.Interface) string {
	if !iface.IsMethodSet() {
		return g.sprint(iface)
	}
	var parts []string
	for i := 0; i < iface.NumMethods(); i++ {
		m := iface.Method(i)
		parts = append(parts, m.Name()+g.sigTail(m.Type().(*types.Signature)))
	}
	if len(parts) == 0 {
		return "interface{}"
	}
	return "interface{ " + strings.Join(parts, "; ") + " }"
}

// expressible checks whether t can be written in this package's stub.
func (g *pkgGen) expressible(t types.Type) error {
	visited := map[types.Type]bool{}
	return walkType(t, visited, func(x types.Type) error {
		switch u := x.(type) {
		case *types.Alias:
			obj := u.Obj()
			if obj.Pkg() != nil && obj.Pkg().Path() != g.path {
				if !g.all[obj.Pkg().Path()] {
					return fmt.Errorf("package %s is not in the crossos stdlib contract", obj.Pkg().Path())
				}
				if !obj.Exported() {
					return fmt.Errorf("cross-package unexported type %s.%s", obj.Pkg().Path(), obj.Name())
				}
				if g.omitted[obj.Pkg().Path()+"."+obj.Name()] {
					return fmt.Errorf("type %s.%s is not in the crossos stdlib contract", obj.Pkg().Path(), obj.Name())
				}
			} else if obj.Pkg() != nil && !obj.Exported() {
				g.needed[obj.Name()] = obj
			}
		case *types.Named:
			obj := u.Obj()
			if obj.Pkg() != nil && obj.Pkg().Path() != g.path {
				if !g.all[obj.Pkg().Path()] {
					return fmt.Errorf("package %s is not in the crossos stdlib contract", obj.Pkg().Path())
				}
				if !obj.Exported() {
					return fmt.Errorf("cross-package unexported type %s.%s", obj.Pkg().Path(), obj.Name())
				}
				if g.omitted[obj.Pkg().Path()+"."+obj.Name()] {
					return fmt.Errorf("type %s.%s is not in the crossos stdlib contract", obj.Pkg().Path(), obj.Name())
				}
				if g.opaqueSet[obj.Pkg().Path()+"."+obj.Name()] {
					// opaque is fine behind pointers/interfaces; value use is
					// recorded but not rejected at generation time.
				}
			} else if obj.Pkg() != nil && !obj.Exported() {
				g.needed[obj.Name()] = obj
			}
		case *types.Interface:
			for i := 0; i < u.NumMethods(); i++ {
				m := u.Method(i)
				if m.Pkg() != nil && m.Pkg().Path() != g.path && !m.Exported() {
					return fmt.Errorf("cross-package unexported interface method %s.%s", m.Pkg().Path(), m.Name())
				}
			}
		}
		return nil
	})
}

func (g *pkgGen) typeParamsDecl(named *types.Named) string {
	tp := named.TypeParams()
	if tp == nil || tp.Len() == 0 {
		return ""
	}
	var parts []string
	for i := 0; i < tp.Len(); i++ {
		t := tp.At(i)
		parts = append(parts, t.Obj().Name()+" "+g.sprint(t.Constraint()))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (g *pkgGen) isOpaque(path, name string) bool { return g.opaqueSet[path+"."+name] }

// emitTypeDecl emits a type declaration for tn (exported or unexported).
// It reports whether the declaration is an opaque placeholder (zero-size struct
// or marker interface) rather than a faithful definition: the contract records
// placeholders under "opaque" so module authors can audit them, and the M9
// by-value gate rejects value use of those types.
func (g *pkgGen) emitTypeDecl(tn *types.TypeName) (placeholder bool) {
	name := tn.Name()
	if g.declared[name] {
		return false
	}
	g.declared[name] = true
	t := tn.Type()
	var code string
	if tn.IsAlias() {
		rhs := types.Unalias(t)
		_ = g.expressible(rhs)
		code = fmt.Sprintf("type %s = %s", name, g.sprint(rhs))
	} else if named, ok := t.(*types.Named); ok {
		under := named.Underlying()
		tpDecl := g.typeParamsDecl(named)
		isIface := false
		if _, ok := under.(*types.Interface); ok {
			isIface = true
		}
		full := false
		if !isIface {
			if _, ok := under.(*types.Struct); ok {
				full = !g.isOpaque(g.path, name) && g.expressible(under) == nil
			} else {
				full = !g.isOpaque(g.path, name) && g.expressible(under) == nil
			}
		} else {
			full = !g.isOpaque(g.path, name) && g.expressible(under) == nil
		}
		if full {
			var u string
			if isIface {
				u = g.ifaceBody(under.(*types.Interface))
				_ = g.expressible(under)
			} else {
				u = g.emitUnderlying(under)
			}
			code = fmt.Sprintf("type %s%s %s", name, tpDecl, u)
		} else {
			if isIface {
				// non-expressible / differing interface: emit a placeholder
				// with a marker method so references still compile but method
				// calls fail (usage is outside the crossos contract).
				code = fmt.Sprintf("type %s%s interface{ myosCrossosOpaque() }", name, tpDecl)
			} else {
				code = fmt.Sprintf("type %s%s struct{ _ [0]func() }", name, tpDecl)
			}
			placeholder = true
		}
	} else {
		code = fmt.Sprintf("type %s %s", name, g.sprint(t))
	}
	g.decls = append(g.decls, code)
	return placeholder
}

// emitUnderlying returns the underlying type literal, using declared names for
// same-package named types and recursive placeholder declarations for needed
// unexported types.
func (g *pkgGen) emitUnderlying(t types.Type) string {
	s := g.sprint(t)
	// Walk once more to register same-package unexported named types so their
	// declarations get emitted too.
	g.expressible(t)
	return s
}

func (g *pkgGen) receiver(named *types.Named) string {
	tp := named.TypeParams()
	if tp != nil && tp.Len() > 0 {
		var names []string
		for i := 0; i < tp.Len(); i++ {
			names = append(names, tp.At(i).Obj().Name())
		}
		return named.Obj().Name() + "[" + strings.Join(names, ", ") + "]"
	}
	return named.Obj().Name()
}

// emitMethods emits the methods for a declared named type.
func (g *pkgGen) emitMethods(named *types.Named, exportedOnly bool) {
	if tp := named.TypeParams(); tp != nil && tp.Len() > 0 {
		// Methods on generic types are instantiated like generic functions and
		// cannot be bodyless: defer to the source pass (emitGenericsFromSource).
		typeName := named.Obj().Name()
		g.genericTypes[typeName] = true
		for i := 0; i < named.NumMethods(); i++ {
			m := named.Method(i)
			if exportedOnly && !m.Exported() {
				continue
			}
			if m.Name() == "init" {
				continue
			}
			g.genericTypeMethods[typeName] = append(g.genericTypeMethods[typeName], m.Name())
		}
		return
	}
	recv := g.receiver(named)
	for i := 0; i < named.NumMethods(); i++ {
		m := named.Method(i)
		if m.Name() == "init" {
			// A method named init is special-cased by the compiler (missing
			// function body is rejected even with an assembly stub), and module
			// code can never call unexported init methods; skip it.
			continue
		}
		if exportedOnly && !m.Exported() {
			continue
		}
		sig := m.Type().(*types.Signature)
		if sig.TypeParams().Len() > 0 {
			// Generic methods (methods with their own type parameters) cannot be
			// declared bodyless: defer to the source pass, which copies the real
			// implementation (instantiated at the call site).
			typeName := named.Obj().Name()
			g.genericTypeMethods[typeName] = append(g.genericTypeMethods[typeName], m.Name())
			continue
		}
		recvKind := "*"
		if _, ok := sig.Recv().Type().(*types.Pointer); !ok {
			recvKind = ""
		}
		// compare signature across OS
		keys := map[string]bool{}
		okAll := true
		for _, pkg := range g.views {
			if pkg == nil {
				continue
			}
			obj := pkg.Scope().Lookup(named.Obj().Name())
			if obj == nil {
				okAll = false
				continue
			}
			nn, ok := obj.(*types.TypeName).Type().(*types.Named)
			if !ok {
				okAll = false
				continue
			}
			found := false
			for j := 0; j < nn.NumMethods(); j++ {
				if nn.Method(j).Name() == m.Name() {
					found = true
					ms := nn.Method(j).Type().(*types.Signature)
					rk := "*"
					if _, ok := ms.Recv().Type().(*types.Pointer); !ok {
						rk = ""
					}
					keys[rk+key(ms)] = true
				}
			}
			if !found {
				okAll = false
			}
		}
		if !okAll || len(keys) != 1 {
			g.fail("method "+named.Obj().Name()+"."+m.Name(), "signature differs across OS or missing")
			continue
		}
		if err := g.expressible(sig); err != nil {
			g.fail("method "+named.Obj().Name()+"."+m.Name(), "not expressible: "+err.Error())
			continue
		}
		g.decls = append(g.decls, fmt.Sprintf("func (_ %s%s) %s%s", recvKind, recv, m.Name(), g.sigTail(sig)))
		g.methodsDeclared[recv+"."+m.Name()] = true
	}
}

// ---- main ------------------------------------------------------------------

func main() {
	out := flag.String("out", "", "output stub GOROOT/src directory")
	exportsSpec := flag.String("exports", "", "linux=file,windows=file,darwin=file export maps")
	pkgsFlag := flag.String("pkgs", "", "comma-separated package paths (in dependency order not required)")
	contractPath := flag.String("contract", "", "write the contract JSON here")
	gorootFlag := flag.String("goroot", "", "Go source root for generic source emission (default $GOROOT)")
	skipGenericFlag := flag.String("skipgeneric", "", "comma-separated packages whose generic source bodies are not emitted")
	emptyPkgsFlag := flag.String("emptypkgs", "", "comma-separated path=name pairs for packages with no export data (empty stub)")
	flag.Parse()
	for _, item := range strings.Split(*emptyPkgsFlag, ",") {
		if kv := strings.SplitN(strings.TrimSpace(item), "=", 2); len(kv) == 2 && kv[0] != "" && kv[1] != "" {
			emptyPkgs[kv[0]] = kv[1]
		}
	}
	goroot := *gorootFlag
	if goroot == "" {
		goroot = os.Getenv("GOROOT")
	}
	for _, p := range strings.Split(*skipGenericFlag, ",") {
		if p = strings.TrimSpace(p); p != "" {
			skipGeneric[p] = true
		}
	}
	if *out == "" || *exportsSpec == "" || *pkgsFlag == "" {
		fmt.Fprintln(os.Stderr, "usage: myosstdgen -out DIR -exports linux=..,windows=..,darwin=.. -pkgs a,b,c [-contract file]")
		os.Exit(2)
	}
	// load export maps
	exps := map[string]*exporter{}
	for _, spec := range strings.Split(*exportsSpec, ",") {
		kv := strings.SplitN(spec, "=", 2)
		if len(kv) != 2 {
			panic("bad -exports item " + spec)
		}
		e := &exporter{name: kv[0], files: map[string]string{}}
		f, err := os.Open(kv[1])
		if err != nil {
			panic(err)
		}
		sc := newLineScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if i := strings.Index(line, "|"); i > 0 {
				e.files[line[:i]] = line[i+1:]
			}
		}
		f.Close()
		e.imp = importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
			p, ok := e.files[path]
			if !ok {
				return nil, fmt.Errorf("no export for %s on %s", path, e.name)
			}
			return os.Open(p)
		})
		exps[e.name] = e
	}

	pkgs := strings.Split(*pkgsFlag, ",")
	all := map[string]bool{}
	for _, path := range pkgs {
		all[path] = true
	}
	views := map[string]map[string]*types.Package{} // path -> goos -> pkg
	for _, path := range pkgs {
		views[path] = map[string]*types.Package{}
		for _, goos := range gooses {
			e := exps[goos]
			if e == nil {
				continue
			}
			if _, ok := e.files[path]; !ok {
				continue
			}
			p, err := e.imp.Import(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "WARN import %s (%s): %v\n", path, goos, err)
				continue
			}
			views[path][goos] = p
		}
	}

	// ---- phase A: classify exported types of every package ----
	omitted := map[string]bool{}
	opaque := map[string]bool{}
	for pass := 0; pass < 4; pass++ {
		changed := false
		for _, path := range pkgs {
			vs := views[path]
			ref := vs["linux"]
			if ref == nil {
				for _, g := range gooses {
					if vs[g] != nil {
						ref = vs[g]
						break
					}
				}
			}
			if ref == nil {
				continue
			}
			var list []*types.TypeName
			for _, name := range ref.Scope().Names() {
				obj := ref.Scope().Lookup(name)
				tn, ok := obj.(*types.TypeName)
				if !ok || !tn.Exported() {
					continue
				}
				list = append(list, tn)
			}
			// deterministic order
			sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
			for _, tn := range list {
				keyName := path + "." + tn.Name()
				if !tn.IsAlias() {
					if named, ok := tn.Type().(*types.Named); ok {
						if _, isIface := named.Underlying().(*types.Interface); isIface {
							// interfaces: must be identical & expressible
							g := &pkgGen{path: path, views: pkgViews(vs), ref: ref, entry: &pkgEntry{}, needed: map[string]*types.TypeName{}, omitted: omitted, opaqueSet: opaque, all: all}
							same := identicalType(pkgViews(vs), tn.Name(), ref)
							// method-level unexported cross-pkg may make it inexpressible
							err := g.expressible(named.Underlying())
							if !same || err != nil {
								if !omitted[keyName] {
									omitted[keyName] = true
									changed = true
								}
							}
							continue
						}
					}
				}
				// alias or named non-interface: emit or opaque
				if tn.IsAlias() {
					g := &pkgGen{path: path, views: pkgViews(vs), ref: ref, entry: &pkgEntry{}, needed: map[string]*types.TypeName{}, omitted: omitted, opaqueSet: opaque, all: all}
					same := identicalType(pkgViews(vs), tn.Name(), ref)
					err := g.expressible(types.Unalias(tn.Type()))
					if !same || err != nil {
						if !omitted[keyName] {
							omitted[keyName] = true
							changed = true
						}
					}
					continue
				}
				g := &pkgGen{path: path, views: pkgViews(vs), ref: ref, entry: &pkgEntry{}, needed: map[string]*types.TypeName{}, omitted: omitted, opaqueSet: opaque, all: all}
				same := identicalType(pkgViews(vs), tn.Name(), ref)
				err := g.expressible(tn.Type())
				if same && err == nil {
					if opaque[keyName] {
						delete(opaque, keyName)
						changed = true
					}
				} else {
					if !opaque[keyName] {
						opaque[keyName] = true
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
	}

	// ---- phase B: emit stubs ----
	if err := os.MkdirAll(*out, 0o755); err != nil {
		panic(err)
	}
	for _, path := range pkgs {
		vs := views[path]
		ref := vs["linux"]
		if ref == nil {
			for _, g := range gooses {
				if vs[g] != nil {
					ref = vs[g]
					break
				}
			}
		}
		if ref == nil {
			// No export data (test-only or data-only package): emit an empty
			// stub so imports resolve; the contract records the reason.
			if name, ok := emptyPkgs[path]; ok {
				dir := filepath.Join(*out, filepath.FromSlash(path))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					panic(err)
				}
				body := "// Code generated by research/verify/stdgen (crossos stdlib contract stub for GOOS=myos). DO NOT EDIT.\n\npackage " + name + "\n"
				if err := os.WriteFile(filepath.Join(dir, "stub.go"), []byte(body), 0o644); err != nil {
					panic(err)
				}
				contractOut.Packages[path] = &pkgEntry{Note: "no export data (test-only or data-only package); empty stub"}
				fmt.Printf("stub %-40s empty (no export data)\n", path)
			}
			continue
		}
		ent := &pkgEntry{}
		for _, g := range gooses {
			if vs[g] != nil {
				ent.Present = append(ent.Present, g)
			}
		}
		pg := &pkgGen{path: path, name: ref.Name(), views: pkgViews(vs), ref: ref,
			imports: map[string]string{}, aliases: map[string]string{}, declared: map[string]bool{},
			needed: map[string]*types.TypeName{}, entry: ent, omitted: omitted, opaqueSet: opaque, all: all,
			genericTypeMethods: map[string][]string{}, genericTypes: map[string]bool{},
			methodsDeclared: map[string]bool{}, funcsDeclared: map[string]bool{}, valuesDeclared: map[string]bool{}}
		// helpers for determinism
		names := append([]string(nil), ref.Scope().Names()...)
		sort.Strings(names)
		var typeNames []*types.TypeName
		var varNames, constNames, funcNames []string
		for _, n := range names {
			obj := ref.Scope().Lookup(n)
			if !obj.Exported() {
				continue
			}
			switch o := obj.(type) {
			case *types.TypeName:
				typeNames = append(typeNames, o)
			case *types.Var:
				varNames = append(varNames, n)
			case *types.Const:
				constNames = append(constNames, n)
			case *types.Func:
				funcNames = append(funcNames, n)
			}
		}
		// Types first (so later references can print), then funcs, vars, consts.
		for _, tn := range typeNames {
			keyName := path + "." + tn.Name()
			if omitted[keyName] {
				ent.Omitted = append(ent.Omitted, tn.Name())
				continue
			}
			if tn.IsAlias() {
				ent.Emitted = append(ent.Emitted, tn.Name())
				pg.emitTypeDecl(tn)
			} else if placeholder := pg.emitTypeDecl(tn); placeholder || opaque[keyName] {
				// A type emitted as a zero-size/marker placeholder is opaque in
				// the contract even when the opaque set missed it (e.g. its
				// layout failed expressibility because a field mentions a
				// syscall-only type): net.Dialer, net.ListenConfig,
				// os.ProcAttr, os.ProcessState are such cases.
				ent.Opaque = append(ent.Opaque, tn.Name())
			} else {
				ent.Emitted = append(ent.Emitted, tn.Name())
			}
			if named, ok := tn.Type().(*types.Named); ok {
				if _, isIface := named.Underlying().(*types.Interface); !isIface {
					pg.emitMethods(named, true)
				}
			}
		}
		// Functions.
		for _, n := range funcNames {
			obj := ref.Scope().Lookup(n).(*types.Func)
			sig := obj.Type().(*types.Signature)
			keys := map[string]bool{}
			okAll := true
			for _, pkg := range pg.views {
				if pkg == nil {
					continue
				}
				o := pkg.Scope().Lookup(n)
				if o == nil {
					okAll = false
					continue
				}
				f, ok := o.(*types.Func)
				if !ok {
					okAll = false
					continue
				}
				keys[key(f.Type().(*types.Signature))] = true
			}
			if !okAll || len(keys) != 1 {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "signature differs across OS or missing")
				continue
			}
			if sig.TypeParams().Len() > 0 {
				// Deferred to emitGenericsFromSource: the compiler rejects
				// bodyless generic functions, so the stub needs the real body.
				pg.genericFuncs = append(pg.genericFuncs, n)
				continue
			}
			if err := pg.expressible(sig); err != nil {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "not expressible: "+err.Error())
				continue
			}
			pg.decls = append(pg.decls, fmt.Sprintf("func %s%s", n, pg.sigTail(sig)))
			pg.funcsDeclared[n] = true
			ent.Funcs = append(ent.Funcs, n)
		}
		// Vars.
		for _, n := range varNames {
			obj := ref.Scope().Lookup(n).(*types.Var)
			keys := map[string]bool{}
			okAll := true
			for _, pkg := range pg.views {
				if pkg == nil {
					continue
				}
				o := pkg.Scope().Lookup(n)
				if o == nil {
					okAll = false
					continue
				}
				v, ok := o.(*types.Var)
				if !ok {
					okAll = false
					continue
				}
				keys[key(v.Type())] = true
			}
			if !okAll || len(keys) != 1 {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "type differs across OS or missing")
				continue
			}
			if err := pg.expressible(obj.Type()); err != nil {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "not expressible: "+err.Error())
				continue
			}
			pg.decls = append(pg.decls, fmt.Sprintf("var %s %s", n, pg.sprint(obj.Type())))
			pg.valuesDeclared[n] = true
			ent.Vars = append(ent.Vars, n)
		}
		// Consts.
		for _, n := range constNames {
			obj := ref.Scope().Lookup(n).(*types.Const)
			keys := map[string]bool{}
			okAll := true
			for _, pkg := range pg.views {
				if pkg == nil {
					continue
				}
				o := pkg.Scope().Lookup(n)
				if o == nil {
					okAll = false
					continue
				}
				c, ok := o.(*types.Const)
				if !ok {
					okAll = false
					continue
				}
				keys[key(c.Type())+"="+c.Val().ExactString()] = true
			}
			if !okAll || len(keys) != 1 {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "value/type differs across OS or missing")
				continue
			}
			if err := pg.expressible(obj.Type()); err != nil {
				ent.Omitted = append(ent.Omitted, n)
				pg.fail(n, "not expressible: "+err.Error())
				continue
			}
			tn := key(obj.Type())
			untyped := strings.HasPrefix(tn, "untyped ")
			// String constants must be emitted as properly escaped Go string
			// literals: constant.Value.String() can contain raw newlines/tabs
			// (e.g. internal/cfg.KnownEnv), which would break the generated stub.
			val := obj.Val().String()
			if obj.Val().Kind() == constant.String {
				val = strconv.Quote(constant.StringVal(obj.Val()))
			}
			if untyped {
				pg.decls = append(pg.decls, fmt.Sprintf("const %s = %s", n, val))
			} else {
				pg.decls = append(pg.decls, fmt.Sprintf("const %s %s = %s", n, pg.sprint(obj.Type()), val))
			}
			pg.valuesDeclared[n] = true
			ent.Consts = append(ent.Consts, n)
		}
		// Needed unexported same-package types: emit until fixed point.
		for {
			var pending []*types.TypeName
			for name, obj := range pg.needed {
				if !pg.declared[name] {
					pending = append(pending, obj)
				}
			}
			if len(pending) == 0 {
				break
			}
			sort.Slice(pending, func(i, j int) bool { return pending[i].Name() < pending[j].Name() })
			for _, obj := range pending {
				if !pg.declared[obj.Name()] {
					pg.emitTypeDecl(obj)
					if named, ok := obj.Type().(*types.Named); ok {
						if _, isIface := named.Underlying().(*types.Interface); !isIface {
							pg.emitMethods(named, false)
						}
					}
				}
			}
		}
		// Real implementations for exported generic functions and methods on
		// exported generic types (generics cannot be resolved to host exports).
		pg.emitGenericsFromSource(goroot, ent)
		// Assemble file.
		var buf strings.Builder
		buf.WriteString("// Code generated by research/verify/stdgen (crossos stdlib contract stub for GOOS=myos). DO NOT EDIT.\n\n")
		fmt.Fprintf(&buf, "package %s\n\n", pg.name)
		if len(pg.imports) > 0 || pg.blankUnsafe {
			var paths []string
			for p := range pg.imports {
				paths = append(paths, p)
			}
			sort.Strings(paths)
			buf.WriteString("import (\n")
			for _, p := range paths {
				fmt.Fprintf(&buf, "\t%s %q\n", pg.imports[p], p)
			}
			if pg.blankUnsafe {
				buf.WriteString("\t_ \"unsafe\"\n")
			}
			buf.WriteString(")\n\n")
		}
		for _, d := range pg.decls {
			buf.WriteString(d)
			buf.WriteString("\n\n")
		}
		dir := filepath.Join(*out, filepath.FromSlash(path))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stub.go"), []byte(buf.String()), 0o644); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stub_asm.s"), []byte("// Code generated by research/verify/stdgen. DO NOT EDIT.\n#include \"textflag.h\"\nTEXT ·myosstubunused(SB), NOSPLIT, $0-0\n\tRET\n"), 0o644); err != nil {
			panic(err)
		}
		contractOut.Packages[path] = ent
		fmt.Printf("stub %-40s decls=%d import=%d opaque=%d omitted=%d\n", path, len(pg.decls), len(pg.imports), len(ent.Opaque), len(ent.Omitted))
	}
	if *contractPath != "" {
		b, _ := json.MarshalIndent(contractOut, "", "  ")
		if err := os.WriteFile(*contractPath, append(b, '\n'), 0o644); err != nil {
			panic(err)
		}
		fmt.Println("contract:", *contractPath)
	}
}

func pkgViews(vs map[string]*types.Package) []*types.Package {
	out := make([]*types.Package, len(gooses))
	for i, g := range gooses {
		out[i] = vs[g]
	}
	return out
}

// tiny scanner to avoid importing bufio just for ScanLines
type lineScanner struct {
	data []byte
	pos  int
	cur  string
}

func newLineScanner(f *os.File) *lineScanner {
	b, _ := io.ReadAll(f)
	return &lineScanner{data: b}
}
func (s *lineScanner) Scan() bool {
	if s.pos >= len(s.data) {
		return false
	}
	i := s.pos
	for i < len(s.data) && s.data[i] != '\n' {
		i++
	}
	s.cur = strings.TrimRight(string(s.data[s.pos:i]), "\r")
	s.pos = i + 1
	return true
}
func (s *lineScanner) Text() string { return s.cur }
