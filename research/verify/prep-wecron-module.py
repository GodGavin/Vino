import os
import re
import shutil
import subprocess
import sys

# SPLIT NOTE (2026-12-30): this script reconstructs the *all-in-one* tree (the
# whole WeCronGo application + vendored modernc SQLite in one module), which is
# now only used as the previous generation for the WeCronGo module hot-update
# demo (see build-wecron-old-module.sh). The current WeCronGo example is split
# into the crossos app research/proto/progwecron (myos/wecron, imports the
# wecronplat stub) and the Windows platform module
# research/proto/progwecronplat (myos/wecronplat: modernc.org/sqlite + Windows
# libc + ffmpeg helper); those two trees are maintained in the repository and
# built by build-wecron-module.sh + build-wecron-crossos-demo.sh. To regenerate
# them from a fresh wecrongo checkout, run this script into a scratch tree and
# apply the same split (sqlite.go: import myos/wecronplat and open with
# wecronplat.Driver; main.go: no os/signal; add stub/wecronplat; copy
# vendor/modernc.org + isatty + strftime + bigfft + humanize + x/sys and the
# wecronplat root package into progwecronplat, with driverName changed to
# "wecronsqlite" in vendor/modernc.org/sqlite/sqlite.go).
#
# Prepare a MyOS module build tree for the WeCronGo application (the whole app:
# web server + scheduler + wxhook + EOS RAM checker + embedded frontend assets +
# SQLite store), copied from the user's project into research/proto/progwecron.
#
#   * module path wecrongo -> myos everywhere; root package main -> wecron with
#     Run() int (serve by default; ops subcommands via WECRON_ARGS)
#   * new module entry package myos/wecron (Run) + meta/main for the -myosout link
#   * go mod vendor
#   * third-party assembly: since M10 (assembly support) the vendored packages
#     that ship assembly are kept as-is by default:
#       - golang.org/x/image/vector/acc_amd64.s (SIMD kernels) + acc_amd64.go
#       - golang.org/x/sys/cpu (cpuid/xgetbv assembly, used by vector)
#     The image builder takes every Go object member of a package archive (Go
#     object + assembly objects) and the loader patches the ABI-wrapper TLS
#     slot per host, so these compile and link into the module image.
#     Pass --noasm (or WECRON_NOASM=1) to reproduce the old patched-out vendor
#     (pure-Go stubs, no assembly) for comparison/debugging.

KEEP_ASM = not ('--noasm' in sys.argv or os.environ.get('WECRON_NOASM') == '1')

SRC = sys.argv[1] if len(sys.argv) > 1 else r'C:\Users\gaowei1-tw\cherrystudioprojects\wecrongo'
DST = sys.argv[2] if len(sys.argv) > 2 else r'C:\Users\gaowei1-tw\gofork-myos\research\proto\progwecron'

if os.path.isdir(DST):
    shutil.rmtree(DST)
os.makedirs(DST)

skip_dirs = {'.git', '.tests', 'cache', '.github', 'deploy', 'vendor'}
for name in os.listdir(SRC):
    if name in skip_dirs:
        continue
    sp = os.path.join(SRC, name)
    dp = os.path.join(DST, name)
    if name == 'WeCron':
        os.makedirs(dp, exist_ok=True)
        for sub in os.listdir(sp):
            if sub == 'WeCron':
                shutil.copytree(os.path.join(sp, sub), os.path.join(dp, sub))
            elif sub.endswith('.go') or sub.endswith('.md'):
                shutil.copyfile(os.path.join(sp, sub), os.path.join(dp, sub))
        continue
    if os.path.isdir(sp):
        shutil.copytree(sp, dp, ignore=shutil.ignore_patterns('*.db', '*.db-*'))
    else:
        shutil.copyfile(sp, dp)

# Rewrite the module path wecrongo -> myos in Go sources and go.mod.
for root, dirs, files in os.walk(DST):
    for f in files:
        if not (f.endswith('.go') or f == 'go.mod'):
            continue
        p = os.path.join(root, f)
        s = open(p, encoding='utf-8').read()
        s2 = s.replace('"wecrongo/', '"myos/wecron/').replace('module wecrongo', 'module myos/wecron')
        # go.mod go directive: keep it buildable by the Go 1.26.0 fork toolchain.
        s2 = s2.replace('go 1.26.6', 'go 1.26.0')
        if s2 != s:
            open(p, 'w', encoding='utf-8', newline='\n').write(s2)

# Root package: main -> wecron, main() -> Run() int.
mp = os.path.join(DST, 'main.go')
s = open(mp, encoding='utf-8').read()
s = s.replace('// Command wecrongo 是 WeCronGo 的统一入口', '// WeCronGo 的统一入口（作为 MyOS 模块时由 myos/wecron.Run 调用）', 1)
s = s.replace('package main\n', 'package wecron\n', 1)
old = '''func main() {
	cfg := config.Default()
	args := os.Args[1:]
	// 无参数或 serve → Web 服务；其余交给运维子命令。
	if len(args) > 0 && args[0] != "serve" {
		os.Exit(runCLI(cfg, args))
	}
	runServe(cfg)
}'''
new = '''// Run 是模块入口：默认启动 Web 服务（serve）。运维子命令可用环境变量
// WECRON_ARGS（如 "menu"、"sync_history --since-yesterday"）指定；未设置时
// 忽略宿主传给模块的 os.Args（那是宿主自己的命令行）。
func Run() int {
	cfg := config.Default()
	var args []string
	if v := strings.TrimSpace(os.Getenv("WECRON_ARGS")); v != "" {
		args = strings.Fields(v)
	}
	// 无参数或 serve → Web 服务；其余交给运维子命令。
	if len(args) > 0 && args[0] != "serve" {
		return runCLI(cfg, args)
	}
	runServe(cfg)
	return 0
}'''
assert old in s, 'main() anchor not found'
s = s.replace(old, new, 1)
if '"strings"' not in s:
    s = s.replace('\t"os/signal"\n', '\t"os/signal"\n\t"strings"\n', 1)
open(mp, 'w', encoding='utf-8', newline='\n').write(s)
for f in ['embed_assets.go', 'embed_assets_test.go']:
    p = os.path.join(DST, f)
    if os.path.exists(p):
        s = open(p, encoding='utf-8').read()
        s2 = re.sub(r'(?m)^package main$', 'package wecron', s)
        if s2 != s:
            open(p, 'w', encoding='utf-8', newline='\n').write(s2)

# Program package cmd/wecron: the module image entry is main.main (a normal Go
# program). The root package wecron is the application library (exports Run).
os.makedirs(os.path.join(DST, 'cmd', 'wecron'), exist_ok=True)
open(os.path.join(DST, 'cmd', 'wecron', 'main.go'), 'w', encoding='utf-8', newline='\n').write('''// myos/wecron is the WeCronGo platform module (module myos/wecron): the root
// package wecron is the application library (exports Run); cmd/wecron is the
// program (entry main.main). It is an OS-specific module built with
//
//	GOOS=myos go build -myoshost=windows -o modwecron-win-meta.myx ./cmd/wecron
//
// (Windows standard library / build tags / syscalls; host=windows, abi=native).
package main

import (
	"os"

	"myos/wecron"
)

func main() {
	if code := wecron.Run(); code != 0 {
		os.Exit(code)
	}
}
''')

print('tree ready at', DST)
print('go files:', sum(1 for r, d, fs in os.walk(DST) for f in fs if f.endswith('.go')))

# Vendor the dependencies so the assembly-bearing packages can be patched.
r = subprocess.run(['go', 'mod', 'vendor'], cwd=DST, capture_output=True, text=True)
if r.returncode != 0:
    print('go mod vendor failed:', r.stdout[-800:], r.stderr[-800:])
    sys.exit(1)
print('vendored')

vp = os.path.join(DST, 'vendor', 'golang.org', 'x', 'image', 'vector', 'acc_amd64.go')
if KEEP_ASM:
    print('keeping third-party assembly (x/sys/cpu, x/image/vector/acc_amd64.s)')
if not KEEP_ASM and os.path.exists(vp):
    s = open(vp, encoding='utf-8').read()
    if 'cpu.X86.HasSSE41' in s:
        open(vp, 'w', encoding='utf-8', newline='\n').write('''// Copyright 2016 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !appengine && gc && !noasm

package vector

// MyOS module builds carry only Go code from each package archive (assembly
// objects are not linked into an image), and the CPU feature detection package
// golang.org/x/sys/cpu is itself assembly-based. The SIMD accumulation kernels
// live in acc_amd64.s, so this copy of the package disables them and keeps the
// generic pure-Go implementations below (never called, but needed because the
// callers reference them).
var haveAccumulateSIMD = false

func fixedAccumulateOpOverSIMD(dst []uint8, src []uint32)     {}
func fixedAccumulateOpSrcSIMD(dst []uint8, src []uint32)      {}
func fixedAccumulateMaskSIMD(buf []uint32)                    {}
func floatingAccumulateOpOverSIMD(dst []uint8, src []float32) {}
func floatingAccumulateOpSrcSIMD(dst []uint8, src []float32)  {}
func floatingAccumulateMaskSIMD(buf []uint32, src []float32)  {}
''')
        print('patched vendor/golang.org/x/image/vector/acc_amd64.go')
vs = os.path.join(DST, 'vendor', 'golang.org', 'x', 'image', 'vector', 'acc_amd64.s')
if not KEEP_ASM and os.path.exists(vs):
    os.remove(vs)
    print('removed vendor/golang.org/x/image/vector/acc_amd64.s')
cd = os.path.join(DST, 'vendor', 'golang.org', 'x', 'sys', 'cpu')
if not KEEP_ASM and os.path.isdir(cd):
    shutil.rmtree(cd)
    print('removed vendor/golang.org/x/sys/cpu')
