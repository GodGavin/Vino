#!/usr/bin/env python3
"""Convert the crossos corpus modules to plain Go programs (2026-12-29 model).

Each module becomes a normal Go module whose program is package main at the
module root:

  research/proto/progXX/
      go.mod           module myos/<pkg>
      main.go          package main; func main() { ... }   (entry main.main)
      <logic>.go       the former mod<pkg> package, now package main
      <extra>/         any other package of the module, now at myos/<pkg>/<extra>

The old layout was `module myos`, a library package `mod<pkg>` and a driver
`main/main.go`; the crossos harness called an entry symbol like
`myos/mod8.SumSlice`. Now `GOOS=myos go build -o name.myx .` builds the module
image directly from the Go module, the entry is `main.main`, and the module
name is the Go module path.

Mapping rules:
  module path : myos/<pkg>  (pkg = package name of the former mod<pkg> package;
                versioned pairs share one module path, e.g. prog79a/prog79b ->
                myos/mod79)
  symbol names: main.Run / main.SumSlice / main.MaxInt / main.Save / main.r /
                main.result / main.global / main.ch / type:main.I ...
  main() body : the former driver's work (call the module entry, print result)

Usage: python3 research/verify/convert-corpus.py [name ...]
Idempotent: already converted modules are skipped (no main/ driver directory).
"""
import os
import re
import shutil
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
PROTO = os.path.join(ROOT, 'research', 'proto')

# name -> entry symbol (as before); the module package comes from the entry.
ENTRY = {
    'mod8': 'myos/mod8.SumSlice', 'mod14': 'myos/mod14.MaxInt', 'mod44': 'main.main',
    'mod72': 'myos/mod72.Save', 'mod73': 'myos/mod73.Save', 'mod74': 'myos/mod74.Save',
    'mod79a': 'myos/mod79.Run', 'mod79b': 'myos/mod79.Run',
    'mod85a': 'myos/mod85.Run', 'mod85b': 'myos/mod85.Run',
}

CROSSOS = ('mod8 mod30 mod31 mod32 mod14 mod33 mod35 mod36 mod37 mod38 mod39 mod40 '
           'mod41 mod42 mod44 mod45 mod46 mod47 mod51 mod52 mod53 mod54 mod55 mod56 '
           'mod57 mod58 mod59 mod60 mod61 mod62 mod63 mod64 mod65 mod66 mod67 mod68 '
           'mod69 mod70 mod71 mod72 mod73 mod74 mod75 mod76 mod77 mod78 mod79a mod79b '
           'mod80 mod81 mod84 mod86 mod87 mod88 mod89 mod90 mod91 mod92 mod93 mod94 '
           'mod85a mod85b mod95 mod96 mod97 mod98').split()

# Targeted builds reuse some prog dirs and need the same conversion.
EXTRA_PROGS = ['prog82']
EXTRA_PKGS = {'prog82': 'mod82'}

# main() bodies that are not the default `fmt.Println(Run())`.
MAIN_BODY = {
    'mod8': ('fmt.Println(SumSlice(10))', ['fmt']),
    'mod14': ('fmt.Println(MaxInt(3, 7), MaxInt(9, 2))', ['fmt']),
    'mod72': ('Save()\n\tfmt.Println(Run())', ['fmt']),
    'mod73': ('Save()\n\tfmt.Println(Run())', ['fmt']),
    'mod74': ('Save()\n\tfmt.Println(Run())', ['fmt']),
}


def module_info(name):
    """Return (prog_dir_name, module_path, pkg)."""
    prog = 'prog' + name[3:]
    if name == 'mod44':
        return prog, 'myos/mod44', 'main'
    entry = ENTRY.get(name, 'myos/%s.Run' % name)
    pkg = entry.split('.')[0].split('/')[1]
    return prog, 'myos/' + pkg, pkg


def convert(name, fixed_prog=None, fixed_pkg=None):
    if fixed_prog:
        prog, modpath, pkg = fixed_prog, 'myos/' + fixed_pkg, fixed_pkg
    else:
        prog, modpath, pkg = module_info(name)
    d = os.path.join(PROTO, prog)
    if not os.path.isdir(d):
        print('skip %-8s (no %s)' % (name, prog))
        return
    if name == 'mod44':
        # prog44 already is a root package main program (var result + init +
        # main); only its module path changes.
        open(os.path.join(d, 'go.mod'), 'w', encoding='utf-8', newline='
').write(
            'module myos/mod44

go 1.26.0
')
        print('converted %-8s -> %-14s (%s, root main kept)' % (name, prog, modpath))
        return
    driver = os.path.join(d, 'main')
    if not os.path.isdir(driver):
        print('skip %-8s (already converted: no main/ driver)' % name)
        return
    # collect package dirs (relative) with Go files, excluding the driver.
    pkgdirs = {}
    for r, ds, fs in os.walk(d):
        if 'vendor' in r:
            continue
        gos = [f for f in fs if f.endswith('.go') and not f.endswith('_test.go')]
        rel = os.path.relpath(r, d).replace(os.sep, '/')
        if rel == 'main' or rel == 'main/...':
            continue
        if rel == 'main':
            continue
        if gos:
            pkgdirs[rel] = gos
    pkgdirs.pop('main', None)
    if pkg not in pkgdirs:
        raise SystemExit('%s: package %s not found in %s (have %s)' % (name, pkg, prog, sorted(pkgdirs)))
    # move: the module package -> root as package main; other packages -> subdir.
    for rel in sorted(pkgdirs):
        if rel == 'main':
            continue
        files = pkgdirs[rel]
        if rel == pkg:
            dst_dir = d
            rename_pkg = True
        else:
            dst_dir = os.path.join(d, rel)
            rename_pkg = False
        os.makedirs(dst_dir, exist_ok=True)
        for f in files:
            src = os.path.join(d, rel, f)
            if os.path.abspath(src) == os.path.abspath(os.path.join(dst_dir, f)):
                continue
            data = open(src, encoding='utf-8').read()
            if rename_pkg:
                data = re.sub(r'^package %s\b' % re.escape(pkg), 'package main', data, count=1, flags=re.M)
            # imports of sibling packages in the old `module myos` world become
            # module-relative paths: myos/<other> -> myos/<pkg>/<other>.
            def fix(m):
                other = m.group(1)
                if other == pkg or other == 'main':
                    return m.group(0)
                return '"%s/%s"' % (modpath, other)
            data = re.sub(r'"myos/([A-Za-z0-9_]+)"', fix, data)
            open(os.path.join(dst_dir, f), 'w', encoding='utf-8', newline='\n').write(data)
            os.remove(src)
        # clean the old package dir if now empty
        old = os.path.join(d, rel)
        if os.path.isdir(old):
            try:
                os.rmdir(old)
            except OSError:
                pass
    shutil.rmtree(driver)
    # go.mod
    open(os.path.join(d, 'go.mod'), 'w', encoding='utf-8', newline='\n').write(
        'module %s\n\ngo 1.26.0\n' % modpath)
    # root main.go (except mod44, which already is a package main program).
    if name != 'mod44':
        body, imports = MAIN_BODY.get(name, ('fmt.Println(Run())', ['fmt']))
        imp = ''
        if len(imports) == 1:
            imp = 'import "%s"\n\n' % imports[0]
        elif imports:
            imp = 'import (\n\t%s\n)\n\n' % '\n\t'.join('"%s"' % i for i in imports)
        open(os.path.join(d, 'main.go'), 'w', encoding='utf-8', newline='\n').write(
            '// %s is a normal Go program: the module image entry is main.main.\n'
            '// Building it with GOOS=myos produces %s-meta.myx.\n'
            'package main\n\n%sfunc main() {\n\t%s\n}\n' % (modpath, name, imp, body))
        print('converted %-8s -> %-14s (%s)' % (name, prog, modpath))
    else:
        open(os.path.join(d, 'go.mod'), 'w', encoding='utf-8', newline='\n').write(
            'module %s\n\ngo 1.26.0\n' % modpath)
        print('converted %-8s -> %-14s (%s, root main kept)' % (name, prog, modpath))


def main():
    targets = sys.argv[1:] or (CROSSOS + EXTRA_PROGS)
    for name in targets:
        if name in EXTRA_PROGS:
            convert(name, name, EXTRA_PKGS[name])
        else:
            convert(name)


if __name__ == '__main__':
    main()
