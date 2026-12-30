#!/usr/bin/env python3
"""WeCronGo as a crossos application module depending on a Windows platform module.

Split:
  myos/wecron      crossos module: the whole WeCronGo application (HTTP server,
                   scheduler, WeChat hook, EOS RAM checker, embedded frontend
                   assets, x/image poster rendering, database/sql client).
                   GOOS=myos go build -o modwecron-meta.myx ./cmd/wecron
  myos/wecronplat  host=windows platform module: only the OS-specific SQLite
                   database/sql driver + its Windows libc (modernc.org/sqlite,
                   modernc.org/libc, go-isatty, x/sys, ...), plus the ffmpeg
                   child-process helper. It registers the "sqlite" driver in
                   the host process's database/sql registry at load time.
                   GOOS=myos go build -myoshost=windows -o modwecronplat-win-meta.myx ./cmd/wecronplat
  myos/wecronx     crossos launcher (kept): runs myos/wecron.Run, the app's
                   exported entry, through the module dependency binding.

The old all-in-one Windows module image modwecron-win-meta.myx (module
myos/wecron, host=windows) is kept as the previous generation to verify
module hot update: same module name, old = host=windows all-in-one, new =
crossos app + platform dependency.

Checks (Windows host):
  A) platform + crossos app: load, deps resolve host=windows, HTTP endpoints,
     SQLite database, unload of the platform module refused;
  B) missing dependency: loading the app without the platform module fails;
  C) hot update: old all-in-one myos/wecron (host=windows) -> new crossos
     myos/wecron via `update`; the new generation serves HTTP; the old
     generation unloads;
  D) wecronx launcher resolves to the crossos app module and hands off.
"""
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))).replace('\\', '/')
HOST = os.environ.get('MYOS_HOST', ROOT + '/research/verify/bin/myosmeta.exe')
BUILD = ROOT + '/research/proto/build'
WORK = ROOT + '/.gotmp/wecron-x'
os.makedirs(WORK, exist_ok=True)

PLAT = BUILD + '/modwecronplat-win-meta.myx'
APP = BUILD + '/modwecron-meta.myx'
OLD = BUILD + '/modwecron-win-meta.myx'
XIMG = BUILD + '/wecronx-meta.myx'
PORT = 18082
ADDR = '127.0.0.1:%d' % PORT

fails = []


def check(cond, msg):
    if cond:
        print('PASS', msg)
    else:
        print('FAIL', msg)
        fails.append(msg)


def http(path, timeout=5):
    req = urllib.request.Request('http://%s%s' % (ADDR, path), headers={'User-Agent': 'myos-wecron-test'})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.headers.get('Content-Type', ''), r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers.get('Content-Type', ''), e.read()


def wait_http(proc, deadline=60):
    end = time.time() + deadline
    while time.time() < end:
        if proc.poll() is not None:
            return False
        try:
            st, _, _ = http('/', timeout=2)
            if st == 200:
                return True
        except Exception:
            pass
        time.sleep(0.4)
    return False


def run_ctl(name, lines, env, wait_seconds=0, http_check=False, probe=None):
    ctl = WORK + '/' + name + '.ctl'
    open(ctl, 'w', encoding='utf-8', newline='\n').write('\n'.join(lines) + '\n')
    log = WORK + '/' + name + '.log'
    lf = open(log, 'w', encoding='utf-8')
    proc = subprocess.Popen([HOST, 'ctl', ctl], cwd=ROOT, env=env, stdout=lf, stderr=subprocess.STDOUT)
    up = False
    if http_check:
        up = wait_http(proc)
        if probe is not None:
            probe(up)
    try:
        proc.wait(timeout=wait_seconds or 120)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()
    lf.close()
    return open(log, encoding='utf-8', errors='replace').read(), up, log


def main():
    if not (os.path.exists(PLAT) and os.path.exists(APP) and os.path.exists(OLD) and os.path.exists(XIMG)):
        subprocess.run(['bash', ROOT + '/research/verify/build-wecron-crossos-demo.sh'], cwd=ROOT, check=True)
    test_db = WORK + '/wecron-crossos.db'

    def fresh_db():
        for f in (test_db, test_db + '-wal', test_db + '-shm'):
            if os.path.exists(f):
                os.remove(f)
        return test_db

    env = dict(os.environ)
    env.update({'WECRON_ADDR': ADDR, 'WECRON_DB_PATH': fresh_db(),
                'WX_APPID': 'wxtestappid', 'WX_APPSECRET': 'wxtestsecret', 'WX_SIGN_TOKEN': 'wxtestsigntoken'})

    # --- scenario A: platform + crossos app (the real service) ---
    def probeA(up):
        check(up, 'A: service answers HTTP within 60s')
        if not up:
            return
        st, ct, body = http('/')
        check(st == 200 and ('微定时' in body.decode('utf-8', 'replace') or 'WeCron' in body.decode('utf-8', 'replace')),
              'A: GET / -> 200 WeCron home (%d bytes)' % len(body))
        st, ct, body = http('/static/css/common_home.css')
        check(st == 200 and 'text/css' in ct and len(body) > 100, 'A: GET /static/css/common_home.css -> 200 text/css')
        st, ct, body = http('/reminds/api/')
        check(st == 401 and b'Authentication credentials were not provided' in body, 'A: GET /reminds/api/ -> 401 JSON')
        st, ct, body = http('/wxhook?signature=0&timestamp=0&nonce=0&echostr=ping')
        check(st == 200 and b'Welcome to WeCron' in body, 'A: GET /wxhook -> 200 Welcome to WeCron')

    out, up, logA = run_ctl('service', [
        'load research/proto/build/modwecronplat-win-meta.myx',
        'load research/proto/build/modwecron-meta.myx',
        'deps 2',
        'start 2',
        'sleep 7000',
        'unload 1',
        'list',
        'quit',
    ], env, http_check=True, probe=probeA)
    check('myos/wecronplat  host=crossos  ->  resolved: loaded module (host=windows)' in out,
          'A: deps 2 resolves the Windows platform module for the crossos app')
    check('unload refused: generation 1 (main.main) is still required by loaded module(s) myos/wecron; unload them first' in out,
          'A: unload of the platform module refused while the crossos app needs it')
    check('myos/wecronplat' in out and 'myos/wecron ' in out, 'A: list shows the module names')
    stripped = out.replace('error: unload refused: generation 1 (main.main) is still required by loaded module(s) myos/wecron; unload them first', '')
    check('error: ' not in stripped, 'A: no unexpected console errors')
    check(os.path.exists(test_db) and os.path.getsize(test_db) > 0, 'A: SQLite database created (%s bytes)' % (os.path.getsize(test_db) if os.path.exists(test_db) else 0))

    # --- scenario B: missing dependency ---
    outB, _, _ = run_ctl('missing', [
        'load research/proto/build/modwecron-meta.myx',
        'quit',
    ], env)
    check('dependency: missing dependency: myos/wecronplat (host=crossos); load it first' in outB,
          'B: crossos app without the platform module fails with a clear missing-dependency error')

    # --- scenario C: module hot update: old all-in-one host=windows myos/wecron -> new crossos app ---
    envC = dict(env)
    envC['WECRON_DB_PATH'] = fresh_db()
    def probeC(up):
        check(up, 'C: updated generation (new crossos myos/wecron) answers HTTP')
        if up:
            st, ct, body = http('/')
            check(st == 200 and len(body) > 1000, 'C: GET / on the updated generation -> 200 (%d bytes)' % len(body))

    outC, upC, logC = run_ctl('update', [
        'load research/proto/build/modwecronplat-win-meta.myx',
        'load research/proto/build/modwecron-win-meta.myx',
        'update research/proto/build/modwecron-meta.myx',
        'list',
        'deps 3',
        'start 3',
        'sleep 7000',
        'retire 2',
        'list',
        'quit',
    ], envC, http_check=True, probe=probeC)
    check('gen 2 loaded: main.main' in outC and 'gen 3 loaded and switched: main.main' in outC, 'C: old (host=windows) and new (crossos) generations of myos/wecron loaded via update')
    check('retire gen 2: ok' in outC or 'retired gen 2' in outC, 'C: old myos/wecron generation retired after update')
    check('myos/wecron' in outC and 'myos/wecronplat' in outC, 'C: list shows module names for both myos/wecron generations and the platform module')
    check('deps gen 3 (main.main):' in outC and 'myos/wecronplat  host=crossos  ->  resolved: loaded module (host=windows)' in outC,
          'C: new generation resolves the platform module dependency')

    # --- scenario D: wecronx launcher -> crossos app ---
    envD = dict(env)
    envD['WECRON_DB_PATH'] = fresh_db()
    def probeD(up):
        check(up, 'D: wecronx launcher reaches the crossos app and serves HTTP')
        if up:
            st, ct, body = http('/')
            check(st == 200 and len(body) > 1000, 'D: GET / through wecronx -> 200 (%d bytes)' % len(body))

    outD, upD, logD = run_ctl('launcher', [
        'load research/proto/build/modwecronplat-win-meta.myx',
        'load research/proto/build/modwecron-meta.myx',
        'load research/proto/build/wecronx-meta.myx',
        'deps 3',
        'start 3',
        'sleep 7000',
        'quit',
    ], envD, http_check=True, probe=probeD)
    check('[gen 3] wecronx: crossos entry -> platform module myos/wecron (host=windows)' in outD,
          'D: wecronx launcher prints its crossos hand-off banner')
    check('myos/wecron  host=crossos  ->  resolved: loaded module (host=crossos)' in outD,
          'D: wecronx resolves myos/wecron to the loaded crossos app module')

    print('WECRON CROSSOS TEST: %s (logs: %s)' % ('PASS' if not fails else 'FAIL (%d)' % len(fails), logA))
    return 1 if fails else 0


if __name__ == '__main__':
    sys.exit(main())
