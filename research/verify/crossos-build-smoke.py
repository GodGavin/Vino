#!/usr/bin/env python3
"""M3/M4 build+load smoke test for crossos images.

For every corpus module (the legacy portable set) this builds a real crossos
image:
  1. module objects with GOOS=myos against the crossos stdlib contract stubs;
  2. metadata link in -myosmodulelink mode (no OS stdlib linked; unresolved
     references are imports with signatures from crossos-import-sigs.txt);
  3. load the image with the crossos-capable host via the console ctl script.

Usage: crossos-build-smoke.py [mod ...]   (default: all legacy portable modules)
Output images: research/proto/build/crossos/<mod>-meta.myx (untracked until M4).
"""
import hashlib
import os
import re
import struct
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
R = ROOT.replace('\\', '/')
GO = R + '/research/toolchain/go/bin/go.exe'
STUBROOT = R + '/.gotmp/myosroot'
SIGS = R + '/research/verify/crossos-import-sigs.txt'
HOST = R + '/.gotmp/m3out/myosmeta-crossos.exe'
WORK = R + '/.gotmp/crossos-out'
OBJDIR = WORK + '/objs'
BUILD = R + '/research/proto/build'
OUTDIR = BUILD + '/crossos'
for d in (WORK, OBJDIR, OUTDIR):
    os.makedirs(d, exist_ok=True)

ENV = dict(os.environ)
ENV.update({
    'GOROOT': STUBROOT, 'GOTOOLCHAIN': 'local', 'GO111MODULE': 'on',
    'GOOS': 'myos', 'GOARCH': 'amd64', 'CGO_ENABLED': '0', 'GOPROXY': 'off',
    'GOCACHE': R + '/research/verify/tmp/gocache',
    'GOTMPDIR': R + '/.gotmp', 'TMP': R + '/.gotmp', 'TEMP': R + '/.gotmp',
})


def parse_image(path):
    b = open(path, 'rb').read()
    _, _, _, _, entry = struct.unpack_from('<IIIII', b, 8)
    syms, target = [], ''
    off = 28
    while off + 8 <= len(b):
        tag, n = struct.unpack_from('<II', b, off)
        p = b[off + 8:off + 8 + n]
        off += 8 + n
        if tag == 2:
            ln = struct.unpack_from('<I', p, 0)[0]
            syms.append(p[4:4 + ln].decode(errors='replace'))
        elif tag == 5:
            ln = struct.unpack_from('<I', p, 0)[0]
            target = p[4:4 + ln].decode(errors='replace')
    return target, syms[entry], syms


def portable_mods():
    s = open(R + '/research/verify/rebuild-portable-images.py', encoding='utf-8').read()
    m = re.search(r'PORTABLE = \((.*?)\)\n', s, re.S)
    return re.findall(r'mod[0-9a-z]+', m.group(1))


def run(cmd, cwd=None, env=None):
    r = subprocess.run(cmd, cwd=cwd, env=env or ENV, capture_output=True, text=True)
    return r.returncode, (r.stdout + r.stderr)


def build_one(mod):
    prog = 'prog' + mod[3:]
    src = R + '/research/proto/' + prog
    old = BUILD + '/' + mod + '-meta.myx'
    if not os.path.exists(old):
        return 'no legacy image (skip)'
    _, entry, _ = parse_image(old)
    rc, out = run([GO, 'list', '-f', '{{.ImportPath}}|{{.Name}}', 'myos/...'], cwd=src)
    if rc != 0:
        return 'go list failed: ' + out.strip()[-160:]
    pkgs = []
    for line in out.splitlines():
        if '|' not in line:
            continue
        imp, name = line.split('|', 1)
        if imp == 'myos/main' or name == 'main':
            if imp == 'myos/main':
                continue
            # module package at module root (package main): compile directly
            files = sorted(f for f in os.listdir(src) if f.endswith('.go') and not f.endswith('_test.go'))
            obj = OBJDIR + '/' + mod + '-root.o'
            rc, o = run([GO, 'tool', 'compile', '-p', 'main', '-trimpath', R, '-l', '-pack', '-o', obj] + files, cwd=src)
            if rc != 0:
                return 'compile root failed: ' + o.strip()[-200:]
            pkgs.append(('main', obj))
            continue
        if imp.startswith('myos/'):
            obj = OBJDIR + '/' + mod + '-' + imp[5:].replace('/', '_') + '.o'
            rc, o = run([GO, 'build', '-gcflags=all=-l', '-o', obj, imp], cwd=src)
            if rc != 0:
                return 'compile ' + imp + ' failed: ' + o.strip()[-200:]
            pkgs.append((imp, obj))
    if not pkgs:
        return 'no module packages'
    rel = '../../../.gotmp/crossos-out/objs/'
    objarg = ','.join(rel + os.path.basename(o) for _, o in pkgs)
    img = OUTDIR + '/' + mod + '-meta.myx'
    outimg = '../../../research/proto/build/crossos/' + mod + '-meta.myx'
    meta = WORK + '/' + mod + '-meta'
    h = hashlib.sha256()
    for _, o in pkgs:
        h.update(open(o, 'rb').read())
    h.update(entry.encode())
    ld = ('-buildid=' + h.hexdigest()[:32] + ' -myosout=' + outimg + ' -myosmoduleobjs=' + objarg +
          ' -myosentry=' + entry + ' -myostarget=crossos -myoshost=crossos -myosabi=canonical ' +
          '-myosmodulelink -myosimportsigs=../../../research/verify/crossos-import-sigs.txt')
    mainpkg = './main' if os.path.isdir(os.path.join(src, 'main')) else '.'
    rc, o = run([GO, 'build', '-gcflags=all=-l', '-ldflags=' + ld, '-o', meta, mainpkg], cwd=src)
    if rc != 0:
        return 'module link failed: ' + o.strip()[-260:]
    if not os.path.exists(img):
        return 'no image written'
    script = WORK + '/' + mod + '-ctl.txt'
    with open(script, 'w', encoding='utf-8') as f:
        f.write('load ' + img.replace('/', '\\') + '\nlist\nquit\n')
    rc, o = run([HOST, 'ctl', script], cwd=ROOT, env=dict(os.environ))
    if 'gen 1 loaded:' not in o:
        return 'load failed: ' + ' | '.join(l for l in o.splitlines() if 'error' in l or 'panic' in l)[:260]
    return 'OK ' + os.path.getsize(img).__repr__() + ' bytes'


def main():
    mods = sys.argv[1:] or portable_mods()
    ok, bad = [], []
    for i, mod in enumerate(mods):
        res = build_one(mod)
        print('%-8s %s' % (mod, res), flush=True)
        if res.startswith('OK') or 'skip' in res:
            ok.append(mod)
        else:
            bad.append((mod, res))
    print('\nCROSSOS SMOKE: %d/%d ok, %d failed' % (len(ok), len(mods), len(bad)))
    for mod, res in bad:
        print('  FAIL', mod, '::', res)
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(main())
