# go1.26.0 维护线：crossos 完整移植清单（待执行）

目标（用户 2026-12-29 更正 (7)）：`go1.26.0` 分支与 main（Go 1.27.5）**同样完整实现**：
1.26.0 源码 fork 工具链 + 完整标准库合同（含泛型）+ 正常 `go build` 构建形态（`GOOS=myos`、`-myoshost=<os>`）
+ loader/linker/汇编 TLS/依赖/门禁 + 普通 Go 程序语料/镜像/hash + 三端 CI 全绿。

现状（2026-12-30）：
- `go1.26.0` 分支仍是 **M0/旧 MyOS fork + 文档**（无 crossos：无 `zgoos_myos`/`zosarch`/`Hmyos`、无 `stdgen`/完整合同、无 `-myoshost` 构建形态、无新 loader 特性）。
- 本地有 Go 1.26.0 工作树 `research/verify/tmp/go126work`（含 `bin/go.exe`，253MB，VERSION go1.26.0）与 `research/verify/tmp/branch126`（分支暂存覆盖层）。
- 所有 main 侧实现已提交在 `main`；移植=把 main 的 fork 覆盖层与脚本按 1.26 源码差异适配，重生成合同/镜像，复制 workflows 到 126。

## A. 工具链 fork 覆盖层（`research/toolchain/` → 126 分支对应文件）
以 `research/toolchain/apply-fork.sh` 的 `copydir`/`copyfile` 清单为准，逐项移植并对 1.26 源码适配：
- `cmd/myosmeta`、`cmd/myosmetalinux`、`cmd/myosmetadarwin`（三端 host loader：mapping/manifest/reloc/
  unload/in-use/harness env/CtlHost/Hold-Drop/rebuildSymTables、`pctab`/`ftab`/`findfunc` 保活修复、`moduledata.Modulename=""`）；
- `cmd/myoscore`：`harness.go`（ModuleName、按模块名分派、`main.*` 符号驱动）、`bench.go`、`console.go`
  （12 次 unload 重试、`entryResultSuffix`/`entryFinishSuffix`、held 引用）、`moduledata.go`、`layout.go`、
  `imageparse.go`、`deps.go`、`typecanon.go`、`help*.go`、`ui.go`、`invoke.go` 等（**1.26 里可能需按旧 API 调整**，
  例如 1.26 没有 1.27 的 interface/method 变化；`Findfunctab`/`typemap` 字段名对齐 1.26 runtime）；
- `cmd/link/internal/ld`：`myosimage.go`、`myosmanifest.go`、`deadcode/main/errors/data/dwarf/lib/pcln.go` 的
  `-myos*` 钩子（`-myosout/-myosmoduleobjs/-myosentry/-myostarget/-myoshost/-myosabi/-myosmodulelink/
  -myosimportsigs/-myosmodname/-myosdeps/-myoskeepall/-myosmanifest`）、多成员对象提取、TLS 槽重写；
- `cmd/go`（**正常构建形态**）：`cfg`（`-myoshost`/`ApplyMyOSHost`/`ExeSuffix=".myx"`/`MyOSStdRoot`、
  `MyOSModule/MyOSCrossos/MyOSHost`）、`main.go invoke` 钩子、`work/build.go`（`-myoshost` flag）、`work/gc.go`
  （`myosLinkArgs` + 链接输出重定向 + `myosExplicitLdflags` 兼容）、`work/shell.go`（`checkDstOverwrite`）、
  `load/pkg.go`（Goroot/myos 标准库 + `setToolFlags` 的 `-l`）、`modload/{build,import,search}.go`、
  `search/search.go`（`std` 枚举）；
- `runtime`：`myos_register.go`（模块注册/typemap/itab/unload/`MyOSModuleInUse`/`MyOSLookupTypeMap`…，含
  `family` 规则原状（loader 传 `Modulename=""` 禁用家族共享））、`runtime2.go`/`stack.go`/`proc.go`/`malloc.go`
  等 fork 钩子（按 1.27 补丁在 1.26 的对应位置重放）、TLS 槽（`asm_amd64.s`/`sys_*` 相关）；
- `internal/syslist/syslist.go`、`internal/goos/zgoos_myos.go`、`internal/platform/zosarch.go`、
  `cmd/dist/build.go`、`cmd/internal/objabi/head.go`；
- 标准库钩子：`encoding/json`（`myos_cache*.go`）、`reflect/myos_cache.go`、`sync/atomic`、`os`、`internal/poll`
  （按 1.26 源码调整文件名/函数名）；
- 可先跑 `diff -r research/toolchain/go/src <1.26 源码>` 定位 1.26 上的编译错误，逐个修。

## B. 完整标准库合同（含泛型）在 1.26 上重生成
```
# 用 1.26 fork 工具链（GOROOT=<go126 fork>）：
python research/verify/gen-crossos-stdlib.py         # 三端 go list std/export → stdgen（含 generics.go）→ 桩包编译收敛 → 安装
```
注意：`gen-crossos-stdlib.py` 的 `TOOLCHAIN` 用 1.26 GOROOT；`stdgen` 需用 1.26 工具链编译；
`-emptypkgs` 列表按 1.26 的 `time/tzdata` 等无 export 包调整；`skipgeneric` 按收敛结果（预计仍是
`crypto/internal/fips140/ecdsa`、`crypto/internal/fips140cache`）；`runtime.AddCleanup` 特殊桩体按 1.26
`cleanupFn`/`Cleanup`/`callCleanup` 布局核对（1.26 与 1.27 应一致，需验证）。产出替换 126 分支的
`research/verify/crossos-stdlib/` 与 `crossos-stdlib-contract.json`。

## C. 镜像/导入签名/语料
- `gen-crossos-sigs.py`（三端 host manifest 交集，1.26 符号表）→ `crossos-import-sigs.txt`；
- 语料：126 分支当前是旧语料（lib 包 + driver main）→ 用 `convert-corpus.py` 转换（或直接把 main 的
  `research/proto/prog*` 普通 Go 程序版本复制过去，注意 126 旧 progs 不同名者）；
- `rebuild-crossos-images.py`（`GOOS=myos go build` / `-myoshost=`）重跑 66+4 镜像 + `crossos-image-hashes.txt`；
- 依赖演示：`progdep1/dep1v2/app1/plat1/appwin`（普通 Go 模块 + 自动依赖）、`progwecronx`（wecronx）、
  `progasm`（asm）用 main 版本；`build-crossos-*-demo.sh`、`run-crossos-*-test.*` 用 main 版本；
- WeCronGo 平台模块：需 1.26 工具链重新 `GOOS=myos -myoshost=windows` 构建（本地 70MB，不入库）并跑
  `wecron-crossos-test.py`（14/14）。

## D. CI
- 把 main 的三端 workflows（含新步骤："Rebuild crossos images with GOOS=myos go build (gates + reproducibility)"、
  Setup Python（windows）、Git-bash 路径、`run-go-tests.sh` 看门狗）复制到 126 分支，Go 版本改为 1.26.0
  （源码下载 URL `go1.26.0.src.tar.gz`）。

## E. 验收
- 126 分支三端 CI 全绿：合同安装/重建 66 镜像+门禁+hash 复现、native `.myx` 全套（含 `module-ctl-demo`、
  hot-update、cross-gen type/itab、output/faults、default console、target/OS 专用模块）、依赖 5/5、
  asm、不透明门禁、Go 自测（`go tool dist test`）；本机：WeCronGo 14/14、`go test cmd/go` 通过。

## F. 覆盖层差异（2026-12-30 实测，apply-fork.sh 清单 vs 126 暂存）
main 覆盖层 124 文件（6 个 copydir + 74 copyfile），126 覆盖层 89 文件（6 个 copydir + 46 copyfile）。
**126 缺的 36 个文件（直接拷贝 + 按 1.26 API 修编译）**：
- cmd/dist/build.go
- cmd/go/main.go、cmd/go/internal/cfg/cfg.go、cmd/go/internal/load/pkg.go、cmd/go/internal/modload/{build,import,search}.go、
  cmd/go/internal/search/search.go、cmd/go/internal/work/{build,gc,shell}.go（新构建形态全套）
- cmd/internal/obj/x86/{asm6,obj6}.go、cmd/internal/objabi/head.go
- cmd/link/internal/ld/{data,dwarf,errors,lib,main,pcln}.go、cmd/link/internal/loader/loader.go
- cmd/myoscore/{deps.go,itablinks.go,generation_test.go,imageparse_test.go,tls_test.go}
- cmd/myosmeta/stdlib_all.go、cmd/myosmetalinux/stdlib_all.go
- encoding/json/v2/myos_cache.go、internal/goos/zgoos_myos.go、internal/platform/zosarch.go
- internal/poll/{fd_unix.go,uring_linux.go,uring_stub.go}、internal/syslist/syslist.go、runtime/iface.go
- （126 独有 reflect/myos_cache.go —— main 侧已改到别的文件名/位置，按 main 为准）
**关键**：126 已有 89 个覆盖文件（三端 loader、cmd/myoscore 大部分）但内容是旧版（M0/M1 时代）；
需用 main 版本整体替换，再按 1.26 的运行时/链接器/标准库 API 差异逐项修编译
（重点：`runtime/moduledata` 字段、`findfunc`/`Findfunctab`、`itab`、`encoding/json` 缓存钩子、
`internal/poll` 文件组织、`cmd/link` 的内部 API 变化、`cmd/go` 1.26 的 work/gc.go 结构）。

推荐执行顺序：
1. 把 main 的 `research/toolchain/go/src` 覆盖文件（124 个）与 `apply-fork.sh` 拷入 `research/verify/tmp/branch126/research/toolchain/`；
2. 用 `go126work` 打上该覆盖（apply-fork），`go build cmd/go cmd/compile cmd/asm cmd/link cmd/myosmeta cmd/myosmetalinux cmd/myosmetadarwin` 逐个修编译错误；
3. 用新 1.26 工具链跑 `gen-crossos-stdlib.py`（`TOOLCHAIN=go126work`）重生成合同 + `gen-crossos-sigs.py`；
4. 语料：把 main 的 `research/proto/prog*`（66 crossos + prog82 + deps/asm/wecronx）拷入 126 树，重建 66+4 镜像与 hash；
5. 抄 main 的三端 workflows（Go 1.26.0 URL、新重建步骤、setup-python/Git-bash、run-go-tests.sh 看门狗）；
6. 126 分支本地跑 `run-windows-native{,-ps1}`（本机无 PowerShell，用 bash 复刻）、`run-crossos-deps-test.sh`、asm、opaque、wecron 14/14；推 126 分支等三端 CI 绿。


## G. 2026-12-30 移植进展（实测）
- 工具链：main 覆盖层（124 文件 + apply-fork.sh）按 `diff 1.27.5 pristine → main` 打成补丁应用到 1.26.0
  （`.gotmp/port126.py`：clean 27 / fuzz 28 / new 15 / reject 2），reject 两处手工修（`internal/runtime/syscall/windows/defs_windows.go`
  补 Win32 错误码；`internal/poll/fd_unix.go` 按 1.26 上下文重放）。
- 1.26 适配改动（已合入 `.gotmp/port126/go/src`）：
  - `runtime/myos_register.go`：补 `moduleTypelinks`/`addModuleItabs`（1.26 的 typelinks 是 `[]int32` 偏移、itab 是 `md.itablinks`）；
    `myosTypelinksInitModule`/`MyOSLookupTypeMap`/`MyOSHostTypes` 用 `typeOff` 键与 `md.typelinks`；
  - `cmd/myoscore/layout.go`/`moduledata.go`：`ModuleData` 改为 1.26 布局（`Types, Etypes`、`Typelinks []int32`、`Itablinks []*Itab`、
    `Typemap map[TypeOff]*Type`），`BuildModuleData` 填 `Typelinks/Itablinks`；
  - `cmd/internal/obj/x86/obj6.go`：crossos TLS 占位 filler 用 `AMOVL $0, r`（1.26 汇编器把 AMOVQ $0 编成 7 字节 MOVQ，
    会让槽变成 16 字节而 loader 只改 14/15 字节 → 残留字节导致 0xc0000005）；1.27 汇编器会把 AMOVQ $0 缩成 MOVL，故 1.27 不用改；
  - `internal/buildcfg/zbootstrap.go`：`defaultGOEXPERIMENT = jsonv2`（1.26 的 encoding/json/v2 在实验开关后；loader 与合同需要它；
    make.bash 以 GOEXPERIMENT=jsonv2 构建即等价）→ 工具版本串 `go1.26.0 X:jsonv2`，go/compile/asm/link 必须一致构建；
  - `cmd/myoscore` 的 harness/bench/console/moduledata 等 main 版本直接可用。
- 合同：`gen126.py`（同 gen-crossos-stdlib 流程，1.26 工具链 + jsonv2）→ **345 包**、**162 泛型体**、8 条内部加密泛型排除、
  omitted 109、opaque 14；导入签名 `crossos-import-sigs.txt` 33,836 条（三端 1.26 manifest 交集）。
- 语料：main 的 66 crossos + prog82 + deps/asm/wecronx 已同步到 branch126，go.mod 改 `go 1.26.0`；66+4 镜像重建；hash 刷新。
- 测试（本机 Windows）：66 镜像 MYOS_TEST 全过（win-local 全分节，含 ctl 5 遍、hot-update、cross-gen、output/faults、
  default console、target）；依赖 5/5；asm PASS；opaque 15/15；WeCronGo crossos 14/14（需 1.26 平台模块重建后复验）。
- **已完成（2026-12-30）**：wecron 126 平台模块重建 + crossos 测试 14/14；branch126 已推送（覆盖层 130 文件 / 合同 345 包 / 导入签名 33,836 / 66+4 镜像与 hash / loader 6 件 / 三端 workflows / 文档）；`apply-fork.sh` CR 处理与 126 覆盖层 3 文件同步；126 workflows 分支触发 + `GOEXPERIMENT=jsonv2` 烘焙；Go 自带测试 jsonv2 4 项修复（见 §H）；三端 CI 全绿：main `8d3deb52`（Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)）；`go1.26.0` `3cf25dab`（Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)）。

## H. 2026-12-30 CI 收口（实测）

1. **apply-fork CR 处理**：126 首轮三端在 "Build patched Go toolchain" 失败——暂存树 `apply-fork.sh` 的 `stripcr` 内嵌原始 CR 被文本复制成换行，`grep -q $'\n'` 恒真、`tr -d '\n'` 删光换行（`cmd/dist/build.go:1:55612: expected 'package', found 'EOF'`）。改为 `printf '\r'` 构造模式 + `tr -d '\015'`；main 同步（`ed552ea2`）。
2. **126 覆盖层同步**：`cmd/internal/obj/x86/obj6.go`（`MOVL $0` TLS filler）、`cmd/myoscore/layout.go`、`cmd/myoscore/moduledata.go` 仍为适配前内容，同步后覆盖层 130 文件与本地验证树逐字节一致（`7ed984e7`）。
3. **126 workflows**：`on.push.branches` 改 `[go1.26.0]`；`make.bash`/`make.bat` 加 `GOEXPERIMENT=jsonv2`（烘焙 `defaultGOEXPERIMENT`）。
4. **1.26 Go 自带测试 jsonv2 4 项修复**（`3cf25dab`，main 同步 `8d3deb52`）：`time` 期望 v1 兼容文案；移植 1.27 `log/slog/json_handler.go`（JSONv2 非法 UTF-8 输出 U+FFFD）与 `json_handler_test.go`（`1+JSONv2Int`、marshaler 测试 + `marshalerASCII`）；`cmd/myoscore` 头部测试 140 列（`go1.26.0-X:jsonv2` 版本串更长）。
5. **三端 CI 全绿**：`go1.26.0` `3cf25dab`（Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)）；`main` `8d3deb52`（Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)）。
