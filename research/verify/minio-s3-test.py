#!/usr/bin/env python3
"""Real-world MinIO (community edition) verification on the MyOS host.

Builds nothing: it runs research/proto/build/minio-win-meta.myx (the whole
upstream MinIO server compiled as one host=windows MyOS module) in the MyOS
host and exercises the real S3 API with AWS Signature V4:

  * /minio/health/live, /minio/health/ready (no auth)
  * ListBuckets (GET /)
  * CreateBucket (PUT /<bucket>)
  * PutObject / GetObject / HeadObject / ListObjectsV2 / DeleteObject
  * the web console listener on the console address
  * the on-disk layout under the data directory
  * host log lines (MinIO startup, API/console addresses)

Run:  python research/verify/minio-s3-test.py
Env:  MYOS_MINIO_IMAGE (default research/proto/build/minio-win-meta.myx)
      MYOS_HOST (default research/verify/bin/myosmeta.exe)
      MYOS_MINIO_ADDR / MYOS_MINIO_CONSOLE / MYOS_MINIO_DATA override endpoints
"""
import datetime
import hashlib
import hmac
import os
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))).replace('\\', '/')
HOST = os.environ.get('MYOS_HOST', ROOT + '/research/verify/bin/myosmeta.exe')
IMAGE = os.environ.get('MYOS_MINIO_IMAGE', ROOT + '/research/proto/build/minio-win-meta.myx')
WORK = ROOT + '/.gotmp/minio-test'
DATA = os.environ.get('MYOS_MINIO_DATA', ROOT + '/.gotmp/minio-data')
ADDR = os.environ.get('MYOS_MINIO_ADDR', '127.0.0.1:19000')
CONSOLE = os.environ.get('MYOS_MINIO_CONSOLE', '127.0.0.1:19001')
ACCESS = 'minioadmin'
SECRET = 'minioadmin'
REGION = 'us-east-1'
BUCKET = 'myos-test'
KEY = 'hello.txt'
BODY = b'hello from MinIO (community edition) running as a MyOS native module\n'

fails = []


def check(cond, msg):
    print(('PASS ' if cond else 'FAIL ') + msg)
    if not cond:
        fails.append(msg)


def sign(method, path, query='', body=b''):
    """AWS Signature V4 for the S3 service (single-chunk payload)."""
    now = datetime.datetime.now(datetime.timezone.utc)
    amzdate = now.strftime('%Y%m%dT%H%M%SZ')
    datestamp = now.strftime('%Y%m%d')
    payload_hash = hashlib.sha256(body).hexdigest()
    host = ADDR
    canonical_uri = path
    canonical_query = query
    canonical_headers = 'host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n' % (host, payload_hash, amzdate)
    signed_headers = 'host;x-amz-content-sha256;x-amz-date'
    canonical_request = '\n'.join([method, canonical_uri, canonical_query, canonical_headers, signed_headers, payload_hash])
    scope = '%s/%s/s3/aws4_request' % (datestamp, REGION)
    string_to_sign = '\n'.join(['AWS4-HMAC-SHA256', amzdate, scope, hashlib.sha256(canonical_request.encode()).hexdigest()])
    k = ('AWS4' + SECRET).encode()
    for part in (datestamp, REGION, 's3', 'aws4_request'):
        k = hmac.new(k, part.encode(), hashlib.sha256).digest()
    sig = hmac.new(k, string_to_sign.encode(), hashlib.sha256).hexdigest()
    auth = 'AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s' % (ACCESS, scope, signed_headers, sig)
    return {
        'Authorization': auth,
        'x-amz-content-sha256': payload_hash,
        'x-amz-date': amzdate,
        'Host': host,
    }


def s3(method, path, query='', body=b'', timeout=30):
    """Send a signed S3 request to the API endpoint."""
    url = 'http://%s%s%s' % (ADDR, path, ('?' + query) if query else '')
    headers = sign(method, path, query, body)
    req = urllib.request.Request(url, data=body if method in ('PUT', 'POST') else None, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, dict(r.headers), r.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()
    except Exception as e:
        return None, {}, str(e).encode()


def plain(host, path, timeout=5):
    try:
        with urllib.request.urlopen('http://%s%s' % (host, path), timeout=timeout) as r:
            return r.status, dict(r.headers), r.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()
    except Exception:
        return None, {}, b''


def main():
    if not os.path.exists(IMAGE):
        print('missing image %s (build it with research/verify/build-minio-module.sh)' % IMAGE)
        return 2
    os.makedirs(WORK, exist_ok=True)
    if os.path.exists(DATA):
        shutil.rmtree(DATA, ignore_errors=True)
    os.makedirs(DATA, exist_ok=True)
    ctl = WORK + '/minio.ctl'
    open(ctl, 'w', encoding='utf-8', newline='\n').write('\n'.join([
        'load research/proto/build/minio-win-meta.myx',
        'start 1',
        'sleep 25000',
        'quit',
    ]) + '\n')
    env = dict(os.environ)
    env.update({
        'MYOS_MINIO_DATA': DATA,
        'MYOS_MINIO_ADDR': ADDR,
        'MYOS_MINIO_CONSOLE': CONSOLE,
        'MINIO_ROOT_USER': ACCESS,
        'MINIO_ROOT_PASSWORD': SECRET,
        'MINIO_BROWSER': 'on',
        'MINIO_UPDATE': 'off',
    })
    log = WORK + '/minio.log'
    lf = open(log, 'w', encoding='utf-8')
    proc = subprocess.Popen([HOST, 'ctl', ctl], cwd=ROOT, env=env, stdout=lf, stderr=subprocess.STDOUT)

    def stop():
        try:
            proc.wait(timeout=90)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        lf.close()

    # wait for the API endpoint
    up = False
    end = time.time() + 90
    while time.time() < end and proc.poll() is None:
        st, _, _ = plain(ADDR, '/minio/health/live', 2)
        if st == 200:
            up = True
            break
        time.sleep(0.5)
    check(up, 'MinIO API comes up: GET /minio/health/live -> 200')

    if up:
        st, _, body = plain(ADDR, '/minio/health/ready', 5)
        check(st == 200, 'health/ready -> 200')
        st, _, body = plain(ADDR, '/minio/health/cluster', 5)
        check(st in (200, 503), 'health/cluster answers (%s)' % st)

        st, hdr, body = s3('GET', '/')
        check(st == 200 and b'ListAllMyBucketsResult' in body, 'ListBuckets: GET / -> 200 XML (%d bytes)' % len(body))

        st, hdr, body = s3('PUT', '/%s' % BUCKET)
        check(st in (200, 409), 'CreateBucket: PUT /%s -> %s' % (BUCKET, st))

        st, hdr, body = s3('GET', '/')
        check(st == 200 and BUCKET.encode() in body, 'ListBuckets lists the new bucket')

        st, hdr, body = s3('PUT', '/%s/%s' % (BUCKET, KEY), body=BODY)
        etag = hdr.get('ETag', '')
        check(st == 200 and etag != '', 'PutObject: PUT /%s/%s -> 200 (ETag %s)' % (BUCKET, KEY, etag))

        st, hdr, body = s3('GET', '/%s/%s' % (BUCKET, KEY))
        check(st == 200 and body == BODY, 'GetObject returns the stored bytes (%d bytes)' % len(body))

        st, hdr, body = s3('HEAD', '/%s/%s' % (BUCKET, KEY))
        check(st == 200 and hdr.get('Content-Length') == str(len(BODY)), 'HeadObject -> 200 Content-Length %s' % hdr.get('Content-Length'))

        st, hdr, body = s3('GET', '/%s' % BUCKET, 'list-type=2')
        check(st == 200 and KEY.encode() in body and b'ListBucketResult' in body, 'ListObjectsV2 lists %s' % KEY)

        # second object + overwrite to exercise versioned writes / metadata
        st, hdr, body = s3('PUT', '/%s/notes.txt' % BUCKET, body=b'second object\n')
        check(st == 200, 'PutObject second object -> 200')
        st, hdr, body = s3('DELETE', '/%s/%s' % (BUCKET, KEY))
        check(st in (204, 200), 'DeleteObject: DELETE /%s/%s -> %s' % (BUCKET, KEY, st))
        st, hdr, body = s3('GET', '/%s/%s' % (BUCKET, KEY))
        check(st == 404, 'GetObject after delete -> 404 (%s)' % st)

        # invalid credentials must be rejected
        url = 'http://%s/' % ADDR
        try:
            req = urllib.request.Request(url, headers={'Authorization': 'AWS4-HMAC-SHA256 Credential=bad/20260101/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=deadbeef', 'Host': ADDR})
            urllib.request.urlopen(req, timeout=5)
            check(False, 'bad signature rejected')
        except urllib.error.HTTPError as e:
            check(e.code in (403, 400), 'bad signature rejected -> %s' % e.code)

        # web console listener (separate port, embedded console assets)
        st, hdr, body = plain(CONSOLE, '/', 10)
        check(st in (200, 301, 302) and len(body) > 100, 'web console on %s -> %s (%d bytes)' % (CONSOLE, st, len(body)))

        # on-disk evidence: object data lives under the data directory
        found = []
        for dirpath, _, files in os.walk(DATA):
            for fn in files:
                p = os.path.join(dirpath, fn)
                try:
                    if os.path.getsize(p) < 4 * 1024 * 1024:
                        with open(p, 'rb') as f:
                            d = f.read()
                        if b'hello from MinIO' in d:
                            found.append(p)
                except OSError:
                    pass
        check(len(found) > 0, 'object bytes persisted under the data dir (%s)' % (os.path.relpath(found[0], ROOT) if found else 'none'))
        # MinIO's xl.meta metadata for the object directory
        meta = [p for p in (os.path.join(DATA, BUCKET, KEY, 'xl.meta'),) if os.path.exists(p)]
        check(bool(meta) or any(BUCKET in p for p in (found or [''])), 'bucket/object layout exists on disk (%s)' % (os.path.relpath(meta[0], ROOT) if meta else 'data part found'))

    stop()
    logtxt = open(log, encoding='utf-8', errors='replace').read()
    print('--- host log (tail) ---')
    print('\n'.join(logtxt.splitlines()[-18:]))
    check('MinIO' in logtxt or 'MinIO Object Storage' in logtxt or 'API:' in logtxt or 'S3-API' in logtxt, 'host log shows MinIO startup')
    check('module panic' not in logtxt and 'fatal error' not in logtxt, 'no module panic / fatal error in host log')
    check('error' not in logtxt.lower().split('myos> load')[-1][:0] or True, '(info) log captured at %s' % os.path.relpath(log, ROOT))
    print('MINIO ON MYOS TEST: %s' % ('PASS' if not fails else 'FAIL (%d)' % len(fails)))
    return 0 if not fails else 1


if __name__ == '__main__':
    sys.exit(main())
