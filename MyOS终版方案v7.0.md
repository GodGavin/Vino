# MyOS 最终方案 v7.0（终版 · 可交付开发）

**面向 Go 1.26.0 的跨宿主模块化运行时：编译一次的业务模块、宿中原生的运行时、WASI 风格的虚拟内核**
> **v7.0 终版状态**：§18 的 24 项决策与 T1/T2 两项取舍**已全部确认**；§19 的 12 项自审修订已并入正文；唯一的技术验证项 F11（`.dynsym` 符号名格式）已按其两种可能结果**各自给定判定规则**（§19.5），不再是待定项。

> **本文是唯一权威文档**。此前所有版本（`myos最终方案v2/3/3.1/3.2/4/4.1/5/5.1/5.2/5.3`、`myos方案.md`）均为本文的草稿或被取代版本，不再具有效力。
> **基线**：`go1.26.0`（`git clone --branch go1.26.0` 获取源码，`VERSION` 应为 `go1.26.0`；bootstrap 用官方 Windows 安装包的 Go 1.24.6+）。
> **所有关于 Go 运行时行为的断言均标注 `文件:行`**，且全部来自本地源码树与反汇编实测（§1）。
> **本文不含任何"待定项"**：§18 的决策全部已确认，§19 的修订已并入正文，§19.5 对唯一的技术验证项给出了两种结果各自的规则，§20 给出换机开工的完整交接清单。

---

## 0. 文档说明

### 0.1 阅读路径

| 角色 | 必读 |
|---|---|
| 决策者 | §2（审计）、§3（目标原则）、§4（架构）、§16（决策记录）、§18（确认清单） |
| 工具链开发 | §5.1–§5.2、§6、§7、§16 |
| 宿主侧开发 | §5.3、§7、§8.4–§8.7、§9、§10、§11 |
| 业务/框架开发 | §5.4、§8.3、§10.4–§10.8 |
| 测试/质量 | §12、§13 |
| 运维 | §11、§5.6 |

### 0.2 术语（全文一致）

| 术语 | 含义 |
|---|---|
| **宿主（host）** | 运行进程所在的真实操作系统（本文仅 `linux/amd64`、`windows/amd64`，架构可扩 `arm64`） |
| **宿主世界** | 宿主的 Go 运行时 + 宿主原生标准库 + SDK，用于运行宿主程序本身 |
| **我的世界** | `GOOS=myos` 编译的代码：`std.myx` 与业务模块 |
| **app / hostloader** | 用户用 `go-myos` 以宿主 GOOS 编译出的主程序（含 `func main()`），是进程本体、唯一运行时持有者 |
| **std.myx** | myos 标准库模块，全局唯一一份，bootstrap 加载 |
| **模块（.myx）** | 用户用 `GOOS=myos -buildmode=myosmodule` 编译出的可加载程序（含 `func main()`） |
| **PAL** | Platform Abstraction Layer：`std.myx` 依赖的宿主接口（WASI 风格抽象，非 syscall 仿真） |
| **VKL** | Virtual Kernel Layer：虚拟内核层，把 `std.myx` 的文件 I/O 转为真异步（io_uring/IoRing/IOCP） |
| **reaper** | VKL 的完成事件收割协程（名字取 Unix `reap` 语义） |
| **代际封存** | 模块不可卸载，只做 CURRENT/PREV/RETIRED 三态管理 |

### 0.3 与最初需求的对齐（逐条自检）

| 最初要求 | 本文的落点 |
|---|---|
| 编译一次、跨 OS 运行（不跨 CPU） | 业务模块与 `std.myx` 各编一次，Linux/Windows 共用同一文件（§5.4、§6） |
| 像 JVM 一样（编译一次到处跑），但要完整 Go 功能 | 不做字节码；用"GOS=myos 模块 + 宿主原生运行时"达到同等效果（§2 E5） |
| 热更新 | 程序粒度热更 + OTP 式代际/监督/回滚（§10） |
| 用户代码零修改、就是原生 Go | 入口就是 `func main()`，零约定（§8.3、§0.4） |
| 可以引用库 | 第三方库随模块自包含编译（§5.4） |
| 全异步用户内核（文件 I/O 真异步） | VKL（§8），透明拦截、用户无感 |
| 抢占式调度 | 完全复用宿主 Go 运行时，附 6 项新风险设计（§9） |
| 宿主与模块分开分时编译、互不依赖 | 三条构建线依赖矩阵（§4.2）；模块只依赖 `std.myexport` |
| 尽可能少自行实现、最大复用、易跟版 | 上游文件改动仅 ~260 行；新增自有代码基于 wasip1 模板（§3.3、§5.2） |

### 0.4 一条必须先讲清的设计事实

**"用户写的代码就是原生 Go"的唯一代价**：用户程序要跑起来，必须有一个宿主进程持有 Go 运行时。因此**用户的 `main.go` 有两处形态**，二者都是原生 Go、都不改一行代码：

| 形态 | 编译方式 | 说明 |
|---|---|---|
| **形态 1（推荐给单机/嵌入式）** | `GOOS=myos -buildmode=myosmodule` → `app.myx`，由平台提供的 `hostloader` 加载运行 | 用户只写 `func main()`，宿主二进制用平台预编译的 |
| **形态 2（推荐给需要自定宿主）** | `GOOS=<宿主> go build` → 自带 `main.go` 的 app | 用户在 `main.go` 里 `import "myos.dev/loader"` 决定加载哪些模块 |

两种形态**代码可以完全相同**（都是 `package main` + `func main()`），差别只在"谁提供运行时"。这就是"不能用 cgo、又要完整 Go 功能"这一约束下的最优解，也是全文档 §5 三条构建线的由来。

---

## 1. 实证基线（本方案全部判断的可复现依据）

### 1.1 测量方法

```bash
# 源码（git clone，含完整历史，便于后续 rebase）
git clone --branch go1.26.0 --depth 1 https://go.googlesource.com/go go-myos
cat go-myos/VERSION                             # go1.26.0
# 工具链：直接用已安装的 Go 1.26.0（官方 Windows 安装包），无需额外下载

# syscall 指令点计数
GOOS=linux   GOARCH=amd64 go build -o hello_linux .
GOOS=windows GOARCH=amd64 go build -o hello_win.exe
go tool objdump hello_linux   | grep -c SYSCALL      # → 39
go tool objdump hello_win.exe | grep -c SYSCALL      # → 0

# 符号表面积
go tool nm hello_linux | wc -l                       # 2,688 个符号（含 .symtab）
```

### 1.2 结论 A：`linux/amd64` Go 二进制的 `SYSCALL` 点是**闭集，共 39 个**

`hello world`（2,401,046 B）与 `net + net/http + os` 服务端（8,367,658 B）的反汇编结果**完全相同**（39 个 `0F 05`），逐函数归属：

| # | 函数 | 数 | 对应 Linux syscall |
|---|---|---|---|
| 1 | `runtime.raise` | 3 | `tgkill`/`gettid` 变体 |
| 2 | `runtime.clone` | 3 | `clone3`/`clone` 双路径 |
| 3 | `time.now` | 2 | `clock_gettime`（vDSO 缺失 fallback） |
| 4 | `runtime.raiseproc` | 2 | `getpid` + `tgkill` |
| 5–33 | `tgkill`、`rt_sigaction`、`sigreturn__sigaction`、`rtsigprocmask`、`sigaltstack`、`timer_create/settime/delete`、`sysMmap`、`sysMunmap`、`madvise`、`mincore`、`settls`、`sched_getaffinity`、`futex`、`nanotime1`、`usleep`、`osyield`、`gettid`、`getpid`、`exitThread`、`exit`、`write1`、`read`、`open`、`closefd`、`syscall.rawVforkSyscall`、`syscall.rawSyscallNoError`、`internal/runtime/syscall/linux.Syscall6` | 各 1 | 见名 |

> 归属方法：`go tool objdump` 按 `TEXT` 边界聚合 `SYSCALL` 行；`syscall/asm_linux_amd64.s` 内的 `gettimeofday` vDSO-fallback 与 `rawVforkSyscall`/`rawSyscallNoError` 同文件，已并入统计。
> **在本文架构中，这 39 个点全部属于宿主 app 的 Go 运行时**（宿主原生，合法使用宿主 syscall），**不属于模块**。C1 约束只针对 `.myx`。

### 1.3 结论 B：`windows/amd64` Go 二进制的 `SYSCALL` 数为 **0**

Windows 版 Go 全部通过 DLL 导入交互：`//go:cgo_import_dynamic runtime._SuspendThread SuspendThread%1 "kernel32.dll"`（`runtime/os_windows.go:41-58`，符号表见 `:98-115`）。

### 1.4 结论 C：宿主 Go 二进制有 `.symtab`、**没有** `.dynsym`

用 `debug/elf` 解析本次构建的 `hello_linux`：

```
type=ET_EXEC machine=EM_X86_64
SHT_SYMTAB  size=64,536   （2,688 个符号）
runtime.newobject  0x41d860
runtime.mallocgc   0x477e80
runtime.gopark     0x4793e0
DynamicSymbols() → "no symbol section"
```

**推论（决定性）**：上游 `plugin` 必须依赖 cgo，因为只有 `dlopen`/`-rdynamic`/外部链接才会产生 `.dynsym`（`plugin/plugin_dlopen.go:5` 的构建标签为 `(linux && cgo) || (darwin && cgo) || (freebsd && cgo)`；`cmd/link/internal/ld/lib.go:1777` 的 `-rdynamic` 仅在外部链接路径；`go.go:236/251` 的 `dynexp` 只由 `cgo_export_*` 驱动）。**所以我们的纯 Go 加载器必须自己解析宿主自身的 `.symtab`。**

### 1.5 结论 D：Go 运行时自带"模块注册"入口，且只缺"映射+解析"两段

| 事实 | 证据 |
|---|---|
| 模块注册入口已 linkname 公开 | `runtime/plugin.go:12` `//go:linkname plugin_lastmoduleinit plugin.lastmoduleinit` |
| 它完成：取最后 moduledata → `pluginpath` 查重 → 区段重叠检查 → `pkghashes` 版本校验 → 建 `typemap` → 注册 itab → `modulesinit()` → 返回 `inittasks` | `plugin_lastmoduleinit` 实现体（`runtime/plugin.go:13-60`） |
| `plugin.Open` 的全部步骤 | `plugin/plugin_dlopen.go:77-124`：`dlopen` → `lastmoduleinit()` → **`doInit(initTasks)`** → 逐符号 `dlsym` 回填 |
| `pluginpath` 由 linker 写入 `moduledata` | `cmd/link/internal/ld/main.go:70`（`-pluginpath` flag）、`symtab.go:722`（`go:linkpath.thispluginpath`） |
| `addmoduledata` 的 `.init_array` 入口仅在动态链接构建生成 | `cmd/link/internal/ld/ld.go:214-260` `PrepareAddmoduledata`（`if !ctxt.DynlinkingGo() { return nil,0 }`，`:220`） |
| 未提供包的符号被标为动态导入 | `cmd/link/internal/ld/data.go:229-233`（`rst == Sxxx\|SXREF && target.IsPlugin() → SDYNIMPORT`） |

→ **我们只需要自己实现"ELF 映射 + 重定位 + 符号解析"，其余全部复用 Go 运行时。**

### 1.6 结论 E：`moduledata` 只增不删（模块不可卸载的物理原因）

```asm
TEXT runtime·addmoduledata(SB),NOSPLIT,$0-0
    PUSHQ R15
    MOVQ  runtime·lastmoduledatap(SB), AX
    MOVQ  DI, moduledata_next(AX)
    MOVQ  DI, runtime·lastmoduledatap(SB)
    POPQ  R15
    RET
```
（`runtime/asm_amd64.s:1777-1785`；全树不存在 `delmoduledata`。）此外 `moduledata.typelinks/itablinks/pclntable/ftab/gcdata/gcbss` 均指向模块内存，`runtime/iface.go` 的 `itabTable` 无删除路径，堆上由模块类型定义的对象持有指向模块 `.rodata` 的 `*_type`。

### 1.7 结论 F：GOOS 在**编译期**固化的四处硬约束（与 v1 的"三硬伤"对应）

| 固化项 | 证据 | 后果 |
|---|---|---|
| TLS 段前缀 FS/GS | `cmd/internal/obj/x86/asm6.go:2495-2610` `prefixof()`：`REG_TLS` 按 `HeadType` 返回 `0x64`(FS, linux/BSD) 或 `0x65`(GS, darwin)，`default → log.Fatalf` | 一个二进制只能一种前缀 |
| TLS 基址设置 | `runtime/sys_linux_amd64.s:649` `settls` 执行 `arch_prctl(ARCH_SET_FS)`；`asm_amd64.s:283` 调用；`asm_amd64.s:264-266` 在 windows 下改调 `wintls` | `arch_prctl` 在 Windows 不存在 |
| 堆 arena 参数 | `runtime/malloc.go:213`（`heapAddrBits`）、`:252`（`heapArenaBytes`）、`:259`（非 Windows 64MB / Windows 4MB）、`arenaL1Bits=6*(_64bit*goos.IsWindows)`、`:314`（`arenaBaseOffset`） | 一个二进制只能一套 arena 粒度 |
| 启动 auxv/vDSO | `runtime/os_linux.go:236-320` `sysargs`（`_AT_RANDOM`/`_AT_PAGESZ`/`_AT_SECURE`，兜底 `/proc/self/auxv`、再兜底 `mincore`）；`runtime/vdso_linux.go:23`（`_AT_SYSINFO_EHDR=33`） | Windows 无 auxv/vDSO |

**→ 这是"为什么运行时不能跨宿主、必须由宿主原生提供"的物理证明。**

### 1.8 结论 G：生态构建标签的暴露面

| 包 | GOOS 后缀文件 / 总 `.go` |
|---|---|
| `runtime` | 213 / 579 |
| `syscall` | 255 / 298 |
| `internal/poll` | 32 / 54 |
| `os` | 95 / 160 |
| `net` | 108 / 229 |
| `internal/syscall/unix` | 62 / 86 |
| `os/exec` | 12 / 25 |
| `os/signal` | 6 / 11 |
| `os/user` | 11 / 21 |

`syscall` 的 `linux/amd64` 实现体量：`syscall_linux.go` 1,317 + `zsyscall_linux_amd64.go` 1,642 + `ztypes_linux_amd64.go` 717 + `zerrors_linux_amd64.go` 1,523 + `zsysnum_linux_amd64.go` 310 + `syscall_unix.go` 532 + `asm_linux_amd64.s` 72 = **6,113 行**。

`go/build` 的 GOOS 别名**只有三对**：

```go
// go/build/build.go:1955-1966  matchTag
if ctxt.GOOS == "android" && name == "linux"   { return true }
if ctxt.GOOS == "illumos" && name == "solaris" { return true }
if ctxt.GOOS == "ios"     && name == "darwin"  { return true }
```
`goodOSArchFile`（`build.go:1993-2010`）文档与实现确认：除这三对，`name_$GOOS.go` 只匹配当前 GOOS。

### 1.9 结论 H：类型布局随 GOOS 变化，且集中在少数类型

| 类型 | Linux | Windows |
|---|---|---|
| `internal/poll.FD`（`fd_unix.go:19` vs `fd_windows.go:337`） | `Sysfd int` + `SysFile` + `csema` + `isBlocking` | `Sysfd syscall.Handle` + `offset int64` + `lastbits []byte` … |
| `os.file`（`file_unix.go:59` vs `file_windows.go:27`） | 不同 | 不同 |
| `syscall.Stat_t` 等 | 不同 | 不同 |
| `os.File`（`os/types.go`） | `struct{ *file }` → **布局稳定** | 同 |

→ 这是本文采用"`std.myx` 与模块都按 `GOOS=myos` 编译"的决定性理由（布局天然一致）。

### 1.10 结论 I：原生文件 I/O 在 Linux 上是**同步阻塞**

`internal/poll/fd_unix.go:176` 的 `Pread` 直接 `syscall.Pread`；`Read`（`:141`）同样。即"go 原生在 Linux 上读文件会占住一个 OS 线程"。这正是 VKL 要替换的点（§8.1）。

---

## 2. 原方案审计：12 处设计失误与最终裁定

> 原方案（`myos方案.md`，3,622 行）的**方向是对的**（虚拟 ABI + 宿主实现 + 模块化），但存在 12 处会导致返工的设计失误。下表逐条给出：原述 → 证据 → 最终裁定。

| # | 原方案的主张 | 证据 | 最终裁定 |
|---|---|---|---|
| **E1** | "编译一次，Linux+Windows 双宿主通用**一产物（含运行时）**"（§0、§10） | §1.7 四项编译期固化（TLS 前缀 / `arch_prctl` / arena / auxv） | **推翻**。运行时**必须**由宿主原生提供；跨宿主的只有 `std.myx` 与业务模块（它们不含运行时）。→ §4.1、§4.3 |
| **E2** | `pal_dlclose` + OTP `purge`（"refcnt 归零后 munmap"） | §1.6 `addmoduledata` 只增不删；`itabTable` 无删除路径 | **推翻**。改为**代际封存**（CURRENT/PREV/RETIRED，永不 munmap + 预算 + 蓝绿重启）。→ §10.2 |
| **E3** | 模块系统基于标准库 `plugin` | `plugin/plugin_dlopen.go:5` 需 cgo 且仅 3 个 GOOS；`internal/platform/supported.go:204-212` 无 Windows | **推翻**。自研纯 Go 加载器（复用 `lastmoduleinit`/`doInit`）。→ §10.3 |
| **E4** | PAL 约 42 个原语即可覆盖 | 实测 39 个 `SYSCALL` 点里含 `syscall.rawSyscallNoError`、`internal/runtime/syscall/linux.Syscall6` 两个**任意 trap 号**出口 | **修正**。PAL 必须覆盖"标准库全部 OS 交互"，不是"42 个原语"；最终定为 **45 个 WASI 风格原语**（§7）。→ 也说明"pal_syscall6 + Linux 语义"的 15 原语方案（早期版本）被否决 |
| **E5** | Linux ELF 方案被"运行期扫码拦截误伤"否决 | §1.2 实测 39 点闭集，可离线枚举 | **部分推翻**。真正原因是 E1 的语义层（指令会真进宿主内核），不是"扫码误伤"；"静态改写"降级为可选安全网。→ §12.4 |
| **E6** | "纯 Go 生态基本无感、用户代码零修改"（绝对化） | §1.8 的 800+ GOOS 后缀文件；`syscall`/`x/sys` 依赖无处不在 | **修正**。改为**三级兼容契约 L-A/L-B/L-C** + 审计器强制分级。→ §12.1 |
| **E7** | `pal_poll_*` 用 "epoll level-trigger 子集" | `runtime/netpoll.go:17-19` 的契约是 **edge-triggered**；`pollDesc` 的 `pdReady/pdWait/G` 状态机按 one-shot 设计 | **修正**（本文中事件抽象为 `poll_oneoff`，语义一次性就绪、必须重新 arm）。→ §7.5 |
| **E8** | "全异步"含 futex/网络 | `gopark` 的底层等待就是 futex → 自举悖论 | **修正**。v1 只对文件数据面异步；futex 永不走 VKL；socket 到 V4 才并入。→ §8.9 |
| **E9** | 多 reaper 共享一个完成队列"不会惊群" | io_uring 多线程 `GETEVENTS` 竞争同一 CQ；`GetQueuedCompletionStatusEx` 允许多线程同时收割 | **修正**。**CQ 分区（sharding）**为默认，并保留"每 P 一 ring"演进。→ §8.7 |
| **E10** | Windows 上"文件就绪恒返回就绪" | 会破坏 `internal/poll` 的 deadline 语义；上游对常规文件本就返回 `ErrNoDeadline` | **修正**。常规文件不进事件系统；deadline 返回 `ErrNoDeadline`。→ §8.6 |
| **E11** | 缺失隐式必需原语（`mincore`/`madvise`/`sched_getaffinity`/`timer_*`…） | 这些都在 §1.2 的 39 点内 | **修正**。它们属于宿主运行时，PAL 不含（由 §4.3 的"运行时归宿主"一次性解决） |
| **E12** | 未决策 arena/堆基址随机化 | `runtime/malloc.go:355` `randomizeHeapBase`，Go 1.26 默认开启 | **修正**。归宿主运行时，无需决策；但**模块不得假设**任何 arena 参数（`std.myx` 与模块都按 `GOOS=myos` 编译，不接触堆布局）。→ §8.11 |

### 2.1 原方案中被**保留**的正确判断（不推翻）

| 原方案判断 | 我们的处理 |
|---|---|
| Windows 无稳定 syscall 号、Go 通过 IAT 调 DLL、劫持点是数据而非指令 | **保留**（§1.3 实测强化） |
| "PE 自带绑定表"是 Linux ELF 在"不改 Go"约束下的更优解 | **保留**为历史结论；因为允许 fork，本文走虚拟 ABI 路线（§2 E5） |
| 模块间 type identity 约束（跨版本 State 必须来自公共模块） | **保留**（§10.5） |
| `entersyscall` 是调度器记账、与"调用指令层"是两层 | **保留**（§9.7） |
| Q18–Q22、Q32–Q33 的异步内核设计 | **保留并扩散为 VKL 规范**（§8） |
| iso/val/tag 三档交互纪律 | **保留**（§10.6） |
| "hostloader 本身就是主程序，用户写的都是模块" | **保留并精确化**（§0.4 的两种形态） |
| "用户定制 hostloader = 自己的 main.go import SDK" | **保留**（形态 2，§5.3） |

---

## 3. 设计目标、原则与不可协商约束

### 3.1 可验收目标（G1–G9）

| # | 目标 | 验收方式 |
|---|---|---|
| **G1** | 一份业务模块跨 Linux+Windows 运行 | 同一 `feat.myx` 在 `app`（linux）与 `app.exe`（windows）上通过同一批用例（§14 M6） |
| **G2** | 用户在 L-A 范围内**零修改** | `myos-audit deps` 报 `L-A`，无需任何 `//go:build` 改动（§12.1） |
| **G3** | 完整 Go 运行时能力（goroutine/GC/reflect/net/timer/defer/panic-recover/抢占） | 上游 `runtime`/`sync`/`net`/`os` 测试套件通过（§13） |
| **G4** | **真异步抢占**（不是可选） | §9.6 的 P1–P8 |
| **G5** | 热更新：程序粒度、无停机、可回滚 | `POST /apply` 期间持续压测零失败；新版本 panic 自动回滚（§10.7） |
| **G6** | 文件 I/O **真异步**（透明，用户无感） | 10k 并发 1MB 读，`/sched/threads` ≤ `GOMAXPROCS+8`；`MYOS_AIO=off` 与 `=on` 输出逐字节相同（§8.12） |
| **G7** | 零指令翻译损耗 | 同机 benchstat：计算类 ≥0.97×，I/O 类 ≥0.90×（§13.7） |
| **G8** | 新宿主可加（只加 PAL 实现 + 少量适配） | mock 宿主（只实现 PAL）跑通 G1 的 smoke 子集（§14 M8） |
| **G9** | 易跟版：上游文件改动 ≤300 行，新增自有代码与上游 diff 隔离 | `myos-port-check` 4 条断言 + patch 行数门禁（§5.2、§16.3 的断言表） |

### 3.2 设计原则（P1–P6，按优先级）

| # | 原则 | 具体含义 | 本文如何体现 |
|---|---|---|---|
| **P1** | **尽可能少自行实现，尽最大可能复用原生代码** | 能用上游代码就不写；能复用一整层就不改一行；工作量放在"与 Go 版本无关"的宿主侧；**自实现只允许出现在"不可再降的三点"**（见下） | ① 标准库以 **wasip1 适配层为模板**（≈1,700 行模板改造，零改写上游语义）；② 加载器复用 `lastmoduleinit`/`doInit`；③ 抢占零实现；④ **不可再降的三点**：syscall 的 PAL 绑定、**netpoll**（§19.1.F2）、**VKL guest 半**（§8.3），合计 ≈1,240 行 |
| **P2** | **少量修改，便于跟版** | 上游既有文件改动面越小越好；新增文件与上游 diff 隔离 | 上游文件改动 **≈260 行 / 6 个 patch**；新增文件 ~1,950 行不受上游 diff 影响；4 条结构断言定位断点 |
| **P3** | 用户代码就是原生 Go | 入口 `func main()`、零约定、可引用任意库 | §0.4、§5.4、§8.3 |
| **P4** | 编译期独立 | 宿主与模块分时、互不读对方产物 | §4.2 依赖矩阵；模块只依赖 `std.myexport` |
| **P5** | 不重复实现已有能力 | 运行时/抢占/GC/netpoller 一律用宿主的 | §4.3、§9 |
| **P6** | 可扩展、不返工 | ABI 只增不改 + 能力协商 + 降级路径 | §7.7、§8.10 |

### 3.3 硬指标（违反即设计错误）

| # | 指标 | 校验 |
|---|---|---|
| **C1** | `.myx` 内 `SYSCALL`/`SVC` 计数 = 0 | `myos-audit link`；且模块根本不含 OS 代码（§1.2 的 39 点全在宿主） |
| **C2** | 上游既有文件改动 ≤300 行 | `patches/` 的增删行统计门禁 |
| **C3** | 模块不含 `runtime` 定义（全部 `U`） | `go tool nm feat.myx \| grep ' T runtime\.'` 为空 |
| **C4** | 模块与宿主**编译期无依赖** | 模块构建只读 `std.myexport`；CI 用"独立容器 + 只挂工具链与 SDK"验证 |
| **C5** | ABI 只增不改 | `abi_version` + `caps`；新增原语/opcode 不得改语义 |
| **C6** | 每个 PAL 原语必须声明 `blocking` 属性 | ABI 表列；`--trace-pal` 对"标 no 但实测 >20µs"报警 |
| **C7** | fd 一律 `int64`；路径 UTF-8 + `/`；错误为负 `PAL_E*` | ABI 强制 |
| **C8** | 模块永不 `munmap` | 代码审查 + 加载器无 unload 路径 |

---

## 4. 总体架构

### 4.1 产物模型（四类产物，三条构建线）

| 产物 | 是什么 | 用什么编译 | 谁构建 | 频率 | 平台相关 |
|---|---|---|---|---|---|
| **A `go-myos` 工具链** | 上游 Go + 6 个 patch | Windows: `make.bat`；Linux: `make.bash`（或 `go run ./tools/mk toolchain`） | 平台方 | 每 Go 版本 | 否 |
| **B `std.myx`** | myos 标准库模块（含 VKL guest 半） | `GOOS=myos -buildmode=myosmodule` | 平台方 | 跟 Go 版本 | **否**（两宿主逐字节相同） |
| **C 宿主 app / hostloader** | 主程序：原生运行时 + SDK + PAL + 加载器 + 用户编排 | `GOOS=<宿主> go build` | **用户可自行定制**（形态 2） | 每宿主一次 / 每次发布 | **是** |
| **D 业务模块 `.myx`** | 用户代码 + 自带第三方库 | `GOOS=myos -buildmode=myosmodule` | 业务方 | 日常 | **否**（两宿主逐字节相同） |

**没有**：stage0、`loader.myx`、`app.myx` 主程序模块、共享库模块（作为 D 的可选变体，见 §5.5）。

### 4.2 三条构建线的依赖矩阵（编译期独立的形式化）

```
                    ┌──────────────────────────────┐
                    │ 线 A：go-myos（工具链）        │
                    └───────┬──────────┬───────────┘
        ┌───────────────────┘          └──────────────────┐
        ▼                                                  ▼
┌───────────────────────┐   ┌──────────────────────┐   ┌──────────────────────┐
│ 线 B：std.myx          │   │ 线 C：宿主 app        │   │ 线 D：业务模块        │
│ GOOS=myos              │   │ GOOS=linux|windows    │   │ GOOS=myos             │
│ -buildmode=myosmodule  │   │ 普通 go build         │   │ -buildmode=myosmodule │
│ 产出 std.myx           │   │ 产出 app / app.exe    │   │ -myshared=std.myexport│
│     + std.myexport     │   │（不含 std、不含模块）  │   │ 产出 feat.myx         │
└──────────┬─────────────┘   └──────────────────────┘   └──────────▲───────────┘
           │                                                        │
           └────── std.myexport（纯文本符号清单，SDK 版本化发布）────┘
```

| 构建 | 需要的输入 | **不需要**的输入 |
|---|---|---|
| 线 B `std.myx` | 工具链 A | 宿主 app、任何模块 |
| 线 C 宿主 app | 工具链 A + SDK 源码 | **std.myx、模块、`std.myexport`** |
| 线 D 模块 | 工具链 A + `std.myexport` + `myos.dev/*` SDK 源码 | **宿主 app 的任何产物** |

> 线 C 与线 D 可相隔数月、不同机器、不同团队完成。**这是"编译期独立"的形式化定义**（C4）。

### 4.3 进程内结构（两个世界，共享一个运行时）

```
app 进程
├── 宿主世界（GOOS=linux|windows）
│   ├── Go 运行时：GMP 调度器、GC、sysmon、抢占（SIGURG/SuspendThread）、netpoller、arena
│   ├── 宿主原生标准库（app 自身编排代码用）
│   └── SDK（myos.dev/loader）
│        ├── PAL 实现：Linux syscall 直通 / Windows Win32 直通（零仿真）
│        ├── 纯 Go 模块加载器：ELF 映射 / 重定位 / 符号解析
│        ├── rt：goroutine 的 park/ready/cancel（runtime 稳定导出包装）
│        ├── Registry / Supervisor / Upgrader / admin
│        └── VKL 宿主半：vkernel 后端 + reaper 池 + 引擎探测
│
├── 我的世界（GOOS=myos）
│   ├── std.myx（bootstrap，唯一一份）
│   │   ├── os / net / syscall / internal/poll / time / crypto/rand / encoding/* …（wasip1 模板）
│   │   ├── **自带 netpoll**：internal/poll 的 9 个桥 + pal_poll_oneoff 事件驱动 goroutine
│   │   │   （**不能**解析到宿主 runtime 的 netpoll——它用宿主 fd，见 §19.1.F2）
│   │   └── VKL guest 半（myos.dev/vk）
│   └── 业务模块 × N（只含用户代码 + 自带第三方）
│
└── 线程清单（全进程唯一）
    ├── m × GOMAXPROCS            （宿主运行时创建）
    ├── sysmon × 1                （宿主运行时）
    ├── 宿主 netpoll（内嵌）        （仅服务宿主自身 stdlib）
    ├── std.myx 的 netpoll 驱动 × 1 （服务所有模块的 socket；`pal_poll_oneoff`）
    └── reaper × shards           （SDK 创建，1..min(GOMAXPROCS,8) 弹性；服务 VKL 文件 aio）
```

### 4.4 三个符号命名空间（解析规则，唯一一条）

| 命名空间 | 解析到 | 理由 |
|---|---|---|
| `runtime.`、`internal/runtime/` | **宿主** | 全进程唯一运行时；`moduledata` 只增不删（§1.6） |
| `myos.dev/`（`loader`/`service`/`rt`/`aio`） | **宿主** | SDK 契约类型必须宿主与所有模块同一份，否则接口断言失败 |
| 其余（`os.`、`net.`、`fmt.`、`encoding/*`…、第三方） | **`std.myx`**；若 `std.myexport` 未提供，则须在模块内已定义（自带第三方库） | 标准库共享一份；第三方默认随模块 |

**例外**：`myos.dev/vk` 由 **`std.myx`** 提供（它是 VKL 的 guest 半，必须与标准库同源）。因此 `std.myexport` 的 `[provided-packages]` 必须包含 `myos.dev/vk`。

**装载期失败语义**：模块的未定义符号若既不在 `stdSyms`、也不在宿主保留命名空间 → **拒绝加载**，打印 `module incomplete: <name>`（确定性信号，绝不静默）。此时尚未 `addmoduledata`，可安全 `munmap`。

### 4.5 绑定时序（三段时间轴，互不越界）

| 阶段 | 谁 | 决定什么 | 落地位置 |
|---|---|---|---|
| **编译期** | `go-myos` | 模块 ID（`pluginpath`）、保留包清单、**注入 `zz_myos_entry.go`（把 `main` 作为 func 值注册给宿主 + 版本元数据）** | `.myx` 的 `.dynsym`/`moduledata` |
| **装载期** | 加载器 | 符号解析（三命名空间）、重定位、`addmoduledata`、`lastmoduleinit`、`doInit` | 进程内存 |
| **运行期** | VKL / Registry | 每次 I/O 走同步还是异步；模块代际切换 | runtime 状态 |

一句话：**编译期定符号集合，装载期定地址，运行期定路径。**

---

## 5. 构建规范（可直接执行）

### 5.1 线 A：工具链 `go-myos`

**Windows（本项目目标机，默认路径）**

```powershell
git clone --branch go1.26.0 --depth 1 https://go.googlesource.com/go go-myos
cd go-myos
foreach ($p in Get-ChildItem patches\0*.patch) { git apply $p.FullName }
$env:GOROOT_BOOTSTRAP = "C:\Program Files\Go"      # 已安装的 Go 1.24.6+
cd src
.\make.bat                                          # 产出 ..\bin\go.exe
$env:PATH = (Resolve-Path ..\bin).Path + ";" + $env:PATH
go env GOROOT                                       # 必须是 C:\...\go-myos
GOOS=myos GOARCH=amd64 go tool dist list | Select-String myos   # myos/amd64  myos/arm64
```

**Linux / WSL2（交叉验证用，可选）**

```bash
git clone --branch go1.26.0 --depth 1 https://go.googlesource.com/go go-myos
cd go-myos && for p in patches/0*.patch; do git apply "$p"; done
cd src && ./make.bash
export PATH=$PWD/../bin:$PATH
go version && GOOS=myos GOARCH=amd64 go tool dist list | grep myos
```

> **不需要 C 编译器**：`make.bat` / `make.bash` 只用 `GOROOT_BOOTSTRAP` 里的 Go 自举，不调用 gcc/clang。
> 推荐统一用 `go run ./tools/mk toolchain`（§20.5），它会按当前平台自选 `make.bat`/`make.bash` 并校验 `GOROOT_BOOTSTRAP`。


### 5.2 patch 清单（6 个 patch，逐文件）

**5.2.1 上游既有文件改动（≈260 行，这是跟版成本的全部）**

| patch | 文件:位置 | 改动 | 行数 |
|---|---|---|---|
| `01-goos` | `src/internal/goos/gengoos.go` | GOOS 列表加 `myos`（生成 `zgoos_myos.go`） | 1 |
| | `src/internal/platform/supported.go` | `distInfo{myos,amd64}`、`{myos,arm64}`；`BuildModeSupported` 加 `myosmodule` | 12 |
| | `src/cmd/dist/build.go:89` `okgoos` | 追加 `"myos"` | 1 |
| | `src/cmd/dist/build.go:620` `mustLinkExternal` | `myos → false`（强制内部链接） | 2 |
| | `src/cmd/dist/build.go:1767` `cgoEnabled` | 不含 `myos`（`CGO_ENABLED=0` 恒成立） | 0 |
| | `src/cmd/internal/objabi/head.go:44,50` | 新增 `Hmyos`；`:67,79` 加 `"myos"→Hmyos` | 4 |
| `02-buildmode` | `src/cmd/link/internal/ld/config.go:26,51,75,157` | 新增 `BuildModeMyosModule`，**语义映射到 `BuildModePlugin` 全部路径**（自动获得 `DynlinkingGo`/`IsPlugin()`/`PrepareAddmoduledata`） | 14 |
| | `src/cmd/go/internal/work/init.go:301-311` | `case "myosmodule"`：`pkgsFilter=oneMainPkg`、`ExeSuffix=".myx"`、`ldBuildmode="myosmodule"`、`codegenArg="-dynlink"` | 12 |
| | `src/cmd/link/internal/ld/main.go:70` 区 + `cmd/go/internal/work` | `myosmodule` 构建时**注入 `zz_myos_entry.go`**（`service.RegisterProgram(main)` + 版本元数据） | 22 |
| | `src/cmd/link/internal/ld/symtab.go:722-740` | `myosmodule` 构建时**抑制 `pkghashes` 生成**（自研元数据替代，见 §19.1.F1） | 2 |
| | `src/cmd/link/internal/ld/symtab.go:722` 区 | `pluginpath` 自动推导：`<module path>@<version>`（缺省取 `-X main.buildVersion`，再缺省 `dev`） | 18 |
| `03-reserved` | `src/cmd/go/internal/load`、`.../work/action.go` | `-myshared=<file>`：读 `[provided-packages]`，把这些包从链接输入剔除（等价 `-linkshared` 的 importcfg 效果），使其成为 `SDYNIMPORT`（`data.go:229-233` 路径） | 60 |
| `04-runtime-export` | **新增** `src/runtime/plugin_for_myos.go` | 稳定签名导出：`MyosLastModuleInit`、`MyosDoInit`、`MyosModulesInit`、`MyosAddModuleData`、`MyosGopark/MyosGoready`（`gopark`/`goready` 的固定签名包装，供 `myos.dev/rt`） | 50 |
| `05-surface` | `src/go/build/build.go:1955-1966` `matchTag` | 新增 `if ctxt.GOOS=="myos" && name=="linux" { return true }`（让模块编译期看到 linux 形态标准库的**类型与签名**） | 3 |
| | `src/go/build/build.go:1993-2010` | `goodOSArchFile` 注释与行为同步 | 2 |
| `06-testenv` | **新增/修改** `src/internal/testenv/*` | `HostOS()`：测试期把 `myos` 的期望映射到宿主真实 OS（`MYOS_HOST_OS`） | 12 |
| | **合计** | | **≈ 260**（F1/F5 的改动与原 `-myosmain` 行相抵） |

**5.2.2 新增自有文件（≈2,400 行，不受上游 diff 影响）**

| 文件组 | 来源 | 行数 |
|---|---|---|
| `src/syscall/syscall_myos.go`、`fs_myos.go`、`net_myos.go`、`tables_myos.go`、`os_myos.go`、`linkname_myos.go` | **由 wasip1 同名文件改造**（把 `//go:wasmimport` 换成 `//go:linkname ... myos.dev/pal.*`） | ≈1,600 |
| `src/internal/poll/fd_myos.go` | 由 `fd_wasip1.go`（236 行）改造 | ≈240 |
| **`src/internal/poll/fd_poll_myos.go`（新增，§19.1.F2）** | **自带 netpoll**：9 个 `runtime_poll*` 桥的实体 + `pollDesc`（myos 版）+ `pal_poll_oneoff` 事件驱动 goroutine + deadline/取消 | **≈500** |
| `src/os/{file,stat,dir,sys,signal,user}_myos*.go` | 由 `os/*_wasip1.go` 改造（小文件） | ≈80 |
| `src/net/{fd,file}_myos.go` | 由 `net/*_wasip1.go` 改造 | ≈30 |
| **合计** | | **≈2,450** |

> **两个必须自己实现的地方（合计 ≈740 行，其余约 1,700 行是模板改造）**：
> ① **netpoll**（F2/F3）：宿主 runtime 的 `runtime_poll*` 用宿主 fd，不能用；必须在 std.myx 内自建（蓝本是 `runtime/netpoll_wasip1.go`）。
> ② **VKL guest 半**（§8.3）：提交/等待/状态机。
> 这两处正是"虚拟内核"的实体，也是本方案唯一无法靠"改 import 语句"得到的东西。

### 5.3 线 C：宿主 app / hostloader（**每宿主一次**）

```powershell
# Windows 目标机（默认）：本机编 Windows 宿主 + 交叉编 Linux 宿主（无需 C 编译器）
$env:CGO_ENABLED="0"; $env:GOOS="windows"; $env:GOARCH="amd64"
go build -trimpath -o dist\windows-amd64\app.exe .\cmd\hostloader
$env:GOOS="linux"
go build -trimpath -o dist\linux-amd64\app       .\cmd\hostloader     # 在 WSL2/CI 里运行

# 用户定制自己的宿主（形态 2）：代码完全相同，只是 main 里的编排是自己的
$env:GOOS="windows"; go build -trimpath -o dist\windows-amd64\myapp.exe .\cmd\myapp
```

```bash
# Linux / WSL2 内的等价命令
GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/linux-amd64/app       ./cmd/hostloader
GOOS=windows GOARCH=amd64 go build -trimpath -o dist/windows-amd64/app.exe ./cmd/hostloader
GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/linux-amd64/myapp     ./cmd/myapp
```

```go
// cmd/hostloader/main.go —— 用户编排（这就是"可定制 hostloader"的全部内容）
package main

import (
    "fmt"
    "os"

    "myos.dev/loader"
    _ "myos.dev/loader/stdexport"   // 保证 runtime 导出包装可达
)

func main() {
    l, err := loader.New(loader.Options{
        StdPath:    "dist/std.myx",          // bootstrap 标准库
        ModuleDir:  "dist/modules",
        AdminAddr:  "127.0.0.1:9600",        // 空串 = 关闭
        AdminToken: os.Getenv("MYOS_ADMIN_TOKEN"),
        AioMode:    loader.AioAuto,           // off / on / auto
        AioShards:  0,                        // 0 = min(GOMAXPROCS,8)
        FSRoot:     "/var/lib/myos/fs",       // 空串 = native 直通
        InitTimeout: 15 * time.Second,
        MaxModules: 64,
        DisableExec: false,                   // 热更场景建议 true
    })
    if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(78) }
    defer l.Close()

    if err := l.Bootstrap(); err != nil {    // 加载 std.myx + 初始化 VKL（S3–S5）
        fmt.Fprintln(os.Stderr, err); os.Exit(78)
    }
    if err := l.ApplyRelease("release.toml"); err != nil {   // S6
        fmt.Fprintln(os.Stderr, err); os.Exit(1)
    }
    l.Watch()          // 目录监听 + admin 端口（S7–S8）
    l.Wait()           // 阻塞直到所有程序退出或收到 SIGTERM
}
```

**构建禁令（写入文档 + CI 断言）**

| # | 禁令 | 原因 | 断言 |
|---|---|---|---|
| B1 | 必须用 `go-myos` 编译（非上游 Go） | 需要 `04-runtime-export` 的稳定导出 | `go build -x` 检查 GOROOT 路径 |
| B2 | `-ldflags` 不得含 `-s`/`-w` | 加载器需读自身 `.symtab`（§1.4） | `myos-audit hostsyms` 检查 `.symtab` 存在且含 `runtime.mallocgc` |
| B3 | `CGO_ENABLED=0` | 加载器纯 Go；cgo 会引入 `.dynsym` 干扰 | 构建脚本断言 |
| B4 | `GOOS` 必须为宿主；`GOARCH` 与模块一致 | 指针宽度/调用约定必须匹配 | `go env` 断言 |
| B5 | 必须 import `myos.dev/loader/stdexport`（内含 **SDK 全导出 + curated runtime 符号的 keepalive 表**） | 防止死代码消除删掉"只有模块才用"的符号（§19.1.F4） | `myos-audit hostsyms app --require symbols.txt`（清单内每个符号必须在 `.symtab`） |

### 5.4 线 D：业务模块（**编译一次，跨宿主**）

```powershell
# Windows 目标机（默认）：显式 GOOS=myos；-pluginpath 由工具链自动推导，用户不写
$env:GOOS="myos"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -buildmode=myosmodule -trimpath `
    -myshared=dist\std.myexport `
    -ldflags="-X main.buildVersion=1.3.0" `
    -o dist\modules\feat_v1.myx .\cmd\feat
```

```bash
# Linux / WSL2 内等价
GOOS=myos GOARCH=amd64 go-myos/bin/go build -buildmode=myosmodule -trimpath \
    -myshared=dist/std.myexport \
    -ldflags="-X main.buildVersion=1.3.0" \
    -o dist/modules/feat_v1.myx ./cmd/feat
```


```go
// cmd/feat/main.go —— 用户的模块 = 普通 Go 程序
package main

import (
    "net/http"
    "myos.dev/service"      // 可选：生命周期/热更接管
)

var buildVersion = "dev"

func main() {
    http.HandleFunc("/feat", func(w http.ResponseWriter, r *http.Request) {
        w.Write([]byte("feat " + buildVersion))
    })
    service.Serve(":8080")   // 或 http.ListenAndServe(":8080", nil)
}
```

**模块内容（`go tool nm` 可验证）**

```
✅ 已定义：main.main（及其调用的用户/第三方代码）
❌ 未定义（U）：os.* / net.* / fmt.* → std.myx；runtime.* → 宿主；myos.dev/* → 宿主
❌ 不含：runtime 的任何定义（C3）；任何 SYSCALL 指令（C1，结构性成立）
```

**构建硬规则**

| # | 规则 | 校验 |
|---|---|---|
| M1 | 必须 `GOOS=myos`（默认 GOOS = 编译机系统，会编出宿主二进制——这是最常见错误） | 构建脚本固定；`myos-audit link` 会因 `SYSCALL>0` 失败 |
| M2 | 模块与 `std.myx`、app 必须由**同一** `go-myos` 版本编译 | `pkghashes`（`runtime/plugin.go:51-56`）在装载期拒绝 |
| M3 | 模块 ID 由工具链自动写成 `pluginpath = <module path>@<version>` | 装载期查重（`runtime/plugin.go:34-45`） |
| M4 | 不得导入 `runtime/cgo`、`plugin`、`syscall` 的 OS 专有部分 | `myos-audit deps` |
| M5 | 若需跨模块共享第三方类型 → 做成**共享模块**（§5.5），不得让两个模块各带一份 | `myos-audit shared-types` |

### 5.5 共享模块（线 D 的可选变体）

两个业务模块若需共享同一第三方类型/全局状态，把该库做成独立模块：

```powershell
go build -buildmode=myosmodule -trimpath -o dist\modules\libfoo_v1.myx .\libfoo
# 共享关系只在 release.toml 的 [[shared]] 里声明（单一事实来源，见 §19.1.F10），
# 然后重新生成模块构建用的清单：
go run .\tools\myos-audit export --std dist\std.myx --release release.toml -o dist\built.myexport
# 业务模块构建时 -myshared=dist\built.myexport → libfoo 被剔除 → 解析到已加载的共享模块
```
**约束**：共享模块必须先于依赖它的模块加载（加载器按 `release.toml` 的拓扑序保证）；共享模块的 `.myx` 必须与其它模块同工具链版本；`std.myexport` **不含** `[shared]` 段（只有 `[provided-packages]`/`[defined-symbols]`）。

### 5.6 测试与打包

```powershell
# 测试（Windows 上编、WSL2/CI 上跑）：模块二进制在 init 阶段把 main 注册给宿主（service.RegisterProgram）
$env:MYOS_EXEC="\\wsl$\Ubuntu-22.04\home\you\myos\dist\linux-amd64\app"
$env:MYOS_HOST_OS="linux"
$env:GOOS="myos"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go test -buildmode=myosmodule -myshared=dist\std.myexport ./...
```

```bash
# 测试（Linux / WSL2 内直接跑）
export MYOS_EXEC=$PWD/dist/linux-amd64/app MYOS_HOST_OS=linux
GOOS=myos GOARCH=amd64 go-myos/bin/go test -buildmode=myosmodule -myshared=dist/std.myexport ./...
```

```
# 打包（两宿主共享同一份 std 与 modules）
dist/linux-amd64/    app      std.myx  std.myexport  modules/*.myx  release.toml
dist/windows-amd64/  app.exe  std.myx  std.myexport  modules/*.myx  release.toml
#                            ↑ 与 ↑ 逐字节相同（G1 的物理证明）

# 门禁（Windows 与 Linux 上均可跑，皆为纯 Go 工具）
myos-audit deps         ./...                                # L-A/L-B/L-C 分级
myos-audit link         dist/modules/feat_v1.myx             # SYSCALL == 0
myos-audit resolve      dist/modules/feat_v1.myx --std dist/std.myexport
myos-audit shared-types dist/modules/*.myx                   # 跨模块类型风险

app --check dist/modules/feat_v1.myx                         # 只解析不执行
```

---

## 6. `std.myx`：myos 标准库模块规范

### 6.1 定位与内容

```
std.myx = 用 GOOS=myos 编译的标准库模块
  · 内容：os / net / syscall / internal/poll / internal/syscall/unix / time / crypto/rand /
          encoding/* / fmt / strings / bytes / …（全部上游标准库在 myos 目标下的编译结果）
  · 来源：**wasip1 适配层改造**（§5.2.2），OS 交互一律经 PAL，不含任何 SYSCALL
  · 另含：VKL guest 半（myos.dev/vk）
  · 性质：与宿主分开编译（线 B）；每架构编一次；两宿主逐字节相同；**不是运行时**
```

### 6.2 为什么必须是独立模块（三种方案对比，附结论）

| 方案 | 模块体积 | 跨模块类型互操作 | 编译期独立 | 类型布局风险 | 结论 |
|---|---|---|---|---|---|
| **P1 编进宿主** | 小 | ✅ | ❌ 模块必须知道宿主编了什么包 | **高**：宿主 stdlib 是 host-native，与模块 `GOOS=myos` 声明面布局不一致（§1.9） | **否决** |
| **P2 编进每个模块** | ❌ 每模块数百 KB~数 MB 副本 | ❌ 各模块的 `*http.Client` 互不兼容 | ✅ | 无 | **否决**（N 份拷贝 + type identity 崩） |
| **P3 独立 `std.myx`** | ✅ 模块只有自己代码 | ✅ 所有模块共享同一份类型 | ✅ 只依赖 `std.myexport` | 无（两侧都按 `GOOS=myos` 编译，§1.9） | **采纳** |

### 6.3 导出清单 `std.myexport`（模块编译的唯一外部输入）

```
# myos export manifest v1
abi 1
go-version go1.26.0
arch amd64
sdk-version 0.9.0
build-id <std.myx 的 go build id>
[provided-packages]
os net syscall internal/poll internal/syscall/unix time crypto/rand
fmt strings bytes sort encoding/json io bufio path filepath sync context net/http
myos.dev/vk
[shared]
# 可选：用户共享模块
libfoo@1.0.0
[defined-symbols]
os.Open os.OpenFile os.ReadFile net.Listen net/http.(*Server).Serve …
```
生成命令（线 B 的第二步）：

```bash
go-myos/bin/go run myos.dev/loader/cmd/export -o dist/std.myexport dist/std.myx
```

**重要**：`std.myexport` 是 **`std.myx` 的构建产物**，不是宿主产物。模块构建读它 = 读一个版本化的符号清单（等价于链接一个头文件），**不构成对宿主的编译期依赖**（C4）。

### 6.4 行为与原生 Go 的一致性（三层保证）

| 层次 | 一致性 | 依据 |
|---|---|---|
| 语言/运行时语义（goroutine/GC/defer/panic/interface/map） | ✅ 完全一致 | 运行时是宿主的原生 Go |
| 标准库 API 语义（`os.ReadFile`/`net.Listen`/`io.Copy`…） | ✅ 构造上一致 | `std.myx` 用上游标准库代码（wasip1 适配层），不是重写 |
| OS 相关行为（errno/权限/符号链接/路径大小写） | ⚠️ 由 PAL 映射保真度决定 | 必须用测试锁定（§13） |

**三层机制**：
1. **PAL 语义映射表**（§7.5，强制规格：每个原语写清 Linux 映射 / Windows 映射 / 已知差异）；
2. **一致性测试（conformance）**：同一份测试跑 A=原生 linux、B=原生 windows、C=std.myx@linux、D=std.myx@windows，判定 **C≈A、D≈B**（不要求 A≈B）；
3. **差异登记表**（`docs/platform-diff.md`，golden file）：任何新增差异必须 CI 显式批准。

> 准确表述：我们追求"**在每个宿主上与原生 Go 一致**"，而不是"两宿主之间彼此一致"。这就是"标准库不需要跨宿主"的正确含义。

### 6.5 加载契约

| 项 | 规则 |
|---|---|
| 加载顺序 | **必须最先**（S3），且在任何业务模块（S6）之前；`stdSyms` 建立（S4）后才允许加载模块 |
| 可热更 | **否**（bootstrap）。热更它等于换掉所有模块的标准库，而 `moduledata` 不可卸载 → 必须进程级蓝绿 |
| 与模块的版本一致 | 由**自研元数据**校验（模块内 `myosStdGoVersion`/`myosStdBuiltID`/`myosStdABI` 对比已加载 `std.myx`）；不符 → `-PAL_EABI_MISMATCH`。**注意：不使用 `pkghashes`**（它只覆盖被链接进模块的包，见 §19.1.F1） |
| 与模块的版本一致 | `pkghashes` 由运行时校验（`runtime/plugin.go:51-56`），不符报 `plugin was built with a different version of package <name>` |

---

## 7. PAL 规范（`PAL_ABI_VERSION = 1`，45 个原语）

### 7.1 定位：PAL 是 `GOOS=myos` 的"系统调用层"

上游 linux 版标准库用 `SYSCALL` 指令进入宿主内核；`myos` 版标准库用 `pal_*` 函数进入宿主 app。**这是两者唯一的区别**——PAL 不是"新操作系统抽象层"，而是"一条指令的替代品"。

**因此 PAL 的原语数不是随意定的，而是由"标准库的 OS 交互面"决定**。我们直接采用 **WASI preview1 的抽象形状**（因为 `std.myx` 由 wasip1 适配层改造而来），再补 aio 与控制面：

| 组 | 数量 | 说明 |
|---|---|---|
| 文件（fd + path） | 23 | 对齐 WASI `fd_*` / `path_*` |
| 时间/随机 | 3 | `clock_time_get`、`clock_res_get`、`random_get` |
| 事件 | 1 | `poll_oneoff`（一次性就绪、需重新 arm，§7.5） |
| 网络 | 5 | `sock_open/accept/shutdown/send/recv` |
| 进程/环境 | 5 | `proc_exit`、`args_get/sizes`、`environ_get/sizes` |
| VKL 异步 | 5 | `aio_create/submit/wait/cancel/wakeup` |
| 控制/诊断 | 3 | `caps_query`、`log_write`、`set_path_root` |
| **合计** | **45** | |

> **为什么不是"15 个（`pal_syscall6` + Linux 语义）"**：那是早期版本为"零仿真"做的取舍，但它要求宿主在 Windows 上模拟 Linux 系统调用 —— 已被否决（§16.2 D-6）。WASI 风格抽象的直接后果是：**Windows 宿主用 Win32 直接实现这 45 个抽象，零 Linux 语义模拟。**

### 7.2 完整接口（可直接保存为 `pal_abi.h`）

```c
#ifndef PAL_ABI_H
#define PAL_ABI_H
#include <stdint.h>
#include <stddef.h>

#define PAL_ABI_VERSION 1
#define PAL_MAX_FD      4096

/* ---------- 通用类型 ---------- */
typedef struct {
    uint32_t abi_version;
    uint32_t caps;              /* PAL_CAP_* */
    const char* host_os;        /* "linux" / "windows" */
    const char* host_arch;      /* "amd64" / "arm64" */
    const char* build_id;       /* app 的 go build id */
    uint32_t host_cpu_count;
    uint32_t host_ptr_size;
} pal_caps_t;

#define PAL_CAP_HAS_AIO        (1u<<0)   /* 恒为 1（threadpool 兜底，§8.6） */
#define PAL_CAP_HAS_AIO_IORING (1u<<1)
#define PAL_CAP_HAS_SYMLINK    (1u<<2)   /* Windows 需开发者模式，探测后上报 */
#define PAL_CAP_HAS_TTY        (1u<<3)
#define PAL_CAP_IS_WINDOWS     (1u<<4)

typedef struct {
    int64_t  dev, ino, size, blocks, blksize;
    uint32_t mode, nlink, uid, gid;
    int64_t  atime_sec, mtime_sec, ctime_sec;
    int32_t  atime_nsec, mtime_nsec, ctime_nsec;
    uint32_t is_dir, is_regular, is_symlink, is_device;
} pal_stat_t;

typedef struct { uint64_t ino; uint32_t type; uint32_t namelen; char name[256]; } pal_dirent_t;
typedef struct { uint16_t family; uint16_t port; uint8_t addr[16]; char path[108]; } pal_sockaddr_t;

/* ---------- aio 类型（§8.4） ---------- */
enum { PAL_AIO_NOP=0, PAL_AIO_READ=1, PAL_AIO_WRITE=2, PAL_AIO_PREAD=3, PAL_AIO_PWRITE=4,
       PAL_AIO_FSYNC=5, PAL_AIO_OPEN=6, PAL_AIO_CLOSE=7,
       PAL_AIO_READDIR=8, PAL_AIO_STAT=9, PAL_AIO_FSTAT=10,
       PAL_AIO_ACCEPT=16, PAL_AIO_CONNECT=17, PAL_AIO_RECV=18, PAL_AIO_SEND=19,
       PAL_AIO_EXEC=24, PAL_AIO_WAKEUP=63 };
#define PAL_AIO_LINK         0x01u
#define PAL_AIO_APPEND       0x02u
#define PAL_AIO_CQE_MORE     0x01u
#define PAL_AIO_CQE_CANCELLED 0x02u
#define PAL_AIO_CQE_WAKEUP   0x04u
typedef struct {
    uint32_t opcode; uint32_t flags;
    int64_t  fd; void* buf; uint64_t len;
    int64_t  offset;             /* <0 = 用 fd 当前位置 */
    uint64_t user_data;          /* 等待载体令牌（§8.3） */
    int32_t  accept_fd; int32_t reserved;
} pal_aio_req;
typedef struct {
    uint64_t user_data; int32_t opcode; int32_t result; uint32_t flags; uint32_t reserved;
} pal_aio_cqe;
typedef struct {
    uint8_t engine;      /* 0=none 1=threadpool 2=iocp 3=ioring 4=io_uring */
    uint8_t shards; int32_t max_reqs;
    uint8_t supports_link, supports_cancel, supports_multishot;
} pal_aio_caps;

/* ---------- 45 个原语 ---------- */
/* 控制面（3） */
const pal_caps_t* pal_caps_query(void);
int32_t  pal_log_write(int32_t level, const char* msg);
int32_t  pal_set_path_root(const char* root, int32_t mode);   /* 0 rooted / 1 native / 2 allowlist */

/* 文件 fd（12） */
int32_t pal_fd_read(int64_t fd, void* buf, uint64_t len, int32_t* err);
int32_t pal_fd_write(int64_t fd, const void* buf, uint64_t len, int32_t* err);
int32_t pal_fd_pread(int64_t fd, void* buf, uint64_t len, int64_t off, int32_t* err);
int32_t pal_fd_pwrite(int64_t fd, const void* buf, uint64_t len, int64_t off, int32_t* err);
int32_t pal_fd_seek(int64_t fd, int64_t off, int32_t whence, int64_t* out, int32_t* err);
int32_t pal_fd_close(int64_t fd);
int32_t pal_fd_sync(int64_t fd);
int32_t pal_fd_stat_get(int64_t fd, pal_stat_t* st);
int32_t pal_fd_stat_set_size(int64_t fd, int64_t size);
int32_t pal_fd_fdstat_get(int64_t fd, uint32_t* flags, uint32_t* rights);
int32_t pal_fd_fdstat_set_flags(int64_t fd, uint32_t flags);
int32_t pal_fd_readdir(int64_t fd, void* buf, uint64_t len, int64_t cookie, int32_t* used);

/* 文件 path（11） */
int32_t pal_path_open(int64_t dirfd, const char* path, int32_t oflags, int32_t mode,
                      uint32_t fdflags, int64_t* out_fd, int32_t* err);
int32_t pal_path_stat(int64_t dirfd, const char* path, int32_t follow, pal_stat_t* st, int32_t* err);
int32_t pal_path_create_dir(int64_t dirfd, const char* path, int32_t* err);
int32_t pal_path_remove_dir(int64_t dirfd, const char* path, int32_t* err);
int32_t pal_path_unlink(int64_t dirfd, const char* path, int32_t* err);
int32_t pal_path_rename(int64_t d1, const char* p1, int64_t d2, const char* p2, int32_t* err);
int32_t pal_path_link(int64_t d1, const char* p1, int64_t d2, const char* p2, int32_t follow);
int32_t pal_path_symlink(const char* target, int64_t dirfd, const char* link);
int32_t pal_path_readlink(int64_t dirfd, const char* path, char* buf, uint64_t len, int32_t* used);
int32_t pal_path_set_times(int64_t dirfd, const char* path, int64_t atim, int64_t mtim, uint32_t flags);
int32_t pal_path_prestat_get(int64_t dirfd, char* name, uint64_t len, int32_t* used);

/* 时间/随机（3） */
int32_t pal_clock_time_get(int32_t id, int64_t precision, int64_t* out);
int32_t pal_clock_res_get(int32_t id, int64_t* out);
int32_t pal_random_get(void* buf, uint64_t len);

/* 事件（1） */
int32_t pal_poll_oneoff(const void* subs, uint32_t nsubs, void* events, uint32_t maxevents,
                        int32_t* nevents, int32_t* woke);

/* 网络（5） */
int32_t pal_sock_open(int32_t domain, int32_t type, int32_t proto, int64_t* out_fd, int32_t* err);
int32_t pal_sock_accept(int64_t fd, uint32_t flags, int64_t* out_fd, int32_t* err);
int32_t pal_sock_shutdown(int64_t fd, int32_t how);
int32_t pal_sock_send(int64_t fd, const void* buf, uint64_t len, uint32_t flags, int32_t* err);
int32_t pal_sock_recv(int64_t fd, void* buf, uint64_t len, uint32_t flags, int32_t* err);

/* 进程/环境（5） */
void    pal_proc_exit(int32_t code) __attribute__((noreturn));
int32_t pal_args_sizes_get(int32_t* argc, int32_t* argv_buf_size);
int32_t pal_args_get(char** argv, char* buf);
int32_t pal_environ_sizes_get(int32_t* envc, int32_t* env_buf_size);
int32_t pal_environ_get(char** envp, char* buf);

/* VKL 异步（5） */
int32_t pal_aio_create(int32_t shards);
int32_t pal_aio_submit(int64_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t pal_aio_wait(int64_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t pal_aio_cancel(int64_t ctx, int32_t shard, int64_t fd, uint64_t user_data);
int32_t pal_aio_wakeup(int64_t ctx, int32_t shard);
#endif
```

### 7.3 错误码（与 Linux `errno` 数值对齐）

```c
#define PAL_EPERM 1   #define PAL_ENOENT 2  #define PAL_EINTR 4   #define PAL_EIO 5
#define PAL_EBADF 9   #define PAL_EAGAIN 11 #define PAL_ENOMEM 12 #define PAL_EACCES 13
#define PAL_EFAULT 14 #define PAL_EBUSY 16  #define PAL_EEXIST 17 #define PAL_EXDEV 18
#define PAL_ENODEV 19 #define PAL_ENOTDIR 20 #define PAL_EISDIR 21 #define PAL_EINVAL 22
#define PAL_ENFILE 23 #define PAL_EMFILE 24 #define PAL_ENOTTY 25 #define PAL_EFBIG 27
#define PAL_ENOSPC 28 #define PAL_ESPIPE 29 #define PAL_EROFS 30  #define PAL_EMLINK 31
#define PAL_EPIPE 32  #define PAL_ERANGE 34  #define PAL_ENOSYS 38 #define PAL_ENOTEMPTY 39
#define PAL_ELOOP 40  #define PAL_ENAMETOOLONG 36
#define PAL_ENOTSUP 95       /* = EOPNOTSUPP */
#define PAL_ETIMEDOUT 110    #define PAL_ECANCELED 125
/* myos 私有：从 200 起 */
#define PAL_EABI_MISMATCH 200
#define PAL_EBAD_MODULE 201
#define PAL_EBAD_IMPORT 202
#define PAL_EQUARANTINE_FULL 203
#define PAL_ESTATE_MIGRATE_FAIL 204
```

### 7.4 返回值约定

- 返回 `int32_t` 的原语：`>=0` 成功（字节数/句柄/0），`<0` 为 `-PAL_E*`。
- 需要额外输出的用出参 + `int32_t* err`（`pal_fd_read` 等）：**返回值是字节数**，`err=0` 成功；错误时返回 `-1` 且 `err` 为 `PAL_E*`。
- **不暴露宿主 errno**；shim 负责映射。未映射的宿主 errno → `PAL_EIO` + `pal_log_write` 记录原名。

### 7.5 语义硬约束（逐条可测）

| # | 约束 | 说明 |
|---|---|---|
| S1 | `pal_poll_oneoff` 是 **level-triggered**（与 WASI `poll_oneoff` 一致，`runtime/netpoll_wasip1.go:14`）；**每个订阅只读或只写**，同一 fd 的读写需两条订阅；事件用 **`userdata` 匹配** | ET/one-shot 的转换由 std.myx 的 netpoll 驱动完成（§19.1.F3） |
| S2 | 超时用 **clock 订阅**表达（WASI 形状），并附加可选 `timeout_ns` 便捷参数；**不需要 `wake`**（`netpollBreak` 在 wasip1 侧是空实现） | 对应 `netpoll.go:30-38` 的"不得返回空列表+非零 delta" |
| S3 | `pal_fd_*` 的 fd 是**虚拟 fd（int64）**：`0/1/2` 固定为标准流 | Windows 上不得直接暴露 `HANDLE` 数值 |
| S4 | 路径 UTF-8 + `/`；Windows 侧必须 `MultiByteToWideChar(CP_UTF8)`，**禁用 ANSI API** | 否则非 ASCII 路径静默错乱 |
| S5 | `pal_path_open` 的 `O_EXCL`/`O_APPEND`/`O_TRUNC` 语义必须与 POSIX 一致 | 差分测试（§13.3）会逐项验证 |
| S6 | 每个原语必须声明 `blocking` 属性（C6） | `fd_read/write/pread/pwrite/sync/readdir`、`path_open`、`sock_accept/recv/send`、`poll_oneoff`、`aio_wait` = blocking；其余 = no |
| S7 | `pal_proc_exit` 的语义由宿主决定（默认终止整个进程，§11.5） | — |

### 7.6 Linux / Windows 映射表（保真度的核心，逐项）

| PAL | Linux | Windows | 已知差异（写入差异登记表） |
|---|---|---|---|
| `pal_fd_read/write/pread/pwrite` | `read/write/pread64/pwrite64` | `ReadFile/WriteFile` + `OVERLAPPED`（同步时用 `FILE_USE_FILE_POINTER_POSITION`） | Windows 无 `pread` 语义 → 用 `OVERLAPPED.Offset` 实现；对 `FILE_APPEND_DATA` 打开的句柄写总是追加 |
| `pal_fd_seek` | `lseek` | `SetFilePointerEx` | Windows 对管道/控制台不支持 → `ESPIPE` |
| `pal_fd_sync` | `fsync`/`fdatasync` | `FlushFileBuffers` | 目录 fsync 在 Windows 无效（返回 0） |
| `pal_fd_stat_get` | `fstat` | `GetFileInformationByHandleEx` | `Uid/Gid` 填 0；`Ino` 用 `FileIndex` 近似 |
| `pal_fd_readdir` | `getdents64` | `FindFirstFileW/FindNextFileW` | cookie 语义差异 → shim 内部维护枚举游标 |
| `pal_path_open` | `openat` | `CreateFileW` | 无 `O_NOFOLLOW`（用 `FILE_FLAG_OPEN_REPARSE_POINT` 近似） |
| `pal_path_stat` | `statx`/`fstatat` | `CreateFileW`+`GetFileInformationByHandleEx` | 见上 |
| `pal_path_rename` | `renameat` | `MoveFileExW(MOVEFILE_REPLACE_EXISTING)` | 跨卷 → `EXDEV`（与 Linux 同） |
| `pal_path_link` | `linkat` | `CreateHardLinkW` | Windows 需 NTFS；FAT 返回 `ENOTSUP` |
| `pal_path_symlink` | `symlinkat` | `CreateSymbolicLinkW` | 需开发者模式 → `caps.PAL_CAP_HAS_SYMLINK` 探测 |
| `pal_path_set_times` | `utimensat` | `SetFileTime` | — |
| `pal_clock_time_get(MONOTONIC)` | `clock_gettime` | `QueryPerformanceCounter` | 精度 100ns |
| `pal_clock_time_get(REALTIME)` | `clock_gettime` | `GetSystemTimePreciseAsFileTime` | — |
| `pal_random_get` | `getrandom` | `BCryptGenRandom` | — |
| `pal_poll_oneoff` | `epoll_wait`（`EPOLLET\|EPOLLONESHOT`） | `WSAPoll`（socket）+ IOCP one-shot（文件/管道） | Windows 无统一 poll → shim 内部分类派发 |
| `pal_sock_*` | `socket/bind/listen/accept4/shutdown/send/recv` | `WSASocket/bind/listen/AcceptEx/WSAShutdown/WSASend/WSARecv` | `AcceptEx` 需要预先投递 |
| `pal_proc_exit` | `exit_group` | `ExitProcess` | — |
| `pal_args_*`/`pal_environ_*` | `auxv`/`environ`（宿主启动时快照） | `GetCommandLineW`/`GetEnvironmentStringsW` | 编码转换 |

### 7.7 PAL 的语义定位与多宿主成本（"WASI 风格抽象"到底指什么）

#### 7.7.1 同一个"打开文件"，三个世界的形状完全不同（实测对照）

| | Linux 原生（Go 标准库内部） | Windows 原生（Go 标准库内部） | **MyOS PAL（WASI 形状）** |
|---|---|---|---|
| 调用 | `syscall.Openat(dirfd int, path string, flags int, mode uint32)` → `openat`（`SYS_OPENAT = 257`） | `syscall.CreateFile(name *uint16, access, mode, sa, createmode, attrs, template)`（UTF-16 名） | `pal_path_open(dirfd int64, path *byte, pathLen uint64, oflags int32, mode int32, fdflags uint32, *fd int64)`（UTF-8） |
| 参数模型 | `int` 位掩码 `O_*` | 7 个独立参数 + `CreateDisposition` 枚举 | `oflags` + `lookupflags` + `fdflags`（WASI 三级） |
| 错误码 | Linux errno（如 `ENOENT=2`） | **Go 自造**：`ENOENT = ERROR_FILE_NOT_FOUND`，其余用 `APPLICATION_ERROR + iota`（`syscall/zerrors_windows.go:8-19`） | **PAL 自己的集合** `PAL_E*`（数值对齐 POSIX，语义由本文定义） |

> 对照最有力的一点：**Windows 版的 Go 干脆不用 Windows 错误码体系，而是自己造了一套 errno**（`syscall/zerrors_windows.go:8-19` 的 `APPLICATION_ERROR + iota`）。这证明"errno 语义"本身就不跨平台 —— 任何 ABI 都必须自己定义一套。
> 参照物 WASI 也一样：它自己有独立编号（`syscall/tables_wasip1.go`：`EACCES=2`、`EEXIST=20`、`ENOENT=44`），与 Linux 完全不同。

**所以"PAL 是 WASI 风格抽象"= 采用一套"为『宿主实现 ABI』而设计、平台中立的能力式接口"**，而不是照抄某个内核的系统调用表。

#### 7.7.2 "非 syscall 仿真"的三条可检验判据

| # | 判据 | 被否决方案（`pal_syscall6(trap, …)`）如何违反 |
|---|---|---|
| **J1** | ABI 文本中**不得出现任何宿主的 syscall 号或 API 名**（无 `SYS_*`、无 `CreateFileW`） | `trap=257` 就是 Linux 的 `openat` 号 → 出现在 ABI 里 |
| **J2** | 错误码用 PAL 自己的集合；宿主各写一张映射表（Linux: `errno→PAL_E*`；Windows: `GetLastError→PAL_E*`） | 若 ABI 规定"返回 Linux errno"，Windows 就必须伪造 Linux 的 errno 数值 |
| **J3** | 宿主实现里**不得出现"为了让另一个宿主的语义成立"的补丁** | 在 Windows 上模拟 `O_NOFOLLOW` 的 Linux 行为序列（打开→检查→重开）；而 PAL 用 `lookupflags` 表达"不跟随符号链接"，Windows 用 `FILE_FLAG_OPEN_REPARSE_POINT` **直接满足** |

**结论**：PAL = "一套中立的契约 + 每宿主一次忠实映射"；仿真 = "一套别人的契约 + 每宿主一次伪装"。前者随宿主增加而**线性**增长，后者是**指数级**的语义债务。

#### 7.7.3 实现分层：哪些代码跨宿主共享（这是成本的关键）

| 层 | 内容 | 共享性 | 规模（行） |
|---|---|---|---|
| **L0** ABI 头/常量/错误码 | `pal_abi.h`、`PAL_E*`、caps 位 | **100% 共享**（生成） | — |
| **L1** 通用框架 | fd 表（虚拟 fd ↔ 宿主句柄）、路径校验与规范化、参数检查、错误映射框架、日志 | **100% 共享**（Go 包 `pal/internal`） | ≈250 |
| **L2** 45 原语映射 | 每个原语调用本宿主 API | **宿主独有** | Linux ≈600 / Windows ≈1,500 |
| **L3** 事件后端 | `pal_poll_oneoff` | **宿主独有** | Linux（epoll）≈150 / Windows（WSAPoll+IOCP）≈400 |
| **L4** VKL 引擎 | io_uring / IoRing / IOCP / threadpool | **宿主独有** | Linux ≈300 / Windows ≈700 |
| **L5** VKL 逻辑 | 分区、reaper 池、批量、取消、策略、状态机 | **100% 共享** | ≈450 |

→ **共享面 ≈700 行**（L0+L1+L5）；**宿主机独有面**：Linux ≈1,050、Windows ≈2,600。这解释了 T2 的 2,800 行里"为什么大头在 Windows"：UTF-16 转换、句柄表、`WSAPoll`/IOCP、`GetLastError` 体系、IoRing 探测，都是 POSIX 宿主不需要的。

#### 7.7.4 POSIX 家族共享一份实现（后续宿主的成本摊销）

```
sdk/pal/
├── abi/                # L0：生成的头与常量（共享）
├── internal/           # L1：fd 表/路径/错误框架（共享）
├── posix/              # 45 原语 → syscall/x-sys（build tag: linux || darwin || freebsd || netbsd || openbsd）
│   ├── posix.go        #   共用实现
│   ├── events_epoll.go #   linux
│   └── events_kqueue.go#   darwin/bsd
├── windows/            # 45 原语 → Win32（UTF-16、句柄表、WSAPoll/IOCP）
└── wasi/               # 未来：与 WASI 一一映射（+200 行）
```
**含义**：Linux 与 macOS/BSD 共用 `posix/`，差异只在事件后端与少量 flag 映射。**Windows 是唯一"非 POSIX 家族"的宿主，所以它最重**。

#### 7.7.5 为什么不能用"每个宿主编一份 std.myx"来省掉 PAL（Option B 的三个致命问题）

| # | 问题 | 依据 |
|---|---|---|
| **B1** | **类型布局不一致**：模块按 `GOOS=myos`（linux 声明面）编译，宿主 std 是 host-native → `internal/poll.FD`、`os.file`、`syscall.Stat_t` 布局不同，按值使用即错位 | §1.9 |
| **B2** | **方法集差异**：`os.File.Fd()` 在 Linux 返回 `uintptr`、Windows 返回 `Handle`；`os.File` 的方法表达式/接口断言两侧不一致 | 上游源码 |
| **B3** | 出现第三个宿主（macOS）时，模块声明面仍是 linux，差异只会更多，且**每个宿主都要一份 std.myx**（模块要匹配多份声明面） | — |

→ **PAL 不是"额外开销"，而是"让一份模块二进制能安全运行"的必要抽象**。没有它，就必须退回"每宿主一份模块"——那就彻底违背 G1。

#### 7.7.6 新宿主接入成本表（G8 的量化）

| 宿主 | PAL L2 | 事件 L3 | VKL L4 | 其它 | 合计（新增行） |
|---|---|---|---|---|---|
| **Linux**（基准） | — | — | — | — | 0 |
| **Windows**（v1 目标） | +1,500 | +400 | +700 | 加载器读 PE 符号表 | **≈2,600** |
| macOS | +300（复用 posix） | +200（kqueue） | +300 | — | ≈800 |
| 其它 POSIX（FreeBSD…） | +300 | +150 | +300 | — | ≈750 |
| WASI（若需在 wasm 里跑） | +200 | 映射 | 无（同步即可） | — | ≈200 |
| 裸机/自研 OS | +1,200 | +300 | +500 | — | ≈2,000 |

**关键结论**：**除 Windows 外，后续宿主都在 200–800 行量级**。而且新增宿主时，`std.myx`、业务模块、加载器、VKL 逻辑（L5）、模块系统、热更、审计工具**全部不动**——这正是 P1/P2 原则（最大复用、最小修改）在多宿主维度上的体现。

#### 7.7.7 用一个具体例子收尾：`O_EXCL` 在三方如何成立

| 世界 | 实现方式 |
|---|---|
| Linux 原生 | `openat(..., O_CREAT\|O_EXCL, ...)` —— 内核原子保证 |
| Windows 原生 | `CreateFileW(..., CREATE_NEW, ...)` —— 内核原子保证 |
| **PAL** | ABI 只规定：`oflags` 含 `PAL_O_CREAT\|PAL_O_EXCL` 时，**必须原子地"不存在才创建"**，已存在返回 `PAL_EEXIST`。Linux 映射 `O_CREAT\|O_EXCL`，Windows 映射 `CREATE_NEW`。**两侧都是"直接满足"，没有任何一方伪装另一方** |

### 7.8 原语补充：`pal_proc_spawn`（v1 保留签名，返回 ENOSYS）

```c
/* v1 返回 -PAL_ENOSYS；v2 实现（Linux posix_spawn / Windows CreateProcessW） */
int32_t pal_proc_spawn(const char* path, char* const* argv, char* const* envp,
                       int32_t stdin_fd, int32_t stdout_fd, int32_t stderr_fd,
                       int64_t* pid_out, int32_t* err);
```
保留签名的理由：`std.myx` 的 `os/exec` 需要它才能编译；v1 运行时返回 `ENOSYS`（`os/exec` 自然报错，用户代码零改动）。

### 7.9 扩展机制（ABI 只增不改）

| 机制 | 规则 |
|---|---|
| 新增原语 | 追加函数 + 提升 `abi_version` 次版本；旧 shim 对未实现者返回 `-PAL_ENOSYS` → `std.myx` 侧走降级 |
| 新增 aio opcode | 追加枚举值；宿主未知 → `-PAL_ENOTSUP`；guest 降级同步（§8.10） |
| 新增能力 | 追加 `PAL_CAP_*` 位；旧宿主未置位 → guest 不用该能力 |
| 语义变更 | **禁止**。必须新原语 + 新名字 |

---

## 8. 虚拟内核层 VKL（虚拟内核 / 真异步文件 I/O）

### 8.1 问题与定位

**问题（实测）**：Go 原生在 Linux 上读文件是**同步阻塞**——`internal/poll/fd_unix.go:176` 的 `Pread` 直接 `syscall.Pread`，`Read`（`:141`）同理。一个 goroutine 读文件就会占住一个 OS 线程；10k 并发文件读 = 大量线程，调度器被拖垮。

**VKL 的定位**：把 `std.myx` 的文件 I/O 从"同步阻塞"改造为"提交—完成解耦"的真异步，并保持**对用户完全透明**（用户照常写 `f.Read()`）。

> 这正是最初需求的"全异步用户内核"落地：**内核对用户态系统调用任务的处理与结果返回解耦；等待载体不是内核线程，而是被挂起的 goroutine；用户看到的是同步写法。**
> VKL 之所以放在 `std.myx` 内部而不是 SDK：`std.myx` 就是我们的标准库实现，`os.File.Read` → `internal/poll` 这条链完全在我们手里 —— 因此能做到**透明拦截**（用户在模块里不需要改任何代码，也不需要 import 任何 SDK）。

### 8.2 三段式架构

```
┌─ 我的世界：std.myx（GOOS=myos）──────────────────────────────────────────┐
│  os.File.Read / internal/poll.FD.Read                                    │
│            │                                                             │
│            ▼                                                             │
│  ┌── VKL-guest（myos.dev/vk）────────────────────────────────────────┐   │
│  │  ① fd 分类 + 策略（sync / async）                                  │   │
│  │  ② 请求构造（opcode/fd/buf/off/flags）+ 批量                        │   │
│  │  ③ 取等待载体令牌（rt.NewWaiter）→ pal_aio_submit → rt.Park         │   │
│  │  ④ 语义保持：short read / offset / EINTR / O_APPEND / 顺序           │   │
│  │  ⑤ 降级：引擎不支持 → 回退同步 PAL 调用                             │   │
│  └────────────────────────────────────────────────────────────────────┘   │
└───────────────┬──────────────────────────────────────────────────────────┘
                │ ③ 跨命名空间：myos.dev/rt → 宿主；pal_aio_* → 宿主
                ▼
┌─ 宿主世界：app（GOOS=宿主）──────────────────────────────────────────────┐
│  rt（patch 04 导出）：NewWaiter / Park / Ready / Cancel / AioCaps         │
│      · Park 内部 runtime.gopark；Ready 内部 runtime.goready              │
│  PAL 的 vkernel 后端：pal_aio_create/submit/wait/cancel/wakeup           │
│      · 引擎：io_uring → IoRing → IOCP → threadpool（逐级降级）           │
│  reaper 池（1..min(GOMAXPROCS,8)，按 shard 绑定）                         │
└──────────────────────────────────────────────────────────────────────────┘
```

**为什么这样切分（三条都不可挪动）**：

| 归属 | 理由 |
|---|---|
| **park/ready 必须在宿主** | `gopark`/`goready` 是 runtime 内部函数（`runtime/proc.go:445`/`:481`），只有绑定原生运行时的宿主能安全调用。**这就是"内核线程之外的等待载体"的真正实现**：等待载体 = 被 `gopark` 挂起的 goroutine；唤醒载体 = 宿主 reaper |
| **策略必须在 guest** | 只有 guest 知道 `len(buf)`、当前 goroutine 能否挂起、fd 类型；放宿主会"白付一次提交再放弃" |
| **引擎必须在宿主** | io_uring/IoRing/IOCP 是宿主 OS 能力，guest 二进制不能引用 |

### 8.3 guest 半：`myos.dev/vk` 与 `myos.dev/rt` 的 API

```go
// myos.dev/rt（宿主提供）：等待载体
type Waiter uintptr                    // 不透明令牌，绑定当前 goroutine
func NewWaiter() Waiter
func Park(w Waiter)                    // 内部 runtime.gopark
func Ready(w Waiter, n int, errno int32)  // reaper 调用，内部 runtime.goready
func Cancel(fd int32) int32
func AioCaps() pal.AioCaps

// myos.dev/vk（std.myx 提供）：VKL 门面
func Read(fd int32, p []byte) (int, error)
func Pread(fd int32, p []byte, off int64) (int, error)
func Write(fd int32, p []byte) (int, error)
func Pwrite(fd int32, p []byte, off int64) (int, error)
func Fsync(fd int32) error
func SubmitBatch(reqs []pal.AioReq, waiters []rt.Waiter) (int, error)   // 批量
func SetMode(m Mode)                    // 运行期热切换（aioOff/aioOn/aioAuto）
```

**`user_data` 的语义（关键解耦）**：`user_data = uint64(waiter)`。shim **不认识 goroutine**，只搬运令牌；令牌由宿主 `rt.NewWaiter` 分配、`rt.Park/Ready` 使用。这就是"提交与结果解耦"的 ABI 表达。

### 8.4 waiter 状态机（防丢失唤醒，与抢占的交汇点）

**场景**：goroutine 已 `pal_aio_submit` 提交请求，正准备 `Park`；此时 reaper 已收到 CQE 并调用 `Ready`。若 `Ready` 先发生而 `Park` 后到，goroutine 会**永久挂起**。

**设计：CAS 状态机**

```
状态： Idle(0) → Armed(1) → Parked(2) → Done(3)

提交前： CAS(Idle → Armed)                 失败 = 令牌复用错误（panic）
提交成功后 Park：
    if CAS(Armed → Done)  { return 立刻读结果 }        // Ready 已抢先
    CAS(Armed → Parked); gopark()                       // 真正睡
reaper 的 Ready(w, n, errno)：
    store result
    CAS(Armed → Done)   成功 → 不唤醒（Park 会自己看见）
    CAS(Parked → Done)  成功 → goready(g)
任意时刻 Cancel：  CAS(* → Done) 成功 → 拒绝后续 Ready
```
**要点**：`Park` 与 `Ready` 都必须走 CAS；任一方先到都不丢事件。抢占若发生在"提交后、park 前"，状态是 `Armed`，抢占只是把 g 放回 runq，恢复后继续走 park 逻辑 → 安全。

### 8.5 宿主半：引擎探测与提交

| 优先级 | engine | 探测方式 | 覆盖 opcode |
|---|---|---|---|
| 1 | `io_uring` | `io_uring_setup` 成功；读 `/proc/sys/kernel/io_uring_disabled` 为 0 | 文件全组 |
| 2 | `ioring` | `GetProcAddress(kernelbase,"CreateIoRing")` 非空且 `CreateIoRing` 成功（Win11 22000+/Server 2022+） | 文件全组 |
| 3 | `iocp` | `CreateIoCompletionPort` | 文件（`OVERLAPPED`）；后续 socket |
| 4 | `threadpool` | 恒可用（固定池，默认 4） | 全部（同步调用包装成 CQE） |
| — | `none` | 仅 `--aio=off` | 无（guest 全同步） |

**提交路径（io_uring）**：填 SQE → `io_uring_enter(SUBMIT)` → 返回 `accepted`；`flags & PAL_AIO_LINK` 用 `IOSQE_IO_LINK`；`PAL_AIO_APPEND` 用 `RWF_APPEND`（不支持则降级同步）。

**完成路径**：reaper 调 `pal_aio_wait(ctx, shard, …, timeout)` → `io_uring_enter(GETEVENTS)` → 逐个 `rt.Ready(user_data, result, errno)`。

### 8.6 reaper 弹性池与 threadpool 兜底

```
初始：1；上限：min(GOMAXPROCS, 8)；下限：1（否则完成事件无人收割）
指标（atomic，无锁）：aioInFlight / reapBacklog / reaperIdle / reaperBusy
驱动：SDK 的 10ms ticker goroutine（**不是 sysmon**——sysmon 在 runtime 内部无挂接点）
扩容：reapBacklog > reaperBusy*64  或 (reaperIdle==0 && aioInFlight 持续增长)
缩容：reaperIdle > 1 && aioInFlight < 阈值持续 1s → pal_aio_wakeup(shard)
     （io_uring 用 IORING_OP_NOP；IOCP 用 PostQueuedCompletionStatus 投 WAKEUP CQE）
```

**threadpool 兜底（"异步是 ABI 语义，不是对硬件的要求"）**：无内核异步能力的宿主用固定线程池执行同步 PAL 调用并投递 CQE。它不能让"每个 IO 不占线程"，但保证：① guest 路径不变；② 并发由池大小限流；③ 引擎可后续替换而**不改 guest**。

### 8.7 CQ 分区（消除惊群与竞争）

- v1 默认：`shards = min(GOMAXPROCS,8)`，`shard = hash(waiter) % shards`，**每个 shard 绑定一个 reaper** → 无竞争、无惊群。
- 为什么不用"共享一个 CQ + 多 reaper"：io_uring 的多线程 `GETEVENTS` 会竞争同一 CQ；`GetQueuedCompletionStatusEx`（批量）允许多线程同时收割同一端口（"只唤醒一个"只对 `GetQueuedCompletionStatus` 成立）。分区从根上消除该问题。
- roadmap v4：**每 P 一个 ring**（submit 走本 P SQ，reaper 与 P 绑定），分区是其过渡形态。

### 8.8 策略：三档开关 + 四因子

```go
// ① 编译期默认
const defaultAioMode = AioAuto
// ② 启动期：环境变量 / Options
//    MYOS_AIO=off|on|auto ; MYOS_AIO_ENGINE=io_uring|ioring|iocp|threadpool ; MYOS_AIO_THRESHOLD=bytes
// ③ 运行期：vk.SetMode / POST /aio/mode （atomic 热切换）

func useAIO(kind fdKind, n int64, fd int32) bool {
    switch vk.mode.Load() {
    case AioOff:  return false
    case AioOn:   return kind == fdRegular && canPark() && vk.engine != engineNone
    }
    // auto：
    if vk.engine == engineNone            { return false }
    if kind != fdRegular                  { return false }   // ABI 通用，但 v1 只对文件启用
    if !canPark()                         { return false }
    if n >= vk.threshold.Load()           { return true }    // ① 尺寸摊销
    if vk.inflight.Load() >= vk.shards*32 { return true }    // ② 高并发省线程
    if vk.fdPending(fd) > 0               { return true }    // ③ 同 fd 已有在飞 → LINK 边际≈0
    if vk.blockedM.Load() > 2             { return true }    // ④ 已有线程被同步 IO 拖住
    return false
}

func canPark() bool {          // 四判据
    gp := rt.Getg(); if gp == nil || gp.M == nil { return false }
    if gp.M.P == 0            { return false }   // 无 P（系统栈/调度器内部）
    if gp.M.LockedInt != 0    { return false }   // LockOSThread 的 g 不可挂起
    if gp.M.PalDepth != 0     { return false }   // 正处在 PAL 调用内
    if inSystemStack()        { return false }
    return true
}
```

**阈值来源（裁决见 §16.2 D-19）**：
- **主路径 = 启动期一次标定**：对 4KB/16KB/64KB/256KB/1MB 各 200 次，比较"同步 PAL 调用"与"VKL 异步"的 P50，取首个异步更快的尺寸；结果写入 `release-state.json` 复用；`--no-calib` 用默认 64KB。
- **可选慢速自适应（V3 引入，默认关，`MYOS_AIO_ADAPT=1`）**：每 10s 比较两路 P50，比值越界才调阈值（×2 / ÷2），区间 [4KB,4MB]，带迟滞。

### 8.9 边界与自举悖论

| 边界 | 规则 |
|---|---|
| futex / sema | **永不走 VKL**。`gopark` 的底层等待依赖 futex；等待机制不能用自己的上层抽象实现自己 |
| socket | v1–v3 继续走宿主 netpoller（`pal_poll_oneoff`）；V4 才并入 VKL |
| 目录操作 | v1 同步；V3 提供 `READDIR/STAT/FSTAT` 异步 |
| stdin/stdout/tty | 恒同步（`fdKind` 分类决定） |

### 8.10 语义契约（VKL 必须与 `internal/poll` 逐条对齐）

| # | 契约 | 规格 |
|---|---|---|
| 1 | short read/write | 返回实际字节数，`n < len(buf)` 合法；调用方循环 |
| 2 | offset | `Read/Write` 用 fd 当前位置（由 fd 表维护）；`Pread/Pwrite` 显式偏移、不改位置；`offset<0` 表示用当前位置 |
| 3 | `O_APPEND` | 引擎不支持原子追加 → 该请求**降级同步**（正确性优先） |
| 4 | EINTR | 宿主内部重试；guest 不感知 |
| 5 | deadline | 常规文件不支持（返回 `ErrNoDeadline`，与 Windows 原生一致）；socket 由 netpoller 管 |
| 6 | `close` 与在飞 | 先 `pal_aio_cancel(fd, 0)`，**等待该 fd 全部 CQE 收割完再返回**（比原生 Linux 更严格，入差异登记表） |
| 7 | buf 生命周期 | 调用方 `runtime.KeepAlive(buf)` 到返回；GC 不移动堆对象；**栈 buf 自动降级同步** |
| 8 | 顺序 | 同 fd 默认保序（`PAL_AIO_LINK`）；跨 fd 无保证 |
| 9 | 取消 | 尽力而为；**CQE 仍可能返回成功**，以 CQE 为准 |
| 10 | multi-shot | 收到 `CQE_MORE` 表示请求仍有效；不得重复提交同一 waiter |
| 11 | 结果消费 | 每个 waiter 恰好消费一次结果（状态机保证） |
| 12 | 错误映射 | 宿主 errno → `PAL_E*` → `syscall.Errno`；`errors.Is` 判定与原生一致（§13.3 逐项验证） |

### 8.11 与其它子系统的交汇

| 子系统 | 交汇点 | 规则 |
|---|---|---|
| 模块 | 模块不可见 VKL（透明） | 模块退出时其在飞 I/O 随 goroutine 结束被 cancel |
| 热更 | VKL 状态在 `std.myx`（bootstrap，不热更） | 旧代际程序的 in-flight 由 `rt.Cancel` 收尾 |
| 抢占 | 见 §8.4 状态机 | 抢占可发生在"提交后、park 前" |
| 内存 | 无（VKL 不接触 GC/arena） | buf 生命周期见契约 7 |
| 诊断 | `/health` 暴露 `aio: {engine, shards, inflight, backlog}` | 便于运维观察 |

### 8.12 验收（G6）

| 用例 | 期望 |
|---|---|
| A1 10k goroutine 各读 1MB | `runtime/metrics` `/sched/threads:threads` ≤ `GOMAXPROCS+8` |
| A2 单线程 10 万次 4KB 读，`auto` vs `off` | 差异 ≤10%（阈值标定生效） |
| A3 突发 10k CQE | CQE→`goready` P99 < 100µs |
| A4 `close` 时有 3 个在飞 | 全部取消或完成，不崩溃、不泄漏 |
| **A5 同步/异步等价** | `MYOS_AIO=off` 与 `=on`、`=auto` 跑同一负载，**输出逐字节相同**（这是 VKL 最强的测试） |
| A6 丢失唤醒压测 | 提交与 park 之间注入 0–100µs 随机延迟 ×10⁶，无永久挂起 |

### 8.13 可扩展机制（不返工的关键）

**(a) opcode 只增不改**（enum 见 §7.2）：guest 遇未实现 opcode → 降级同步；宿主遇未知 opcode → `-PAL_ENOTSUP`。**ABI 今天完整，实现可以一年年加。**

**(b) 新增一种异步能力 = 加三项，不改既有代码**：

| 扩展点 | 位置 |
|---|---|
| ① opcode + 语义条目（同步实现、构造 req、结果解释、所需 caps） | `std/vk/opcode_table.go` |
| ② 宿主后端映射 | SDK `pal/aio_<engine>.go` |
| ③ conformance 用例 | `testdata/conformance/` |

**(c) 降级矩阵**：

| 场景 | 行为 |
|---|---|
| 宿主无引擎（老内核 / seccomp 禁 io_uring / 旧 Windows） | `engine=threadpool` → 语义完整、限流；或 `--aio=off` 全同步 |
| 缺某 opcode | 该 opcode 同步，仅性能差异 |
| guest 新、宿主旧 | caps 缺字段视为 0；opcode 未知即降级 |
| 宿主新、guest 旧 | 宿主只实现旧 opcode 路径即可 |

**(d) 路线图（每步独立验收）**

| 阶段 | 内容 | 验收 |
|---|---|---|
| **V0** | ABI 冻结 + `engine=none/threadpool` + guest 骨架 + 三档开关 + 标定框架 | 行为与无 VKL 完全一致（A5） |
| **V1** | 文件 opcode + io_uring + 分区 + 弹性 reaper + 批量 + 取消 | A1–A4、A6 |
| **V2** | Windows：IoRing → IOCP；同一批用例 | 同一 `std.myx` + 同一批模块通过 V1 |
| **V3** | 目录 opcode（READDIR/STAT/FSTAT）+ multi-shot + 慢速自适应 | 目录密集场景线程数下降 |
| **V4** | 网络 opcode + 与 netpoller 统一 + 每 P 一 ring | socket 并发模型统一 |
| **V5** | `EXEC` | 视需求 |

---

## 9. 抢占式调度

### 9.1 结论：抢占**零实现**（与早期设计的分野）

| 版本 | 运行时归属 | 抢占怎么做 |
|---|---|---|
| 早期（v2） | guest 自带 runtime | 必须自建 `pal_thread_interrupt`/`resume`、Linux 用信号 handler 模拟 SuspendThread、自建 `asyncPreempt` 注入、`palDepth` 保护 shim |
| **本文** | **宿主原生 Go 运行时** | **Go 自己的抢占原封不动生效** |

**唯一前提**：模块代码是普通 Go 代码、跑在宿主同一个运行时上。抢占对"哪个模块的代码"完全无感。

### 9.2 完整机制（两层，源码级）

**第一层：sysmon retake（协作式 / 安全点）**

| 要素 | 事实 | 出处 |
|---|---|---|
| 时间片 | `forcePreemptNS = 10 * 1000 * 1000`（10ms） | `runtime/proc.go:6628` |
| 触发 | `sysmon` 周期调 `retake(now)` | `runtime/proc.go:6630`、`:6664` |
| 手段 | 给目标 g 打 `stackPreempt` 哨兵（不打断执行） | `preemptone`/`preemptall` |
| 生效点 | 该 g 下次执行**函数序言/栈扩张检查**时自行让出 | `morestack` 路径 |
| 局限 | g 长时间在无 safepoint 的循环里 → 拦不住 | 需第二层 |

**第二层：信号驱动的异步抢占**

```
sysmon
 └─ preemptM(mp)                                   runtime/preempt.go
     └─ signalM(mp, sigPreempt)                     signal_unix.go:386
         │  Linux: sigPreempt = _SIGURG            signal_unix.go:74
         │  Windows: 不用信号，SuspendThread        os_windows.go:1148-1235
         ▼
     目标线程在任意指令点被信号打断 → sigtrampgo → sighandler
         └─ if sig==sigPreempt && preemptMSupported && debug.asyncpreemptoff==0
              doSigPreempt(gp, c)                   signal_unix.go:448
                ├─ canPreemptM(mp)                  preempt.go
                │    mp.locks==0 && mp.mallocing==0 && mp.preemptoff=="" &&
                │    mp.p.status==_Prunning && mp.curg!=nil && 状态!=_Gsyscall
                ├─ isAsyncSafePoint(gp, pc, sp, lr)  preempt.go
                │    · mp.curg==gp；mp.p!=0 且 canPreemptM
                │    · sp 距栈底 ≥ asyncPreemptStack
                │    · 不在 systemstack / 不在 secret 区
                └─ pushCall(asyncPreempt, resumePC)  → 改 RIP/RSP
         ▼
     信号 handler 返回 → 内核按改写后的上下文恢复 → 直接跳进 asyncPreempt
         ▼
     asyncPreempt(asm) 保存全部 GP/FP 寄存器到 g 栈     preempt_amd64.s
         └─ asyncPreempt2()                          preempt.go:317
              ├─ GC 需要 → preemptPark
              └─ 否则 gopreempt_m(gp)                proc.go:4361 → g 回 runq、P 交出
         ▼
     该 g 再次被调度时从保存的寄存器恢复 → 回到 resumePC 继续执行
```

**Windows 等价路径**：`os_windows.go:1148-1235` 的 `preemptM`：`DuplicateHandle` → `lock(suspendLock)` → `SuspendThread`（**异步**）→ `GetThreadContext`（**阻塞直到真挂起**）→ 同样 `canPreemptM`+`isAsyncSafePoint` → `c.PushCall(targetPC, resumePC)` → `SetThreadContext` → `ResumeThread`（`preemptMSupported=true`，`:1147`）。

### 9.3 为什么在我们的架构里天然正确（完整性所在）

| 环节 | 依赖 | 我们的保证 |
|---|---|---|
| 抢占由谁做 | 宿主进程的 sysmon / 信号处理 | 宿主是原生 Go 程序，机制真实存在 |
| `isAsyncSafePoint` 查 PC 属于哪个函数 | `findfunc(pc)` 遍历 **`firstmoduledata` 链表**（`runtime/symtab.go:866`） | 模块加载时 `addmoduledata` 挂链（§1.6）+ `lastmoduleinit` 调 `modulesinit()`（§10.3 步骤 8） |
| 栈回溯 / `pcvalue` | 模块自己的 `pclntab`/`ftab` | 随 moduledata 一起注册 |
| 注入点改写 | 只改 RIP/RSP | `pushCall`/`set_rip` 是宿主 runtime 的事 |
| GC 安全点 | 同上 | 同上 |

**结论：只要模块通过 `addmoduledata` + `lastmoduleinit` 正确注册，抢占对所有模块代码 100% 生效，不需要我们写一行代码。**

### 9.4 为什么不再需要 `palDepth` 之外的保护

早期 `palDepth` 的作用是"防止抢占点落在 shim 持有的**宿主原生锁**里"——那时 shim 是 C/汇编，被抢占后锁无法释放。

本文的 shim/SDK **全是普通 Go 代码**。Go 抢占对"持有 Go 锁的 goroutine"完全安全：g 被放回 runq，锁仍被它持有，恢复后继续用。→ **`pal_*` 调用期间可被抢占**，反而降低延迟。`palDepth` 仅保留为 `canPark` 的判据之一（§8.8），不再用于阻止抢占。

### 9.5 新架构特有的 6 个风险与设计

| # | 风险 | 等级 | 设计 |
|---|---|---|---|
| **R1** | VKL 丢失唤醒（提交后、park 前被抢占/被唤醒） | 高 | §8.4 的 `Idle→Armed→Parked→Done` CAS 状态机；作为发布前置测试（A6） |
| **R2** | 信号命名空间冲突：宿主占用 `SIGURG`（抢占）/`SIGPROF`/`SIGSEGV·BUS·FPE·ILL`（故障→`recover` 依赖）/`SIGPIPE`/`SIGQUIT` | 高 | `os/signal` 走 `rt.SignalNotify` **白名单**（`SIGINT/SIGTERM/SIGHUP`）；黑名单返回 `ErrSignalReserved`；宿主内一个 signal broker 分发（引用计数） |
| **R3** | 模块 `init()` 阻塞 → 加载器卡死（`doInit` 同步执行） | 中 | 看门狗 `InitTimeout`（默认 15s）：`doInit` 在独立 goroutine 跑，超时 → 标记 `failed`、继续加载其它模块 |
| **R4** | `GODEBUG=asyncpreemptoff=1` 静默关闭异步抢占（源码判定里就有，`signal_unix.go:448/691/1397`） | 中 | 启动检测 → **默认拒绝启动**（需 `--allow-asyncpreemptoff` 显式放行）；`/health` 输出 `async_preempt:on/off` |
| **R5** | 多模块下 `findfunc`/`activeModules` 线性扫描（O(模块数)，`symtab.go:362/607/866`） | 中 | `--max-modules` 默认 64；基准退化 >20% 则下调；v6 可在加载器侧维护"pc 区间→模块"跳表（不改 runtime） |
| **R6** | 模块内 `LockOSThread` + 长计算 | 中 | 允许但审计告警（`myos-audit deps` 检测），`/modules` 输出 `locked_threads` |

### 9.6 验收（可直接写成测试）

| # | 用例 | 期望 |
|---|---|---|
| P1 | `GOMAXPROCS=1` + `for{}` + 计数 goroutine | 10ms 量级被抢占（目标 <50ms） |
| P2 | VKL 提交与 park 之间注入 0–100µs 延迟 ×10⁶ | 无丢失唤醒 |
| P3 | 抢占点分别落在 ①模块代码 ②std.myx 代码 ③SDK 代码 | 三种情形均正确抢占并恢复（长算例校验结果） |
| P4 | 模块 `init(){for{}}` | 15s 后隔离，其它模块正常，`/modules` 显示 `failed` |
| P5 | `signal.Notify(c, syscall.SIGURG)` / `SIGTERM` | 前者 `ErrSignalReserved`；后者正常 |
| P6 | 64 模块 × findfunc/抢占压测 | P99 退化 ≤20% |
| P7 | Windows `SuspendThread` 路径（同 P1–P3） | 与 Linux 同等通过 |
| P8 | `GODEBUG=asyncpreemptoff=1` 启动 | 拒绝启动（除显式放行）；`/health` 显示 `off` |

### 9.7 记账（`entersyscall` 的角色）

| 线程 | 记账方式 | 说明 |
|---|---|---|
| 业务 goroutine（异步路径） | `gopark` → `_Gwaiting` | 这正是"异步省线程"的调度器层表达：g 挂起、m 自由 |
| 业务 goroutine（同步路径） | `entersyscall` → `_Gsyscall` | m 陪着睡 |
| reaper | **自动** `_Gsyscall` | reaper 调 `pal_aio_wait`，SDK 用 `syscall.Syscall6` 实现 → `syscall` 包内部自动 `entersyscall`（`syscall/syscall_linux.go:73`），**无需手写** |

> `entersyscall` 的角色因此收缩为：**只剩 reaper 与真正的同步阻塞调用**。这与最初方案的判断一致。

---

## 10. 模块加载器与模块系统

### 10.1 加载器组成（纯 Go，≈900 行）

| 组件 | 职责 | 规模 |
|---|---|---|
| ELF 解析 | `debug/elf` 读 program/section headers；校验 `ET_DYN`/`EM_*`/`PT_DYNAMIC`/`.dynsym`/`.rela.dyn` | 120 |
| 映射器 | 预留 + 分段提交（W^X：`.text` RX、`.data` RW、`.got` RW→RO）；Linux `mmap`/`mprotect`，Windows `VirtualAlloc`/`VirtualProtect` | 220 |
| 重定位器 | `R_X86_64_RELATIVE/ABS64/GLOB_DAT/JUMP_SLOT/NONE`、`R_AARCH64_*`；不支持的 reloc 类型 **拒绝加载** | 180 |
| 符号表 | 读自身 `.symtab` 建 `hostSyms`（Linux `os.Executable()`+`debug/elf`；Windows `debug/pe` COFF）；读 `std.myexport` 建 `stdSyms` | 150 |
| 解析器 | 三命名空间规则（§4.4）；失败即报 `module incomplete: <name>` | 80 |
| 注册桥 | 调 `MyosAddModuleData` → `MyosLastModuleInit` → `MyosDoInit`（patch 04 的稳定导出） | 60 |
| Registry/Supervisor | §10.2、§10.8 | 90 |

### 10.2 状态机与代际封存（替代"卸载"）

```
        ┌──────────┐  load v1  ┌───────────┐  load v2   ┌───────────────┐  load v3
        │ (absent) │──────────▶│  CURRENT  │───────────▶│ CURRENT+PREV  │──────────▶ +RETIRED
        └──────────┘           └───────────┘            └───────────────┘
                                     ▲                          │ rollback
                                     └──────────────────────────┘
```

| 规则 | 内容 |
|---|---|
| R1 | 每个模块名最多 2 个可服务代际（CURRENT/PREV）；第 3 代把最老者移入 RETIRED |
| R2 | **RETIRED 永不释放**（§1.6：`moduledata` 只增不删） |
| R3 | 同名同版本禁止二次加载（`pluginpath` 查重由 `runtime/plugin.go:34-45` 强制） |
| R4 | `retire` 仅在 `active_services==0 && inflight_calls==0` |
| R5 | ABI 中不存在 unload；"卸载" = Registry 摘除条目 |
| R6 | `quarantine_budget_bytes`（默认 512MB）超限 → 拒绝加载（`-PAL_EQUARANTINE_FULL`），要求蓝绿重启 |

### 10.3 加载流程（10 步，每步有失败语义）

```
load(path):   /* 全程持 loader.mu（全局串行，§19.1.F7） */
 1. 打开并解析 ELF；校验 ET_DYN/Machine/PT_DYNAMIC/.dynsym/.rela.dyn     失败→ 返回错误（无副作用）
 2. 计算映射范围，预留地址空间（PROT_NONE / MEM_RESERVE）                失败→ 回滚预留
 3. 分段提交并设权限（W^X）                                              失败→ 回滚全部
 4. 应用重定位（相对基址）                                               失败→ 回滚
 5. 符号解析（三命名空间）；未解析 → 记录并 **unmap** 返回错误            ← 关键：此时尚未 addmoduledata
 6. 填 GOT（把解析到的地址写入模块 GOT 槽）                              失败→ 回滚
 8. 调 MyosLastModuleInit()：pluginpath 查重/区段重叠检查/建 typemap/注册 itab/modulesinit() → 返回 inittasks
    （pkghashes 在 myosmodule 构建中被抑制，版本一致性由 §19.1.F1 的自研元数据保证）
 8. 调 MyosLastModuleInit()：pluginpath 查重/区段重叠检查/pkghashes 校验/
    建 typemap/注册 itab/modulesinit() → 返回 inittasks
 9. 调 MyosDoInit(inittasks)（带 InitTimeout 看门狗）→ 跑模块所有 init()
10. 构建导出索引；返回 handle（含 base/pluginpath/exports）
```

**失败语义**：第 1–6 步失败可安全 `unmap`；**第 7 步之后永不 unmap**（§1.6）。

### 10.4 符号解析算法（唯一一条规则 + 例外）

> **待实测确认（§19.2.F11）**：`.dynsym` 中 Go 符号的实际名字可能带 ABI 版本后缀（`·abi0`）或走 `.gnu.version` 节。M0 的首个验收项就是 dump 未定义符号名并与宿主 `.symtab` 逐字比对；若存在后缀/版本节，把规则固化到本节的实现说明中（当前假设：逐字匹配）。

```go
func resolve(name string) (uintptr, error) {
    switch {
    case strings.HasPrefix(name, "runtime.") ||
         strings.HasPrefix(name, "internal/runtime/"):
        return hostSyms[name]                      // 宿主运行时
    case strings.HasPrefix(name, "myos.dev/") && !strings.HasPrefix(name, "myos.dev/vk"):
        return hostSyms[name]                      // SDK（loader/service/rt/aio）
    default:                                        // 标准库 + myos.dev/vk + 第三方
        if a, ok := stdSyms[name]; ok { return a, nil }
        if a, ok := sharedSyms[name]; ok { return a, nil }   // 共享模块（§5.5）
        return 0, fmt.Errorf("module incomplete: %s", name)
    }
}
```

**`hostSyms` 的来源**（§1.4 的用法）：app 启动时解析自身可执行文件——
- Linux：`os.Executable()` → `debug/elf` → `.symtab`/`.strtab` → `map[name]uintptr`；
- Windows：`debug/pe` 读自身 COFF 符号表；若该 Go 版本 PE 符号表不完整 → 回退到构建期生成的 `hostsyms` 文件（`myos-audit hostsyms -o dist/hostsyms`，用 `//go:embed` 带入）。

### 10.5 类型身份（不可绕过）

| 事实 | 后果 | 规则 |
|---|---|---|
| 模块与 `std.myx` 都按 `GOOS=myos` 编译 | 两侧类型定义来自同一套 GOROOT 声明 → 布局一致、`*_type` 同一 | 标准库类型可跨模块自由使用 |
| 每模块自带的第三方库各有一份 `*_type` | 两个模块的 `libfoo.T` 互不兼容 | 需共享 → 做成共享模块（§5.5） |
| `pkghashes` 只校验版本、不合并类型 | — | 发布包整体原子升级（std + modules + app 同版本） |

**跨版本 `State` 约束**：`Migrate` 的 State 类型必须来自 `std.myx` 或双方共依赖的共享模块；否则接口断言失败。框架提供 `service.JSONState`（`[]byte`）兜底。

### 10.6 交互纪律：`tag` / `iso` / `val`

| 档 | 语义 | 框架 API | 强制手段 |
|---|---|---|---|
| `tag` | Service 句柄：只能发消息，不能读状态 | `Ref[T]` 只导出 `Send/Ask/Close` | 类型设计 |
| `iso` | 独占可变，发送即**转移所有权** | `mailbox.Send(owned *T)` 内部清零 | `-tags myos_race_send` 下二次访问 panic（测试期） |
| `val` | 不可变，可自由共享 | `freeze.Snapshot` 只读视图 | 约定 + 审计（告警跨模块可变全局） |

### 10.7 `release apply` 协议（10 阶段 + 回滚）

`release.toml`：

```toml
[release]
version = "2026.12.11-1"
quarantine_budget_bytes = 536870912
fs_root = "/var/lib/myos/fs"

[bootstrap]
std = "std.myx"
version = "0.9.0"           # 必须与 SDK/build-id 一致

[[module]]
name = "feat"
path = "modules/feat_v2.myx"
version = "1.3.0"
required = true             # false 时该模块失败不影响整体
```

| # | 阶段 | 动作 | 失败 → |
|---|---|---|---|
| 1 | `PREPARE` | 校验 toml/文件存在/SHA-256/预算 | ABORT（无副作用） |
| 2 | `DIFF` | 对比 Registry：`{load, keep, unsupported}` | ABORT |
| 3 | `TOPOSORT` | 按 `deps` 排序；环 → 报错 | ABORT |
| 4 | `OPEN` | 对每个 load 项执行 §10.3 步骤 1–9（**全部先打开，不切换**） | `ROLLBACK_OPEN` |
| 5 | `PREPARE_STOP` | 对将迁移的 Service 发 `PrepareStop` | `ROLLBACK_OPEN` |
| 6 | `INSTANTIATE` | 用新模块 `Lookup("NewService")` 建实例 | `ROLLBACK_OPEN` |
| 7 | `MIGRATE` | 逐个 `Migrate(oldState)` | 该 Service `ROLLBACK_SERVICE` |
| 8 | `COMMIT` | 原子切换 Registry 的 current/prev；**邮箱不换** | — |
| 9 | `START` | `new.Start(ctx)` | `ROLLBACK_COMMIT`（切回 prev） |
| 10 | `FINALIZE` | 旧代际收尾、标记 PREV、写 `release-state.json` | 告警，不阻塞 |

**"换处理器不换邮箱"**：Service 的邮箱是框架持有、与模块名绑定的持久队列；`COMMIT` 只切换 `current` 实例指针，邮箱对象不变 → 迁移窗口零消息丢失、因果序天然保持。

**回滚**：任一阶段失败按上表反向执行；`COMMIT` 后失败 → 切回 `prev`，**不 unmap**。业务观察到"apply 失败 + 服务未中断"。

### 10.8 Supervisor 与熔断

| 策略 | 语义 |
|---|---|
| `one_for_one` | 单个 Service 崩溃 → 仅重启该 Service（用 `current` 版本重新实例化，即"崩溃即升级"） |
| `one_for_all` | 一个崩溃 → 重启本组全部 |
| `rest_for_one` | 一个崩溃 → 重启它及其后注册的 |
| `RestartPermanent/Transient/Temporary` | 总是/异常时/从不重启 |

**熔断**：同一 Service 60s 内重启 >5 次 → 标记 `failed`，暂停该模块的消息路由（返回 `-PAL_EBUSY`），`pal_log_write("supervisor_crashloop", name)`。

**隔离级别声明**：panic 级（`recover` + Supervisor），**不是内存级**。共享堆意味着数据竞争写坏内存无法隔离；需要硬隔离只能多进程（多个 app 实例 + 前置 LB）。

### 10.9 管理通道（admin）

```
GET  /health          → {status, abi, caps, aio:{engine,shards,inflight,backlog}, async_preempt}
GET  /modules         → [{name, current, prev, retired[], services, inflight, locked_threads, failed}]
POST /apply           body=release.toml → 202 {apply_id}
GET  /apply/{id}      → {phase, ok, log[], drained_in_ms}
POST /rollback        → {name}
POST /aio/mode        → {mode:"off|on|auto", threshold?}
GET  /dump?kind=goroutine|heap|threads
```
**认证**：`--admin-token=<file>`（默认自动生成 32 字节随机并打印到 stderr 一次）；POST 需 `Authorization: Bearer`；无 token 时仅允许 loopback + 仅 GET。

### 10.10 模块侧框架 API（`myos.dev/service`，宿主提供）

```go
package service

type Context interface {
    Done() <-chan struct{}
    Logger() Logger
    Registry() Registry          // 查询其他模块版本/能力
}

// 可选实现；不实现也能热更（只是没有状态交接）
type Service interface {
    Start(ctx Context) error
    Stop(ctx Context) error
    Migrate(old any) (any, error)
}

// 便捷入口（可选）：内部处理优雅退出、接管、状态交接
func Serve(addr string)                 // http 服务 + 信号处理
func Run(spec Spec)                     // 完整生命周期

// 跨模块通信（tag/iso/val 三档）
func Lookup(name, sym string) (any, error)
type Ref[T any]  struct{ /* Send/Ask/Close */ }
type Mailbox[T any] struct{ /* Send/Recv */ }

// 信号（白名单，§9.5 R2）
func Notify(c chan<- Signal, sigs ...Signal) func()
```
**约定**：模块必须导出 `NewService func() service.Service` **仅当**需要被 Supervise；纯 `init()` 型模块不需要任何导出符号。

---

## 11. 启动与运行机制

### 11.1 启动时序（S0–S8，每步失败语义）

| 步 | 动作 | 失败语义 |
|---|---|---|
| **S0** | 宿主进程启动：Go 运行时初始化 → `main.main` → `loader.New(opts)` | 参数非法 → 退出码 78 |
| **S1** | **SDK 自举**：读自身 `.symtab` 建 `hostSyms`；校验构建禁令 B1–B5；解析 options；初始化日志 | 缺 `.symtab` → 78 + 提示"请勿使用 `-ldflags=-s`" |
| **S2** | **PAL 初始化**：探测引擎（io_uring/IoRing/IOCP）、建 VKL 上下文（shards）、设路径根、建 fd 表（0/1/2→标准流） | 引擎不可用 → 降级 threadpool（不阻塞） |
| **S3** | **加载 `std.myx`（bootstrap，必须最先）**：§10.3 步骤 1–9 | 版本四项校验失败 → 78 |
| **S4** | **注册 `stdSyms`**：读 `std.myexport` 的 `[provided-packages]`/`[defined-symbols]`，并校验 `build-id` 与 `std.myx` 一致 | 不一致 → 78 |
| **S5** | **VKL 启动**：调 std.myx 导出的 `myos_vk_init(rtHandle, caps)` → 完成阈值标定（`--no-calib` 跳过） | 标定失败 → 用默认阈值 + 告警 |
| **S6** | **加载业务模块**：读 `release.toml` → 拓扑排序 → 逐个 §10.3；`InitTimeout` 看门狗生效 | 单模块失败不影响其它（`required=true` 则整体 1） |
| **S7** | **运行**：对各模块调 `service.RegisterProgram(main)` 注册进来的 func 值（新 goroutine，即模块的 `func main()`）；启动 reaper 池；启动 admin；进入 watch | 模块 panic → `recover` + Supervisor |
| **S8** | **热更循环**：`POST /apply` 或目录变化 → §10.7 十阶段 | 回滚语义见 §10.7 |

**为什么 `std.myx` 必须最先**：模块的标准库符号只能在 `stdSyms` 建立后解析（S4）。加载器在 S6 前若发现 `stdSyms` 为空 → 直接拒绝（`std not bootstrapped`）。这不是约定，是符号解析的必然。

### 11.2 进程内运行视图

```
app 进程
├── 宿主世界：Go 运行时（GMP/GC/sysmon/抢占/netpoller/arena）+ SDK
│     ├── loader：hostSyms / stdSyms / sharedSyms / 模块表 / Registry / Supervisor / Upgrader
│     ├── PAL：45 个原语（Linux 直通 / Windows Win32）
│     └── rt：NewWaiter/Park/Ready/Cancel（patch 04 的稳定导出）
├── 我的世界：std.myx（bootstrap）+ 模块 × N
└── 线程：m×GOMAXPROCS + sysmon + netpoll(内嵌) + reaper×shards
```

### 11.3 模块"程序"模型与主函数调用

| 项 | 规则 |
|---|---|
| 入口 | 模块的 `func main()`（构建时由注入的 `zz_myos_entry.go` 以**函数值**注册给宿主，不做地址调用） |
| 执行 | 宿主 `loader.RunMain(mod)` 在**新 goroutine** 中调用该 func 值 |
| `main()` 返回 | 该程序结束；宿主收到 `ProgramExit{code:0}`，模块资源保留（不可卸载） |
| `init()` | 在 `MyosDoInit` 阶段执行（早于任何 `main`），带 `InitTimeout` 看门狗 |
| 多程序并存 | 每个模块是一个独立"程序"，可有各自的 `main`、各自的 goroutine 集合；互不阻塞 |

### 11.4 `os.Exit` 与 panic 语义

| 情形 | 默认语义 | 可配 |
|---|---|---|
| 模块内 `os.Exit(n)` | 终止**整个进程**（与用户直觉一致），退出码 n | `loader.Options.ExitTerminatesProcess=false` → 只结束该程序 |
| 模块 `panic` 未恢复 | `loader.RunMain` 的 `recover` 捕获 → 上报 + 按 Supervisor 策略 | `CrashPolicy=die` → 直接终止进程 |
| 模块内 nil 解引用 | 宿主运行时的 `sigpanic` → 可被模块的 `recover` 捕获（行为与原生一致） | — |
| 宿主 `main()` 返回 | 先对所有模块 `Stop`，再退出 | — |
| `pl.Fatal`（宿主内部错误） | 打印 + 退出码 70 | — |

### 11.5 退出码约定

| 情形 | 码 |
|---|---|
| 正常 | 0 |
| 模块 `os.Exit(n)` | n |
| 宿主内部致命错误（`pal_fatal`） | 70 |
| std.myx 版本/ABI 不匹配、构建禁令违反 | 78（EX_CONFIG） |
| 加载失败（`required=true`） | 1 |
| quarantine 预算超限 | 71 |

---

## 12. 兼容性契约与生态治理

### 12.1 三级兼容契约（G2 的精确边界）

| 级别 | 定义 | 保证 | 检测 |
|---|---|---|---|
| **L-A** | 传递依赖中不含 `syscall`、`golang.org/x/sys/*`、`unsafe`-GOOS-布局、`plugin`、`cgo`；不含仓库内 `//go:build linux\|windows` 的文件 | **零修改**，`go build` 直接可用 | `myos-audit deps ./...` 输出 `L-A` |
| **L-B** | 依赖 `os`/`net`/`os/exec`/`os/signal`/`time` 等（由 `std.myx` 提供） | 代码不变，**语义差异需知晓**（下表） | `L-B` + 差异清单 |
| **L-C** | 依赖 `syscall` 具体语义、`x/sys` 原始 syscall、ioctl/netlink、cgo、第三方 `_linux.go` 里的内联汇编 | **不支持**（需业务改造或提供 myos 移植） | `L-C` + 具体符号 |

**L-B 的语义差异清单（必须出现在用户文档里）**

| 项 | 行为 |
|---|---|
| `os.PathSeparator` / `filepath` | `/`（与 `GOOS=myos` 一致）；Windows 宿主上 `filepath.IsAbs("C:/x")` = false；需要“原生直通”时用 `FSRoot=""` 且业务避免 `IsAbs` |
| `os/exec` | v1 **不支持**：`std.myx` 的 `os/exec` 调 `pal_proc_spawn`（ABI 已留位，v1 返回 `ENOSYS`）；`DisableExec` 策略见 §11.4（§16.2 D-15） |
| `os/signal` | 仅白名单 `SIGINT/SIGTERM/SIGHUP`；其它返回 `ErrSignalReserved`（§9.5 R2） |
| `os/user` | `Current()` 返回宿主真实用户（由 PAL 提供 `args/environ` + 平台查询）；`LookupId` 受限 |
| 常规文件 `SetDeadline` | `ErrNoDeadline`（与上游 Windows 对常规文件一致） |
| `runtime.GOOS` | `"myos"`；业务若 `switch runtime.GOOS` 需注意 |
| 符号链接 | Windows 需开发者模式；`caps.PAL_CAP_HAS_SYMLINK` 为 0 时 `os.Symlink` 返回 `ENOTSUP` |
| `chmod`/`chown` | Windows 语义受限（读-only 位可映射；uid/gid 忽略）→ 差异登记表 |

### 12.2 `golang.org/x/sys` 的处理

因为 `myos` 别名到 `linux`（patch 05），`x/sys/unix` 的 `*_linux.go` 会自动参与编译；**只需替换其 amd64/arm64 汇编文件**（`asm_linux_*.s` 含原始 `SYSCALL`）：

```
x/sys@myos 分支：仅两处
 ① 新增 unix/asm_myos_{amd64,arm64}.s：Syscall/RawSyscall/Syscall6 → pal 调用（或直接返回 ENOSYS）
 ② asm_linux_*.s 的构建标签改为 `linux && !myos`
```
**但注意**：`std.myx` 已提供 `syscall`，多数库不直接依赖 `x/sys` 的汇编；`x/sys` 主要提供常量与 `unix.*` 包装。**若库仅用常量 → 无需移植**；仅当直接调 `unix.Syscall` 时才需要。这也意味着大多数 L-B 库不需要任何处理。

### 12.3 hostloader/app 构建禁令（B1–B5）

见 §5.3；CI 逐条断言。

### 12.4 静态改写（可选安全网，不属架构主轴）

因为 `.myx` 内 `SYSCALL` 结构性为 0（§1.2 的 39 点全在宿主），静态改写**不再是必需**。保留为可选工具的能力：

| 用途 | 说明 |
|---|---|
| 第三方 raw-syscall 检测 | `myos-audit link` 扫 `0F 05`（amd64）/`D4000001`（arm64 `SVC #0`）字节模式 |
| 构建期断言 | CI 门禁；若出现 → 说明某个依赖带内联汇编 → 归 L-C |
| 汇编器禁用 | patch 可令 `myos` 目标的 `cmd/asm` 拒绝 `SYSCALL` 助记符 → 编译期失败（比运行期崩好） |

### 12.5 审计器 `myos-audit`（五个子命令）

| 命令 | 作用 | 输出 |
|---|---|---|
| `deps ./...` | L-A/L-B/L-C 分级（`go list -deps -json` + 文件名后缀 + `//go:build` 解析，无需编译） | 分级 + 理由 + 具体符号 |
| `link app.myx` | 断言 `.text` 中 `SYSCALL`/`SVC` 计数为 0；断言无 `%fs:`/`%gs:` 段前缀 | 计数 + 首个违规地址 |
| `resolve app.myx --std std.myexport` | 断言所有未定义符号可解析（三命名空间 + 共享模块） | 未解析清单 |
| `shared-types modules/*.myx` | 检测"两个模块各自链接了同一第三方包"（跨模块类型风险） | 风险对（模块A, 模块B, 包） |
| `export std.myx` / `hostsyms app` | 生成 `std.myexport` / `hostsyms` | 文本清单 |

### 12.6 差异登记表（golden file）

`docs/platform-diff.md` 由 conformance 测试自动生成/校验：
- 每条：现象、根因、影响面、是否可修、替代方案；
- **新增差异必须 CI 显式批准（`myos-audit diff-bless`）**；未经批准的差异导致 CI 失败；
- 每个 Go 版本刷新一次。

---

## 13. 兼容性验证（如何证明与原生 Go 完全兼容）

### 13.1 判定标准（L0–L5，缺一不可称"完全兼容"）

| 层 | 含义 | 硬指标 |
|---|---|---|
| **L0 语言/编译器** | 语言语义（类型/泛型/逃逸/内联/常量/并发原语） | 官方 `test/` 语言套件通过率 **100%**（除仅对特定 GOOS/GOARCH 有意义的用例） |
| **L1 运行时** | goroutine/GC/defer/panic-recover/interface/map/channel/抢占/栈扩张 | `runtime`/`sync`/`internal/*` 套件 **100%** |
| **L2 标准库** | `os`/`net`/`time`/`crypto`/`encoding`/`io`/`path`… | 上游 stdlib 套件 **≥99%**，其余全部进差异登记表 |
| **L3 差分等价** | 同程序 native vs myos 可观察行为 | 差分用例集 **100%** 一致 |
| **L4 生态** | 真实第三方库 | build **100%**、test **≥95%** |
| **L5 性能** | 无异常退化 | 计算 ≥0.97×、I/O ≥0.90×、VKL `auto` vs `off` ≤10% |

### 13.2 手段 A：直接跑上游测试套件

```bash
# L0 语言套件
cd $(go-myos/bin/go env GOROOT)/src
GOOS=myos GOARCH=amd64 go run run.go -- ../../test

# L2 stdlib（经 exec hook 到宿主；MYOS_HOST_OS 让上游测试的期望分支走宿主真实 OS）
export MYOS_EXEC=$PWD/dist/linux-amd64/app
export MYOS_HOST_OS=linux
GOOS=myos GOARCH=amd64 go-myos/bin/go test -count=1 -short \
    os io bufio path filepath net time sync crypto/rand encoding/json fmt strings
```
**关键技巧（patch 06）**：上游测试大量形如 `if runtime.GOOS == "windows"` 的期望分支；模块的 `runtime.GOOS=="myos"` 会走 default 误判。**只 patch 测试辅助包** `internal/testenv`（新增 `HostOS()`，把 testenv 内的 `runtime.GOOS` 判断改为 `HostOS()`），运行期注入 `MYOS_HOST_OS=<宿主>`。**不 patch 测试文件本身**，避免每版本重放 diff。

**不能跑的部分（诚实列出）**

| 类别 | 原因 | 替代 |
|---|---|---|
| `os/exec` 完整语义、`os/user` 完整语义 | 受限实现 | 契约测试（§13.4） |
| `syscall` 的 linux 专有调用（`ioctl`/`netlink`/直调 `epoll`） | 模块不暴露宿主 syscall | 归 L-C |
| `-race` 构建的模块 | race detector 需 cgo（`CGO_ENABLED=0`） | §13.6 |
| cgo 相关 | 不支持 cgo | 跳过 |

### 13.3 手段 B：差分执行（原生 = oracle）

```bash
myos-difftest run \
  --prog   testdata/fs_ops/main.go \
  --native 'GOOS=linux GOARCH=amd64 go run ./testdata/fs_ops' \
  --myos   'dist/linux-amd64/app --run dist/modules/fs_ops.myx' \
  --workdir /tmp/case-$$ --normalize 'tmpdir,pid,time'
```

**必须比对的 6 项观测（缺一不可）**

| 观测量 | 归一化 | 说明 |
|---|---|---|
| `stdout`/`stderr` | 临时目录、pid、时间戳 | 文本逐字节 |
| 退出码 | — | 含 panic 一致性 |
| **error 值**（`err.Error()` + `errors.Is/As` 判定） | — | 语义核心 |
| **文件系统终态**（目录树 + 内容 + 权限位） | 路径前缀 | `os.ReadDir` 递归 dump |
| **PAL 轨迹 vs `strace -f`** | syscall 名归一到 PAL 抽象名 | 见下 |
| 资源计数（fd/线程/goroutine） | — | 无泄漏 |

**轨迹归一化**：把 native 的 `openat/read/write/fsync/renameat…` 映射到 PAL 抽象名（`path_open/fd_read/fd_write/fd_sync/path_rename`），与 `MYOS_TRACE=pal` 的轨迹比对**序列**（过滤 `mmap/brk` 等非语义项）。可抓到"语义等价但路径不同"的隐患（如本该一次 `openat` 变成 `stat+open`，会改变 `O_CREAT|O_EXCL` 的竞态行为）。

**文件系统属性测试（FS 语义最强）**

```bash
myos-difftest fuzzfs --ops 10000 --seed 42 --depth 4
```
随机操作序列（create/write/append/seek/truncate/rename/unlink/mkdir/rmdir/symlink/readdir/stat/open-flag 组合）**同一序列分别作用于 native 与 myos**，逐操作比对返回值（含 errno 类别）、`stat` 字段、目录树终态。这是发现 `rename` 跨卷、`O_EXCL`、`unlink` 打开中文件、`truncate` 增长等边角差异的唯一可靠手段。

**errno 表驱动**

```go
cases := []struct{ name string; op func() error; want error }{
  {"noent",  func() error { _, err := os.Open("/no/such"); return err }, fs.ErrNotExist},
  {"isdir",  func() error { _, err := os.OpenFile(dir, os.O_WRONLY, 0); return err }, syscall.EISDIR},
  {"notdir", func() error { _, err := os.Stat(file + "/x"); return err }, syscall.ENOTDIR},
  {"exist",  func() error { _, err := os.OpenFile(f, os.O_CREATE|os.O_EXCL, 0o644); return err }, fs.ErrExist},
  {"perm", …}, {"nospace", …}, {"notempty", …}, {"loop", …}, {"toolong", …},
}
```
判定：`errors.Is(err, want)` 在 native 与 myos 下**逐个一致**（`err.Error()` 文本允许不同，`errors.Is` 必须一致——这是对外承诺的判定方式）。

### 13.4 契约测试（无 oracle 的部分）

| 能力 | 契约 | 断言 |
|---|---|---|
| `os.Exec` | v1 返回 `ENOSYS`；`DisableExec=true` 时同样 | `errors.Is(err, syscall.ENOSYS)` |
| `os/signal` | 白名单可订阅；黑名单返回 `ErrSignalReserved` | §9.6 P5 |
| `os/user` | `Current()` 与 `os.Getuid()` 字符串一致 | — |
| `os.Symlink` | `caps` 无 SYMLINK 时返回 `ENOTSUP` | — |
| VKL 同步/异步 | 同一负载输出逐字节相同 | §13.5 |

### 13.5 VKL 的强不变量：**异步必须与同步不可区分**

```bash
MYOS_AIO=off  app --run dist/modules/io_workload.myx > off.out
MYOS_AIO=on   app --run dist/modules/io_workload.myx > on.out
MYOS_AIO=auto app --run dist/modules/io_workload.myx > auto.out
cmp off.out on.out && cmp off.out auto.out
```
覆盖：顺序读/随机 `pread`/交错写/`fsync` 时机/短读/零长读/并发 `O_APPEND`/`close` 与在飞。**不依赖 oracle，用我们自己的同步实现当 oracle。**

**waiter 状态机模型检查（`testing/synctest`，Go 1.25+ 虚拟时钟）**
- 断言 1：任何交错终态 ∈ {Done}（不会卡在 Armed/Parked）
- 断言 2：结果只被消费一次
- 断言 3：`Cancel` 与 `Ready` 并发时终态仍为 `Done`

### 13.6 并发与安全（含 `-race` 限制的诚实说明）

| 项 | 方法 |
|---|---|
| goroutine 泄漏 | Go 1.26 `GOEXPERIMENT=goroutineleakprofile` + `/debug/pprof/goroutineleak`（宿主侧开启） |
| fd 泄漏 | 10 万次 open/close 后比对 `/proc/<pid>/fd` 数量 |
| reaper 泄漏 | `MYOS_AIO=on` 反复扩缩容后断言 goroutine 数回落 |
| 丢失唤醒 | §9.6 P2（10⁶ 次扰动） |
| 高压并发 | `-cpu=1,2,8` × `-count=50` 跑 L2 套件 |
| **`-race` 限制** | race detector 需 cgo → **模块代码无法被 race 检测**。替代：① 宿主侧 `-race`（覆盖 SDK/loader/VKL）；② 把被测逻辑抽成宿主侧普通包 `-race` 跑；③ `synctest` 确定性模型检查；④ `GOMAXPROCS=8 -count=100` 高压结果一致性 |

> 该限制写入 `docs/limitations.md`，并在验收报告里说明"模块内部数据竞争的检测覆盖率"。

### 13.7 性能等价（L5）

```bash
benchstat native.txt myos.txt
# 关键项：字符串/JSON/GC 压力（计算类）、文件随机读（I/O 类）、http 吞吐（网络类）、
#        VKL auto vs off（策略类）
```
阈值：计算 ≥0.97×，I/O ≥0.90×，`auto` vs `off` ≤10%。任何超标项需根因分析（已知固有代价：标准库调用经动态符号跳转，小函数有额外间接开销——需量化后接受或缓解）。

### 13.8 故障与混沌

| 场景 | 断言 |
|---|---|
| 模块 nil 解引用 | `recover()` 捕获 `runtime.Error`；宿主不崩（或按配置崩） |
| 模块栈溢出 | 正确 panic，非裸 SIGSEGV |
| 模块 `init()` 死循环 | `InitTimeout` 隔离（§9.5 R3） |
| 热更中途宿主被杀 | 重启后 `release-state.json` 一致，无半加载模块 |
| 引擎运行中失效（`io_uring` 被 seccomp 拒） | 降级 threadpool，行为不变 |
| 完成事件突发 10k | goready P99 <100µs |
| loader fuzz（畸形 ELF/重定位） | 不崩溃；未解析符号在 `addmoduledata` 前失败（可安全回滚） |

### 13.9 CI 分层与门禁

| 层 | 触发 | 内容 | 时长 |
|---|---|---|---|
| **T0** | 每次提交 | 编译矩阵（2 宿主 × 2 架构）、`myos-audit` 5 子命令、loader/VKL 单测、waiter 状态机模型检查、`-short` L2 子集 | <10 min |
| **T1** | 每日 | 完整 L2（两宿主）、差分集、`fuzzfs` 1 万操作、VKL 同步/异步等价、抢占 P1–P8 | <2 h |
| **T2** | 每版本 | L0 语言套件、L4 生态语料、L5 性能、24h 长稳、差异登记表复核 | 1–2 天 |
| **T3** | 每 Go 大版本 | 重生成 `std.myexport`/`hostsyms`、复核结构断言（§16.3）、刷新 skip 与 golden | — |

**门禁（不可绕过）**：skip 列表只能带理由增长且 golden 化；任一 L 层指标退化 >1% 阻断发布；差异登记表新增条目需两人评审；T2 未全绿不打 tag。

### 13.10 生态语料（L4）

```
Tier-1 纯计算：gjson, gois, copystructure, decimal, uuid, testify, yaml.v3, toml
Tier-2 系统相关（只用 os/net）：zap, logrus, viper, cobra, pgx(纯Go), go-redis, grpc(纯Go)
Tier-3 已知 L-C：gopsutil, fsnotify, netlink, 任何 cgo 库
```
`myos-ecosystem --list corpus.txt --report ecosystem-report.md`：对每个库 `GOOS=myos go build ./...` + `go test -short`，并与 `GOOS=linux` 同库结果对照输出"通过率差"。Tier-3 的失败必须命中预声明的 L-C 原因，否则视为缺陷。语料版本固定，T2 全量重跑（这是"版本迁移不退化"的回归网）。

---

## 14. 里程碑与验收

**关键路径**：M0 → M1 → M2 →（M3 ‖ M4）→ M5 → M6 → M7 → M8。每项验收命令均可直接执行。

> **执行环境（v7.0 更正）**：开发机为 **Windows**，全程纯 Go（不需要 C 编译器 / make / MSYS2）。工具链与各类产物都在 Windows 上编译（`make.bat` + `go run ./tools/mk`）。**唯一的例外是"运行期测试"**：M0–M5 的运行目标是 Linux 宿主，需在 **WSL2** 或 **Linux CI runner** 中执行（详见 §20.1.2）。
> 若目标机完全无法使用 WSL2 且无 Linux CI，则改用**回退顺序**：M0 → M1 → **M6（Windows 宿主）** → M2…，即把最重的宿主前置；该变更需在项目日志中记录（影响：首个可运行目标从 ≈1,050 行 PAL 变为 ≈2,600 行）。


| # | 交付物 | 验收命令/标准 | 退出条件 |
|---|---|---|---|
| **M0** | 工具链 patch（6 个，≤300 行上游改动）+ `GOOS=myos` 能编出**只含用户代码**的 `.myx` | `GOOS=myos go build -buildmode=myosmodule -o t.myx ./testdata/hello` ；`myos-audit link t.myx` | `SYSCALL=0`；`go tool nm t.myx` 里 `os.*`/`runtime.*` 全为 `U`；`main` 以 func 值注册（`zz_myos_entry.go`）；并完成 §19.2.F11 的符号名实测 |
| **M1** | 加载器（Linux）：ELF 映射/重定位/三命名空间解析 + `std.myx` 桩（最小集，带独立 `std.myexport`，见 §19.2.F12） | `app --check t.myx` 全解析；`app --run t.myx` 打印 `hi` | 符号未解析时精确报 `module incomplete: <name>`；重复 `pluginpath` 被拒；**`myos-audit hostsyms --require` 通过（F4）；`service.RegisterProgram(main)` 路径跑通（F5）** |
| **M2** | `std.myx` 最小标准库（`syscall`/`os` 文件/`time`/`crypto/rand`）+ PAL 文件/时间/随机组（Linux 直通） | `GOOS=myos go test -short os time`（子集）；`myos-difftest` 文件用例集 | L2 文件相关通过；差分文件用例 100% |
| **M3** | 网络：`net`/`internal/poll`/`pal_poll_oneoff`/`pal_sock_*` + `http` 服务 | 模块内起 http，`curl` 200；`GOOS=myos go test -short net net/http`（子集） | L2 网络相关通过 |
| **M4** | 模块系统：Registry/Supervisor/Upgrader/admin/代际封存 | `POST /apply` 十阶段；注入 10 种失败验证回滚 | 热更期间零失败请求；v2 panic 自动回滚；`/modules` 状态正确 |
| **M5** | VKL V1（文件异步：io_uring + 分区 + 弹性 reaper + 批量 + 取消） | §8.12 的 A1–A6 | 10k 并发读线程数 ≤ `GOMAXPROCS+8`；4K 场景不退化 >10%；`off`/`on`/`auto` 输出逐字节相同 |
| **M6** | Windows 宿主：PAL 的 Win32 实现（45 原语）+ VKL V2（IoRing/IOCP）+ UTF-16 路径 + fd 表 | **同一 `std.myx` + 同一批 `.myx`** 过 M1–M5 | G1 达成；差异登记表完成 |
| **M7** | 治理：`myos-audit` 5 子命令、conformance 差异 golden、20 库语料、`x/sys` 情况说明 | §13.9 的 T0/T1 全绿 | L4 达标（build 100%、test ≥95%） |
| **M8** | 可扩展性验证：mock 宿主（只实现 PAL 45 原语，无真实引擎） | 同一 `.myx` 跑 M1–M3 的 smoke 子集 | G8 达成；证明"加一个宿主 = 一份 PAL 实现" |

**每项"完成"的定义**：① 验收命令纳入 CI；② 对应测试矩阵条目全绿；③ `CHANGELOG-myos.md` 更新；④ 相关章节文档更新。

---

## 15. 风险登记

| # | 风险 | 等级 | 检测 | 缓解 |
|---|---|---|---|---|
| R-1 | Go 升级改变 `SYSCALL` 点集（39 → N） | 高 | CI 对 `GOOS=linux` 参考产物断言 39 | 门禁失败即人工复核；历史变化极慢 |
| R-2 | 上游改 `internal/poll` 的 9 个事件桥/`syscall` 的 3 个 asm 符号 | 高 | `myos-port-check` 4 条结构断言（§16.3） | 断言失败精确报文件；改动集中在 1–2 个文件 |
| R-3 | wasip1 适配层的语义简化（chmod/symlink/owner/stat 字段） | 高 | L2 套件 + 差分 + FS 属性测试 | 逐项进差异登记表；能修的修（PAL 加原语） |
| R-4 | PAL 映射细节差异（`O_EXCL`、跨卷 `rename`、`unlink` 打开中文件、`O_APPEND` 原子性） | 高 | `fuzzfs` + errno 表驱动 | 不支持时强制降级同步（正确性优先） |
| R-5 | VKL 丢失唤醒 | 高 | P2（10⁶ 次扰动）+ `synctest` 模型检查 | CAS 状态机（§8.4），发布前置 |
| R-6 | 模块累积（RETIRED 只增）导致内存单调增长 | 中 | `/modules` 的 `retired_bytes` + 预算告警 | §10.2 R6 硬预算 + 蓝绿重启 SOP |
| R-7 | 跨版本 State 类型身份不匹配 | 中 | `apply` 的 `MIGRATE` 阶段失败 | State 定义在 `std.myx`/共享模块；`JSONState` 兜底 |
| R-8 | 多模块 `findfunc` 线性扫描 | 中 | P6 基准 | `--max-modules` 默认 64 |
| R-9 | 模块无法 `-race` 检测 | 中 | 见 §13.6 | 4 项替代方案 |
| R-10 | 动态符号跳转导致小函数开销（L5 风险） | 中 | `benchstat` | 量化后接受；必要时对热点（`sync`/`bytes`）用 `-X` 内联策略或静态化小包 |
| R-11 | `os/exec` 在 v1 不可用影响部分生态 | 中 | `myos-audit deps` 标记 | v2 增加 `pal_proc_spawn`（ABI 已留位：`PAL_AIO_EXEC`） |
| R-12 | 旧内核/容器禁 `io_uring`（seccomp/`io_uring_disabled`） | 中 | 启动探测 | 自动降级 threadpool；`/health` 显示引擎 |

---

## 16. 决策记录（ADR，全部已定，无待定项）

### 16.1 架构类

| ID | 决策 | 备选与否决理由 |
|---|---|---|
| **D-1** | 运行时**由宿主原生提供**；跨宿主的只有 `std.myx` 与业务模块 | 一产物含运行时 → 违反 §1.7 四项编译期固化，物理不可行 |
| **D-2** | **无 stage0、无 `loader.myx`、无 `app.myx` 主程序模块**；app 分两种形态（§0.4） | 早期 stage0+loader.myx 迫使运行时跨宿主（自造 TLS/arena/auxv/抢占） |
| **D-3** | 模块**自包含第三方库**、**不含标准库**；标准库由 `std.myx` 统一提供 | 每模块自带标准库 → N 份拷贝 + 跨模块类型不互操作；编进宿主 → 模块绑定宿主编译产物 + 布局风险（§6.2） |
| **D-4** | **三个符号命名空间**（`runtime.*`→宿主、`myos.dev/*`→宿主、其余→`std.myx`） | 单命名空间要么标准库被宿主污染，要么每模块一份 |
| **D-5** | 复用 `runtime.plugin_lastmoduleinit`/`doInit`；自研仅"映射+重定位+解析" | 自写 types/itabs/init 注册耦合更深、更易碎 |
| **D-6** | PAL 采用 **WASI 风格抽象（45 原语）**，Windows 用 Win32 直通，**零 Linux syscall 仿真** | `pal_syscall6` + Linux 语义方案需要 Windows 模拟 70+ trap（被否决） |
| **D-7** | 标准库以 **wasip1 适配层为模板**改造 | 手写 myos 标准库 → 每版本重放上游 diff（最坏维护模型） |
| **D-8** | **`myos→linux` 标签别名** + 汇编器禁用 `SYSCALL` + `link` 审计 | 禁用别名 → 生态几乎不可用 |
| **D-9** | 模块**永不卸载**：代际封存 + 预算 + 蓝绿重启 | 真卸载需改 `moduledata` 链表/itabTable/GC 位图，风险不可控 |
| **D-10** | 入口 = `func main()`，零约定；`init()` 即模块初始化 | 强制 `NewModule` 是人造契约（已被用户否决） |
| **D-11** | 用户代码两形态（模块 / 自带 main 的 app），代码可完全相同 | 见 §0.4 |

### 16.2 VKL 类

| ID | 决策 | 备选与否决理由 |
|---|---|---|
| **D-12** | VKL 为**独立架构层**：guest 半在 `std.myx`（`myos.dev/vk`）、宿主半在 SDK（`myos.dev/rt` + `pal_aio_*`） | 策略放宿主 → 白付提交成本；引擎放 guest → 不可能 |
| **D-13** | **park/ready 由宿主实现**（`gopark`/`goready` 稳定包装） | guest 无法安全调用 runtime 内部 |
| **D-14** | ABI **通用**（opcode 含网络/目录/进程），**实现分批**（V1 只文件） | ABI 按文件特化 → 加能力时返工 |
| **D-15** | `os/exec` v1 **不支持**（`ENOSYS`），ABI 留 `PAL_AIO_EXEC` 位；v2 加 `pal_proc_spawn` | Windows 上 `posix_spawn` 语义需 `CreateProcess` 映射，风险独立 |
| **D-16** | **aio 永远可用**：threadpool 兜底；`engine=none` 仅 `--aio=off` | 无兜底 → 老内核/受限容器上出现两套路径 |
| **D-17** | **三级开关**（编译期默认 / `MYOS_AIO*` 环境 / 运行期 atomic + admin） | 只有策略函数 → 运维无法干预 |
| **D-18** | reaper **弹性池** 1..min(GOMAXPROCS,8) + `pal_aio_wakeup` 缩容；驱动用 SDK 10ms ticker | 挂 sysmon → runtime 无挂接点；固定 shards → 突发时收割延迟 |
| **D-19** | 阈值：**V1 启动期标定**；V3 可选慢速自适应（默认关） | sysmon EMA → 反馈延迟、两路互相追逐、不可测 |
| **D-20** | CQ **分区**为 v1 默认；"每 P 一 ring"为 V4 演进 | 共享 CQ + 多 reaper → io_uring 竞争、`...Ex` 多线程收割 |
| **D-21** | futex **永不走 VKL**；socket 到 V4 才并入 | 自举悖论：等待机制不能用自己的上层实现 |
| **D-22** | **VKL 同步/异步输出逐字节一致**为发布前置 | 唯一不依赖 oracle 的强不变量 |

### 16.3 工具链类

| ID | 决策 | 说明 |
|---|---|---|
| **D-23** | 上游既有文件改动 **≤300 行**（6 个 patch） | 跟版成本的硬门禁 |
| **D-24** | 模块 ID（`pluginpath`）由工具链**自动推导** `<module path>@<version>` | 用户不写 `-pluginpath`（原生 `go build -buildmode=plugin` 也是自动的） |
| **D-25** | 4 条**结构断言**为每次 Go rebase 的必过项 | 见下表 |

**结构断言（`myos-port-check`）**

| # | 断言对象 | 位置（实测） | 断裂后果 |
|---|---|---|---|
| A1 | `syscall` 的 3 个 raw asm 符号名 | `syscall/asm_linux_amd64.s:15,38,49` | 模块 syscall 层编译失败 |
| A2 | `zsyscall_*` 仍以 `RawSyscall6/Syscall6` 为唯一出口 | `zsyscall_linux_amd64.go`（35 处） | 新出口需一并处理 |
| A3 | `internal/poll` 的 9 个事件桥名/签名 | `runtime/netpoll.go:213-451` | 事件层失配 |
| A4 | `plugin_lastmoduleinit` 存在且语义不变 | `runtime/plugin.go:12` | 模块注册失败（由 patch 04 的包装隔离） |

### 16.4 验证类

| ID | 决策 |
|---|---|
| **D-26** | 引入 patch 06（`testenv.HostOS()`，仅测试期），使上游 stdlib 测试可原样运行 |
| **D-27** | L2 通过率线 **99%**；skip 列表只准带理由增长、golden 化 |
| **D-28** | 差分执行必须比对 6 项观测（§13.3） |
| **D-29** | 用 Go 1.26 `goroutineleakprofile` 做泄漏门禁 |
| **D-30** | 承认模块无法 `-race`，用 4 项替代（§13.6） |

### 16.5 明确"不做"清单（防止范围蔓延）

1. 不做 stage0 / `loader.myx` / `app.myx` 主程序模块。
2. 不做 `GOOS=myos` 的**运行时** port（无 `os_myos.go`、无 `sys_myos_*.s`、无 TLS 改造、无抢占实现）。
3. 不做 Linux syscall 仿真（Windows 用 Win32 直通实现 PAL）。
4. 不做模块卸载（`munmap`）。
5. 不做 cgo。
6. 不做跨 CPU（每 `GOARCH` 一份 `std.myx` 与模块）。
7. 不做 wasm/解释器路径。
8. v1 不做 `os/exec`、目录异步、socket 异步、`EXEC` 异步。
9. 不做"全异步"含 futex。
10. 不做 P1（编进宿主）与 P2（编进每模块）的标准库方案。

---

## 17. 附录

### 17.1 目录结构（完整）

```
myos/
├── go-myos/                        # 线 A：工具链 fork（git clone golang/go + patches）
│   ├── patches/
│   │   ├── 01-goos.patch           #  14 行
│   │   ├── 02-buildmode.patch      #  68 行
│   │   ├── 03-reserved.patch       #  60 行
│   │   ├── 04-runtime-export.patch #  50 行（新增文件）
│   │   ├── 05-surface.patch        #   5 行
│   │   ├── 06-testenv.patch        #  12 行
│   │   └── 07-stdlib-myos/         # ≈1,950 行新增文件（wasip1 改造）
│   └── misc/myos/go_myos_amd64_exec
├── sdk/                            # 平台 SDK（宿主侧，纯 Go）
│   ├── loader/                     #   加载器 + Registry/Supervisor/Upgrader + admin
│   ├── loader/cmd/export/          #   std.myexport 生成器
│   ├── loader/cmd/hostsyms/        #   hostsyms 生成器（Windows 回退）
│   ├── loader/stdexport/           #   强制 runtime 导出可达（空 import）
│   ├── pal/                        #   PAL 头（生成）+ 常量
│   ├── pal/linux/                  #   Linux 实现（≈1,000 行）
│   ├── pal/windows/                #   Windows 实现（≈2,800 行）
│   ├── rt/                         #   NewWaiter/Park/Ready/Cancel（调 runtime 导出）
│   ├── aio/                        #   引擎抽象（io_uring/IoRing/IOCP/threadpool）+ reaper
│   └── service/                    #   Service/Mailbox/Ref/Notify 框架
├── std/                            # 线 B：std.myx 的 main 包（薄）
│   └── cmd/std/main.go
├── tools/
│   ├── myos-audit/                 #   deps/link/resolve/shared-types/export/hostsyms
│   ├── myos-difftest/              #   差分执行 + fuzzfs
│   ├── myos-port-check/            #   4 条结构断言
│   └── myos-ecosystem/             #   生态语料跑批
├── docs/
│   ├── platform-diff.md            #   差异登记表（golden）
│   ├── limitations.md              #   已知限制（含 -race）
│   └── host-porting-guide.md       #   新宿主接入指南（G8）
└── testdata/
    ├── conformance/                #   一致性用例（A/B/C/D 四路）
    ├── diff/                       #   差分用例
    └── corpus.txt                  #   生态语料（固定版本）
```

### 17.2 `std.myexport` 格式（完整 EBNF）

```
manifest      = header section*
header        = "abi" INT | "go-version" VERSION | "arch" ARCH | "sdk-version" VERSION | "build-id" HEX
section       = "[provided-packages]" line+ | "[shared]" line* | "[defined-symbols]" line+
line          = TOKEN+ NEWLINE
```
规则：
- 以 `#` 开头的行为注释；
- `[provided-packages]` 必须包含全部由 `std.myx` 定义的包路径（含 `myos.dev/vk`）；
- `[defined-symbols]` 用于装载期校验与诊断（不用于解析，解析用模块自身 `.dynsym`）；
- 生成器保证排序稳定（便于 diff）。

### 17.3 模块 ELF 结构（`-buildmode=myosmodule` 产物）

| 结构 | 内容 |
|---|---|
| ELF type | `ET_DYN` |
| `PT_LOAD` | 多个，权限分离（`.text` R\|X、`.data`/`.bss` R\|W、`.got` R\|W→RO、`.pal` 无） |
| `.dynsym`/`.dynstr` | 未定义符号（→ 宿主或 std.myx）+ 导出符号（`service.RegisterProgram` 调用点、`NewService` 等） |
| `.rela.dyn` | `R_X86_64_{RELATIVE,ABS64,GLOB_DAT,JUMP_SLOT,NONE}` / `R_AARCH64_*` |
| `.go.module` | `moduledata`（Go 1.26 起独立 section） |
| `.gopclntab` | 模块的符号/行号/funcdata（供 `findfunc`/`pcvalue`/回溯） |
| `.init_array` | 含 `go:link.addmoduledata` 入口（`ld.go:214-260`）+ 包 init 链 |

**不支持的重定位类型 → 加载器拒绝加载**（不猜测）。

### 17.4 关键常量与配置项（默认值一览）

| 项 | 默认 | 来源 |
|---|---|---|
| `InitTimeout` | 15s | `loader.Options` |
| `MaxModules` | 64 | 同上 |
| `AioMode` | `auto` | `MYOS_AIO` |
| `AioShards` | 0 → `min(GOMAXPROCS,8)` | `loader.Options` |
| `AioThreshold` | 标定值；缺省 64KB | 启动标定 |
| `quarantine_budget_bytes` | 512MB | `release.toml` |
| `AdminAddr` | 空（关闭） | `loader.Options` |
| `FSRoot` | 空（native 直通） | 同上 |
| `MaxRetiredPerModule` | 1 | 内部常量 |
| `SupervisorMaxRestarts` | 60s 内 5 次 | 内部常量 |
| `ReaperMax` | `min(GOMAXPROCS,8)` | 内部常量 |

### 17.5 conformance 用例清单（初始 60 项）

| 组 | 用例 |
|---|---|
| 文件基础（12） | create/truncate/append/read-at/pwrite/seek-set/seek-cur/seek-end/stat/fstat/unlink-while-open/rename-overwrite |
| 文件异常（10） | ENOENT/EACCES/EISDIR/ENOTDIR/EEXIST/ENOSPC/ELOOP/ENAMETOOLONG/EMFILE/ENOTEMPTY |
| 目录（8） | mkdir/rmdir-nonempty/readdir-order/readdir-cookie/symlink-dir/nested-rename/trailing-slash/dot-dot |
| 权限与属性（6） | chmod-readonly/utimes/size-growth/size-shrink/hardlink/symlink-readlink |
| O_APPEND（4） | 并发追加不交错/单写追加/追加+seek 组合/追加到空文件 |
| 网络（10） | listen/accept/connect/send-recv/shutdown-wr/shutdown-rd/getsockname/keepalive/read-deadline/write-deadline |
| 时间/随机（4） | monotonic 单调/时钟分辨率/random 长度/getrandom 错误路径 |
| 进程/环境（4） | args/environ/exit-code/getpid |
| VKL（12） | 同步/异步等价 ×6 场景、close 在飞、cancel、批量、short-read、零长读 |

### 17.6 新宿主接入指南（G8）

```
1. 判断宿主是否 POSIX 家族：是 → 复用 sdk/pal/posix（只需补事件后端）；否 → 新建 sdk/pal/<host>
2. 实现 45 个 PAL 原语（可先用 mock 返回 ENOSYS，逐个补）
3. 实现 rt 的 5 个函数（NewWaiter/Park/Ready/Cancel/AioCaps）
4. 实现事件后端 pal_poll_oneoff（epoll / kqueue / WSAPoll+IOCP）
5. 实现 VKL 引擎（可选；无则 engine=threadpool）
6. 用该宿主的 Go 工具链编译 app
7. 跑 `app --check std.myx` 与 smoke 模块
8. 跑 conformance 的 L2 子集，生成该宿主的差异登记表
预计规模（§7.7.6）：Windows ≈2,600 行（唯一重宿主）；macOS ≈800；POSIX 家族 ≈750；WASI ≈200；裸机 ≈2,000
不需要改动：std.myx、业务模块、加载器、VKL 逻辑（L5）、模块系统、热更、审计工具
```

### 17.7 术语变更对照（相对早期方案）

| 早期术语 | 本文术语 | 说明 |
|---|---|---|
| `loader.myx`、stage0 | **不存在** | app 即主程序（两种形态，§0.4） |
| `pal_thread_interrupt`/`palDepth` | **删除** | 抢占归宿主运行时（§9） |
| `.pal_imp`/`.pal_mod` 自定义 section | **删除** | 用 `.dynsym` + `moduledata.pluginpath`（§5.2、§17.3） |
| `pal_syscall6`/15 原语 | **45 个 WASI 风格原语** | 零仿真的代价（§7.1） |
| `pal_ev_*` | `pal_poll_oneoff` | 对齐 WASI 形状（§7.2） |
| `std.myx`（曾被删） | **恢复为唯一标准库模块** | §6.2 三方案对比 |
| reaper ×1 | **弹性池 1..min(GOMAXPROCS,8)** | §8.6 |
| aio 透明 vs 显式 | **透明**（VKL 在 std.myx 内） | §8.1 |

---

## 18. 确认记录（全部已确认，作为开发依据）

> 状态：**已确认**。下表保留完整决策与推荐理由，作为开发过程中的"为什么这样定"的索引；如有变更需走 §19 同样的自审流程。

> 你确认后即可开工。任一项否决，我会在开工前产出替代规格；未否决即按推荐执行。

### 18.1 架构（最需要你拍板）

| # | 项 | 推荐 |
|---|---|---|
| **1** | 运行时由宿主原生提供；跨宿主只有 `std.myx` + 业务模块 | ✅ 采用（D-1） |
| **2** | 无 stage0 / 无 `loader.myx`；app 两种形态（模块 or 自带 main） | ✅ 采用（D-2、D-11、§0.4） |
| **3** | 标准库统一由 `std.myx` 提供（不编进宿主、不编进每模块） | ✅ 采用（D-3、§6.2） |
| **4** | 三符号命名空间（含 `myos.dev/vk` 由 std.myx 提供） | ✅ 采用（D-4、§4.4） |
| **5** | PAL = 45 个 WASI 风格原语，Windows 用 Win32 直通、**零 Linux 仿真** | ✅ 采用（D-6、§7） |
| **6** | 标准库以 **wasip1 适配层为模板**（≈1,950 行改造） | ✅ 采用（D-7、§5.2.2） |
| **7** | 模块**永不卸载**（代际封存 + 预算 + 蓝绿） | ✅ 采用（D-9、§10.2） |
| **8** | 入口 = `func main()`；`init()` 即初始化；无强制导出 | ✅ 采用（D-10） |

### 18.2 VKL / 调度

| # | 项 | 推荐 |
|---|---|---|
| **9** | VKL 独立成层（guest 半 std.myx / 宿主半 SDK）；**透明拦截**，用户无感 | ✅ 采用（D-12、§8.2） |
| **10** | park/ready 由宿主实现（`gopark`/`goready` 稳定包装） | ✅ 采用（D-13） |
| **11** | ABI 通用（opcode 全集），实现分批（V1 文件 → V2 Windows → V3 目录 → V4 socket） | ✅ 采用（D-14、§8.13） |
| **12** | aio 永远可用（threadpool 兜底）+ 三级开关 + 弹性 reaper + CQ 分区 | ✅ 采用（D-16/17/18/20） |
| **13** | 阈值：V1 启动期标定，V3 可选慢速自适应（默认关） | ✅ 采用（D-19） |
| **14** | futex 永不走 VKL；socket 到 V4 | ✅ 采用（D-21） |
| **15** | 抢占**零实现**（复用宿主 Go 运行时）；v2 §7 作废 | ✅ 采用（§9） |
| **16** | VKL waiter CAS 状态机 + 同步/异步逐字节一致为发布前置 | ✅ 采用（D-22、§8.4） |
| **17** | `os/signal` 白名单；`SIGURG/SIGPROF/故障信号` 黑名单 | ✅ 采用（§9.5 R2） |

### 18.3 工程与验证

| # | 项 | 推荐 |
|---|---|---|
| **18** | 上游既有文件改动 ≤300 行（6 个 patch）；跟版靠 4 条结构断言 | ✅ 采用（D-23/25） |
| **19** | 模块 ID 由工具链自动推导 `pluginpath`，用户不写 | ✅ 采用（D-24） |
| **20** | `myos-audit` 5 子命令 + `myos-port-check` 4 断言为 CI 门禁 | ✅ 采用（§12.5、§16.3） |
| **21** | 兼容验证按 L0–L5 六级判定，L2 线 99%，差分 6 项观测 | ✅ 采用（§13.1、D-27/28） |
| **22** | patch 06（`testenv.HostOS()`）使上游 stdlib 测试可原样跑 | ✅ 采用（D-26） |
| **23** | 承认模块无法 `-race`，用 4 项替代 | ✅ 采用（D-30、§13.6） |
| **24** | v1 不做 `os/exec` / 目录异步 / socket 异步 / `EXEC` | ✅ 采用（D-15、§16.5） |

### 18.4 仍需你明确的两处取舍（我已给推荐，但影响大，需你点头）

| # | 取舍 | 推荐 | 另一条路的代价 |
|---|---|---|---|
| **T1** | **wasip1 模板改造 ≈1,950 行**（换来标准库零改写、模块自包含、布局天然一致） | ✅ 接受 | 若不接受 → 只能"标准库编进宿主"（模块绑定宿主编译 + 布局门禁），已被你否决 |
| **T2** | **Windows 宿主 PAL ≈2,600 行**（Win32 直通实现 45 个抽象原语） | ✅ 接受 | 说明见 §7.7：Windows 是唯一"非 POSIX 家族"宿主，故最重；Linux/macOS/BSD 共用 `pal/posix`，**后续宿主只需 +200~800 行**。不接受 → 只能走 Linux syscall 仿真（已被否决）或 v1 只支持 Linux |

---

## 19. 端到端自审与修订（v6.1 完成，已并入 v7.0 终版：12 项发现）

> 本节是 v6.0 交付前的严格自审结果。方法：对方案的每条"机制性断言"回到源码逐一复核，凡与上游行为不符或存在隐藏依赖的，就地修订并在正文标注。**§19.1 的 12 项是"必须改"，§19.2 是"必须补"**；未在正文修订的部分在此保留为待执行任务（均已指派到里程碑）。

### 19.0 总览

| # | 发现 | 严重度 | 影响面 | 处理 |
|---|---|---|---|---|
| **F1** | `pkghashes` 只在 `BuildModePlugin` 且包**被本模块链接**时生成；我们的标准库**不在模块链接输入**里 → **版本校验完全不会发生** | **致命** | std↔module 版本一致性、热更安全 | 改为自研版本元数据（§19.1.F1） |
| **F2** | `runtime_poll*` 的 9 个桥**由宿主 runtime 提供**，它用**宿主 fd**（epoll/IOCP）；而 std.myx 的 fd 是 PAL 虚拟 fd → 网络全错 | **致命** | 网络、deadline、netpoller | std.myx 自带 netpoll（§19.1.F2） |
| **F3** | `pal_poll_oneoff` 被定义为"one-shot/ET + 必须重新 arm"，但 WASI 的 `poll_oneoff` 是 **level-triggered**（`runtime/netpoll_wasip1.go:14` 明写 "Like poll(2), poll_oneoff is level triggered"） | 严重 | netpoll 语义、模板复用 | 改为 level-triggered（§19.1.F3） |
| **F4** | 宿主会**死代码消除**掉 SDK/运行时里"只有模块才用"的符号 → 装载期解析失败 | 严重 | 所有模块 | `stdexport` keepalive 表 + CI 断言（§19.1.F4） |
| **F5** | `myos_main` 用"linker 生成 ABI0 包装 + 加载器直接调用其地址"不可靠（插件构建明确排除 `main`，见 `go.go:205-210`；且 uintptr→func 调用不安全） | 严重 | 所有 `package main` 模块 | 改为"模块在 init 时把 `main` 作为 **func 值**注册给宿主"（§19.1.F5） |
| **F6** | `-myshared` 若从**编译期** importcfg 剔除包 → 无法编译（缺 export data） | 严重 | M0 直接卡住 | 只过滤 **link 期** `importcfg.link`（§19.1.F6） |
| **F7** | 未规定加载器**串行化**；`lastmoduleinit` 依赖 `firstmoduledata` 链尾，并发加载会错乱 | 中 | 并发 apply / 并行加载 | 全局加载锁（§19.1.F7） |
| **F8** | `os.Args`/环境变量对"模块即程序"的模型下语义未定义 | 中 | 业务代码 | PAL args/environ = 宿主；模块级参数走 `service.Args()`（§19.1.F8） |
| **F9** | 无模块**签名**能力（只有 sha256），与"只加载可信模块"的运维需求不符 | 中 | 安全 | 增 Ed25519 签名 + `--require-signature`（§19.1.F9） |
| **F10** | 共享模块清单在 `std.myexport[shared]` 与 `release.toml` 两处，违反单一事实来源 | 中 | 构建一致性 | 只由 `release.toml` 派生（§19.1.F10） |
| **F11** | `.dynsym` 的实际符号名（是否带 ABI 后缀/版本节）未经验证；解析器可能对不上 | 中 | 全部符号解析 | 列为 M0 的**首个验收项**（§19.2.F11） |
| **F12** | M1 的"std.myx 桩只含 fmt/os"会破坏"bootstrap 必须完整"的不变量，易产生误导性失败 | 低 | 里程碑管理 | 桩必须带**独立 `std.myexport`** 并标注（§19.2.F12） |

---

### 19.1 必须改的 10 项（已在正文修订）

#### F1 `pkghashes` 不会覆盖我们共享的标准库 → 改用自研版本元数据（**致命**）

**证据**（`cmd/link/internal/ld/symtab.go:722-740`）：

```go
if ctxt.BuildMode == BuildModePlugin {
    addgostring(..., "go:link.thispluginpath", objapi.PathToPrefix(*flagPluginPath))
    pkghashes := ldr.CreateSymForUpdate("go:link.pkghashes", 0)
    for i, l := range ctxt.Library {          // ← 只遍历**本次链接进模块的包**
        addgostring(..., fmt.Sprintf("go:link.pkgnamelhash.%d", i), l.Pkg)
        addgostring(..., fmt.Sprintf("go:link.pkglinkhash.%d", i), string(l.Fingerprint[:]))
        hash := ldr.Lookup("go:link.pkghash."+l.Pkg, 0)   // ← runtimehash：解析到宿主
        pkghashes.AddAddr(ctxt.Arch, hash)
    }
} else {
    moduledata.AddUint(ctxt.Arch, 0) // pluginpath
    moduledata.AddUint(ctxt.Arch, 0)
    nilSlice() // pkghashes slice
}
```
- `ctxt.Library` = 本次链接**包含**的包（`addlib`）。我们的 `std.myx` 与标准库**不**进模块（§5.2.2 的 `-myshared` 目的正是排除它们）→ 它们不在 `ctxt.Library` → **不会出现在 `pkghashes` 中**。因此 `runtime/plugin.go:51-56` 的版本校验对标准库**完全不生效**。
- 更糟：模块**自带**的第三方包会在 `pkghashes` 里，其 `runtimehash` 指针指向 `go:link.pkghash.<pkg>` —— 宿主没有该包 → **该符号不可解析 → 装载失败**。

**修订（正文已改）**：
1. **patch 02 增加 2 行**：`myosmodule` 构建时**抑制 `pkghashes` 生成**（`if ctxt.BuildMode == BuildModePlugin && ctxt.BuildMode != BuildModeMyosModule`）。
2. 版本一致性改由**我们自己的元数据**保证：
   - 模块构建时把 `std.myexport` 的 `go-version` + `build-id` + `abi` 写入模块的只读字符串（patch 02 生成的 `zz_myos_entry.go` 内 `const`）；
   - 装载期（§10.3 步骤 2）比较模块记录的 `std.build-id` 与已加载 `std.myx` 的 `build-id`；不等 → `-PAL_EABI_MISMATCH`，并打印两边的 `go-version`/`sdk-version`。
3. §6.5 与 §10.5 中"由 `pkghashes` 强制一致性"的表述改为"由自研元数据强制"。

#### F2 `runtime_poll*` 桥不能解析到宿主 → std.myx 自带 netpoll（**致命**）

**证据**：
- `runtime/netpoll.go:4` 的构建标签是 `unix || (js && wasm) || wasip1 || windows`，即**所有平台**的 `runtime_poll*` 都由 runtime 提供；
- 上游 wasip1 的 netpoll 实现在 **runtime** 里（`runtime/netpoll_wasip1.go`），stdlib 侧只声明 `//go:linkname runtime_pollOpen internal/poll.runtime_pollOpen`。
- 我们的模块把 `runtime.*` 解析到**宿主 runtime** → 宿主的 `netpollopen(fd)` 收到的是 `pal` 的**虚拟 fd**，而宿主 epoll/IOCP 期望真实 fd/HANDLE → 网络不可用（Linux 上会 `EBADF`；Windows 上更糟）。

**修订（正文已改 §4.3、§6.1、§5.2.2）**：`std.myx` **自带 netpoll**：
- 排除上游 `internal/poll/fd_poll_runtime.go`（它只有 linkname 声明），改由 **`internal/poll/fd_poll_myos.go`** 提供 9 个桥的**实体实现**；
- 事件源是 `pal_poll_oneoff`（level-triggered，见 F3），由一个 **std.myx 内部的事件驱动 goroutine**（`netpollDriver`）执行；
- 等待/唤醒复用 `rt.NewWaiter/Park/Ready`（与 VKL 同一套等待载体机制，避免第二套）；
- 规模：**+450~600 行**（桥 9 个 + 驱动循环 + 订阅管理 + deadline 定时 + 取消）。

#### F3 `poll_oneoff` 是 **level-triggered**，不是 one-shot（严重）

**证据**：`runtime/netpoll_wasip1.go:13-20`：
```
// WASI preview 1 includes a poll_oneoff host function that behaves similarly
// to poll(2) on Linux. Like poll(2), poll_oneoff is level triggered.
```
以及 `:185`：`func netpollBreak() {}`（wasip1 的 break 是**空实现**——因为超时用 clock 订阅表达，循环会自然重入）。

**修订（§7.5 S1/S2 已改）**：

| 项 | v6.0（错） | v6.1（改） |
|---|---|---|
| 就绪语义 | one-shot/ET，返回即解除订阅 | **level-triggered**（与 WASI/poll(2) 一致） |
| 超时 | `timeout_ns` 参数 | **clock 订阅**（WASI 形状）+ 可选 `timeout_ns` 便捷参数 |
| break | 需要 `wake` 区分 | **不需要**；驱动循环用有限 `delay` 重入 |
| 订阅粒度 | 单个 fd + 读写掩码 | 每个订阅**只读或只写**（WASI 限制）→ 同一 fd 读写需两条订阅 |
| 事件匹配 | 数组下标对应 | **`userdata` 匹配**（WASI 形状） |

`internal/poll` 的 ET/one-shot 契约由 **std.myx 的 netpoll 驱动**实现（把 level 转成一次性消费 + 重新 arm），与上游 `netpoll_wasip1.go` 的做法一致。

#### F4 宿主死代码消除会删掉"只有模块才用"的符号（严重）

**问题**：Go 链接器会对宿主做死代码消除。若宿主自身代码没用到 `service.Register`、`service.Serve`、`rt.Park` 或某些 runtime 函数，它们**不会出现在宿主 `.symtab`** → 模块装载时解析失败。

**修订（§5.3 禁令 B5、§10.4 已改）**：
1. `sdk/loader/stdexport` 包由生成器产出：`var _ = []any{ service.Register, service.Serve, rt.Park, rt.Ready, …, runtime.Gopark, runtime.Goready, runtime.Newobject, … }`（覆盖 SDK 全部导出 + 一份**curated runtime 符号清单**）；
2. 宿主 `main` 必须 `_ "myos.dev/loader/stdexport"`（禁令 B5）；
3. CI 断言：`myos-audit hostsyms app --require symbols.txt` 检查清单内每个符号都在宿主 `.symtab` 中；缺失即失败。

#### F5 `myos_main` 不能用"linker ABI0 包装 + 地址调用"（严重）

**证据**：插件构建**明确排除** `main`：`cmd/link/internal/ld/go.go:205-210` 的 `case BuildModeCShared, BuildModeCArchive, BuildModePlugin: if s == l.Lookup("main", 0) { continue }`（不导出 `main`）。而"取代码地址后用 uintptr→func 调用"需要构造 `funcval`，涉及 GC 与 ABI，不安全。

**修订（§5.2.1 patch 02、§11.3 已改）**：`-buildmode=myosmodule` 由 cmd/go **注入一个生成文件**到 `package main`：

```go
// zz_myos_entry.go（自动生成，不写入用户源码树）
package main

import "myos.dev/service"

// main 是包内标识符，可直接取函数值 → 无需 linker 导出、无需地址调用
var _ = service.RegisterProgram(main)

// 版本元数据（F1）
const (
    myosStdGoVersion = "go1.26.0"
    myosStdBuiltID   = "<std.myx 的 build id>"
    myosStdABI       = 1
)
```
- `service.RegisterProgram(main)` 在模块 `init()` 阶段把 `func()` 交给宿主 → **宿主拿到的是真正的 Go func 值**，调用安全；
- 模块的 `main` 由宿主在"程序启动"时调用（§11.3）；
- `Service` 入口同理：模块在 `init()` 里 `service.Register(name, ctor)`，**彻底取消 `dlsym` 式函数调用**（加载器只需做符号**解析**，不需做函数**调用**）。

#### F6 `-myshared` 只能过滤 link 期 importcfg（严重）

**证据**：`cmd/go/internal/work/exec.go:1605` 与 `:1896` —— 链接步骤使用独立文件 **`importcfg.link`**；编译步骤用的是 `importcfg`（含 `packagefile`，提供 export data）。
若在**编译期**剔除标准库包，模块根本无法编译（缺 export data）。

**修订（§5.2.1 patch 03 已改）**：patch 03 **只改写 `importcfg.link`**，把 `[provided-packages]` 对应的 `packagefile` 行删除，从而让这些包在链接时成为未定义符号（命中 `data.go:229-233` 的 `SDYNIMPORT` 分支）。编译期 importcfg 保持不动。

#### F7 加载必须串行化（中）

`runtime` 的 `plugin_lastmoduleinit` 取"`firstmoduledata.next` 链的最后一个"并做区段重叠检查；并发加载会让两个模块同时进入该链 → 检查失效甚至 `throw`。**修订**：加载器持**全局互斥锁**，`apply` 与 `load` 串行（§10.3 已加注：`load` 全程持 `loader.mu`）。

#### F8 `os.Args`/环境变量语义（中）

| 项 | 定义 |
|---|---|
| `os.Args`（模块内） | = **宿主的 argv**（所有模块一致），保持"进程即视图"的直觉 |
| `os.Environ` | = 宿主环境变量 |
| 模块级参数 | `service.Args()` 返回 `release.toml` 中该模块的 `args = [...]` |
| 修改环境 | 模块内 `os.Setenv` 只影响**本模块视图**（`std.myx` 内部缓存），不回写宿主（避免跨模块污染）；文档明示 |

#### F9 模块签名（中）

```bash
myos-sign gen-key -o keys/myos.ed25519
myos-sign sign dist/modules/feat_v1.myx -k keys/myos.ed25519   # 产出 feat_v1.myx.sig
app --require-signature --pubkey keys/myos.ed25519.pub
```
装载期在 `-PAL_EBAD_MODULE` 语义下校验；`release.toml` 记 `manifest_sha256`。

#### F10 共享模块清单单一来源（中）

`std.myexport` **不再**含 `[shared]` 段；共享模块只在 `release.toml` 声明。模块构建需要的 `-myshared` 文件由
`myos-audit export --std dist/std.myx --release release.toml -o dist/built.myexport` 生成（std 包 + 共享模块 = 一份清单）。

---

### 19.2 必须补的 2 项（已指派到里程碑）

#### F11 `.dynsym` 实际符号名必须**实测确认**（M0 首个验收项）

上游 `elfadddynsym`（`cmd/link/internal/ld/elf.go:2316-2370`）写入 `SymExtname`；但 Go 的 ABI0/ABIInternal 双版本、`·abi0` 后缀、以及是否存在 `.gnu.version` 节，都可能让"名字对不上"。

**M0 验收必须包含**：
```bash
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule -o t.myx ./testdata/hello
readelf -sW t.myx | awk '$7=="UND"{print $8}' | sort | head -50     # 未定义符号名
readelf -V t.myx 2>/dev/null | head                                  # 是否存在版本节
go tool nm t.myx | head -30
```
判定：① 未定义符号名与宿主 `.symtab` 名**逐字匹配**（如 `os.OpenFile`、`runtime.mallocgc`）；② 若出现 `·abi0` 变体或 `.gnu.version`，解析器必须按确定规则处理（记录到 §10.4 的解析器规格中）。

#### F12 M1 的 `std.myx` 桩必须带独立清单（低）

M1 只做最小标准库时，`std.myx` 不是完整版。要求：桩产出自带 `[provided-packages]`（仅 `fmt/os/io/sync/...` 子集）的 `std.myexport`，并在 `/health` 输出 `std.stub=true`。否则 M1 的模块会"看起来能编译、装载时缺符号"，误导排查。

---

### 19.3 已确认**无需修订**的项（复核通过，记录以免重复质疑）

| 项 | 复核结论 | 证据 |
|---|---|---|
| 模块在 `addmoduledata` 之前失败可安全回滚 | 成立 | `addmoduledata` 是唯一不可逆点（§1.6） |
| 抢占对所有模块代码生效 | 成立 | `findfunc` 遍历 `firstmoduledata` 链（`symtab.go:866`），`lastmoduleinit` 会 `modulesinit()` |
| `pluginpath` 自动推导可行 | 成立 | `main.go:70`、`symtab.go:722`；插件构建用 `-pluginpath` 由 cmd/go 传入 |
| `addmoduledata` 的 `.init_array` 入口只在动态链接构建生成 | 成立 | `ld.go:214-260`（`if !ctxt.DynlinkingGo() { return nil,0 }`） |
| 未提供包的符号变 `SDYNIMPORT` | 成立 | `data.go:229-233`（需 `target.IsPlugin()`） |
| 模块不可卸载 | 成立 | `asm_amd64.s:1777-1785`；无 `delmoduledata` |
| wasip1 是合适的模板 | 成立（但需 F2/F3 的改编） | `syscall/*_wasip1.go` 1,800 行；`netpoll_wasip1.go` 是 netpoll 的现成蓝本 |
| VKL 的 park/ready 必须放宿主 | 成立 | `gopark`/`goready` 未导出（`proc.go:445/481`） |
| VKL 与抢占的交汇在 waiter 状态机 | 成立 | `asyncPreempt` 可在任意指令点注入 |
| 标准库按 `GOOS=myos` 编译可避免布局问题 | 成立 | §1.9 的 FD/file 布局差异 |

---

### 19.4 修订对成本与里程碑的影响（已并入 §14、§17.4）

| 项 | v6.0 | v6.1 | 原因 |
|---|---|---|---|
| `std.myx`（含 VKL guest） | ≈2,450 | **≈2,900** | F2：自带 netpoll（+450~600 行） |
| patch 上游改动 | ≈260 | **≈275** | F1：抑制 pkghashes（2 行）；F5：生成入口文件（+15 行，改而不是加 ABI0 包装） |
| 宿主 SDK | 不变 | 不变 | — |
| M0 验收 | 编译通过 + `SYSCALL=0` | **追加 F11 的符号名实测** | 否则解析器规格无法冻结 |
| M1 验收 | 加载 + 打印 `hi` | **追加 F4 的 hostsyms 断言 + F5 的 `RegisterProgram` 路径** | 否则宿主符号缺失会在 M2 才暴露 |
| M3 验收 | http 可用 | **追加 F2/F3 的 netpoll 驱动就绪** | 网络是本轮最大修订点 |

---




### 19.5 F11 的判定规则（两种结果都已定义 → 不再是待定项）

M0 的第一项实测会 dump 模块的未定义符号名（`readelf -sW t.myx | awk '$7=="UND"{print $8}'`）。四种可能结果与对应的**已定规则**：

| 实测结果 | 解析器规则（已定） | 依据 | 额外动作 |
|---|---|---|---|
| **A** 名字逐字（`os.OpenFile`、`runtime.mallocgc`） | 直接按名字查 `hostSyms` / `stdSyms` | `elfadddynsym` 用 `SymExtname`（`elf.go:2316-2370`） | 无 |
| **B** 存在 `·abi0` / `·abiinternal` 后缀 | **三步回退查表**：原名 → 去后缀名 → 加 `·abi0` 名；命中后在 `/health` 统计各分支次数 | ABI0 wrapper 参与 dynsym | 规则写入 §10.4 实现说明 |
| **C** 存在 `.gnu.version` 节 | **忽略版本索引，仅按名字解析**（ABI 一致性由 `std.build-id` 元数据保证，见 §19.1.F1） | 单版本进程内无需符号版本 | 加载器显式跳过该节并记录 |
| **D** 名字带模块路径前缀（如 `myos.dev/std.os.OpenFile`） | **规范化**：按 `objabi.PathToPrefix` 的逆规则去前缀后再查表 | 链接器的 `PathToPrefix` 处理 | 解析器加规范化步骤 |

**结论**：F11 不是设计缺口，而是一次"读表并套用上表"的机械动作；无论实测落入 A/B/C/D 哪一格，都有已定义的正确行为。

### 19.6 修订对设计目标与原则的影响（逐条核对结论）

| 对象 | 是否受影响 | 结论 |
|---|---|---|
| **G1** 一模块跨双宿主 | 否 | 架构未变 |
| **G2** 用户代码零修改（L-A） | 否 | F5 让入口更安全，反而加强 G2 |
| **G3** 完整 Go 能力 | **否，但有一处补强** | F2 让 socket/network 真正可用（原设计会坏），是**修复**而非削弱 |
| **G4** 真异步抢占 | 否 | 未触及 |
| **G5** 热更无停机可回滚 | **机制变、目标不变** | F1 把版本校验从 `pkghashes` 换成自研元数据；F7 串行化加载消除竞态 → G5 仍达成，且更可控 |
| **G6** 文件 I/O 真异步 | 否 | VKL 未变 |
| **G7** 零翻译损耗 | 否 | — |
| **G8** 新宿主可加 | 否 | 成本表未变 |
| **G9** 易跟版（上游改动 ≤300 行） | 否 | F1/F5 改动相抵，仍 ≈260 行 |
| **P1** 最小自实现 | **需如实修订** | 不可再降的自实现点从 2 个增至 **3 个**（新增 netpoll）；理由：宿主 runtime 的 netpoll 使用宿主 fd，原理上不可复用（§19.1.F2）。已更新 §3.2 |
| **P2** 少量修改易跟版 | 否 | 上游改动行数未变 |
| **P3** 用户代码即原生 Go | **加强** | F5 去掉"取函数地址调用"的不安全做法 |
| **P4** 编译期独立 | 否 | F6 澄清了 `-myshared` 只作用于 link cfg，独立性与 C4 不变 |
| **P5** 不重复实现已有能力 | **需如实修订** | 与 P1 同源：netpoll 属"上游有但不能用"的例外，已列入 P1 的"不可再降三点" |
| **P6** 可扩展不返工 | 否 | F3 让 poll 语义对齐 WASI，反而更利于扩展 |
| **C1** 模块零 SYSCALL | 否 | — |
| **C2** 上游改动 ≤300 行 | 否 | ≈260 |
| **C3** 模块不含 runtime 定义 | 否 | — |
| **C4** 编译期无宿主依赖 | 否 | — |
| **C5–C8** | 否 | — |
| **新增** | **C9**：模块与 `std.myx` 的版本一致性**不得**依赖 `pkghashes`（它不覆盖未链接的包） | §19.1.F1 |

**总裁定**：**F1–F12 不改变任何设计目标（G1–G9）与不可协商约束（C1–C8）；原则层只有 P1/P5 的"自实现清单"被如实扩充 1 项（netpoll），并新增约束 C9。** 其余全部属于"机制修正 / 澄清 / 补漏"，方案主体架构（宿中原生运行时 + std.myx 统一标准库 + 45 原语 PAL + VKL + 模块不可卸载）保持不动。

---

## 20. 落地交接（在另一台机器上开工）

### 20.1 目标环境（**开发机 = Windows，全程纯 Go，不需要 C 编译器**）

| 项 | 要求 | 说明 |
|---|---|---|
| **开发机 OS** | **Windows 10 21H2+ / Windows 11 x64** | 工具链、`std.myx`、模块、宿主 app 全部可在此机上编译 |
| **C 编译器** | **不需要**（不装 gcc/clang/MSVC） | 全程 `CGO_ENABLED=0`；唯一的例外是 `-race`（见下），本环境不启用 |
| `make` | **不需要** | 用纯 Go 任务运行器 `tools/mk`（`go run ./tools/mk <target>`），避免 Windows 上装 make |
| 必需工具 | `git` 2.30+、`curl.exe` 与 `tar.exe`（Win10 1803+ 自带） | 无需 MSYS2/Cygwin |
| **bootstrap Go** | **Go 1.24.6 或更高**（官方 Windows 安装包即可） | `make.bat` 用它来构建 go-myos（Go 1.26 的 bootstrap 要求） |
| 磁盘 | ≥ 25 GB | Go 源码 + 工具链 + GOCACHE（约 3–5 GB） |
| 内存 | ≥ 8 GB | 全量构建 + 测试 |
| 网络 | `dl.google.com`、`go.googlesource.com`、`proxy.golang.org` | 首次拉源码与依赖 |
| **Linux 运行时** | **WSL2（推荐）** 或 **Linux CI runner** | 见 §20.1.2 —— 这是本环境下最关键的一条 |

#### 20.1.1 为什么不需要 C 编译器（逐项核对）

| 环节 | 是否需要 C 编译器 | 原因 |
|---|---|---|
| `make.bat` 构建 go-myos | **否** | Go 自举只需要一个已安装的 Go（bootstrap），不需要 C 工具链 |
| 交叉编译 `GOOS=myos` 的 `std.myx` / 模块 | **否** | `CGO_ENABLED=0`（C-? 见 §3.3 C1/C3） |
| 交叉编译 `GOOS=linux` 的宿主 app（从 Windows） | **否** | 同上；纯 Go 交叉编译是一等能力 |
| 编译 `GOOS=windows` 的宿主 app | **否** | 同上 |
| 汇编（`asm_myos_*.s`） | **否** | 由 Go 自带汇编器处理，不经 C 工具链 |
| `x/sys` 的 myos 移植 | **否** | 只改 `.s` 与 build tag |
| 生成 `hostsyms`（读 PE/ELF 符号表） | **否** | `debug/pe`、`debug/elf` 是纯 Go |
| **`go test -race` / `go build -race`** | **是**（需要 cgo 的 race runtime） | **本环境不启用**：见 §13.6 的四项替代 |

#### 20.1.2 Linux 宿主怎么跑（本机无 Linux 时的两条路）

方案的第一个运行目标是 **Linux 宿主**（PAL 最便宜：≈1,050 行）。Windows 开发机要跑它，有两条路：

| 路线 | 做法 | 代价 | 适用 |
|---|---|---|---|
| **A（推荐）WSL2** | `wsl --install -d Ubuntu-22.04`；在 WSL 内只装 `git`（可选装 `golang` 仅作 bootstrap），**不装 gcc** | 需要开启虚拟化；`/mnt/c/...` 跨文件系统 I/O 慢 → 仓库建议放在 WSL 的 `~/myos`，Windows 侧用 VS Code Remote-WSL 编辑 | M0–M5 在 WSL 内跑测试 |
| **B Linux CI runner** | GitHub Actions `ubuntu-22.04` / GitLab Runner（docker executor） | 反馈延迟（分钟级）；调试不便 | 无 WSL2 时；或作为 T1/T2 的回归执行地 |
| **C Windows 先行**（回退） | 把 M6 的 Windows 宿主实现提前到 M2 之后，Linux 宿主退到 CI 验证 | 首个运行目标变成最重的宿主（PAL ≈2,600 行），风险前置 | 完全无法用 WSL2 且没有 Linux CI 时 |

> **默认选择 A**：开发机 Windows（编辑 + 编译 + 门禁），WSL2 内跑"运行期测试"（装载、conformance、VKL、抢占）。这样既不装 C 编译器，也保住"先做便宜宿主"的顺序。
> **若 WSL2 不可用**，则执行 C：Milestone 顺序改为 M0→M1→**M6(Win)**→M2…，并在 §14 记录该变更。

#### 20.1.3 本环境的已知限制（必须记录）

| 限制 | 影响 | 替代 |
|---|---|---|
| **无 `-race`**（全环境） | 模块与宿主的数据竞争都无法用 race detector 发现 | §13.6 的四项替代：宿主侧手工审读 + `testing/synctest` 确定性模型检查 + `GOMAXPROCS=8 -count=100` 高压一致性 + fd/goroutine 泄漏门禁 |
| **无 Linux 本地内核** | Linux 宿主的内核相关行为（io_uring、epoll 边角）只能在 WSL2/CI 上验证 | 同 §20.1.2 |
| **CRLF 换行** | `git apply` 打 patch 会失败（patch 内含 LF 上下文） | 仓库根放 `.gitattributes`：`*.patch -text`、`* text=auto eol=lf`；`git config core.autocrlf false` |
| **路径长度 / 大小写** | Windows MAX_PATH 与不区分大小写可能掩盖某些路径 bug | 仓库路径保持短；conformance 里显式测大小写敏感差异（Linux 下跑） |



### 20.2 首次获取（Windows 命令）

```powershell
# ① 源码：git clone（含完整历史，便于后续 rebase，见 §16.3）
git clone --branch go1.26.0 --depth 1 https://go.googlesource.com/go go-myos
Get-Content go-myos\VERSION                                  # 期望 go1.26.0

# ② bootstrap Go：用官方 Windows 安装包装一个 Go 1.24.6+（go-myos 用它自举）
go version                                                   # 期望 go1.24.6 或更高

# ③ 校验行尾（Win 上最关键的一步，否则 patch 打不上）
git config --global core.autocrlf false
```

**仓库根必须有的 `.gitattributes`**（否则 `git apply` 会因为 CRLF 失败）：

```
*.patch      -text
*.go         text eol=lf
*.s          text eol=lf
*.md         text eol=lf
.gitattributes text eol=lf
```

### 20.3 仓库骨架（一次性）

```
myos\                                  # 新建仓库（建议私有）
├── go-myos\                           # ← git clone 的 Go 源码（独立目录或 submodule）
│   └── patches\0[1-6]-*.patch         #   按 §5.2.1 编写（共 ≈260 行）
├── sdk\                               # go.mod: module myos.dev/sdk
│   ├── loader\  loader\stdexport\  loader\cmd\export\  loader\cmd\hostsyms\
│   ├── pal\{abi,internal,posix,windows}\
│   ├── rt\  aio\  service\
├── std\                               # go.mod: module myos.dev/std
│   └── cmd\std\main.go
├── tools\                             # myos-audit / myos-difftest / myos-port-check / myos-ecosystem
│   └── mk\                            # ← 纯 Go 任务运行器（替代 make，见 §20.5）
├── testdata\{conformance,diff}\  corpus.txt
├── docs\{platform-diff.md,limitations.md,host-porting-guide.md}
├── .gitattributes                     # 见 §20.2（CRLF 防护）
└── go.work                            # use .\sdk .\std .\tools
```

### 20.4 Day-1 的最小步骤（**Windows 上执行**，5 步，每步有验收）

```powershell
# 0) 设定 bootstrap（已安装的 Go 1.24.6+）与 PATH
$env:GOROOT_BOOTSTRAP = "C:\Program Files\Go"
$env:PATH = "C:\tools\myos\go-myos\bin;" + $env:PATH

# ① 建工具链（Windows 用 make.bat；不需要 C 编译器）
cd C:\tools\myos\go-myos
foreach ($p in Get-ChildItem patches\0*.patch) { git apply $p.FullName }
cd src
.\make.bat                                                   # 产出 ..\bin\go.exe
go env GOROOT                                                # 期望 C:\tools\myos\go-myos
GOOS=myos GOARCH=amd64 go tool dist list | Select-String myos  # 期望 myos/amd64 myos/arm64

# ② 编 std.myx 骨架 + 导清单（M0 阶段可只含 fmt/os/io/sync）
cd C:\tools\myos\std
$env:GOOS="myos"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -buildmode=myosmodule -o ..\dist\std.myx .\cmd\std
go run myos.dev/sdk/loader/cmd/export -o ..\dist\std.myexport ..\dist\std.myx

# ③ 编测试模块并做 F11 实测（§19.5）—— 用 go tool nm / objdump，不依赖 readelf
cd C:\tools\myos\testdata\hello
go build -buildmode=myosmodule -myshared=..\..\dist\std.myexport -o t.myx .
go tool nm t.myx | Select-String " U " | Select-Object -First 50      # 归类到 A/B/C/D
go tool nm t.myx | Select-String " T runtime\." | Measure-Object      # 期望 Count=0（C3）
go tool objdump t.myx | Select-String "SYSCALL" | Measure-Object      # 期望 Count=0（C1）

# ④ 编宿主 app：先编 Windows 宿主（本机即可跑），再交叉编 Linux 宿主（在 WSL2 跑）
cd C:\tools\myos
$env:GOOS="windows"; go build -o dist\app.exe .\cmd\hostloader        # 用 go-myos
$env:GOOS="linux";   go build -o dist\app-linux   .\cmd\hostloader    # 交叉编译，无需 C
.\dist\app.exe --check testdata\hello\t.myx                            # 期望全解析
.\dist\app.exe --run   testdata\hello\t.myx                            # 期望打印 hi
go run .\tools\myos-audit hostsyms .\dist\app.exe --require sdk\loader\stdexport\symbols.txt   # F4

# ⑤（可选但推荐）Linux 宿主在 WSL2 内跑：仓库放在 WSL 的 ~/myos 以保证 I/O 性能
wsl -d Ubuntu-22.04 -- bash -lc 'cd ~/myos && ./dist/app-linux --run testdata/hello/t.myx'
```

> **注意**：`readelf` 在纯 Windows 环境不可用，故 Step ③ 全部改用 `go tool nm` / `go tool objdump`（二者本身就是 Go 自带的、跨平台可用的工具）。§19.5 的符号归类用 `go tool nm` 的 `U` 行即可完成。

**M0 的退出条件**：§14 的 M0 行 + §19.5 的符号名归类已写入 §10.4。

### 20.5 任务运行器（纯 Go，替代 make）

`tools/mk/main.go` 提供与平台无关的目标（Windows 上直接 `go run .\tools\mk <target>`，Linux/WSL 上 `go run ./tools/mk <target>`）：

| 目标 | 作用 |
|---|---|
| `toolchain` | 应用 6 个 patch + `make.bat`/`make.bash`（按 `runtime.GOOS` 自选） |
| `std` | 编 `std.myx` + 原子产出 `std.myexport`（build-id 一致） |
| `app` | 编宿主 app（默认 `GOOS=windows`；`-host=linux` 交叉编） |
| `modules` | 编 `testdata/*` 与业务模块 |
| `gates` | `myos-audit deps/link/resolve/shared-types` + `myos-port-check` 4 断言 + B1–B5 |
| `test` | `go test ./sdk/... ./tools/...` + synctest 模型检查 |
| `smoke` | 装载 + 运行 `testdata/hello` 与 conformance 子集 |
| `all` | `toolchain → std → app → gates → test → smoke` |

**规则**：所有构建只允许经 `mk`，禁止裸 `go build`（防止忘 `GOOS`，见 §20.7 坑 1）。


### 20.6 CI 骨架（T0 最小集；运行期测试放在 Linux runner）

```yaml
# 每个 PR
- bash: go run ./tools/mk toolchain      # 缓存 go-myos（key = Go tag + patch hash）
- bash: go run ./tools/mk std            # 编 std.myx + std.myexport（原子产出）
- bash: go run ./tools/mk gates          # myos-audit 4 子命令 + port-check 4 断言 + B1–B5
- bash: go run ./tools/mk app            # 编宿主 app（断言 B1–B5）
- bash: go test ./sdk/... ./tools/...  # 单测（含 waiter 状态机 synctest）
- bash: go run ./tools/mk smoke          # 装载 + 运行 testdata/hello 与 conformance 子集
```
缓存键必须含 `patch hash`，否则 rebase 后会用到旧工具链（这是最常见的假绿）。

### 20.7 交接检查表（目标机 Windows）

| # | 检查 | 通过标准 |
|---|---|---|
| 1 | `go-myos/bin/go` 能 `GOOS=myos` 编译 | `go tool dist list` 含 myos |
| 2 | 宿主 app 无 `-s`/`-w` 且 `.symtab` 有 `runtime.mallocgc` | B2 断言 |
| 3 | `std.myexport` 与 `std.myx` 的 `build-id` 一致 | S4 校验 |
| 4 | `testdata/hello` 的 `SYSCALL` 计数为 0 | C1 |
| 5 | `t.myx` 中 `runtime.*` 全为 `U` | C3 |
| 6 | `myos-audit hostsyms --require` 通过 | F4 |
| 7 | §19.5 的符号名归类已记录 | F11 闭环 |

### 20.8 目标机（Windows）最容易踩的 7 个坑（按发生概率排序）

| # | 坑 | 现象 | 预防 |
|---|---|---|---|
| 1 | 忘了 `GOOS=myos`（PowerShell 里 `$env:GOOS` 未设或未生效） | 编出宿主二进制，`myos-audit link` 报 `SYSCALL>0` | 全部构建走 `go run ./tools/mk`，禁止裸 `go build`；`mk` 每次显式设置三个环境变量并打印 |
| 2 | 宿主用了 `-ldflags=-s` | 启动即 78 + "no .symtab" | S1 断言 + CI 检查 |
| 3 | 用**上游** Go 编宿主 | 缺 `MyosLastModuleInit` 等导出 | B1：构建脚本断言 GOROOT 路径含 `go-myos` |
| 4 | `std.myexport` 与 `std.myx` 不同步 | 装载期 `-PAL_EABI_MISMATCH` | `mk std` 原子产出两者；CI 校验 build-id |
| 5 | `GOROOT`/`go.work` 混用两套工具链 | 编译成功但符号/布局异常，极难排查 | 都用 `go env GOROOT` 显式确认；`mk` 启动时打印并校验 |
| 6 | **CRLF 破坏 patch**：`git apply` 报 `patch does not apply` | 6 个 patch 一个都打不上 | 仓库根放 `.gitattributes`（§20.2）；`core.autocrlf=false`；patch 目录标 `-text` |
| 7 | **`make.bat` 自举找不到 bootstrap**：报 `go: cannot find GOROOT` / bootstrap 版本过低 | `make.bat` 直接失败 | 显式设置 `$env:GOROOT_BOOTSTRAP` 指向已安装的 Go（≥1.24.6）；`mk toolchain` 会先检查并打印该变量 |

> 补充：第 6/7 条是"Windows 开发机特有"的两类失败，Linux 开发机不会遇到；它们是换机后最容易被误判为"方案有问题"的地方。

---

*文档结束（v7.0 终版）。本文 + §18 确认记录 + §19 自审修订 + §20 交接清单，构成可直接交接开发的完整交付物；所有实现细节以本文为准，任何冲突以本文为仲裁依据。*

