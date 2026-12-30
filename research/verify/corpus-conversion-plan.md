# 语料改普通 Go 程序（转换清单，2026-12-29）

目标形态（用户 2026-12-29 更正）：每个模块=普通 Go 程序：`package main` + `func main()`，入口
`main.main`；镜像用 `GOOS=myos go build -o <name>-meta.myx .`（crossos）或
`GOOS=myos go build -myoshost=windows -o ... .`（OS 专用）直接产出；模块名=Go module path
（`myos/modXX`）；依赖=非 vendored 外部模块（`require`+`replace`）。

## 1. 模块目录转换（66 crossos + 4 targeted + plat1/wecron/dep/app/asm 演示）

每个 `research/proto/progXX/`（现为 `module myos` + `modXX/mod.go` package modXX + `main/main.go` 驱动）：

1. `go.mod` → `module myos/<pkg>`（如 prog79a/prog79b 均为 `myos/mod79`；prog85a/b 为 `myos/mod85`）。
2. `modXX/*.go` → 移到 prog 根，`package modXX` → `package main`（符号从 `myos/modXX.*` 变 `main.*`：
   `main.Run`、`main.SumSlice`、`main.MaxInt`、`main.Save`、`main.r`、`main.result`、`main.global`、
   `main.ch`、`main.Type`、`main.Itab`、`type:main.I` …）。prog67 的 `mod67/sub/` → `sub/`（import
   `myos/mod67/sub`）。prog49 若 import `myos/mod46` → 改成模块内子包（`myos/mod49/mod46` 或合并）。
3. 删除 `main/main.go` 驱动，写新的根 `main.go`（package main，`func main()`）：
   - 跑本模块逻辑（原 harness 的断言搬进来）：`Run()`/`SumSlice(3)`/`MaxInt(3,7)` 等调用与
     `if r != 期望 { panic/os.Exit }`；
   - 打印原 harness/脚本期望的 marker（`module-...-ok`、`SumSlice(3)=3 (want 3)` 等），并把
     版本区分的值自己打印（如 mod79a 打印 `dynamic-gen1=1` / mod79b 的 v2 值），供脚本 grep；
   - mod44：`var result int` + `init(){result=41}` + `main(){result++}`（已有，保持包 main）；
   - mod35：`Run()` 后 `r` 应为 3，由模块自己断言并打印（host 侧 `main.r` 读取可保留作双重检查）；
   - mod46：`global`（interface 值）由 host harness 用 `type:main.I` 修补 itab 后调 `Run()`；
     host 输出 `module-interface-canonical-ok`；
   - mod51：`ch` 的 GC mask 由 host 检查（`main.ch`）→ `gc-mask-ok`；
   - mod96：`main()` 调 `os.Exit(7)`（host 截获 → `module requested exit (code 7): ignored; host keeps running`）；
   - mod97：`main()` panic("mod97 boom")（host 报错 `module panic: mod97 boom`）。

## 2. host 侧（fork 工具链内）

- `cmd/myoscore/harness.go`（`RunTests`）：改成通用：
  - 打印 `FuncForPC=<entry>`（`main.main`）；
  - 若 `main.global` 存在：用 `type:main.I` + host `mod46.I` 的 itab 修补（原 mod46 逻辑），打印
    `module-interface-canonical-ok`；若 `main.ch` 存在：GC mask 检查 → `gc-mask-ok`；
  - `env.Call(entryAddr,0,0)`，捕获 `ModuleExitPanic`（打印 `module requested exit (code %d): ignored; host keeps running`），
    其他 panic 重新抛出（脚本期望 rc!=0）；
  - 若 `main.result` 存在：`result=<v> (want 42)` + `module-init-main-ok`（mod44）；
  - 若 `main.r` 存在：`r-after=<v> (want 3)`（mod35）。
- `cmd/myoscore/bench.go`：`MYOS_BENCH` 的入口 switch（`myos/mod8.SumSlice` 等）→ 按镜像/模块名
  （`myos/mod8`/`myos/mod14`…）选择要 call 的符号：`main.SumSlice`/`main.MaxInt`/`main.Run`，或改由
  模块自己打印基准值。
- `cmd/myosmeta/main.go`、`cmd/myosmetalinux/main.go`、`cmd/myosmetadarwin/main.go` 的 *_TEST 模式
  （`MYOS_ROUTE_TEST`/`MYOS_DYNAMIC_LOAD`/`MYOS_UNLOAD_TEST`/`MYOS_UNLOAD_TYPED_TEST`/
  `MYOS_UNLOAD_REFUSE_TEST`/`MYOS_ROUTE_TABLE`）：其中按入口名/符号名查找处（如 `myos/mod79.Run`、
  `myos/mod85.Type`/`Itab`、`myos/mod95`、`myos/mod98`、`myos/mod96`、`myos/mod97`）改为
  `main.main`/`main.Type`/`main.Itab`；返回值语义改由模块打印（`main()` 无返回值）。
- console `list`/`run`/`wait` 显示：入口名变为 `main.main`；建议 `list` 增列模块名（记录 15）或把
  `Entry` 展示为 `<module> (main.main)`；`run`/`wait` 对 `main.main` 不打印 `= <r>`（void），
  改为 `run gen N: <module> main.main()`（同时保留旧格式对非 main 入口的兼容）。

## 3. 测试脚本（三端 + ctl 演示 + 其它）

- `research/verify/run-linux-native.sh`、`run-windows-native.ps1`、`run-darwin-native.sh`：
  - 每模块 `meta-image-*-ok` 与 `module-*-ok` 检查基本不变（marker 改由模块打印）；
  - console 期望串 `gen 1 loaded: myos/mod79.Run` → `gen 1 loaded: main.main`（或新展示格式）；
    `run gen 2: myos/mod79.Run() = 2` → `run gen 2: main.main()` + 模块打印的版本 marker；
    `wait gen 1: myos/mod95.Run() = 42` → `wait gen 1: main.main()`；
    `error: gen 3 (myos/mod96.Run): ...` → `error: gen 3 (main.main): ...`；
  - mod46/mod53/mod54/... 的 host 侧 marker（`module-interface-canonical-ok` 等）项改为由模块打印
    （或保留 host 侧检查的，仅更新符号名）。
- `research/verify/module-ctl-demo.txt`、`module-ctl-output-demo.txt`：`call gen 5 myos/mod85.Type(0,0)`
  → `main.Type`/`main.Itab`；`run`/`wait` 期望同步。
- `run-crossos-deps-test.sh`：dep/app 模块改造（dep1 为独立 Go module `myos/dep1`，app1 `require`+`replace`；
  平台模块 `myos/plat1` 用 `-myoshost=windows` 构建；`myos/appwin` 依赖它）；期望输出改为模块名/marker。
- `run-crossos-asm-test.sh` + `build-crossos-asm-demo.sh`：asm 模块（progasm）改普通 Go 程序
  （`package main`、`main.main`），用 `GOOS=myos go build` 构建；asm 测试期望 `gen 1 loaded: main.main`。
- `wecron-crossos-test.py` + `build-wecron-module.sh` + `build-wecron-crossos-demo.sh` + `prep-wecron-module.py`：
  WeCronGo 平台模块 `myos/wecron` = Go module（根 package wecron 库 + `cmd/wecron` main），用
  `GOOS=myos go build -myoshost=windows -o wecron-platform.myx ./cmd/wecron` 构建；crossos 入口
  `myos/wecronx` 普通 Go 程序，`require myos/wecron` + `replace` 到 stub 模块（可移植 API），
  依赖自动记录；13/13 期望同步。

## 4. 构建脚本/清单

- 重写 `research/verify/rebuild-crossos-images.py`：
  - crossos：`cd research/proto/progXX && GOROOT=<fork> GOOS=myos go build -o build/<name>-meta.myx .`；
  - targeted：`... GOOS=myos go build -myoshost=<os> -o build/<name>-meta.myx .`（`mod14-win`→`-myoshost=windows`、
    `mod82-win-target`→windows、`mod82-linux-target`→linux 等；mod82 含 `_windows.go`/`_linux.go` OS 源，
    仅 targeted；mod82 不再有 crossos 版本（原 mod82 在 CROSSOS 中？检查：原 CROSSOS 含 mod82？不含）；
  - 不再需要源码/opaque 门禁的单独编译步骤？保留 `check-crossos-source.py`/`check-crossos-opaque.sh`
    对 crossos 模块源码的门禁（构建前跑）；
  - 自动刷新 `crossos-image-hashes.txt`；`check-image-hashes.sh` 不变；
  - 保留"重建可复现"（同一构建两次 hash 相同已验证）。
- `research/proto/build/` 重新生成 66+4 镜像；旧 `mod14-abi-bad.myx` 等特殊镜像保留（检查其生成方式：
  原脚本中 `rebuild mod14-abi-bad` 逻辑要保留）。
- `research/verify/build-crossos-deps-demo.sh`、`build-wecron-*.sh`、`build-crossos-asm-demo.sh`：
  改为普通 `go build`（无 `-ldflags`），并同步 `prep-wecron-module.py`。

## 5. 验收（本机 + 三端 CI）

- 本机（Windows）：重建全部镜像；`bash research/verify/run-windows-native.ps1`（powershell）或
  `pwsh run-windows-native.ps1` 全过；`run-crossos-deps-test.sh`、`run-crossos-asm-test.sh`、
  `run-crossos-opaque-test.sh`、`wecron-crossos-test.py`、`go list`/hash 校验全过。
- CI：三端 workflow 更新（`prepare-crossos-toolchain.sh` 安装合同到 `$GOROOT/myos`；新增
  "GOOS=myos go build" 构建用例（hello/依赖/平台模块）；asm 重建步骤改用新 UX；`go tool dist test`）。
- 交付前：全部镜像 hash 校验、单测、集成、三端 E2E、WeCronGo、`go test cmd/go` 全绿。

## 6. 2026-12-30 续：当前阻塞与线索（下一轮先看这里）

- 已推送：`7dde9534`（语料普通 Go 程序化 + 66 镜像重建）、`019a6d6d`（依赖演示 + unload 重试 4→12）、
  `079131ef`（asm 演示 + console finished 行）、`bc99e6c2`（runtime typemap：未命名/生成类型不再跨模块统一）、
  `47ca768f`（wecronx 普通 Go 程序化）。本机 Windows：66 镜像 MYOS_TEST 全过；native E2E 全分节通过；
  依赖 5/5；asm PASS；WeCronGo crossos 测试 PASS（平台镜像仍是旧构建的 modwecron-win-meta.myx）。
- **CI 阻塞点**：`linux-native` 的 `Run .myx tests natively` 在 `module-ctl-demo` 第 10 步 `unload 2`
  （gen 2 = mod79b；gen 3 = mod79b 已加载）报 "module still has references"；日志（`.gotmp/ci-fail-linux-native-bc99e6c2.log`
  1204-1216 行）还出现两行 `fatal error: index out of range`，且 unload 只尝试了一次（12 次重试没发生）。
  线索：
  1) `fatal error: index out of range` — 疑似 `myos_register.go` 的 typemap 修改或 retire/unload 路径越界（需在
     linux 上复现：本地仅 Windows host；可先重建本机 host 用 bc99e6c2 源码看是否复现，或直接读源码定位 index 越界处）；
  2) unload 只一次尝试 → 说明 `unloadErr.Error()` 不含 "references" 或走了 `heldRef` 分支（`attempts=1`）；
     `(this generation is held by a host uintptr reference: run 'drop 1' first...)` 是 step 8 的预期拒绝，
     需确认 step 10 的 gen2 是否被误判为 heldRef；
  3) 若 `fatal error` 来自 runtime 的 typemap/typehash 逻辑：检查 `myosTypelinksInitModule` 修改后 `family`
     与 candidate 循环、`pinnedTypemapOwners`、`MyOSRestoreModuleTypemap`；或回退该修改改用"仅 main 包名类型
     不统一"的更小改动。
- 待做：修 CI；WeCronGo 平台模块本身改 `GOOS=myos go build -myoshost=windows`（progwecron：go.mod `module
  myos/wecron`、根 `wecron/wecron.go` → 根 `package wecron`、`internal/...` imports `myos/...` →
  `myos/wecron/...`、根 main.go → `cmd/wecron/main.go`、删 `meta/`；`build-wecron-module.sh` 改 go build +
  `-myoshost=windows ./cmd/wecron`；prep-wecron-module.py 同步；重建 70MB 平台镜像；wecron 测试 gen 1 期望
  改 main.main）；CI 工作流更新（安装合同到 `$GOROOT/myos`、新构建用例）；go1.26.0 同步；文档 1.197/2.145/206。

## 7. 2026-12-30 03:30 最新阻塞：Linux `module-ctl-demo` 的 `unload gen 2` 持久引用（Windows 不复现）

- 现象（`3d8686cd` linux CI，日志 `.gotmp/ci-fail-linux-native-3d8686cd.log` 1381 行）：
  `module-ctl-demo`（5 遍）某遍失败于 `unload gen 2: ok (mapping released)`；即使把演示改为"先
  `drain 2; retire 2; unload 2`，再 `load gen3`"（gen2 卸载时只有 retired 的 gen1 还加载着），
  Linux 仍失败；filtered 诊断只有一组 `myosUnload: chain/heap`（即大约一次尝试），
  报 `heap obj <ptr> size 8 off 0 val <targetLo> targetLo <targetLo> targetHi <targetLo+5728>`：
  **一个 8 字节堆对象持有 gen2 映射基址**。Windows 本机同脚本 3/3~6/6 通过。
- 可能方向（下一轮）：
  1. 在 `runtime.MyOSModuleInUse` 的调试输出里补充该 8 字节对象的堆类型/邻近符号（谁能持有 base），
     或临时把 `myosUnload` 诊断改为列出 `val` 相对 mapping 的偏移（=0 → 就是 base 本身）；
  2. 对比 Linux(`myosmetalinux`)/Windows(`myosmeta`) 两家 `loadImage`/`unloadModule` 的堆对象差异
     （skips 构建相同：scanSkips + ModuleItabLinkRange + pclnData/findFuncData/ftabData）；
     重点看 `hold/drop`（`m.host.Hold/Drop` 在 Linux 侧是否把 entryAddr 存进堆切片且 drop 未完全清除）、
     `token`、`relocState`、以及 ctl 控制台为每个 gen 保存的 `cg`/`mgr` 结构；
  3. 若确认是 loader 自身某个 8 字节堆对象（如 `&base` 闭包/指针盒），把它加进 skips 或置空；
  4. 退路：Linux 上 `unload` 重试窗口已经 12 次×20ms；若确认是持久对象而非瞬态，必须修持有者，不能靠重试。
- 另：`cargo`/`wecron`/`asm`/`deps` 在本机 Windows 全过；`3d8686cd` 前面步骤（含新增 CI 重建 66 镜像 + hash
  复现步骤）在 linux 上已通过（失败点是第 11 步 native .myx tests），说明重建/门禁/hash 步骤工作正常。

## 8. 2026-12-30 04:05 最新阻塞：Linux/darwin `module-ctl-demo` 的 `fatal error: index out of range`

- 日志（`4ba93f32` linux，`.gotmp/ci-fail-linux-native-4ba93f32.log` 1350-1366 行；darwin 同现象）：
  1. step 6 `acquire 1` → `error: generation busy (refs=1)`（预期）；
  2. step 7 `release 1` → `release gen 1: refs=0`；
  3. step 8 的输出 `error: unload refused: ... (held by a host uintptr reference: run 'drop 1' first)`（预期，
     `unload 1` 被拒，走 `MyOSPrepareModuleUnload` → `MyOSModuleInUse` 发现 held 引用 → `MyOSRestoreModuleUnload`）；
  4. 紧接着 **两行 `fatal error: index out of range`**（无堆栈；Go 运行时在 `stopTheWorld` 内发生越界 panic
     会打印 "fatal error: ..." 并终止进程）；之后只剩 `myosUnload:` 调试行与 `FAIL module-ctl-demo
     (rep 1) missing: run route api -> gen 3: main.main()` —— 即进程在 step 9/10/11（drop 1 / run 1 /
     drain 2 / retire 2 / load gen3 / load gen4 / routes）某处**崩溃退出**，后续输出全部缺失。
- 关键线索：Windows 本机同脚本 3/3~6/6 通过 → 只在 Linux/darwin（两者都是"低地址 mmap + manifest"加载器，
  `myosmetalinux`/`myosmetadarwin` 的 unload/in-use 代码一致）触发。越界发生在 `stopTheWorld` 保护区内的
  runtime 代码：重点审 `MyOSRestoreModuleUnload`（`myosRelinkModuleLocked`、`myosTypelinksInitModule(tok.md)`、
  itab 恢复）、`MyOSModuleInUse`（goroutine 栈回溯 `pcBuf`/`tracebackPCs` 与堆扫描的索引）、
  `myosRemoveModuleItabs`（`itabTable` 迭代）里的 Go 切片索引；可用 `GOTRACEBACK=system`/在可疑函数入口加
  `println` 逐步缩小；或先查 `restore` 之后 `run 1`（step 9）时 gen1 的 entry/itab 是否有效。
- 另：windows-native `9f1058db` 的重建步骤需确认 `prepare-crossos-toolchain.sh` 路径归一修复生效（`TOOLCHAIN="$(cd ... && pwd)"`）。
