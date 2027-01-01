#!/usr/bin/env python3
"""crossos-module source gate: reject OS-specific source in crossos modules.

规格 / v11.0 的规则（此前原型没有实现，导致 Linux 别名可以冒充 crossos）：
  crossos 模块只能包含 OS 无关的纯 Go 源码：不得使用 OS 构建标签、OS 文件名后缀、
  syscall / golang.org/x/sys 等 OS 专用包、runtime.GOOS/GOARCH 等编译期 OS 常量、
  os.PathSeparator / filepath.Separator / os.DevNull 等编译期 OS 常量，或 cgo。
  发现上述内容时必须拒绝并提示改用 OS-targeted 目标（-myostarget=<os>/<arch>）。

用法：
  check-crossos-source.py <prog-dir> [<prog-dir> ...]     # 检查模块源码（跳过 main/、meta/、vendor/、_test.go）
  check-crossos-source.py --all [research/proto]         # 审阅所有 prog*/myos 模块
退出码：0 = 全部 OS 无关；1 = 有 OS 专用源码（crossos 目标必须拒绝）；2 = 用法错误。

注意：这是启发式静态检查（源码层）；`unsafe` 仅给出人工复核警告（OS 布局的 unsafe 需要复核）。
"""
import os
import re
import sys

OS_NAMES = r'(?:aix|android|darwin|dragonfly|freebsd|hurd|illumos|ios|js|linux|myos|netbsd|openbsd|plan9|solaris|unix|wasip1|windows|zos)'

# MyOS minimal syscall contract (syscall/stub.go): only these identifiers may
# appear in crossos module sources; everything else in syscall is OS-specific.
SYSCALL_ALLOW = {'Signal', 'RawConn', 'Conn', 'Errno', 'SysProcAttr', 'SIGHUP', 'SIGINT', 'SIGQUIT', 'SIGTERM', 'SIGKILL', 'Getenv', 'Setenv', 'Unsetenv', 'Clearenv', 'Environ', 'Getpid', 'Rmdir'}
GOOS_SUFFIX = re.compile(r'_(?:' + OS_NAMES + r')(?:_[a-z0-9]+)?\.go$')


def module_go_files(prog_dir):
    """Go files that belong to the module package(s), not the metadata-exe helpers."""
    out = []
    for root, dirs, files in os.walk(prog_dir):
        rel = os.path.relpath(root, prog_dir)
        top = rel.split(os.sep)[0]
        dirs[:] = [d for d in dirs if d not in ('main', 'meta', 'vendor', '.git', 'WeCron', 'third_party')]
        if top in ('main', 'meta', 'vendor'):
            continue
        for f in sorted(files):
            if f.endswith('_test.go'):
                continue
            if f.endswith('.go') or f.endswith('.s'):
                out.append(os.path.join(root, f))
    return out


def scan_file(path):
    s = open(path, encoding='utf-8', errors='replace').read()
    reasons = []
    fname = os.path.basename(path)
    if fname.endswith('.s'):
        # Assembly is allowed in crossos modules (amd64 only): it is compiled
        # with GOOS=myos and its ABI wrappers get the loader-patched TLS slot.
        # OS-specific assembly belongs to OS-targeted modules: reject OS build
        # tags / OS filename suffixes and flag syscall-like symbols.
        if re.search(r'_(?:' + OS_NAMES + r')\.s$', fname):
            reasons.append('OS 汇编文件名后缀: ' + fname)
        for mm in re.finditer(r'(?m)^//go:build\s+(.*)$', s):
            line = mm.group(1).strip()
            if re.search(OS_NAMES, line):
                reasons.append('OS 构建标签(汇编): ' + line[:70])
        for mm in re.finditer(r'(?m)^//\s*\+build\s+(.*)$', s):
            line = mm.group(1).strip()
            if re.search(OS_NAMES, line):
                reasons.append('OS 构建标签(汇编): ' + line[:70])
        if re.search(r'·[Ss]yscall|SYS_|syscall\.', s):
            reasons.append('汇编中的 syscall 调用（应属于 OS-targeted 模块）')
        warnings = []
        if re.search(r'TLS', s):
            warnings.append('汇编使用 TLS（crossos 由 loader 按宿主改写 g 加载序列）')
        return reasons, warnings
    m = GOOS_SUFFIX.search(fname)
    if m and fname != 'main.go':
        reasons.append('GOOS 文件名后缀: ' + fname)
    for mm in re.finditer(r'(?m)^//go:build\s+(.*)$', s):
        line = mm.group(1).strip()
        if re.search(OS_NAMES, line):
            reasons.append('OS 构建标签: ' + line[:70])
    imports = re.findall(r'(?m)^\s*(?:[A-Za-z0-9_.]+\s+)?"([^"]+)"', s)
    for imp in imports:
        if imp.startswith('golang.org/x/sys/') or imp.startswith('golang.org/x/sys'):
            reasons.append('OS 专用导入: ' + imp)
        if imp == 'C':
            reasons.append('cgo 导入: "C"')
    if re.search(r'\bruntime\.GOOS\b|\bruntime\.GOARCH\b', s):
        reasons.append('编译期 OS 常量: runtime.GOOS/GOARCH')
    for pat in (r'\bos\.PathSeparator\b', r'\bfilepath\.Separator\b', r'\bos\.DevNull\b',
                r'\bos\.PathListSeparator\b', r'\bfilepath.ListSeparator\b'):
        if re.search(pat, s):
            reasons.append('编译期 OS 常量: ' + pat.replace('\\b', '').replace('\\', ''))
    for mm in re.finditer(r'\bsyscall\.([A-Za-z_][A-Za-z0-9_]*)', s):
        if mm.group(1) not in SYSCALL_ALLOW:
            reasons.append('syscall 非契约子集: syscall.' + mm.group(1) + '（OS 语义应在 -myoshost 平台模块里）')
            break
    warnings = []
    if re.search(r'(?m)^\s*(?:[A-Za-z0-9_.]+\s+)?"unsafe"', s):
        warnings.append('import unsafe（OS 布局需人工复核）')
    return reasons, warnings


def check_prog(prog_dir):
    bad, warn = [], []
    files = module_go_files(prog_dir)
    for p in files:
        r, w = scan_file(p)
        rel = os.path.relpath(p, prog_dir)
        if r:
            bad.append((rel, r))
        if w:
            warn.append((rel, w))
    return files, bad, warn


def main(argv):
    if len(argv) < 2:
        print(__doc__)
        return 2
    args = argv[1:]
    if args[0] == '--all':
        base = args[1] if len(args) > 1 else os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'proto')
        progs = sorted(os.path.join(base, d) for d in os.listdir(base)
                       if d.startswith('prog') and os.path.isdir(os.path.join(base, d)))
    else:
        progs = args
    total_bad = 0
    for prog in progs:
        if not os.path.isdir(prog):
            print('SKIP (not a dir):', prog)
            continue
        files, bad, warn = check_prog(prog)
        name = os.path.basename(prog.rstrip('/\\'))
        if bad:
            total_bad += 1
            print('OS-SPECIFIC  %-10s  (%d go files) → must use an OS-targeted target, not crossos' % (name, len(files)))
            for rel, rs in bad[:8]:
                print('    %-28s %s' % (rel, '; '.join(rs)))
        else:
            print('os-neutral   %-10s  (%d go files)%s' % (name, len(files), '  [warn: %s]' % ', '.join(r for _, ws in warn for r in ws) if warn else ''))
    print('\n%d/%d program dirs contain OS-specific source' % (total_bad, len(progs)))
    return 1 if total_bad else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv))
