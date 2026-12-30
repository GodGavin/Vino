#!/usr/bin/env python3
"""Regenerate the crossos standard-library contract stubs and manifest.

The crossos contract covers **every** standard-library package common to
linux/windows/darwin (the `go list std` intersection, minus OS-specific or
builtin domains: syscall, unsafe, plugin, runtime/cgo, vendor/...), all of
their exported declarations, and the exported generic functions / methods on
generic types:

* non-generic exported functions/methods are bodyless declarations resolved to
  the host's own stdlib symbols at load time (module link mode);
* exported generic functions and methods on generic types carry their real
  implementation copied from the reference (linux) standard library source
  (generics are instantiated at the call site and cannot be declared
  bodyless); a generic item is only included when its source is identical on
  all three reference OSes;
* non-generic unexported helpers referenced by copied generic code are emitted
  as bodyless declarations (host-resolved), unexported types get their real
  definition from source;
* packages without export data (test-only or data-only, e.g. time/tzdata) get
  an empty stub so imports resolve;
* the few generic items whose source depends on OS-specific or runtime-internal
  constants (crypto/internal/fips140/ecdsa, crypto/internal/fips140cache) stay
  omitted with the reason recorded in the contract;
* runtime.AddCleanup is generic and cannot be copied verbatim (its helper
  closure reaches OS-dependent runtime constants), so the contract emits a
  cross-OS body that keeps the runtime's core (argument boxing + the host's
  non-generic runtime.addCleanup) — see research/verify/stdgen/generics.go.

Outputs (both committed):
  research/verify/crossos-stdlib/            stub tree (one stub.go per package)
  research/verify/crossos-stdlib-contract.json  per-package
      present_on / emitted / opaque / omitted / funcs / vars / consts /
      generic_bodies / omit_reason

Inputs: the fork toolchain (research/toolchain/go, or CROSSOS_GO/CROSSOS_GOROOT)
and its three-OS stdlib export data (regenerated here).

Usage: python3 research/verify/gen-crossos-stdlib.py
"""
import collections
import json
import os
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
R = ROOT.replace('\\', '/')
GO = os.environ.get('CROSSOS_GO', os.path.join(ROOT, 'research', 'toolchain', 'go', 'bin', 'go'))
if not os.path.exists(GO) and os.path.exists(GO + '.exe'):
    GO += '.exe'
TOOLCHAIN = os.environ.get('CROSSOS_TOOLCHAIN', os.path.join(ROOT, 'research', 'toolchain', 'go'))
WORK = os.path.join(ROOT, '.gotmp', 'stdlib-gen')
STUBS = os.path.join(HERE, 'crossos-stdlib')
CONTRACT = os.path.join(HERE, 'crossos-stdlib-contract.json')

EXCLUDE = {'unsafe', 'syscall', 'plugin', 'runtime/cgo'}
EXCLUDE_PREFIX = ('vendor/',)
EMPTY = ('crypto/internal/fips140test=fipstest,embed/internal/embedtest=embedtest,'
         'internal/copyright=copyright,internal/coverage/test=test,'
         'internal/runtime/wasitest=wasi_test,net/internal/cgotest=cgotest,time/tzdata=tzdata')


def env_for(goos):
    e = dict(os.environ)
    e.update({'GOROOT': TOOLCHAIN, 'GOTOOLCHAIN': 'local', 'GO111MODULE': 'on', 'GOPROXY': 'off',
              'CGO_ENABLED': '0', 'GOARCH': 'amd64', 'GOEXPERIMENT': 'jsonv2',
              'GOCACHE': os.path.join(ROOT, 'research', 'verify', 'tmp', 'gocache'),
              'GOTMPDIR': os.path.join(ROOT, '.gotmp'), 'TMP': os.path.join(ROOT, '.gotmp'),
              'TEMP': os.path.join(ROOT, '.gotmp')})
    if goos:
        e['GOOS'] = goos
    else:
        e.pop('GOOS', None)
    return e


def run(args, **kw):
    r = subprocess.run(args, capture_output=True, text=True, encoding='utf-8', errors='replace', **kw)
    return r


def main():
    os.makedirs(WORK, exist_ok=True)
    # 1) three-OS std package lists and export maps
    std = {}
    exports = {}
    for goos in ('linux', 'windows', 'darwin'):
        r = run([GO, 'list', 'std'], env=env_for(goos))
        if r.returncode != 0:
            print(r.stderr)
            return 1
        std[goos] = set(x.strip() for x in r.stdout.splitlines() if x.strip())
        r = run([GO, 'list', '-e', '-export', '-f', '{{.ImportPath}}|{{.Export}}', 'std'], env=env_for(goos))
        if r.returncode != 0:
            print(r.stderr)
            return 1
        lines = [l for l in r.stdout.splitlines() if '|' in l and l.split('|', 1)[1]]
        exports[goos] = os.path.join(WORK, 'exports-%s.txt' % goos)
        with open(exports[goos], 'w', encoding='utf-8', newline='\n') as f:
            f.write('\n'.join(lines) + '\n')
    inter = sorted(std['linux'] & std['windows'] & std['darwin'])
    pkgs = [p for p in inter if p not in EXCLUDE and not p.startswith(EXCLUDE_PREFIX)]
    with open(os.path.join(WORK, 'pkgs.txt'), 'w', encoding='utf-8', newline='\n') as f:
        f.write('\n'.join(pkgs) + '\n')
    print('std packages: %d (intersection), contract packages: %d' % (len(inter), len(pkgs)))

    # 2) build the generator
    stdgen = os.path.join(WORK, 'stdgen.exe')
    r = run([GO, 'build', '-o', stdgen, '.'], cwd=os.path.join(HERE, 'stdgen'), env=env_for(None))
    if r.returncode != 0:
        print('stdgen build failed:', r.stderr or r.stdout)
        return 1

    # 3) generate, compile-check, and skip packages whose generic source cannot
    # be expressed in the cross-OS contract (the generator records the reason).
    skip = {'crypto/internal/fips140/ecdsa', 'crypto/internal/fips140cache'}
    out = os.path.join(WORK, 'out')
    stubroot = os.path.join(WORK, 'stubroot')
    for iteration in range(8):
        if os.path.isdir(out):
            shutil.rmtree(out)
        cmd = [stdgen, '-goroot', TOOLCHAIN, '-out', out,
               '-exports', 'linux=%s,windows=%s,darwin=%s' % (exports['linux'], exports['windows'], exports['darwin']),
               '-pkgs', ','.join(pkgs), '-contract', os.path.join(WORK, 'contract.json'),
               '-emptypkgs', EMPTY]
        if skip:
            cmd += ['-skipgeneric', ','.join(sorted(skip))]
        r = run(cmd, env=env_for('linux'))
        if r.returncode != 0:
            print('stdgen failed:', (r.stderr or '')[-2000:])
            return 1
        # closed stub GOROOT for the compile check
        if os.path.isdir(stubroot):
            shutil.rmtree(stubroot)
        shutil.copytree(out, os.path.join(stubroot, 'src'))
        shutil.copyfile(os.path.join(TOOLCHAIN, 'src', 'go.mod'), os.path.join(stubroot, 'src', 'go.mod'))
        shutil.copytree(os.path.join(TOOLCHAIN, 'src', 'unsafe'), os.path.join(stubroot, 'src', 'unsafe'))
        os.makedirs(os.path.join(stubroot, 'pkg'), exist_ok=True)
        shutil.copytree(os.path.join(TOOLCHAIN, 'pkg', 'include'), os.path.join(stubroot, 'pkg', 'include'))
        for name in os.listdir(os.path.join(TOOLCHAIN, 'pkg', 'tool')):
            shutil.copytree(os.path.join(TOOLCHAIN, 'pkg', 'tool', name), os.path.join(stubroot, 'pkg', 'tool', name))
        env = env_for('myos')
        env['GOROOT'] = stubroot
        bad = []
        for i in range(0, len(pkgs), 15):
            chunk = pkgs[i:i + 15]
            r = run([GO, 'build'] + chunk, cwd=os.path.join(stubroot, 'src'), env=env)
            if r.returncode != 0:
                for p in chunk:
                    rr = run([GO, 'build', p], cwd=os.path.join(stubroot, 'src'), env=env)
                    if rr.returncode != 0:
                        bad.append((p, (rr.stderr or rr.stdout).strip().splitlines()))
        if not bad:
            break
        culprits = set()
        for p, lines in bad:
            for line in lines:
                if line.startswith('# '):
                    culprits.add(line[2:].split(':')[0].strip().split(' ')[0])
        new = culprits - skip
        print('round %d: %d stub packages fail; adding %s to -skipgeneric' % (iteration + 1, len(bad), sorted(new)))
        if not new:
            for p, lines in bad[:10]:
                print('  ', p, '::', ' | '.join(lines[:3])[:240])
            print('cannot converge')
            return 1
        skip |= new
    else:
        print('did not converge')
        return 1

    # 4) install into the repository
    if os.path.isdir(STUBS):
        shutil.rmtree(STUBS)
    shutil.copytree(out, STUBS)
    shutil.copyfile(os.path.join(WORK, 'contract.json'), CONTRACT)

    # 5) report
    c = json.load(open(CONTRACT, encoding='utf-8'))['packages']
    gb = sum(len(e.get('generic_bodies') or []) for e in c.values())
    om = sum(len(e.get('omitted') or []) for e in c.values())
    op = sum(len(e.get('opaque') or []) for e in c.values())
    gom = []
    for p, e in c.items():
        for k, reason in (e.get('omit_reason') or {}).items():
            if 'generic' in reason:
                gom.append(p + '.' + k)
    print('stub tree: %s (%d packages); contract: %s' % (STUBS, len(c), CONTRACT))
    print('generic bodies: %d; generic items omitted: %d %s' % (gb, len(gom), gom))
    print('omitted items: %d; opaque types: %d' % (om, op))
    return 0


if __name__ == '__main__':
    sys.exit(main())
