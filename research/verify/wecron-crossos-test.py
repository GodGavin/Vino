#!/usr/bin/env python3
"""M7: WeCronGo as a crossos module depending on host=windows platform code.

The real WeCronGo application (modernc SQLite's libc, go-isatty, x/sys and
syscall signal handling are OS-specific) is built as the native host=windows
platform module myos/wecron. The crossos module myos/wecronx (GOOS=myos,
crossos stdlib contract, module link, target=crossos) declares the dependency
myos/wecron host=windows and calls myos/wecron.Run; the loader binds the
crossos module's import to the loaded platform module's exported symbol.

Checks (Windows host):
  - platform module loads (gen 1: myos/wecron.Run), crossos module loads
    (gen 2: myos/wecronx.Run) and deps 2 shows the resolved host=windows dep;
  - start 2 prints the crossos hand-off banner and the real WeCronGo service
    answers HTTP: / (200, title), /static/css/common_home.css (200, text/css),
    /reminds/api/ and /eosram/api/ (401 JSON), /wxhook (200 Welcome to WeCron);
  - the SQLite database file is created;
  - unload 1 (platform module) is refused while the crossos module needs it;
  - loading the crossos module without the platform module fails with
    "missing dependency: myos/wecron (host=windows); load it first".

Requires the platform image (build-wecron-crossos-demo.sh) and the host binary
(research/verify/bin/myosmeta.exe; MYOS_HOST overrides).
"""
import os
import shutil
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
PORT = 18082
ADDR = '127.0.0.1:%d' % PORT
DB = WORK + '/wecron-crossos.db'

PLAT = BUILD + '/modwecron-win-meta.myx'
XIMG = BUILD + '/wecronx-meta.myx'


def http(url, timeout=5):
    req = urllib.request.Request(url, headers={'User-Agent': 'myos-wecron-test'})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.headers.get('Content-Type', ''), r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers.get('Content-Type', ''), e.read()


def run_ctl(name, lines, env):
    ctl = WORK + '/' + name + '.ctl'
    open(ctl, 'w', encoding='utf-8', newline='\n').write('\n'.join(lines) + '\n')
    log = WORK + '/' + name + '.log'
    with open(log, 'w', encoding='utf-8') as f:
        r = subprocess.run([HOST, 'ctl', ctl], cwd=ROOT, env=env, stdout=f, stderr=subprocess.STDOUT, timeout=120)
    return open(log, encoding='utf-8', errors='replace').read(), r.returncode, log


def main():
    if not (os.path.exists(PLAT) and os.path.exists(XIMG)):
        subprocess.run(['bash', ROOT + '/research/verify/build-wecron-crossos-demo.sh'], cwd=ROOT, check=True)
    if os.path.exists(DB):
        os.remove(DB)
    env = dict(os.environ)
    env.update({
        'WECRON_ADDR': ADDR,
        'WECRON_DB_PATH': DB,
        'WX_APPID': 'wxtestappid',
        'WX_APPSECRET': 'wxtestsecret',
        'WX_SIGN_TOKEN': 'wxtestsigntoken',
    })
    fails = []

    def check(cond, msg):
        if cond:
            print('PASS', msg)
        else:
            print('FAIL', msg)
            fails.append(msg)

    # --- scenario 1: full service through the crossos -> host=windows dependency
    ctl = WORK + '/service.ctl'
    open(ctl, 'w', encoding='utf-8', newline='\n').write('\n'.join([
        'load research/proto/build/modwecron-win-meta.myx',
        'load research/proto/build/wecronx-meta.myx',
        'deps 2',
        'start 2',
        'sleep 28000',
        'unload 1',
        'quit',
    ]) + '\n')
    log_path = WORK + '/service.log'
    logf = open(log_path, 'w', encoding='utf-8')
    proc = subprocess.Popen([HOST, 'ctl', ctl], cwd=ROOT, env=env, stdout=logf, stderr=subprocess.STDOUT)

    deadline = time.time() + 60
    up = False
    while time.time() < deadline:
        if proc.poll() is not None:
            break
        try:
            st, ct, body = http('http://%s/' % ADDR, timeout=2)
            if st == 200:
                up = True
                break
        except Exception:
            time.sleep(0.5)
        if not up:
            time.sleep(0.5)
    check(up, 'service answers HTTP within 60s')
    if up:
        st, ct, body = http('http://%s/' % ADDR)
        check(st == 200 and ('微定时' in body.decode('utf-8', 'replace') or 'WeCron' in body.decode('utf-8', 'replace')),
              'GET / -> 200 with WeCron title (%d bytes)' % len(body))
        st, ct, body = http('http://%s/static/css/common_home.css' % ADDR)
        check(st == 200 and 'text/css' in ct and len(body) > 100, 'GET /static/css/common_home.css -> 200 text/css (%d bytes)' % len(body))
        st, ct, body = http('http://%s/reminds/api/' % ADDR)
        check(st == 401 and b'Authentication credentials were not provided' in body, 'GET /reminds/api/ -> 401 JSON')
        st, ct, body = http('http://%s/eosram/api/' % ADDR)
        check(st == 401 and b'Authentication credentials were not provided' in body, 'GET /eosram/api/ -> 401 JSON')
        st, ct, body = http('http://%s/wxhook?signature=0&timestamp=0&nonce=0&echostr=ping' % ADDR)
        check(st == 200 and b'Welcome to WeCron' in body, 'GET /wxhook -> 200 Welcome to WeCron (%d bytes)' % len(body))
    try:
        proc.wait(timeout=60)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()
    logf.close()
    out = open(log_path, encoding='utf-8', errors='replace').read()
    check('gen 1 loaded: myos/wecron.Run' in out, 'platform module loaded: gen 1 myos/wecron.Run')
    check('gen 2 loaded: myos/wecronx.Run' in out, 'crossos module loaded: gen 2 myos/wecronx.Run')
    check('myos/wecron  host=windows  ->  resolved: loaded module (host=windows)' in out,
          'deps 2 reports the resolved host=windows dependency')
    check('[gen 2] wecronx: crossos entry -> platform module myos/wecron (host=windows)' in out,
          'crossos entry runs and hands off to the platform module')
    check('unload refused: generation 1 (myos/wecron.Run) is still required by loaded module(s) myos/wecronx; unload them first' in out,
          'unload of the platform module refused while the crossos module depends on it')
    stripped = out.replace('error: unload refused: generation 1 (myos/wecron.Run) is still required by loaded module(s) myos/wecronx; unload them first', '')
    stripped = stripped.replace('unload refused: generation 1 (myos/wecron.Run) is still required by loaded module(s) myos/wecronx; unload them first', '')
    check('error: ' not in stripped, 'no unexpected console errors')
    db_ok = os.path.exists(DB) and os.path.getsize(DB) > 0
    check(db_ok, 'SQLite database file created via the platform module (%s bytes)' % (os.path.getsize(DB) if os.path.exists(DB) else 0))

    # --- scenario 2: missing dependency
    out2, rc2, log2 = run_ctl('missing', [
        'load research/proto/build/wecronx-meta.myx',
        'quit',
    ], env)
    check('dependency: missing dependency: myos/wecron (host=windows); load it first' in out2,
          'crossos module without the platform module fails with a clear missing-dependency error')

    print('WECRON CROSSOS TEST: %s (logs: %s)' % ('PASS' if not fails else 'FAIL (%d)' % len(fails), log_path))
    return 1 if fails else 0


if __name__ == '__main__':
    sys.exit(main())
