#!/usr/bin/env python3
"""Generate the crossos import signature table for module-link mode.

The crossos image must carry the same Go type-signature strings the host
manifests use for ABI checks.  We derive them from the three host manifests
(windows/linux/darwin, built from the same fork and stdlib with -myoskeepall):
a symbol enters the table only when all three manifests agree on the signature
(and whether an ABIInternal variant exists); OS-specific symbols are excluded.

Output: research/verify/crossos-import-sigs.txt
  lines: name|sig|abi1   (abi1 = 1 when the manifests have an ABIInternal entry)

Usage: gen-crossos-sigs.py [manifest...]
"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
DEFAULT = [
    os.path.join(ROOT, 'research', 'verify', 'bin', 'myosmeta.exe.myosmanifest'),
    os.path.join(ROOT, 'research', 'verify', 'bin', 'myosmetalinux.myosmanifest'),
    os.path.join(ROOT, 'research', 'verify', 'bin', 'myosmetadarwin.myosmanifest'),
]
OUT = os.path.join(ROOT, 'research', 'verify', 'crossos-import-sigs.txt')


def load(path):
    m = json.load(open(path, encoding='utf-8'))
    sig = {}
    abi1 = set()
    for e in m['entries']:
        name = e['name']
        s = e.get('sig', '')
        if s and not sig.get(name):
            sig[name] = s
        if e.get('abi', 0) == 1:
            abi1.add(name)
    return sig, abi1


def main():
    paths = sys.argv[1:] or DEFAULT
    if len(paths) != 3:
        print('need the three host manifests (windows/linux/darwin)', file=sys.stderr)
        return 2
    views = [load(p) for p in paths]
    names = set()
    for sig, _ in views:
        names |= set(sig)
    lines = []
    kept = 0
    skipped = 0
    for name in sorted(names):
        sigs = [v[0].get(name, '') for v in views]
        a1 = [name in v[1] for v in views]
        if len(set(sigs)) != 1 or len(set(a1)) != 1:
            skipped += 1
            continue
        if not sigs[0]:
            continue
        if '|' in name or '\n' in name:
            skipped += 1
            continue
        lines.append('%s|%s|%d' % (name, sigs[0], 1 if a1[0] else 0))
        kept += 1
    with open(OUT, 'w', encoding='utf-8', newline='\n') as f:
        f.write('# crossos import signatures: name|sig|abi1 (intersection of windows/linux/darwin host manifests)\n')
        f.write('\n'.join(lines) + '\n')
    print('crossos-import-sigs: %d entries kept, %d names differ across OS / skipped -> %s' % (kept, skipped, OUT))
    return 0


if __name__ == '__main__':
    sys.exit(main())
