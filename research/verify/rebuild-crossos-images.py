#!/usr/bin/env python3
"""Rebuild all module images from source with the normal Go build (GOOS=myos).

Every corpus module is a normal Go program (package main, entry main.main, Go
module path = module name); see convert-corpus.py and corpus-conversion-plan.md.

* 66 **crossos** modules (research/proto/progXX):
      GOOS=myos GOARCH=amd64 go build -o research/proto/build/<name>-meta.myx .
  -> crossos module: host=crossos, abi=canonical, goos=myos; the standard
  library is the cross-OS contract at $GOROOT/myos/src (module link mode,
  import signature table automatic); the module name is the Go module path;
  packages imported from other (non-vendored) Go modules become module
  dependencies (record 16) automatically.
  Gates before building: check-crossos-source.py rejects OS-specific source;
  check-crossos-opaque.sh rejects by-value use of opaque contract types.
* 4 **OS-specific** modules (prog14 / prog82 for windows and linux):
      GOOS=myos GOARCH=amd64 go build -myoshost=<os> -o ...-meta.myx .
  -> built against that OS's real standard library / build tags / syscalls;
  image attributes host=<os>, abi=native, goos=<os> (loads on that OS only).

refresh research/verify/crossos-image-hashes.txt for the 66 crossos images.

Usage: python3 research/verify/rebuild-crossos-images.py [name ...]
Requires the fork toolchain (research/toolchain/go, or CROSSOS_TOOLCHAIN /
GOROOT) with the crossos contract installed ($GOROOT/myos/src and
$GOROOT/myos/import-sigs.txt); prepare-crossos-toolchain.sh installs it on
demand.
"""
import hashlib
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
R = ROOT.replace('\\', '/')


def bash_exe():
    """Return a working bash. On Windows, `bash` on PATH resolves to the WSL
    stub when the caller is PowerShell, so prefer Git for Windows' bash."""
    if os.name == 'nt':
        for cand in (r'C:\Program Files\Git\bin\bash.exe', r'C:\Program Files\Git\usr\bin\bash.exe'):
            if os.path.exists(cand):
                return cand
    return 'bash'


BASH = bash_exe()


def toolchain():
    for cand in (os.environ.get('CROSSOS_TOOLCHAIN'), os.environ.get('GOROOT'),
                 os.path.join(ROOT, 'research', 'toolchain', 'go')):
        if cand and os.path.isdir(os.path.join(cand, 'pkg', 'tool')):
            return cand
    return os.path.join(ROOT, 'research', 'toolchain', 'go')


TOOLCHAIN = toolchain()
GO = os.environ.get('CROSSOS_GO', os.path.join(TOOLCHAIN, 'bin', 'go'))
if not os.path.exists(GO) and os.path.exists(GO + '.exe'):
    GO += '.exe'
GATE = os.path.join(HERE, 'check-crossos-source.py')
OPAQUE_GATE = os.path.join(HERE, 'check-crossos-opaque.sh')
BUILD = os.path.join(ROOT, 'research', 'proto', 'build')

CROSSOS = ('mod8 mod30 mod31 mod32 mod14 mod33 mod35 mod36 mod37 mod38 mod39 mod40 '
           'mod41 mod42 mod44 mod45 mod46 mod47 mod51 mod52 mod53 mod54 mod55 mod56 '
           'mod57 mod58 mod59 mod60 mod61 mod62 mod63 mod64 mod65 mod66 mod67 mod68 '
           'mod69 mod70 mod71 mod72 mod73 mod74 mod75 mod76 mod77 mod78 mod79a mod79b '
           'mod80 mod81 mod84 mod86 mod87 mod88 mod89 mod90 mod91 mod92 mod93 mod94 '
           'mod85a mod85b mod95 mod96 mod97 mod98').split()

# name, prog dir, -myoshost value
TARGETED = [
    ('mod14-win', 'prog14', 'windows'),
    ('mod14-linux-target', 'prog14', 'linux'),
    ('mod82-win-target', 'prog82', 'windows'),
    ('mod82-linux-target', 'prog82', 'linux'),
]


def env_for(goos):
    env = dict(os.environ)
    env.update({
        'GOROOT': TOOLCHAIN, 'GOTOOLCHAIN': 'local', 'GO111MODULE': 'on', 'GOPROXY': 'off',
        'CGO_ENABLED': '0', 'GOARCH': 'amd64', 'GOOS': goos,
        'GOCACHE': os.path.join(ROOT, 'research', 'verify', 'tmp', 'gocache'),
        'GOTMPDIR': os.path.join(ROOT, '.gotmp'), 'TMP': os.path.join(ROOT, '.gotmp'),
        'TEMP': os.path.join(ROOT, '.gotmp'),
    })
    return env


def ensure_contract():
    if os.path.isdir(os.path.join(TOOLCHAIN, 'myos', 'src', 'fmt')) and os.path.isfile(
            os.path.join(TOOLCHAIN, 'myos', 'import-sigs.txt')):
        return
    subprocess.run([BASH, os.path.join(HERE, 'prepare-crossos-toolchain.sh')], check=True,
                   env=dict(os.environ, CROSSOS_TOOLCHAIN=TOOLCHAIN))


def check_gate(prog, src):
    g = subprocess.run([sys.executable, GATE, src], capture_output=True, text=True)
    if g.returncode != 0:
        raise RuntimeError('crossos source gate failed for %s (OS-specific source; use an OS-specific module):\n%s%s'
                           % (prog, g.stdout, g.stderr))


def check_opaque_gate():
    g = subprocess.run([BASH, OPAQUE_GATE], capture_output=True, text=True)
    if g.returncode != 0:
        raise RuntimeError('crossos opaque-type gate failed for the corpus (an opaque stdlib type is used by value; use *T instead):\n%s%s'
                           % (g.stdout, g.stderr))


def build(mod, prog, host=None):
    src = os.path.join(ROOT, 'research', 'proto', prog)
    out = os.path.join(BUILD, '%s-meta.myx' % mod)
    cmd = [GO, 'build']
    if host:
        cmd += ['-myoshost=' + host]
    cmd += ['-o', out, '.']
    r = subprocess.run(cmd, cwd=src, env=env_for('myos'), capture_output=True, text=True,
                       encoding='utf-8', errors='replace')
    if r.returncode != 0:
        raise RuntimeError('go build failed for %s (%s):\n%s' % (mod, prog, (r.stderr or r.stdout)[-1500:]))
    data = open(out, 'rb').read()
    print('OK %-22s %-10s entry=main.main sha256=%s' % (mod, 'host=' + (host or 'crossos'), hashlib.sha256(data).hexdigest()), flush=True)


def update_hashes():
    lines = []
    for m in CROSSOS:
        p = os.path.join(BUILD, '%s-meta.myx' % m)
        lines.append('%s  %s-meta.myx' % (hashlib.sha256(open(p, 'rb').read()).hexdigest(), m))
    with open(os.path.join(HERE, 'crossos-image-hashes.txt'), 'w', encoding='utf-8', newline='\n') as f:
        f.write('\n'.join(lines) + '\n')
    print('hash list updated: %d crossos images' % len(lines))


def main():
    ensure_contract()
    names = sys.argv[1:]
    if names:
        unknown = [n for n in names if n not in CROSSOS and n not in [t[0] for t in TARGETED]]
        if unknown:
            print('unknown image name(s): %s' % ', '.join(unknown))
            sys.exit(1)
    else:
        for prog in sorted(set(['prog' + m[3:] for m in CROSSOS])):
            check_gate(prog, os.path.join(ROOT, 'research', 'proto', prog))
        check_opaque_gate()
    for m in CROSSOS:
        if not names or m in names:
            build(m, 'prog' + m[3:])
    for name, prog, host in TARGETED:
        if not names or name in names:
            build(name, prog, host)
    if not names:
        update_hashes()


if __name__ == '__main__':
    main()
