# MyOS 模块管理 Demo 使用指南（从编译到 CLI 命令）

本文档面向第一次接触 MyOS 的读者，给出**从构建 fork 工具链、构建宿主 loader、构建/复用 `.myx` 镜像，到运行模块管理 CLI demo** 的完整流程，并逐条解释 demo 中的命令与输出。

> 项目现名 **Vino**（**V**ino **i**s **n**ot an **O**S!，灵感来自 Wine 项目）；`myos` 是临时工程代号，仍用于代码、`.myx` 镜像、工具名（`myosmeta` 等）与历史文档。本项目为**实验性研究项目**，处于**非常早期**阶段，可能有未知 bug，**不能用于生产环境**；文中 “MyOS/宿主/模块” 等旧称均指 Vino。

- Demo 脚本：[research/verify/module-ctl-demo.txt](<research/verify/module-ctl-demo.txt>)
- 完整参考输出：[research/verify/module-ctl-demo.out](<research/verify/module-ctl-demo.out>)
- 管理控制台实现：[cmd/myoscore/console.go](<research/toolchain/go/src/cmd/myoscore/console.go>)、[vt.go](<research/toolchain/go/src/cmd/myoscore/vt.go>)、[ui.go](<research/toolchain/go/src/cmd/myoscore/ui.go>)、[term_linux.go](<research/toolchain/go/src/cmd/myoscore/term_linux.go>)/[term_darwin.go](<research/toolchain/go/src/cmd/myoscore/term_darwin.go>)/[term_windows.go](<research/toolchain/go/src/cmd/myoscore/term_windows.go>)
- 宿主适配：Windows [cmd/myosmeta/main.go](<research/toolchain/go/src/cmd/myosmeta/main.go>)、Linux [cmd/myosmetalinux/main.go](<research/toolchain/go/src/cmd/myosmetalinux/main.go>)

---

## 1. Demo 能证明什么

管理控制台是宿主 loader 的**单进程模块管理界面**：所有命令和所有模块都在同一个进程、同一个 Go Runtime、同一个堆内运行；代际、引用计数、路由由 `cmd/myoscore.GenerationManager` 管理，镜像映射、调用、物理卸载由各 OS 的 loader 完成，模块自身的 stdin/stdout/stderr 由每个代际独立的虚拟终端承载。控制台有两种显示形态：终端上的**全屏多路复用控制台**（witr 风格彩色 TUI：顶栏/可点击标签页/管理面板 + 每个模块各自的面板/提示栏，鼠标点击切焦点、滚轮滚动，同屏并行、I/O 分离）与脚本/管道下的**行模式**（管理输出原样、模块输出 `[gen N] ` 前缀）。

Demo 覆盖：

| 能力 | Demo 中的体现 |
|---|---|
| 加载与运行 | `load` → `activate` → `run` |
| 热更新 | `update <新代镜像>` 加载新代并切换默认路由 |
| 回滚 / 再切换 | `rollback`、`switch <id>` |
| 调用者引用计数 | `acquire` / `release`、`route acquire` / `route release` |
| 排空与退役 | `drain`、`retire`；有引用时 `retire` 返回 `generation busy` |
| 物理卸载拒绝 | `hold` 注册宿主侧 `uintptr` 引用后 `unload` 被拒（安全退役，映射保留） |
| 物理卸载成功 | `drop` 后对已退役且无引用的干净代 `unload` 成功，映射释放 |
| 命名路由 | `route set/switch/rollback/run/acquire/release/list` |
| 跨代类型/itab 身份 | `call <id> myos/mod85.Type`、`call <id> myos/mod85.Itab` 两代地址相等 |
| 状态观察 | `list`、`status` |
| **模块 I/O 隔离** | 每个代际有独立虚拟终端：`mod95` 的 stdout/stderr 只出现在 `[gen 1]` 下、`mod98` 只读到自己 stdin 的输入并只在 `[gen 2]` 下回显，管理输出不混入模块输出（行模式前缀 / 全屏控制台各自面板） |
| **鼠标/键盘输入与并行显示** | 全屏控制台：点击面板或标签（或 `Tab`/`Ctrl+]`）切焦点、滚轮滚动、拖拽分隔线调整区域、双击放大；焦点在某模块面板时按键只进该模块 stdin；多模块同时运行互不影响 |
| **模块故障隔离与宿主生命周期** | `mod96` 调 `os.Exit(7)`、`mod97` panic 都只作为该代错误上报，宿主继续运行；模块结束不退出宿主，只有 `quit`/`exit`/Ctrl+D 空行/EOF/Ctrl+C 才退出 |

> 物理卸载是**受限能力**：只有运行时能证明没有 goroutine、堆对象、全局变量引用时才允许解除映射；否则返回 `Busy`/拒绝，保留映射（安全退役）。

---

## 2. 前置条件

- 平台：Windows 10/11 x64、Linux x64 或 macOS（Intel/amd64；Apple Silicon 可用 Rosetta 2 运行 darwin/amd64 宿主）；本文给出三端命令。
- 仓库：`GodGavin/Vino`（本地示例路径 `<repo-root>`，如 `C:\work\myos` 或 `/home/user/myos`）。
- 工具：
  - `bash`、`curl`、`tar`（Windows 可用 Git Bash 执行 `apply-fork.sh`；macOS 自带 BSD sed/awk，`apply-fork.sh` 已做兼容）；
  - 一个 bootstrap Go（CI 用 `actions/setup-go` 的 `stable`，当前为 go1.27.5），用于从源码构建 Go 1.27.5 fork；
  - 已构建的 fork 工具链（仓库本地 `research/toolchain/go`），或按第 3.1 节从源码构建。
- 仓库自带、可直接使用（已提交到 `research/verify/bin/`）：
  - 宿主：Windows `research/verify/bin/myosmeta.exe` + `myosmeta.exe.myosmanifest`；Linux `research/verify/bin/myosmetalinux` + `myosmetalinux.myosmanifest`；macOS `research/verify/bin/myosmetadarwin` + `myosmetadarwin.myosmanifest`；
  - 镜像：`research/proto/build/mod79a-meta.myx`、`mod79b-meta.myx`、`mod85a-meta.myx`、`mod85b-meta.myx`（以及 60+ 其他crossos镜像）；
  - demo 脚本与参考输出：`research/verify/module-ctl-demo.txt`、`research/verify/module-ctl-demo.out`；
  - I/O 与故障隔离 demo 脚本：`research/verify/module-ctl-output-demo.txt`（用到 `mod95`–`mod98` 镜像）。

> **只想先跑 demo？** 直接跳到[第 4 节](#4-运行-demo)（4.1 全屏控制台、4.2 行模式/脚本、4.3 模块运行语义与故障隔离）。第 3 节是从源码构建的完整流程。

---

## 3. 从源码编译（完整流程）

以下命令均假设当前目录是**仓库根目录**，并用 `<ABS>` 表示仓库根目录的绝对路径。

### 3.1 构建 fork 工具链

1. 下载 Go 1.27.5 源码并解压：

   ```bash
   # Linux
   cd /tmp
   curl -fsSLO https://go.dev/dl/go1.27.5.src.tar.gz
   tar -xzf go1.27.5.src.tar.gz
   # 得到 /tmp/go
   ```

   ```bat
   rem Windows（Git Bash 或 cmd 均可下载解压）
   cd /d %RUNNER_TEMP%
   curl -fsSLO https://go.dev/dl/go1.27.5.src.tar.gz
   tar -xzf go1.27.5.src.tar.gz
   rem 得到 %RUNNER_TEMP%\go
   ```

2. 应用 MyOS fork 文件：

   ```bash
   # Linux
   bash research/toolchain/apply-fork.sh /tmp/go linux
   ```

   ```bash
   # Windows（Git Bash；路径用 / 或 %RUNNER_TEMP% 展开后的路径）
   bash research/toolchain/apply-fork.sh "$RUNNER_TEMP/go" windows
   ```

   `apply-fork.sh` 会复制/注入：

   - 共享核心 `cmd/myoscore`（镜像解析、重定位、moduledata 构造、manifest 校验、代际管理、`ctl` 解释器、基准）；
   - 宿主 loader：`cmd/myosmeta`（Windows）、`cmd/myosmetalinux`（Linux）、`cmd/myosimage2`（独立镜像工具）、`cmd/myosgencheck`（共享核心自检）、`cmd/internal/myosimg`（共享镜像构建器）；
   - 运行时：`runtime/myos_register.go`（模块注册/typemap/itab/卸载/跨代类型规范化/`MyOSGetItab` 等）；
   - 链接器：`-myoskeepall`、`-myosmanifest`、`-myosout` 以及 `myosmanifest.go`、`myosimage.go`；
   - 编译器：`compile_gotype.patch`（在 `prepareFunc` 中记录函数 Go 类型签名符号）；
   - `encoding/json`、`reflect` 的模块缓存清理钩子；
   - Linux 额外复制 `internal/poll/fd_unix.go`、`uring_linux.go`、`uring_stub.go` 并应用 `iface_debug.patch`；
   - 注：`os/file_windows.go`、`internal/poll/fd_windows.go` 仅在 Windows 构建时生效。

3. 构建工具链：

   ```bash
   # Linux
   cd /tmp/go/src
   GOROOT_BOOTSTRAP="$(go env GOROOT)" ./make.bash
   ```

   ```bat
   rem Windows
   cd /d %RUNNER_TEMP%\go\src
   for /f "delims=" %%i in ('go env GOROOT') do set GOROOT_BOOTSTRAP=%%i
   make.bat
   ```

   构建完成后工具链在 `/tmp/go/bin/go`（Windows：`%RUNNER_TEMP%\go\bin\go.exe`）。

后续所有命令使用这套工具链，并设置：

```bash
export GOROOT=/tmp/go            # Windows: set GOROOT=%RUNNER_TEMP%\go
export GOTOOLCHAIN=local
export GOPROXY=off
export CGO_ENABLED=0
export GOOS=linux                # 或 windows
export GOARCH=amd64
```

### 3.2 构建宿主 loader

1. 生成完整标准库导入文件（让宿主保留并导出完整非 internal 标准库）：

   ```bash
   # Linux
   GO="$GOROOT/bin/go" bash research/verify/gen-stdlib-imports.sh linux amd64 "$GOROOT/src/cmd/myosmetalinux/stdlib_all.go" main
   ```

   ```bash
   # Windows（Git Bash）
   GO="$GOROOT/bin/go.exe" bash research/verify/gen-stdlib-imports.sh windows amd64 "$GOROOT/src/cmd/myosmeta/stdlib_all.go" main
   ```

2. 构建宿主：

   **Linux**

   ```bash
   export GOROOT=/tmp/go GOTOOLCHAIN=local GO111MODULE=off GOPROXY=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64
   mkdir -p research/verify/bin
   "$GOROOT/bin/go" build -trimpath \
     -ldflags="-myoskeepall -myosmanifest=$PWD/research/verify/bin/myosmetalinux.myosmanifest" \
     -o research/verify/bin/myosmetalinux cmd/myosmetalinux
   ```

   **Windows（cmd）**

   ```bat
   set GOROOT=%RUNNER_TEMP%\go
   set GOTOOLCHAIN=local
   set GO111MODULE=off
   set GOPROXY=off
   if not exist research\verify\bin mkdir research\verify\bin
   set LDFLAGS=-myoskeepall -myosmanifest=research\verify\bin\myosmeta.exe.myosmanifest
   "%GOROOT%\bin\go.exe" build -trimpath -ldflags="%LDFLAGS%" -o research\verify\bin\myosmeta.exe cmd\myosmeta
   ```

   **macOS（darwin/amd64；先按 3.1 用 `apply-fork.sh <go-root> darwin` 构建 fork）**

   ```bash
   export GOROOT=/tmp/go GOTOOLCHAIN=local GO111MODULE=off GOPROXY=off CGO_ENABLED=0 GOOS=darwin GOARCH=amd64
   GO="$GOROOT/bin/go" bash research/verify/gen-stdlib-imports.sh darwin amd64 "$GOROOT/src/cmd/myosmetadarwin/stdlib_all.go" main
   "$GOROOT/bin/go" build -trimpath \
     -ldflags="-myoskeepall -myosmanifest=$PWD/research/verify/bin/myosmetadarwin.myosmanifest" \
     -o research/verify/bin/myosmetadarwin cmd/myosmetadarwin
   ```

   说明：macOS 宿主解析自身 Mach-O 符号表（`main.hostAnchor` 等），用 hint-only `mmap`（不传 `MAP_FIXED`，避免覆盖 dyld/运行时映射）映射模块；无 io_uring，文件 I/O 走 darwin 原生系统调用；`MYOS_TEST=1` 成功标记为 `meta-image-darwin-ok`。

   说明：

   - `-myoskeepall` 保留全部符号，供宿主导出表使用；
   - `-myosmanifest=<path>` 由 fork 链接器在链接时写出 `<path>`，包含所有 text/data 符号、ABI、`sig`（Go 类型签名）和 `abi_digest`；loader 启动时读取 `<exe>.myosmanifest` 并校验 build ID / ABI digest；
   - **manifest 是链接副作用**：Go build cache 命中时链接器不会运行，旧 manifest 不会更新。构建时请使用**新的/绝对路径**的 `-myosmanifest`，或先删除旧文件；构建完成后确保 manifest 与 exe 同名（如 `myosmeta.exe` → `myosmeta.exe.myosmanifest`）；
   - **构建宿主必须加 `-trimpath`（或使用独立 `GOCACHE`）**：Go 发布版按版本号（`go1.27.5`）而非构建 ID 作为缓存键。构建 fork 工具链时，上游 `go1.27.5` bootstrap 会先把 `runtime`、`internal/runtime/maps`、`internal/bytealg` 等标准库归档以不带 MyOS `Gotype` 签名的形式写入同一个 `GOCACHE`；若随后宿主构建不带 `-trimpath`，会命中这些缓存归档，导致链接出的 manifest 缺少 `runtime.mapassign_fast64`、`runtime.memequal`、`runtime.memequal_varlen` 等函数签名，加载模块时报 `host has no ABI signature for ...`。`-trimpath` 既改变缓存键、强制由已安装的 fork 编译器重新编译标准库，又移除本地用户名/路径；CI 与仓库宿主均以此方式构建；
   - 产物：`research/verify/bin/myosmetalinux` + `.myosmanifest`、`research/verify/bin/myosmeta.exe` + `.myosmanifest`，或 `research/verify/bin/myosmetadarwin` + `.myosmanifest`。

3. 可选自检：`"$GOROOT/bin/go" run cmd/myosgencheck`（共享核心解析/重定位/manifest 校验自检）。

### 3.3 构建 demo 镜像（可选；仓库已带预构建镜像）

镜像由**模块对象**和**链接器直出 `.myx`** 两步生成。以 `mod79a`（gen1，`Run()=1`）为例：

```bat
rem Windows cmd；Linux 把路径换成 / 形式即可
set GOROOT=%RUNNER_TEMP%\go
set GOTOOLCHAIN=local
set GOPROXY=off
set GO111MODULE=on
set GOOS=linux
set GOARCH=amd64
set CGO_ENABLED=0

rem 1) 编译模块对象（业务代码只编译一次）
"%GOROOT%\bin\go.exe" build -C research\proto\prog79a -gcflags=all=-l ^
  -o "%CD%\research\proto\build\mod79a-linux.o" myos/mod79

rem 2) 链接 metadata exe 的同一次链接中直接写出 .myx（-myosout）
"%GOROOT%\bin\go.exe" build -C research\proto\prog79a -gcflags=all=-l ^
  -ldflags="-myosout=%CD%\research\proto\build\mod79a-meta.myx -myosmoduleobjs=%CD%\research\proto\build\mod79a-linux.o -myosentry=myos/mod79.Run -myostarget=portable" ^
  -o "%CD%\research\verify\bin\prog79a.exe" .\main
```

要点：

- 第 2 步中，链接器在生成 metadata exe 的**同一次链接**里：
  - 模块 text/data/relocs 来自原始模块对象（`-myosmoduleobjs`）；
  - pclntab/rodata/gofunc 来自同一次链接的输出（metadata exe）；
  - import 的 Go 类型签名/ABI 来自链接器 loader 的 `SymGoType`，写入 `.myx` 记录 9；
  - `-myosentry` 指定入口符号，`-myostarget` 为 `crossos`（旧称 portable）或 `windows/amd64`、`linux/amd64` 等 OS-targeted 目标。
- 同理构建：
  - `mod79b`：`prog79b`，入口 `myos/mod79.Run`；
  - `mod85a` / `mod85b`：`prog85a` / `prog85b`，入口 `myos/mod85.Run`（`Type()` / `Itab()` 用于跨代类型/itab 检查）。
- **metadata exe 必须与模块对象使用相同 GOOS**（crossos 镜像现用 `GOOS=myos` + 模块链接模式；此段为旧 `GOOS=linux` 别名构建的历史说明，详见下方 2026-12-29 更新）；混用 Windows metadata exe 可能报 `function size too small`。
> **注意（2026-12-29 更新）**：crossos 镜像现由 `python3 research/verify/rebuild-crossos-images.py [mod ...]` 构建：`GOOS=myos` 对象 + `research/verify/crossos-stdlib/` 标准库合同桩（`prepare-crossos-toolchain.sh` 装配 `.gotmp/myosroot`）+ 链接器模块链接模式（`-myosmodulelink`，不经 OS 标准库链接）+ `-myosimportsigs=research/verify/crossos-import-sigs.txt`；镜像字段 `target=crossos`、`host=crossos`、`abi=canonical`、`goos=myos`。构建前先过 OS 无关源码门禁 `check-crossos-source.py`；含 OS 专用源码的模块保持 OS-targeted（如 `mod14-win`/`mod82-win-target`，`GOOS=<os>` + `-myostarget=<os>/amd64`）。旧的 `GOOS=linux` 别名构建已废弃；本指南历史段落中的 portable/可移植均指 crossos（旧称）。

> **模块依赖（M6，2026-12-29）**：模块镜像可声明依赖（构建时 `-myosdeps=module|host|sha,...`，记录 16）。依赖必须先 `load`；`deps <id>` 查看声明/解析；`crossos→crossos` 与 `crossos→host=windows` 均支持（示例：`build-crossos-deps-demo.sh`；`load research/proto/build/plat1-win-meta.myx` 后 `load research/proto/build/appwin-meta.myx`，Windows 上 `start 2` 输出 `appwin: windows-platform(windows)`）。缺失依赖/宿主不匹配会明确报错；依赖方仍加载时 `unload`/`retire` 被依赖模块会被拒绝。依赖需显式先 `load`（Auto-load 未实现，缺失时提示 `load it first`）；`sha256` 钉扎已实现（`-myosdeps=module|host|sha,...`，不匹配报 `image sha256 mismatch`）。详见方案 §0.2、报告 1.186 与 1.188。
> **WeCronGo 依赖实测（M7，2026-12-29）**：`build-wecron-crossos-demo.sh` 构建平台模块 `modwecron-win-meta.myx`（真实 WeCronGo，host=windows，70MB，需外部 wecrongo 源码，不入库）与 crossos 入口 `wecronx-meta.myx`（5.7KB，依赖 `myos/wecron|windows`）；Windows 宿主 `load` 平台模块 → `load wecronx` → `deps 2` → `start 2`，真实服务即可访问（`/`、`/static/...`、`/reminds/api/` 401、`/wxhook`），`wecron-crossos-test.py` 13/13。非 Windows 宿主加载 `wecronx` 会报 `dependency myos/wecron requires host=windows, this host=<os>/amd64`。
> **依赖机制增强（M8，2026-12-29）**：`-myosdeps=module|host|sha` 支持 sha256 钉扎（不匹配报 `image sha256 mismatch`）；依赖热更新：同一模块多代加载时，新加载的依赖方解析到最新兼容代（如 dep1 v2），旧依赖方仍绑旧代；旧代在更新代未卸时不可卸。跨模块函数/数据/类型/接口装箱/类型断言已验证（`app1`）。

> **汇编支持（M10，2026-12-29）**：crossos 模块可含 `.s` 汇编（amd64）：`research/verify/build-crossos-asm-demo.sh` 构建 `asm-meta.myx`（Go↔asm：`Add`/`AddBias`/`CallGo`→`helper`，asm 读 Go 变量 `bias`；`Run()=42096`）；`run-crossos-asm-test.sh` 三端 CI 验证。镜像构建器取归档全部 Go 对象成员（Go + 汇编对象），ABI 感知重定位；Go↔asm 的 ABI 包装需要从 TLS 取 g，GOOS=myos 代码生成 14/15 字节占位槽，loader 按宿主改写（Linux `%fs:-8`、Darwin `%gs:0x30`、Windows `runtime.tls_g`+GS 两次间接）。门禁允许 `.s`，但带 OS 构建标签/OS 文件名后缀/syscall 类汇编属于 OS-targeted。注意：crossos 汇编仅 amd64。WeCronGo 的第三方汇编已恢复（`prep-wecron-module.py` 默认保留 `x/sys/cpu` 与 `x/image/vector/acc_amd64.s`，平台镜像含 `cpuid`/`xgetbv`/`*SIMD` 真实汇编体，`wecron-crossos-test.py` 13/13）。

> **交付状态（2026-12-29）**：M1–M10 完成，三端 CI 全绿 `b9d40a91`（Linux/Windows/macOS：`.myx` 原生测试、依赖 9/9+9/9+8/8、汇编三端、不透明按值门禁 15/15、Go 自测）；后续增强（不阻塞交付）：标准库合同覆盖扩展、泛型合同、`myos build/verify` CLI、依赖自动加载（当前显式 `load`）、`go1.26.0` 维护线同步（未同步、如实标注未实现）。详见报告 1.190。



- 仓库自带镜像位于 `research/proto/build/`；66 个 crossos 镜像的 SHA256 记录在 [research/verify/crossos-image-hashes.txt](<research/verify/crossos-image-hashes.txt>)，可用 `bash research/verify/check-image-hashes.sh` 校验。
- 单独加载一个镜像确认宿主正常：

  ```bat
  set MYOS_TEST=1
  research\verify\bin\myosmeta.exe research\proto\build\mod79a-meta.myx
  rem 期望末尾输出 meta-image-ok（Linux 为 meta-image-linux-ok，macOS 为 meta-image-darwin-ok）
  ```

### 3.3.1 模块例子源码（全部在 `research/proto/prog*/`）

每个示例模块都是一个独立的 Go module（`go.mod`：`module myos`），目录结构统一：

```text
research/proto/prog79a/
├── go.mod              # module myos
├── main/main.go        # 普通 package main，仅用于生成 metadata exe（pclntab/rodata）
└── mod79/mod.go        # 业务模块包：普通 Go 包，无任何 MyOS 特殊约定
```

仓库包含 90+ 个示例模块源码（`research/proto/prog*`，约 290 个 `.go`/`go.mod` 文件），对应 [MyOS模块语料清单.md](<MyOS模块语料清单.md>) 中的全部镜像。Demo 直接用到的 4 个模块完整源码如下：

**mod79a（gen1，`Run()=1`）— `research/proto/prog79a/`**

```go
// research/proto/prog79a/mod79/mod.go
package mod79

func Run() int { return 1 }
```

```go
// research/proto/prog79a/main/main.go
package main

import (
	"fmt"
	"myos/mod79"
)

func main() { fmt.Println(mod79.Run()) }
```

**mod79b（gen2，`Run()=2`）— `research/proto/prog79b/`**：与 prog79a 相同，仅 `mod79/mod.go` 返回 `2`。

```go
// research/proto/prog79b/mod79/mod.go
package mod79

func Run() int { return 2 }
```

**mod85a / mod85b（跨代类型与 itab 身份）— `research/proto/prog85a/`、`research/proto/prog85b/`**（两者源码相同）：

```go
// research/proto/prog85a/mod85/mod.go（prog85b 同）
package mod85

import (
	"reflect"
	"unsafe"
)

type I interface{ M() int }

type T struct{ V int }

func (t T) M() int { return t.V }

// Run/Type 返回 reflect.TypeOf(T{}) 的描述符地址。
func Run() int {
	t := reflect.TypeOf(T{})
	return int((*[2]uintptr)(unsafe.Pointer(&t))[1])
}

func Type() int { return Run() }

// Itab 返回 var i I = T{} 的 itab 地址。
func Itab() int {
	var i I = T{V: 7}
	return int((*[2]uintptr)(unsafe.Pointer(&i))[0])
}
```

对应的 `main/main.go` 都是：

```go
package main

import (
	"fmt"
	"myos/mod85"
)

func main() { fmt.Println(mod85.Run()) }
```

I/O 与故障隔离 demo 模块（同样在 `research/proto/prog95`–`prog98`）：

- `mod95`：`fmt.Println`/`fmt.Fprintln(os.Stderr, ...)`/`log.Println` 输出后返回 42（模块输出 demo）；
- `mod96`：打印 `before-exit-line` 后调 `os.Exit(7)`（`os.Exit` 被宿主拦截 demo）；
- `mod97`：打印 `before-panic-line` 后 panic（宿主隔离 panic demo）；
- `mod98`：`bufio.Scanner` 读自己的 stdin，逐行回显 `echo:<行>`，EOF 后返回 42（键盘/控制台输入 demo）。

**一键从源码重建这些 demo 镜像**（在仓库根目录执行，需要 fork 工具链；可跨平台运行）：

```bash
bash research/verify/build-demo-modules.sh
```

脚本内容见 [research/verify/build-demo-modules.sh](<research/verify/build-demo-modules.sh>)：对每个模块先用 `go build -trimpath` 编译 `modXX` 包得到 `modXX-linux.o`，再用 `-ldflags='-myosout=... -myosmoduleobjs=... -myosentry=... -myostarget=portable'` 链接 metadata exe 并同时写出 `.myx`（即 3.3 节的两步）。重建后镜像位于 `research/proto/build/`；可运行 `MYOS_TEST=1 <宿主> research/proto/build/mod79a-meta.myx` 验证 `meta-image-ok`。

> **重建模块镜像不需要重建宿主。** 宿主（`myosmeta.exe` / `myosmetalinux`）是每个 OS 各一份的 loader 程序，包含 Go Runtime、标准库、加载器与 `ctl` 命令解释器；只有**宿主侧代码**（`cmd/myosmeta*`、`cmd/myoscore`、`runtime/myos_register.go`、fork 的 stdlib/编译器/链接器）变化时才需要重新构建宿主。业务模块的新增/修改只编译模块本身得到 `.myx`，同一个宿主直接加载。
>
> 所有 90+ 示例模块的源码与构建方式相同（`progN` → `modN`；多包示例见 `prog67`：`mod67` 与 `mod67/sub`，构建时对象列表为 `mod67-linux.o,mod67sub-linux.o`）。全量重建脚本见 [research/verify/rebuild-crossos-images.py](<research/verify/rebuild-crossos-images.py>)。

### 3.3.2 运行 Go 自带测试（上游测试套件）

除 MyOS 模块语料外，CI 还会运行 Go 自带测试套件（`go tool dist test`：标准库 + runtime + cmd 工具链 + 特殊测试）：

```bash
# 在仓库根目录；脚本自动找 fork 工具链（GOROOT / $RUNNER_TEMP/go / /tmp/go）
bash research/verify/run-go-tests.sh
# 只跑指定测试（例：runtime 包）
bash research/verify/run-go-tests.sh -run '^runtime$'
```

说明：

- 测试以 **module 模式**（`GO111MODULE=on`）、`CGO_ENABLED=0` 运行，临时目录放 `$RUNNER_TEMP`（或 `TMPDIR`）下（不在仓库内）；这是必须的：GOPATH 模式会把 GODEBUG 默认值强制成 go1.20 导致 `crypto/rsa`/`crypto/tls` 失败，仓库内的 `research/verify/go.mod` 会让 `go/build` 的 `TestImportPackageOutsideModule` 失败。
- 默认只排除 `cmd/api:check` 与 `cmd/relnote:check`（上游 API 冻结检查）：fork 在 `runtime`/`os`/`reflect`/`sync/atomic`/`encoding/json` 增加了导出 `MyOS*` 钩子；其余全部真实运行。
- 宿主 loader 启动时设置 `poll.MyOSAsyncFiles = true` 才启用 io_uring（Linux）/`FILE_FLAG_OVERLAPPED`+IOCP（Windows）；`go` 工具与 Go 自带测试不设该开关，保持上游同步文件语义。
- 稳定性：`run-go-tests.sh` 仅当唯一失败为 `TestEntropySamples`（CPU 抖动熵健康测试）时重试该测试；CI 的 G7 基准与 `mod77` 计时检查各重试 1 次。
- 已知边界：模块代码把宿主进程中自身打开的 `*os.File` 作为 `os/exec` 子进程 stdio 或对 `Fd()` 做裸 `syscall.Write` 时，子进程/裸调用看到的是重叠句柄（宿主自身与 Go 自带测试路径不受影响）。

### 3.4 准备 demo 脚本

- 直接使用仓库自带 [research/verify/module-ctl-demo.txt](<research/verify/module-ctl-demo.txt>)（15 步管理命令）与 [research/verify/module-ctl-output-demo.txt](<research/verify/module-ctl-output-demo.txt>)（I/O 隔离与故障隔离），或复制为 `my-demo.txt` 修改；
- 脚本格式：每行一条命令，`#` 开头为注释，空行忽略；
- 脚本中的镜像路径是**相对路径**（`research/proto/build/...`），请在**仓库根目录**运行宿主；
- 脚本模式为行模式：模块输出是 `[gen N] <line>`，给模块喂 stdin 用 `input <gen> <text...>`，关闭用 `eof <gen>`。

---

## 4. 运行 Demo

在仓库根目录执行（`<loader>` 在 Windows 为 `research\verify\bin\myosmeta.exe`，Linux 为 `research/verify/bin/myosmetalinux`，macOS 为 `research/verify/bin/myosmetadarwin`；下文以 `<loader>` 表示）。

### 4.1 全屏管理控制台（交互终端：彩色多面板 + 标签页 + 鼠标拖拽/缩放 + 复制粘贴 + Tab 补全 + 完整 help）

```bat
rem Windows：运行两个模块并打开全屏管理控制台（可点击/拖拽/滚轮/键盘操作）
research\verify\bin\myosmeta.exe research\proto\build\mod95-meta.myx research\proto\build\mod98-meta.myx
rem 也可以不带镜像：先进入全屏控制台（欢迎卡），再 load / start 加载并启动模块
research\verify\bin\myosmeta.exe ctl
```

```bash
# Linux / macOS
research/verify/bin/myosmetalinux research/proto/build/mod95-meta.myx research/proto/build/mod98-meta.myx
research/verify/bin/myosmetadarwin research/proto/build/mod95-meta.myx research/proto/build/mod98-meta.myx
```

界面参考 witr（[github.com/pranshuparmar/witr](https://github.com/pranshuparmar/witr)）、lazygit、k9s 等现代 Go TUI 的布局与配色（256 色 dark 主题：紫/蓝品牌与聚焦色、绿=运行、黄=已退出、红=错误、灰=提示），支持**真实鼠标**（点击聚焦、滚轮滚动、**拖拽分隔线调整区域大小**、**双击面板放大/还原**、**拖选文本自动复制**）、**Tab 补全**（命令 / 镜像与文件路径 / help 主题）、**`clear` 清屏**与**完整的 `help` 使用指南**：

![全屏管理控制台：启动两个模块后的初始界面（管理面板在左，模块面板在右）](<research/verify/img/fullscreen-console.png>)

- **顶栏**：`Vino` 品牌徽标 + **键盘焦点指示**（`keyboard ▸ console` 或绿色 `keyboard ▸ gen 2 mod98`——一眼看出当前按键会去哪）+ `native module host • go1.27.5` + 右侧实时统计 `◉ 2 modules  ▸ 1 running  ✔ 1 exited  ✖ 0 failed` 与时钟。
- **标签栏**（可点击）：`0 console ❯`、`1 mod95 ✔`、`2 mod98 ◉`——点任意标签即把键盘焦点切到对应面板；当前聚焦标签高亮（蓝底白字），模块标签带状态徽标（`◉` 运行中 / `✔` 已退出 / `✖` 出错 / `◦` 空闲 / `◌` 已卸载）。
- **管理面板**（左，标题 `❯ console • management • typing`）：命令历史按类型着色（命令回显紫、`gen N loaded` 青、`started` 绿、`finished` 琥珀、`error:` 红），**长行自动换行（软换行）**——`image-sha256=...`、`entry name=...`、`help` 等超宽内容完整显示、不会被截断；底部输入行 `❯ `（聚焦显示光标块；未聚焦变暗并提示 `click or Tab: commands | keys -> gen 2 stdin`，明确告知按键正在进入哪个模块）。
- **模块面板**（右，纵向排列，每个模块一个圆角边框面板）：标题 `◉ gen 2 • mod98 • running`（聚焦追加 `• ▸ typing`，边框/标题高亮蓝色）；内容**只显示该模块自己的 stdout/stderr**，长行同样软换行，各自独立滚动；无输出时显示 `(running - no output yet)`。
- **底部提示栏**：按当前焦点显示可用操作（控制台：`Tab/click complete/focus  ^V paste  ^Ins copy  drag resize  dblclick zoom  Enter run  ^D quit  wheel scroll`；模块：`typing ▸ gen 2 (mod98)  Enter newline  Ctrl+D EOF  drag resize  dblclick zoom  wheel scroll  Tab focus`）；右侧 `vino` 徽标；复制/粘贴/补全等操作会在右侧短暂显示绿色 `✔ ...` 提示（如 `✔ copied 10 chars`），出错时显示红色 `✖ ...` 摘要。
- **鼠标**：
  - **单击**任意面板或标签 → 聚焦该面板；
  - **拖选文本**：在管理面板日志或任意模块面板里按住左键拖动 → 选中区域高亮（蓝底白字），**松手即自动复制到剪贴板**，底部显示 `✔ copied N chars`；`Esc` 或按任意键/点击清除选区；
  - **拖拽分隔线**：拖动 `console | modules` 竖直分隔线调整管理面板宽度（窄终端堆叠布局下拖水平分隔线调整高度）；拖动两个模块面板之间的分隔线调整各自高度；
  - **双击**任意面板或标签 → 该面板**放大占满整个主体**（再双击、按 `Esc`、或点其它标签/面板还原）；
  - **滚轮**在光标所在面板上下滚动历史（滚动后标题显示 `• ▴ N`，滚回底部自动恢复跟随最新输出）；上滑/下滑可来回反复（Windows `MOUSE_WHEELED` 的增量按 MSDN 取 `dwButtonState` 高 16 位有符号值，1.179 修复了此前误读 `dwControlKeyState` 导致真实鼠标只能上滑、到顶后卡住的问题）。
  Windows 用 `ReadConsoleInputW` 读取真实 `INPUT_RECORD`（鼠标按下/拖动/滚轮/键盘/窗口大小）；Linux/macOS 用 xterm SGR 鼠标协议（`?1000h`+`?1002h` 拖拽跟踪+`?1006h`）。
- **复制 / 粘贴**（各面板通用）：
  - **复制**：鼠标拖选（松手自动复制）；或 `Ctrl+Insert`（Windows 控制台标准） / `Ctrl+Shift+C` —— 有选区时复制选区，**没有选区时复制当前聚焦面板的可见文本**（管理面板日志或模块输出）；
  - **粘贴**：`Ctrl+V` 或 `Shift+Insert` —— 管理面板聚焦时粘贴到命令行（换行变空格，可直接回车执行）；模块面板聚焦时粘贴到**该模块自己的 stdin**（保留换行；模块按行读取时记得回车提交最后一行）；
  - 系统剪贴板：Windows 走 `OpenClipboard`/`SetClipboardData`（`CF_UNICODETEXT`），Linux/macOS 复制走 OSC 52、粘贴由终端的 bracketed paste 送入（`?2004h`）；**若系统剪贴板不可用**（锁屏/无桌面会话/CI），自动退化为**控制台内剪贴板**——复制/粘贴在本控制台内仍可用，提示为 `copied N chars (console clipboard)`。
- **Tab 补全**（命令行通用体验）：
  - 控制台输入行**非空**时按 `Tab` 补全光标处单词：首词补全**命令名**（`lo`→`load `、`un`→`unload `）；`load`/`update` 后补全**镜像与文件路径**（`mod98`→候选 `mod98-linux.o`/`mod98-meta.myx`，`mod98-m`→`mod98-meta.myx `；目录 `research/proto/b`→`research/proto/build/`；`load ` 直接 `Tab` 列出可用镜像）；`help` 后补全命令/主题名；`focus` 后补全 `console`/代号；
  - 唯一候选直接补全（命令/文件后自动加空格）；多候选时补全**公共前缀**，并在日志里以 `• ...` 提示行列出候选（过多时 `... (+N more)`），底部提示 `N completions`；
  - 控制台输入行为空（或焦点在模块面板）时 `Tab` 仍是**切换面板**；`Shift+Tab`/`Ctrl+]` 始终切换面板。
- **镜像路径解析**（从任意目录都能 `load`）：`load`/`update` 接受**绝对路径**、**相对当前目录**、**相对仓库根**（如 `research/proto/build/mod98-meta.myx`，即使你在 `research/verify/bin` 下），以及**裸镜像名** `mod98` / `mod98-meta.myx`（在 `research/proto/build` 下查找）。找不到或镜像损坏时只在控制台显示 `error: cannot load ... (image not found; ... press Tab to complete; see 'help load')`，**不会让宿主崩溃**。
- **generation 与 route 是什么**：`generation`（gen N）= 一次 `load` 加载出来的模块实例（有自己的 id、入口、状态、引用计数、虚拟终端与运行记录；**不同模块、或同一模块的不同版本都是不同的 generation**，例如 `load mod98`→gen 1、`load mod95`→gen 2、再 `load mod98`→gen 3）；`route` = 指向某个 generation 的名字——**默认路由**就是 `current`（`run`/`start` 不带 id 时使用；`activate`/`switch <id>` 切换、`rollback` 回退、`update <image>` 加载新代并切默认路由），**命名路由** `route set api 3` 等可让多个角色/版本并存。状态流转：`Ready`（已加载未成为 current）→ `Active`（current 或被路由）→ `Draining`（已切走）→ `Retired`（可 `unload`）。要卸载当前默认路由的 generation，先让另一个 generation 接替：`load mod95`（gen 2）→ `switch 2`（gen 1 变 Draining）→ `retire 1` → `unload 1`；只加载了一个 generation 时 `switch 2` 会提示先 `load` 另一个镜像（或 `quit` 退出宿主，进程退出自然释放映射）。`help generations` 有完整说明。
- **`run` / `wait` 在全屏控制台里不阻塞命令行**：`run <id>` 启动模块后**立即返回**（控制台显示 `run gen N: started ... (running in background - result prints when it finishes; Ctrl+D in its pane or 'eof N' ends it)`），结果行 `run gen N: <entry>() = <result>` 在模块结束时自动打印；因此像 mod98 这种**读 stdin 的模块**不会让控制台"没反应"——点它的面板输入，或按 `Ctrl+D`（EOF）让它结束，`wait <id>` 在它仍在运行时给出提示、结束后打印结果。一次性模块（如 mod95）结果几乎立刻出现。**行模式**（`ctl <脚本>`/管道）里 `run` 仍是同步 `start`+`wait`，并在等待前关闭模块 stdin（EOF）以免脚本死锁。
- **`clear` / `cls` 清屏**：清空管理面板日志（模块面板输出保留；命令历史仍可用 `↑`/`↓` 调出）；`Ctrl+L` 等效。
- **`help` 完整指南（中英双语）**：控制台输入 `help` 显示完整使用说明——**英文指南在前、中文指南（快速指南/屏幕/鼠标/复制粘贴/键盘/命令/镜像路径/专题/演示脚本）在后**；`help <command>`/`help <topic>` 为**中文页在前、英文页在后**（每条含 `用法 / usage` 与 `示例 / example`）。内容覆盖屏幕布局、鼠标、复制/粘贴、Tab 补全、键盘、行模式、全部命令索引与示例；`help <command>` 显示单个命令的详细页（用途、`usage:` 语法、行为说明、`example:` 示例）；`help <topic>`（`generations`/`keys`/`mouse`/`copy`/`complete`/`layout`/`io`/`modules`/`routes`/`refs`/`unload`/`faults`）给出专题说明。未知主题会报错并列出可用主题。

![help 完整指南（管理面板滚动到顶部，长行自动换行；标题显示已上滚 93 行）](<research/verify/img/fullscreen-console-help.png>)

- **聚焦模块面板并直接输入**（点击 gen 2 面板 → 顶栏焦点药丸变绿、底部提示切换为模块输入、管理面板变暗并说明 `keys -> gen 2 stdin`；键入 `hello` 回车 → 只有 gen 2 面板出现 `echo:hello`，管理面板/其它模块面板完全不受影响）：

![点击 gen 2 面板后输入 hello：只有该模块面板回显 echo:hello，顶栏/底部/面板标题都标明焦点](<research/verify/img/fullscreen-console-chat.png>)

- **拖拽调整区域大小**（把 `console | modules` 分隔线向右拖 8 列后，管理面板变宽、模块列右移，焦点不变）：

![拖拽分隔线后：管理面板加宽，模块面板仍在右侧独立显示](<research/verify/img/fullscreen-console-drag.png>)

- **双击放大单个面板**（双击 gen 1 面板：它占满主体宽度，管理面板暂时隐藏；`Esc` 或再双击还原）：

![双击放大 gen 1 面板（主体全宽显示单个模块）](<research/verify/img/fullscreen-console-zoom.png>)

- **拖选复制**（在 gen 1 面板拖选 `echo:hello`：选中区域蓝底高亮，松手自动复制，底部 `✔ copied 10 chars`）：

![拖选文本：选中区域高亮，底部显示 copied N chars](<research/verify/img/fullscreen-console-copy.png>)

- **Tab 补全**（输入 `load mod98` 后按 Tab：补全公共前缀 `mod98-` 并列出候选 `mod98-linux.o` / `mod98-meta.myx`；再输入 `m` 按 Tab 补全为 `load mod98-meta.myx `）：

![Tab 补全：公共前缀 + 候选列表 + 底部提示](<research/verify/img/fullscreen-console-complete.png>)

- **卸载不需要先 switch/retire；所有 generation 都能卸载**：`unload <id>` 会对 Ready/Draining/当前默认路由的 generation **自动先 retire**（退役当前默认路由只是清空默认路由——之后没有 current，`run`/`start` 不带 id 会提示先 `load`），所以 `load mod98` → `eof 1`（或点面板 `Ctrl+D`）→ `unload 1` 一步到位。卸载成功后该代的面板/标签立即从 TUI 消失（`list` 仍保留记录，flags 显示 `unmapped`）；无关模块互不引用，可以各自卸载；把剩下的也逐个卸载后控制台回到欢迎卡（0 modules），再 `load` 新镜像即得到新的 generation。同一模块的热更新家族（如 mod79a → mod79b）因共享 canonical 类型仍需从新到旧卸载。脚本里若模块已 `start` 且在等 stdin，先 `eof 1` 再 `unload`（运行中的模块会让 `unload` 拒绝并提示先让它结束）。

![独立模块卸载：gen 1 直接卸载（自动 retire、清空默认路由），gen 2/gen 3 不受影响，面板/标签随之移除](<research/verify/img/fullscreen-console-unload.png>)

- **全部卸载后回到欢迎卡**（gen 2、gen 3 也逐个 `unload`；控制台显示 0 modules + 欢迎卡，没有任何标签；`list` 仍能查到 unmapped 记录；`load mod79b` 得到 gen 4 继续工作）：

![全部卸载：0 modules、欢迎卡、无模块标签](<research/verify/img/fullscreen-console-unloaded.png>)

- **未加载模块时的欢迎卡（中英双语）**（彩色 `VINO` ASCII 横幅、`Vino is not an OS!` + `Vino 不是操作系统！`、`native module host • one Go runtime • native machine-code modules` + `原生模块宿主 • 单个 Go 运行时 • 原生机器码模块`、`QUICK START • 快速上手`，7 条操作提示均为英文+中文：`load mod98 加载镜像`、`start 1 在独立 goroutine 运行`、`click a pane 点击面板输入`、`Tab / click tab 切换面板 • wheel 滚动`、`drag a divider 拖动分隔线 • double-click 放大`、`help 完整指南 • help <command>`、`Ctrl+D 空行退出`）：

![欢迎界面（未加载模块）](<research/verify/img/fullscreen-console-welcome.png>)

- **颜色与宽度**：`NO_COLOR`（非空）或 `TERM=dumb` 时关闭颜色（仍用粗体/反色标记焦点与选中标签）；界面符号全部选为在 Windows 中文控制台与 xterm 都占 1 列的窄字形，模块输出里的 CJK/emoji 按显示宽度（2 列）计算并据此软换行，保证各面板边框严格对齐、不会因宽字形折行错位。
- **宿主生命周期**：模块 `return` 后其面板变 `✔ exited N`，宿主继续可用；`os.Exit` 被拦截并显示 `module requested exit (code N): ignored, host keeps running`；模块 panic 隔离为 `module panic: ...`；宿主只在用户退出（`quit`/`exit`、空行 `Ctrl+D`）或 Ctrl+C 时退出。

> 截图说明：以上图片是运行中的 Windows 控制台**屏幕缓冲区**按真实字符与颜色渲染出的预览（自动化会话运行时桌面处于锁屏状态，无法直接截屏）；窗口内实际内容与之一致（真实终端另有字体/鼠标指针等）。全屏控制台的渲染、焦点、点击/拖拽/双击/滚轮/按键路由、复制粘贴、Tab 补全、清屏与卸载策略由 `cmd/myoscore` 的 **26 项单元测试**（假终端 + Windows 控制台事件解析）覆盖：行模式 2 项 + 全屏 22 项（`...Multiplexer`、`...ScrollAndResize`、`...Welcome`、`...QuitCommand`、`...SoftWrap`、`...DragResize`、`...Zoom`、`...CommandsAndEcho`、`...KeyboardAndEOF`、`...LayoutSweep`、`...HiddenModules`、`...CJKAndBorders`、`...NoColor`、`...SelectionCopyPaste`、`...Completion`、`TestConsoleHelp`、`TestConsoleLoadPathsAndErrors`、`TestConsoleClearCommand`、`TestConsoleUnloadPolicyAndHints`、`TestConsoleUnloadAllGenerations`、`TestConsoleGenerationsHelpAndHints`、`TestConsoleRunNonBlocking`）+ Windows 滚轮解析 2 项（`TestWindowsWheelDeltaUsesButtonStateHighWord`、`TestWindowsButtonBitsIgnoreWheelHighWord`）；真实 Windows 控制台路径另由两份端到端脚本注入真实 `INPUT_RECORD`（点击/拖拽/双击/滚轮/键盘/剪贴板，滚轮增量按真实 `dwButtonState` 布局）验证：`tui_e2e.py`（9 节：初始/命令回显/help/模块输入/滚轮上滑 170 格并逐格下移找到指南、再下滚 200 格/Ctrl+D/拖拽/放大/quit）与 `tui_e2e2.py`（双语欢迎卡、Tab 补全、中文 help 同屏双语、滚轮上/上/下/下/上/交替往返回归、路径与坏镜像、拖选复制与 Ctrl+Insert、复制粘贴回控制台、粘贴进模块 stdin、clear 与 Ctrl+L、直接卸载当前代与全卸→欢迎卡→重载运行、quit）。

### 4.2 行模式（脚本 `ctl <script>`、管道、或非终端输入）

非终端环境（CI、管道、`ctl script.txt`）下，同一个管理控制台使用**行模式**：

- 管理输出原样打印；模块输出逐行加前缀 `[gen N] `（`[gen N] <line>`），例如 `[gen 1] module-output-line stdout`；这样管理输出与各模块输出可区分、可并行交错显示，且不需要终端。
- 模块 stdin 通过管理命令喂入：`input <gen> <text...>`（追加一行，自动加换行）、`eof <gen>`（关闭该模块 stdin，读端得到 EOF）。脚本模式下键盘不直接进入模块。
- 运行控制：`load`/`update` 加载；`start [gen]` 在模块自己的 goroutine 里启动入口并**立即返回**（模块持续运行就持续运行）；`wait [gen]` 等待其结束并打印结果；`run [gen]` = `start` + `wait`（用于一次性的模块；全屏控制台里异步打印结果、不阻塞命令行，行模式同步等待）；`list` 的 `run` 列显示 `running`/`exited=N`/`error`。
- 例（I/O 与故障隔离 demo，`research/verify/module-ctl-output-demo.txt`）：

```bash
<loader> ctl research/verify/module-ctl-output-demo.txt
```

预期关键输出（节选）：

```text
myos> load research/proto/build/mod95-meta.myx
gen 1 loaded: myos/mod95.Run
myos> load research/proto/build/mod98-meta.myx
gen 2 loaded: myos/mod98.Run
myos> start 1
started gen 1: myos/mod95.Run
[gen 1] module-output-line stdout
[gen 1] module-output-line stderr
[gen 1] 2026/... module-output-line log
gen 1 (myos/mod95.Run) finished: result=42
myos> start 2
started gen 2: myos/mod98.Run
myos> input 2 hello
input gen 2: queued 6 bytes for its stdin
myos> input 2 world from console
input gen 2: queued 19 bytes for its stdin
myos> eof 2
eof gen 2: stdin closed
[gen 2] echo:hello
[gen 2] echo:world from console
gen 2 (myos/mod98.Run) finished: result=42
myos> wait 2
wait gen 2: myos/mod98.Run() = 42
myos> load research/proto/build/mod96-meta.myx
gen 3 loaded: myos/mod96.Run
myos> run 3
[gen 3] before-exit-line
gen 3 (myos/mod96.Run) finished with error: module requested exit (code 7): ignored, host keeps running
error: gen 3 (myos/mod96.Run): module requested exit (code 7): ignored, host keeps running
myos> load research/proto/build/mod97-meta.myx
gen 4 loaded: myos/mod97.Run
myos> run 4
[gen 4] before-panic-line
gen 4 (myos/mod97.Run) finished with error: module panic: mod97 boom
error: gen 4 (myos/mod97.Run): module panic: mod97 boom
myos> quit
```

  这里：`mod95` 的三行输出只在 `[gen 1]` 下；`mod98` 读到自己 stdin 里的两行并只回显在 `[gen 2]` 下；`mod96` 的 `os.Exit(7)` 与 `mod97` 的 panic 都被当作该代自己的错误上报，宿主继续运行。
- 直接带镜像参数启动（默认模式）也是这个控制台：`<loader> research/proto/build/mod95-meta.myx research/proto/build/mod79a-meta.myx` 会加载并启动两个模块，然后从 stdin 读管理命令（管道可写 `wait 1`、`wait 2`、`quit`）；不设 `MYOS_TEST` 时不会运行测试用的 `RunTests` harness，也不打印 `meta-image-*` 标记（它们只属于 `MYOS_TEST=1` 测试模式）。
- `quit`/`exit`、stdin EOF 是宿主退出的时机。

### 4.3 模块运行语义与故障隔离

- 没有宿主“模块模式”：`start`/`run` 只是在该模块自己的 goroutine 里调用其入口。入口返回 → 该次运行结束；入口阻塞（读 stdin、等 channel、循环）→ 模块继续运行；宿主不干预、不改写其行为。
- 模块 goroutine 由运行时打上模块标记（`runtime.MyOSSetModule`/`MyOSCurrentModule`，`runtime/runtime2.go` 的 `g.myosModule`；模块新建 goroutine 在 `newproc1` 继承）；宿主 `os` 钩子（`os/file_posix.go` 的 `read`/`write` 调用 `os.MyOSStdioHook`）把带标记 goroutine 对 `os.Stdin/os.Stdout/os.Stderr` 的读写路由到该模块自己的虚拟终端（`cmd/myoscore/vt.go` 的 `moduleVT`）。
- 非标准文件句柄（模块自己 `os.Open` 的文件、网络连接等）不受钩子影响，正常走系统调用。
- 模块 `os.Exit(code)`（含 `log.Fatal`）：`os.MyOSExitHook`（宿主入口安装）panic `myoscore.ModuleExitPanic{Code}`，由 `Manager.invoke` 恢复为该模块的错误，宿主不退出；`os.Exit` 之后的语句不会执行。
- 模块 panic：`Manager.invoke` 恢复并报告 `module panic: <值>`，宿主继续运行。
- 运行中的模块不可物理卸载：`unload` 在模块 goroutine 仍存活时会因 `MyOSModuleInUse` 扫描到模块 PC 而拒绝（`error: unload refused: module still has references ...`）；先让模块结束（`eof`/它自己返回）再 `retire`+`unload`。
- 测试模式（`MYOS_TEST`、`MYOS_BENCH`、`MYOS_IMAGES`、`MYOS_DYNAMIC_LOAD`、`MYOS_UNLOAD_*`、`MYOS_ROUTE_TEST`、`MYOS_BAD_SIG` 等）仍运行原 `.myx` 语料 harness（`RunTests`），位于 `cmd/myoscore/harness.go`，与正常控制台路径互不影响。

---

## 5. CLI 命令参考

### 5.1 调用方式

```text
<loader> <image.myx> [image.myx ...]     # 加载并启动这些模块（各自代际与虚拟终端），再进入管理控制台
<loader> ctl <script>                    # 行模式：执行脚本文件中的管理命令，跑完退出
<loader> ctl -                           # 从 stdin 读管理命令（终端上为全屏控制台，否则行模式）
<loader> ctl                             # 同上
```

- 控制台形态：stdin 与 stdout 都是终端且没有脚本参数时用**全屏控制台**（4.1 节）；否则用**行模式**（4.2 节：管理输出原样、模块输出 `[gen N] ` 前缀）；
- 脚本模式下每条命令执行前回显 `myos> <命令>`；终端交互模式下由全屏控制台绘制 `myos> ` 提示符与命令输入行；
- 单条命令失败只打印 `error: ...`，脚本继续执行（适合演示失败路径，如 Busy 退役、卸载拒绝）；
- 所有命令在**同一进程**内共享代际、引用、路由、各模块虚拟终端状态；
- `quit`/`exit`（或脚本/管道 EOF、全屏控制台 Ctrl+D 空行）结束控制台，宿主退出；Ctrl+C 按原生 Go 语义终止进程；
- 三端调用方式相同，只需把 `<loader>` 换成 `research/verify/bin/myosmetalinux`、`research\verify\bin\myosmeta.exe` 或 `research/verify/bin/myosmetadarwin`。

### 5.2 命令全集

| 命令 | 参数 | 作用 | 成功输出 / 失败语义 |
|---|---|---|---|
| `load` | `<image.myx>` | 映射镜像并注册为一代（Ready，不运行） | `gen <id> loaded: <entry>` |
| `update` | `<image.myx>` | 加载新代并切换默认路由（不自动运行） | `gen <id> loaded and switched: <entry>` |
| `activate` / `switch` | `<id>` | 切换默认路由到指定代；旧 current 若不再被路由使用则变 Draining | `default route -> gen <id>` |
| `rollback` | — | 默认路由回滚到上一代 | `default route rolled back -> gen <id>` |
| `start` | `[id]` | 在该代自己的 goroutine 里启动入口并立即返回；模块持续运行就继续运行 | `started gen <id>: <entry>`；运行结束时有 `gen <id> (<entry>) finished: result=<n>` 或 `... finished with error: ...`；已卸载/已在运行报错 |
| `run` | `[id]` | = `start` + `wait`（一次性模块用）；全屏控制台里立即返回并在结束时打印结果（不阻塞命令行），行模式同步等待 | 控制台：`run gen <id>: started ... (running in background ...)`，结束后 `run gen <id>: <entry>() = <n>`；模块 panic/`os.Exit` 报 `error: gen <id> (<entry>): ...` |
| `wait` | `[id]` | 等待已启动的该代运行结束；全屏控制台里若仍在运行只给提示（不阻塞），结束后打印结果 | `wait gen <id>: <entry>() = <n>`；运行中：`gen <id> (<entry>) is still running; focus its pane and press Ctrl+D (EOF) or run 'eof <id>' ...`；未启动 `error: generation <id> has not been started` |
| `input` | `<id> <text...>` | 给该代 stdin 喂一行（追加换行） | `input gen <id>: queued <n> bytes for its stdin` |
| `eof` | `<id>` | 关闭该代 stdin（读端得到 EOF） | `eof gen <id>: stdin closed` |
| `acquire` | `[id]` | 增加当前（或指定）代调用者引用 | `acquire gen <id>: refs=<n>` |
| `release` | `[id]` | 减少引用 | `release gen <id>: refs=<n>` |
| `drain` | `<id>` | 等待该代引用归零（Draining/Retired 有引用在途时用；Ready/Active 且 refs=0 时直接 retire/unload 即可） | `drained gen <id>: refs=0` |
| `retire` | `<id>` | 退役（Ready/Draining/当前默认路由都可；要求 refs=0、未被命名路由使用）；退役当前默认路由会清空默认路由 | `retired gen <id>`（当前路由被清空时另起一行 `default route cleared: no current generation ...`）；有引用 `error: generation busy`；有命名路由 `error: retire gen N: named route "x" still points at it ...` |
| `hold` | `<id>` | 宿主侧登记一个指向该代入口的隐藏 `uintptr` 引用 | `hold gen <id>: host-side uintptr reference registered` |
| `drop` | `<id>` | 移除 `hold` 登记 | `drop gen <id>: host-side reference removed` |
| `unload` | `<id>` | 物理卸载（**自动先 retire**，不需要先 switch/retire；要求无运行中模块 goroutine、无引用、无路由/hold；当前/唯一/全部 generation 都可卸载，面板与标签随之移除） | `unload gen <id>: ok (mapping released)`（必要时先打印 `retired gen <id> (before unload)`，若它是当前默认路由再打印 `default route cleared: ...`）；拒绝时 `error: unload refused: ...` 并提示下一步（`eof`/`drop`/`release`/移动路由/同族先卸新代） |
| `list` | — | 列出代际：id、entry、state、refs、run（`running`/`exited=N`/`error`/`-`）、flags（current/route/held/unmapped） | 表格 |
| `status` | — | 输出 current、previous、命名路由、held 代 | 多行 |
| `route list` | — | 列出命名路由 | `route <name> -> gen <id>` |
| `route set` / `route switch` | `<name> <id>` | 绑定/切换命名路由 | `route <name> -> gen <id>` |
| `route rollback` | `<name>` | 命名路由回滚到上一目标 | `route <name> rolled back -> gen <id>` |
| `route acquire` | `<name>` | 通过路由获取引用（refs+1） | `acquire route <name>: gen <id> refs=<n>` |
| `route release` | `<name>` | 释放路由引用 | `release route <name>: gen <id> refs=<n>` |
| `route run` | `<name>` | 启动并等待路由目标代入口 | `run route <name> -> gen <id>: <entry>() = <n>` |
| `call` | `<id> <symbol> [a] [b]` | 调用模块任意符号（如 `myos/mod85.Type`），同步等待 | `call gen <id> <symbol>(<a>,<b>) = <n>` |
| `focus` | `<gen>` 或 `console` | 全屏控制台：切换键盘焦点（行模式报错 `focus requires the full-screen console`） | `focus -> gen <id>` / `focus -> console` |
| `echo` | `<text>` | 原样输出文本 | `<text>` |
| `sleep` | `<ms>` | 休眠毫秒 | — |
| `quit` / `exit` | — | 结束命令会话（宿主退出） | — |
| `help` | `[command|topic]` | 完整使用指南：总览（布局/鼠标/键盘/行模式/命令索引）或单命令详细页（usage/说明/example）或专题页（keys/mouse/layout/io/modules/routes/refs/unload/faults） | 多行帮助文本（TUI 内自动换行） |


### 5.3 代际状态机

```text
Ready ──activate/update/route set──► Active ──switch/rollback/route 切换──► Draining
   │                                    │                                       │
   └─────────────── retire ─────────────┴───────────── retire ─────────────────┤
                                                                                ▼
                                          Retired ──unload（无引用/无运行中）──► Unmapped
```

- `Active` 是默认路由当前目标；被命名路由引用的代即使不是 current 也保持 `Active`；
- `Ready`、`Draining` 与当前默认路由（`Active` 且无路由引用）都可直接 `retire`：**退役当前默认路由会清空默认路由**（`current=0`，`run`/`start` 不带 id 报 `no current generation`，`switch` 前需先 `load`/`activate` 一个代）；不再强制"必须先 switch 走再 retire"；
- `retire` 只被三件事阻止：`refs>0`（`error: generation busy`）、命名路由仍指向它、已 Retired；`unload` **自动先 retire**，所以通常不需要单独敲 `retire`；
- `unload` 成功后该代的描述符与面板/标签被移除（`list` 中显示 `unmapped`，`focus`/`switch` 会说明它已卸载/退役）；`run`/`call` 该代报 `generation <id> is unmapped`；**所有 generation 都可以卸载**，全卸完后控制台回到欢迎卡（0 modules），再 `load` 即得到新的 generation（id 继续递增）。

---

## 6. Demo 15 步逐条说明

| 步骤 | 命令 | 目的 | 预期 |
|---|---|---|---|
| 1 | `load mod79a`；`list` | 加载 gen1（`Run()=1`） | gen1 `Ready` |
| 2 | `activate 1`；`run`；`list` | 激活默认路由并运行（`run` = `start` + `wait`） | `gen 1 (myos/mod79.Run) finished: result=1`；`run gen 1 ... = 1`；gen1 `Active current` |
| 3 | `update mod79b`；`run`；`list` | 热更新到 gen2（`Run()=2`） | gen2 `Active current`；gen1 `Draining`；`run = 2` |
| 4 | `rollback`；`run` | 默认路由回滚 | `run gen 1 ... = 1` |
| 5 | `switch 2`；`run`；`list` | 再切到 gen2 | `run gen 2 ... = 2` |
| 6 | `acquire 1`；`retire 1` | 有引用时退役应被拒 | `acquire ... refs=1`；`error: generation busy` |
| 7 | `release 1`；`drain 1`；`retire 1`；`list` | 释放、排空、退役 | `retired gen 1` |
| 8 | `hold 1`；`unload 1` | 宿主侧隐藏 `uintptr` 引用使物理卸载被拒 | `error: unload refused: module still has references ...` |
| 9 | `drop 1`；`run 1` | 移除隐藏引用；被拒后映射保留、仍可调用 | `run gen 1 ... = 1` |
| 10 | `load mod79b`（gen3）；`switch 3`；`drain 2`；`retire 2`；`unload 2` | 对干净代完成物理卸载 | `unload gen 2: ok (mapping released)`；gen2 `unmapped` |
| 11 | `load mod79a`（gen4）；`route set api 3`；`route set admin 4`；`route list`；`route run api/admin` | 命名路由绑定与运行 | `api -> gen 3`（`=2`），`admin -> gen 4`（`=1`） |
| 12 | `route switch api 4`；`route run api`；`route rollback api`；`route run api` | 路由切换与回滚 | `api -> gen 4`（`=1`），回滚后 `api -> gen 3`（`=2`） |
| 13 | `route acquire api`；`route release api`；`status` | 路由引用计数与状态 | `refs=1` → `refs=0`；`current=3 previous=2` |
| 14 | `load mod85a`（gen5）；`load mod85b`（gen6）；`call 5/6 myos/mod85.Type`、`Itab` | 跨代类型/itab 身份 | 两代 `Type` 地址相同；两代 `Itab` 地址相同 |
| 15 | `list`；`status` | 最终状态 | gen1/gen2 `Retired`（gen2 `unmapped`），gen3/gen4 `Active`（带 route 标记），gen5/gen6 `Ready` |

> 第 8 步的拒绝是**预期行为**：`hold` 让宿主堆里保留一个指向 gen1 入口的 `uintptr`，运行时无法证明无引用，因此安全退役、保留映射。第 10 步选择**另一代干净模块 gen2** 演示成功卸载，是因为被拒绝卸载的句柄在准备阶段已被清理，同一句柄不支持重复 `unload`。

---

## 7. 写自己的管理脚本

脚本就是一行一条命令的文本。示例（`my-script.txt`）：

```text
# 加载两代，切到新代，路由绑定，引用保护，排空退役，物理卸载
load research/proto/build/mod79a-meta.myx
activate 1
run
update research/proto/build/mod79b-meta.myx
run
route set api 2
route run api
acquire 1
retire 1          # 预期 generation busy（gen1 仍有引用）
release 1
drain 1
retire 1
unload 1          # 预期 ok（若省略 retire 直接 unload 也可：会自动先 retire）
route switch api 2
status
```

运行：

```bat
research\verify\bin\myosmeta.exe ctl my-script.txt
```

异步与输入（给持续运行的模块喂 stdin，再关闭并等待）：

```text
load research/proto/build/mod98-meta.myx
start 1
input 1 hello
input 1 world
eof 1
wait 1
```

建议：

- 先 `list` 确认代际 id，再对 id 操作；
- `retire` 前确保：`refs=0`、未被命名路由使用（Ready/Draining/当前默认路由都可直接 retire；退役当前默认路由会清空默认路由）；
- `unload` 会自动先 retire，所以不需要先 switch/retire；只需确保没有 `hold`、没有后台 goroutine/堆引用（运行中的模块先 `eof`/`Ctrl+D` 或 `wait`）；无关模块可各自卸载，同族（如 mod79a→mod79b）从新到旧；全部卸载后回到欢迎卡；
- 需要演示失败路径时直接写命令即可，脚本会在 `error:` 后继续。

---

## 8. 结果解读与边界

- **物理卸载是受限能力**：被拒绝时模块仍映射、运行时注册恢复、可继续 `run`/`call`（安全退役）；loader 句柄在拒绝后**已恢复**（`lm` 字段恢复、`syms`/`offsets` 从镜像重建），因此同一句柄可**重试 `unload`**（`drop` 后再次 `unload 1` 会成功）。
- **已修复的健壮性问题**：`unload gen 2` 误拒（两层原因均已修复：① 旧实现保守堆扫描读到复用槽 padding 旧地址 → 指针对象按 GC 位图只扫真实指针槽；② macOS 低地址映射与 noscan 数据缓冲（字符串/`[]byte`）字节字重合 → 堆扫描跳过 noscan 堆对象，见报告 1.174；`hold` 用指针槽；`module-ctl-demo` 本地 5/5 通过，CI 对 demo 重复 5 次）；`typed-unload mod84` 死锁（`internal/poll.(*FD).readWriteLock` 在等待写锁期间 fd 被关闭时泄漏读锁/引用；已修复，循环 150/150 通过）；`MyOSModuleInUse` 访问已回收 `moduledata` 崩溃（pin + 扫描期间保留 loader 引用 + 拒绝后恢复）。
- **跨代类型/itab**：类型身份按 `typesEqual`（包路径、类型名、结构）判定，与原生 Go/plugin `typelinksinit` 一致；首个加载代的描述符与 itab 为规范对象，后代同名同结构类型共享；方法表指向首代。修改类型名或结构得到不同类型。
- **Windows 本地普通文件 pending 取消**：`CancelIoEx` 无法在 pending 期取消本地 NTFS 读（文档已记录）；确定性取消由命名管道 IOCP 测试覆盖，普通文件 close/error/短读由 mod84/mod87 覆盖。
- **G7 比例**：`native ns/op ÷ module ns/op`（module/native 吞吐比），7 轮交替、每轮比值取中位数；计算类目标 0.97、I/O 类 0.90。
- **macOS 宿主（G8）**：`research/verify/bin/myosmetadarwin`（darwin/amd64）已在真实 macOS CI（`macos-15-intel`）验证：60 个crossos镜像 `meta-image-darwin-ok`、dynamic-load、unload-refuse、typed-unload ×5、target mismatch、负向 manifest/ABI、hot-update + route table、cross-gen-type-itab、`module-ctl-demo`（5 次）、`module-output-and-faults`、`default-mode-console`；无 io_uring，文件 I/O 走 darwin 原生系统调用；`windows/amd64`/`linux/amd64` targeted 镜像在 macOS 上按设计 `target mismatch`。
- **G9 已完成**：fork 升级到 Go 1.27.5；宿主/镜像/三端 CI 均基于 1.27.5；`moduledata` 连续类型布局（record 11）与运行时缓存清理已适配，详见 README 与验证报告。

---

## 9. 常见问题

| 现象 | 原因 / 处理 |
|---|---|
| manifest 未更新 / loader 报 build ID 或 ABI digest 不匹配 | `-myosmanifest` 是链接副作用；Go build cache 命中时链接器未运行。用新的/绝对路径的 manifest 路径重链，或先删除旧 manifest；确保 `<exe>.myosmanifest` 与 exe 同名 |
| `-myosout` 没有生成 `.myx` | 同上，build cache 命中导致链接器未运行；使用新的 `-myosout`/`-o` 路径，或 `go clean -cache` 后重试 |
| `function size too small: myos/modXX...` | metadata exe 与模块对象 GOOS 不一致；crossos 镜像请用 `GOOS=myos` + 模块链接模式构建（`rebuild-crossos-images.py`），历史 `GOOS=linux` 别名构建已废弃 |
| `ABI signature mismatch for ...` / `missing ABI signature` | 宿主 manifest 与镜像的 import 类型签名不一致；用同一套 fork 工具链重建宿主与镜像。负向测试可用 `MYOS_BAD_SIG=runtime.makeslice` 观察拒绝 |
| `target mismatch: ...` | 镜像 target 与宿主 OS 不匹配；`crossos`（旧称 portable）可在 Linux/Windows/macOS amd64 加载，OS-targeted 镜像只能在对应 OS 加载（macOS 上 `windows/amd64`、`linux/amd64` 均被拒绝） |
| `run gen N` 报 `generation N is unmapped` | 该代已成功物理卸载，不能再次调用 |
| `unload` 报 `module goroutine is running` | 模块还在跑（例如读 stdin 的 mod98）：先 `eof N`（或点它的面板按 `Ctrl+D`）让它结束，再 `unload N` |
| `unload` 报 `refs=N: release ...` | 还有 `acquire`/`route acquire` 引用未 `release` |
| `unload`/`retire` 报 `named route "x" still points at it` | 先 `route set x <其他代号>` 把命名路由移走 |
| `unload` 报 `module still has references`（非 held/refs/运行中） | 同模块热更新家族里更新的代仍引用它的 canonical 类型：先卸载更新的代（从新到旧）；无关模块之间不会互相阻塞 |
| `retire` 报 `generation busy` | 还有 `acquire`/`route acquire` 引用未 `release` |
| `run`/`start` 报 `no current generation` | 当前默认路由为空（例如刚把当前/唯一 generation 卸载，或退役了当前默认路由）：`load <image>` 一个新代，或 `activate <id>` 指定已加载的映射代 |
| `switch` 报 `generation not found ... only gen N is loaded` | 只加载了一个 generation：先 `load` 另一个镜像（如 `load mod95`）再 `switch 2`；或 `quit` 退出宿主（进程退出自然释放映射） |
| `switch` 报 `generation N is unmapped/retired ...` | 该代已卸载/退役，不能成为 current：`load` 新镜像，或 `switch` 到仍映射的代号 |
| 想定位卸载拒绝原因 | 设置 `MYOS_UNLOAD_DEBUG=1` 再运行；会打印堆扫描命中的对象、地址、目标范围或 moduledata 链 |
| 在非仓库根目录运行 `ctl` | `load`/`update` 现在接受绝对路径、相对当前目录、相对仓库根，以及裸镜像名（`load mod98`）——从任意目录（如 `research\verify\bin`）都能加载；Tab 可补全镜像名与路径；找不到只报 `error: cannot load ...`，不会崩溃宿主 |
| demo 一闪而过、程序马上退出 | `ctl <脚本>` 是行模式批处理：脚本跑完（或 `quit`/EOF）宿主就退出。要在终端里持续管理并同时看模块运行，直接运行 `<loader> <image.myx>`（或 `<loader> ctl`）进入全屏控制台；管道/脚本下则用 `start` 让模块持续运行、再用 `wait`/`list` 观察；详见第 4.1/4.2 节 |
| 模块读 stdin 没反应 / 一直等 | 行模式下模块 stdin 只能由 `input <gen> <text...>` 喂入、`eof <gen>` 关闭；全屏控制台里用 `Ctrl+]`/`focus <gen>` 把焦点切到该模块面板后直接按键（`Ctrl+D` 关闭其 stdin） |
| 交互模式下按键跑进了某个模块 | 当前焦点在模块面板（顶部状态行 `focus: gen N`）；按 `Ctrl+]` 切回 `console`，或输入 `focus console` |
| macOS 上 `meta-image-ok` 没出现 | darwin 宿主的成功标记是 `meta-image-darwin-ok`；`MYOS_TEST=1` 下 Linux 为 `meta-image-linux-ok`、Windows 为 `meta-image-ok` |
| macOS 上文件 I/O 没有 `io-uring submits=...` | macOS 无 io_uring；darwin 宿主 `MyOSUringStats` 返回 false，文件 I/O 走原生系统调用；`mod75`/`mod78`/`mod80` 在 macOS 只检查 `module-file-io-ok` 等功能标记 |
| macOS 上 `check-image-hashes.sh` 报 `sha256sum: command not found` | macOS 无 `sha256sum`；脚本已回退到 `shasum -a 256 -c` |

---

## 10. 相关文档

- [README.md](<README.md>)（中英双语入口）
- [MyOS原始要求.md](<MyOS原始要求.md>)（唯一验收基线）
- [MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>)
- [MyOS原生模块原型验证报告.md](<MyOS原生模块原型验证报告.md>)
- [MyOS宿主加载实现日志与跨OS移植指南.md](<MyOS宿主加载实现日志与跨OS移植指南.md>)
- [MyOS模块语料清单.md](<MyOS模块语料清单.md>)（60+ 镜像与逐项验证点）
