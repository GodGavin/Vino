#!/usr/bin/env python3
"""Module-dependency mechanism test (M6 + M8) for the crossos loader.

Builds the synthetic dependency images with build-crossos-deps-demo.sh and
drives the console through ctl scripts with the host binary:

  1. crossos -> crossos: dep1 loaded, app1 declares myos/dep1 (host=crossos);
     app1 binds its imports to dep1's exported function, data variable and type
     (method call, interface boxing, type assertion); unload/retire of dep1 is
     refused while app1 is loaded; after unloading app1, dep1 unloads cleanly.
  2. missing dependency: app1 without dep1 fails with a clear error.
  3. host mismatch: an app declaring dep host=linux fails on this Windows host.
  4. crossos -> host=windows: native windows platform module plat1 loaded,
     crossos appwin binds myos/plat1.Who to it and prints the platform string.
  5. standalone module: deps reports "none (host imports only)".
  6. hot update: dep1 v1 + app1 -> v1; dep1 v2 + new app1 -> newest generation
     (v2); older same-family generation cannot unload while a newer is loaded.
  7. sha256 pinning: matching pin resolves; wrong pin / other generation fails.

Usage: crossos-deps-test.py            (MYOS_HOST overrides the host binary)
"""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))).replace('\\', '/')
HOST = os.environ.get('MYOS_HOST', ROOT + '/research/verify/bin/myosmeta.exe')
WORK = ROOT + '/.gotmp/deps-demo'
os.makedirs(WORK, exist_ok=True)
BUILD = ROOT + '/research/proto/build'


def run_ctl(name, lines):
    script = os.path.join(WORK, name + '.ctl.txt')
    open(script, 'w', encoding='utf-8', newline='\n').write('\n'.join(lines) + '\n')
    r = subprocess.run([HOST, 'ctl', script], cwd=ROOT, capture_output=True, text=True, timeout=180)
    return r.stdout + r.stderr, r.returncode


CASES = [
    ('crossos_to_crossos', [
        'load research/proto/build/dep1-meta.myx',
        'load research/proto/build/app1-meta.myx',
        'deps 2',
        'start 2',
        'sleep 1200',
        'unload 1',
        'retire 1',
        'unload 2',
        'unload 1',
        'quit',
    ], [
        'gen 1 loaded: myos/dep1.Run',
        'gen 2 loaded: myos/app1.Run',
        'deps gen 2 (myos/app1.Run):',
        'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)',
        '[gen 2] app1: dep1-v1 add= 42',
        '[gen 2] app1: data 42',
        '[gen 2] app1: counter 6 Counter(6)',
        '[gen 2] app1: boxed Counter(6)',
        '[gen 2] app1: assert 6',
        'unload refused: generation 1 (myos/dep1.Run) is still required by loaded module(s) myos/app1; unload them first',
        'retire gen 1: still required by loaded module(s) myos/app1; unload them first',
        'unload gen 2: ok (mapping released)',
        'unload gen 1: ok (mapping released)',
    ]),
    ('missing_dependency', [
        'load research/proto/build/app1-meta.myx',
        'quit',
    ], [
        'dependency: missing dependency: myos/dep1 (host=crossos); load it first',
    ]),
    ('host_mismatch_dependency', [
        'load research/proto/build/app1-linuxdep-meta.myx',
        'quit',
    ], [
        'dependency: dependency myos/dep1 requires host=linux, this host=windows/amd64',
    ]),
    ('crossos_to_host_windows', [
        'load research/proto/build/plat1-win-meta.myx',
        'load research/proto/build/appwin-meta.myx',
        'deps 2',
        'start 2',
        'sleep 1200',
        'retire 1',
        'unload 1',
        'quit',
    ], [
        'gen 1 loaded: myos/plat1.Run',
        'gen 2 loaded: myos/appwin.Run',
        'myos/plat1  host=windows  ->  resolved: loaded module (host=windows)',
        '[gen 2] appwin: windows-platform(windows)',
        'retire gen 1: still required by loaded module(s) myos/appwin; unload them first',
        'unload refused: generation 1 (myos/plat1.Run) is still required by loaded module(s) myos/appwin; unload them first',
    ]),
    ('standalone_deps_none', [
        'load research/proto/build/dep1-meta.myx',
        'deps 1',
        'quit',
    ], [
        'deps gen 1 (myos/dep1.Run): none (host imports only)',
    ]),
    ('sha_pin_ok', [
        'load research/proto/build/dep1-meta.myx',
        'load research/proto/build/app1pin-meta.myx',
        'deps 2',
        'start 2',
        'sleep 1200',
        'quit',
    ], [
        'gen 1 loaded: myos/dep1.Run',
        'gen 2 loaded: myos/app1.Run',
        'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)',
        '[gen 2] app1: dep1-v1 add= 42',
    ]),
    ('sha_pin_mismatch', [
        'load research/proto/build/dep1-meta.myx',
        'load research/proto/build/app1badpin-meta.myx',
        'quit',
    ], [
        'gen 1 loaded: myos/dep1.Run',
        'dependency: dependency myos/dep1: image sha256 mismatch',
    ]),
    ('sha_pin_other_generation', [
        'load research/proto/build/dep1v2-meta.myx',
        'load research/proto/build/app1pin-meta.myx',
        'quit',
    ], [
        'gen 1 loaded: myos/dep1.Run',
        'dependency: dependency myos/dep1: image sha256 mismatch',
    ]),
    ('crossos_hot_update_dep', [
        'load research/proto/build/dep1-meta.myx',
        'load research/proto/build/app1-meta.myx',
        'start 2',
        'sleep 1200',
        'load research/proto/build/dep1v2-meta.myx',
        'load research/proto/build/app1-meta.myx',
        'deps 4',
        'start 4',
        'sleep 1200',
        'unload 2',
        'unload 4',
        'unload 2',
        'unload 3',
        'unload 1',
        'quit',
    ], [
        'gen 1 loaded: myos/dep1.Run',
        'gen 2 loaded: myos/app1.Run',
        '[gen 2] app1: dep1-v1 add= 42',
        'gen 3 loaded: myos/dep1.Run',
        'gen 4 loaded: myos/app1.Run',
        'deps gen 4 (myos/app1.Run):',
        'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)',
        '[gen 4] app1: dep1-v2 add= 42',
        'unload refused: module still has references',
        'unload gen 4: ok (mapping released)',
        'unload gen 3: ok (mapping released)',
        'unload gen 1: ok (mapping released)',
    ]),
]


def main():
    need = ['dep1-meta.myx', 'app1-meta.myx', 'app1-linuxdep-meta.myx', 'plat1-win-meta.myx', 'appwin-meta.myx',
            'dep1v2-meta.myx', 'app1pin-meta.myx', 'app1badpin-meta.myx']
    if not all(os.path.exists(os.path.join(BUILD, n)) for n in need):
        subprocess.run(['bash', ROOT + '/research/verify/build-crossos-deps-demo.sh'], cwd=ROOT, check=True)
    failed = 0
    for name, lines, wants in CASES:
        out, rc = run_ctl(name, lines)
        missing = [w for w in wants if w not in out]
        if missing:
            failed += 1
            print('FAIL', name, 'missing expectations:', missing)
            print('--- output ---')
            print(out[-1600:])
        else:
            print('PASS', name)
    print('DEPS TEST: %d/%d cases passed' % (len(CASES) - failed, len(CASES)))
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
