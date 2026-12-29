import os
import re
import shutil
import subprocess
import sys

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
        s2 = s.replace('"wecrongo/', '"myos/').replace('module wecrongo', 'module myos')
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

# Module entry package myos/wecron.
os.makedirs(os.path.join(DST, 'wecron'), exist_ok=True)
open(os.path.join(DST, 'wecron', 'wecron.go'), 'w', encoding='utf-8', newline='\n').write('''// Package wecron is the MyOS module entry for the WeCronGo application.
//
// The whole WeCronGo program (web server, scheduler, wxhook, EOS RAM checker,
// embedded assets, SQLite store) is linked into one native module image; the
// host calls Run() on the module's own goroutine, its stdin/stdout/stderr go to
// its own console pane, and the host keeps running even when the module exits.
package wecron

import root "myos"

// Run starts WeCronGo (the web service by default; see WECRON_ARGS for the
// ops subcommands) and returns its exit code. The service blocks while it
// serves; the host can retire/unload it once it returns.
func Run() int {
	return root.Run()
}
''')

# Metadata-exe helper (linked with -myosout).
os.makedirs(os.path.join(DST, 'meta'), exist_ok=True)
open(os.path.join(DST, 'meta', 'main.go'), 'w', encoding='utf-8', newline='\n').write('''package main

import (
	"fmt"

	"myos/wecron"
)

func main() { fmt.Println(wecron.Run()) }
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
