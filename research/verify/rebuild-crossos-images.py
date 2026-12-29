#!/usr/bin/env python3
"""Rebuild all module images from source for the crossos contract.

Two kinds of images are produced in research/proto/build/:

* 66 **crossos** images (the former "portable" set):
    - source gate: check-crossos-source.py rejects OS-specific source;
    - opaque gate: check-crossos-opaque.sh rejects by-value use of opaque
      contract types (net.Dialer, os.ProcAttr, ... must stay behind *T);
    - module objects compiled with GOOS=myos against the API-only crossos
      standard-library contract stubs (research/verify/crossos-stdlib, assembled
      into the crossos GOROOT by prepare-crossos-toolchain.sh);
    - linked in linker module-link mode (-myosmodulelink): no OS standard
      library is linked; stdlib/runtime references stay imports with signatures
      from research/verify/crossos-import-sigs.txt;
    - image attributes: target=crossos, host=crossos, abi=canonical, goos=myos.
* 4 **native OS-targeted** images (mod14/mod82 for windows/linux): GOOS=<os>
  objects compiled against that OS's real stdlib, linked normally with
  -myostarget=<os>/amd64; attributes derived by the linker (host=<os>,
  abi=native, goos=<os>).

Finally research/verify/crossos-image-hashes.txt is refreshed for the 66
crossos images.

Usage: python3 research/verify/rebuild-crossos-images.py [mod ...]
Run from anywhere; requires research/toolchain/go (fork toolchain). The stub
GOROOT (CROSSOS_GOROOT, default <repo>/.gotmp/myosroot) is assembled on demand.
"""
import hashlib
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
R = ROOT.replace('\\', '/')
GO = os.environ.get('CROSSOS_GO', os.path.join(ROOT, 'research', 'toolchain', 'go', 'bin', 'go'))
if not os.path.exists(GO) and os.path.exists(GO + '.exe'):
    GO += '.exe'
STUBROOT = os.environ.get('CROSSOS_GOROOT', os.path.join(ROOT, '.gotmp', 'myosroot'))
SIGS = os.path.join(ROOT, 'research', 'verify', 'crossos-import-sigs.txt')
GATE = os.path.join(HERE, 'check-crossos-source.py')
OPAQUE_GATE = os.path.join(HERE, 'check-crossos-opaque.sh')
BUILD = os.path.join(ROOT, 'research', 'proto', 'build')
WORK = os.path.join(ROOT, '.gotmp', 'crossos-build')
OBJDIR = os.path.join(WORK, 'objs')

# The crossos corpus (formerly the legacy "portable" set).
CROSSOS = ('mod8 mod30 mod31 mod32 mod14 mod33 mod35 mod36 mod37 mod38 mod39 mod40 '
           'mod41 mod42 mod44 mod45 mod46 mod47 mod51 mod52 mod53 mod54 mod55 mod56 '
           'mod57 mod58 mod59 mod60 mod61 mod62 mod63 mod64 mod65 mod66 mod67 mod68 '
           'mod69 mod70 mod71 mod72 mod73 mod74 mod75 mod76 mod77 mod78 mod79a mod79b '
           'mod80 mod81 mod84 mod86 mod87 mod88 mod89 mod90 mod91 mod92 mod93 mod94 '
           'mod85a mod85b mod95 mod96 mod97 mod98').split()

# Entry symbols that are not myos/<mod>.Run (kept from the original corpus).
ENTRY = {
    'mod8': 'myos/mod8.SumSlice', 'mod14': 'myos/mod14.MaxInt', 'mod44': 'main.main',
    'mod72': 'myos/mod72.Save', 'mod73': 'myos/mod73.Save', 'mod74': 'myos/mod74.Save',
    'mod79a': 'myos/mod79.Run', 'mod79b': 'myos/mod79.Run',
    'mod85a': 'myos/mod85.Run', 'mod85b': 'myos/mod85.Run',
}

# name, prog dir, module package, entry, target, GOOS
TARGETED = [
    ('mod14-win', 'prog14', 'myos/mod14', 'myos/mod14.MaxInt', 'windows/amd64', 'windows'),
    ('mod14-linux-target', 'prog14', 'myos/mod14', 'myos/mod14.MaxInt', 'linux/amd64', 'linux'),
    ('mod82-win-target', 'prog82', 'myos/mod82', 'myos/mod82.Run', 'windows/amd64', 'windows'),
    ('mod82-linux-target', 'prog82', 'myos/mod82', 'myos/mod82.Run', 'linux/amd64', 'linux'),
]


def run(cmd, env, cwd=None):
    r = subprocess.run(cmd, env=env, cwd=cwd, capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(' '.join(cmd) + '\n' + (r.stdout + r.stderr)[-1200:])


def base_env():
    env = dict(os.environ)
    env.update({
        'GOTOOLCHAIN': 'local', 'GOPROXY': 'off', 'CGO_ENABLED': '0', 'GOARCH': 'amd64',
        'GOCACHE': os.path.join(ROOT, 'research', 'verify', 'tmp', 'gocache'),
        'GOTMPDIR': os.path.join(ROOT, '.gotmp'), 'TMP': os.path.join(ROOT, '.gotmp'),
        'TEMP': os.path.join(ROOT, '.gotmp'),
    })
    return env


def ensure_stubroot():
    if os.path.isdir(os.path.join(STUBROOT, 'src', 'fmt')) and os.path.isdir(os.path.join(STUBROOT, 'pkg', 'tool')):
        return
    subprocess.run(['bash', os.path.join(HERE, 'prepare-crossos-toolchain.sh')], check=True,
                   env=dict(os.environ, CROSSOS_GOROOT=STUBROOT))


def rel(path, start):
    return os.path.relpath(path, start).replace('\\', '/')


def crossos_env():
    env = base_env()
    env.update({'GOROOT': STUBROOT, 'GO111MODULE': 'on', 'GOOS': 'myos'})
    return env


def native_env(goos):
    env = base_env()
    env.update({'GOROOT': os.path.join(ROOT, 'research', 'toolchain', 'go'), 'GO111MODULE': 'on', 'GOOS': goos})
    return env


def check_gate(prog, src):
    g = subprocess.run([sys.executable, GATE, src], capture_output=True, text=True)
    if g.returncode != 0:
        raise RuntimeError('crossos source gate failed for %s (OS-specific source; use an OS-targeted target):\n%s%s'
                           % (prog, g.stdout, g.stderr))


def check_opaque_gate():
    g = subprocess.run(['bash', OPAQUE_GATE], capture_output=True, text=True)
    if g.returncode != 0:
        raise RuntimeError('crossos opaque-type gate failed for the corpus (an opaque stdlib type is used by value; use *T instead):\n%s%s'
                           % (g.stdout, g.stderr))


def build_crossos(mod):
    prog = 'prog' + mod[3:]
    src = os.path.join(ROOT, 'research', 'proto', prog)
    check_gate(prog, src)
    entry = ENTRY.get(mod, 'myos/' + mod + '.Run')
    env = crossos_env()
    out = os.path.join(WORK, 'mod-%s' % mod)
    rc = subprocess.run([GO, 'list', '-f', '{{.ImportPath}}|{{.Name}}', 'myos/...'], cwd=src, env=env,
                        capture_output=True, text=True)
    if rc.returncode != 0:
        raise RuntimeError('go list failed for %s: %s' % (prog, (rc.stderr or rc.stdout)[-500:]))
    objs = []
    for line in rc.stdout.splitlines():
        if '|' not in line:
            continue
        imp, name = line.split('|', 1)
        if imp == 'myos/main':
            continue
        if name == 'main':
            # Module package at the module root (prog44): compile the object
            # directly so no executable is produced.
            files = sorted(f for f in os.listdir(src) if f.endswith('.go') and not f.endswith('_test.go'))
            obj = os.path.join(OBJDIR, 'crossos-%s-root.o' % mod)
            run([GO, 'tool', 'compile', '-p', 'main', '-trimpath', ROOT, '-l', '-pack', '-o', obj] + files, env, cwd=src)
            objs.append(obj)
            continue
        if imp.startswith('myos/'):
            obj = os.path.join(OBJDIR, 'crossos-%s-%s.o' % (mod, imp[5:].replace('/', '_')))
            run([GO, 'build', '-gcflags=all=-l', '-o', obj, imp], env, cwd=src)
            objs.append(obj)
    if not objs:
        raise RuntimeError('no module packages in ' + prog)
    h = hashlib.sha256()
    for o in objs:
        h.update(os.path.basename(o).encode())
        h.update(open(o, 'rb').read())
    h.update(entry.encode())
    h.update(b'crossos-1')
    outimg = 'research/proto/build/%s-meta.myx' % mod
    outrel = rel(os.path.join(ROOT, outimg), src)
    objarg = ','.join(rel(o, src) for o in objs)
    meta = os.path.join(WORK, '%s-meta' % mod)
    ld = ('-buildid=' + h.hexdigest()[:32] + ' -myosout=' + outrel +
          ' -myosmoduleobjs=' + objarg + ' -myosentry=' + entry +
          ' -myostarget=crossos -myoshost=crossos -myosabi=canonical -myosmodulelink' +
          ' -myosimportsigs=' + rel(SIGS, src))
    mainpkg = './main' if os.path.isdir(os.path.join(src, 'main')) else '.'
    run([GO, 'build', '-gcflags=all=-l', '-ldflags=' + ld, '-o', meta, mainpkg], env, cwd=src)
    img = os.path.join(BUILD, '%s-meta.myx' % mod)
    data = open(img, 'rb').read()
    print('OK %-22s crossos entry=%s sha256=%s' % (mod, entry, hashlib.sha256(data).hexdigest()), flush=True)


def build_targeted(name, prog, pkg, entry, target, goos):
    src = os.path.join(ROOT, 'research', 'proto', prog)
    env = native_env(goos)
    obj = os.path.join(OBJDIR, 'native-%s.o' % name)
    run([GO, 'build', '-gcflags=all=-l', '-o', obj, pkg], env, cwd=src)
    h = hashlib.sha256()
    h.update(open(obj, 'rb').read())
    h.update(entry.encode())
    h.update(target.encode())
    h.update(b'native-1')
    outimg = 'research/proto/build/%s-meta.myx' % name
    outrel = rel(os.path.join(ROOT, outimg), src)
    meta = os.path.join(WORK, '%s-meta' % name)
    ld = ('-buildid=' + h.hexdigest()[:32] + ' -myosout=' + outrel +
          ' -myosmoduleobjs=' + rel(obj, src) + ' -myosentry=' + entry +
          ' -myostarget=' + target)
    run([GO, 'build', '-gcflags=all=-l', '-ldflags=' + ld, '-o', meta, './main'], env, cwd=src)
    img = os.path.join(BUILD, '%s-meta.myx' % name)
    data = open(img, 'rb').read()
    print('OK %-22s native  target=%s entry=%s sha256=%s' % (name, target, entry, hashlib.sha256(data).hexdigest()), flush=True)


def update_hashes():
    lines = []
    for m in CROSSOS:
        p = os.path.join(BUILD, m + '-meta.myx')
        if os.path.exists(p):
            lines.append(hashlib.sha256(open(p, 'rb').read()).hexdigest() + '  ' + m + '-meta.myx')
    hl = os.path.join(ROOT, 'research', 'verify', 'crossos-image-hashes.txt')
    open(hl, 'w', encoding='utf-8', newline='\n').write('\n'.join(lines) + '\n')
    print('updated', hl, len(lines), 'entries')


def main():
    os.makedirs(OBJDIR, exist_ok=True)
    mods = sys.argv[1:] or (CROSSOS + [t[0] for t in TARGETED])
    ensure_stubroot()
    check_opaque_gate()
    done = 0
    for m in mods:
        t = next((t for t in TARGETED if t[0] == m), None)
        if t:
            build_targeted(*t)
        else:
            build_crossos(m)
        done += 1
    print('done %d/%d' % (done, len(mods)))
    update_hashes()


if __name__ == '__main__':
    main()
