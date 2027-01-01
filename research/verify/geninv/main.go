// geninv is a development helper: it lists exported generic functions and
// methods on generic types across the standard library (using the linux export
// map), to size the "generics in the crossos contract" work.
package main

import (
	"bufio"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"sort"
	"strings"
)

func main() {
	exportFile := os.Args[1]
	pkgsFile := os.Args[2]
	files := map[string]string{}
	f, err := os.Open(exportFile)
	if err != nil {
		panic(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "|"); i > 0 {
			files[line[:i]] = line[i+1:]
		}
	}
	f.Close()
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		p, ok := files[path]
		if !ok {
			return nil, fmt.Errorf("no export for %s", path)
		}
		return os.Open(p)
	})
	pf, err := os.Open(pkgsFile)
	if err != nil {
		panic(err)
	}
	var pkgs []string
	sc2 := bufio.NewScanner(pf)
	for sc2.Scan() {
		if s := strings.TrimSpace(sc2.Text()); s != "" {
			pkgs = append(pkgs, s)
		}
	}
	pf.Close()
	sort.Strings(pkgs)
	total := 0
	var all []string
	for _, path := range pkgs {
		if _, ok := files[path]; !ok {
			continue
		}
		p, err := imp.Import(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "WARN %s: %v\n", path, err)
			continue
		}
		names := p.Scope().Names()
		sort.Strings(names)
		for _, n := range names {
			obj := p.Scope().Lookup(n)
			if !obj.Exported() {
				continue
			}
			switch o := obj.(type) {
			case *types.Func:
				if sig, ok := o.Type().(*types.Signature); ok && sig.TypeParams().Len() > 0 {
					all = append(all, path+"."+n+" (func)")
					total++
				}
			case *types.TypeName:
				named, ok := o.Type().(*types.Named)
				if !ok || named.TypeParams().Len() == 0 {
					continue
				}
				for i := 0; i < named.NumMethods(); i++ {
					m := named.Method(i)
					if !m.Exported() {
						continue
					}
					all = append(all, path+"."+n+"."+m.Name()+" (method on generic type)")
					total++
				}
			}
		}
	}
	for _, s := range all {
		fmt.Println(s)
	}
	fmt.Fprintf(os.Stderr, "TOTAL generic exported funcs/methods: %d across %d packages\n", total, len(pkgs))
}
