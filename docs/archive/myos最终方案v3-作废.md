# MyOS 最终交付方案 v3.0（架构更正版）

**面向 Go 1.26.0 的跨宿主虚拟 ABI 与模块化运行时**

> **本文取代 v2.0（`myos最终方案v2.md`）。** v2 存在**重大架构错误**：它把产物拆成 `stage0` + `loader.myx` 两件，并为了让 `loader.myx` 跨宿主通用而发明了"`GOOS=myos` 的 Go 运行时 port"（删段寄存器 TLS、统一 arena、stage0 合成 auxv、自建抢占原语……）。这是**错误方向**：**产物里没有 `loader.myx`**，**hostloader 本身就是主程序**。v3 按此更正，并因此**删除 v2 的 §5.4/§5.5/§6/§7/§8 全部内容与 §4 的大部分 ABI**（它们是在解决一个自己制造的问题）。
> 实证基线仍是 `go1.26.0`（本地源码树 + 反汇编实测，见 §1）。

---

## 0. 更正声明：错在哪、为什么错、更正后的收益

### 0.1 v2 的错误链（一句话）

v2 假设"`loader.myx` 是 `GOOS=myos` 编译的模块，需要一个不含 Go 运行时的 `stage0` 来装载它"，于是**被迫让 Go 运行时本身跨宿主通用**，进而不得不删掉段寄存器 TLS、统一 arena 参数、让 stage0 合成 auxv、自建抢占原语——**这四个问题全部是自造的**。

### 0.2 更正后的正确模型

```
HostLoader（每宿主一个，用**宿主原生 GOOS** 编译的普通 Go 程序）
  = 主程序 / 进程本体 / 唯一的 Go 运行时持有者
  ├─ Go 运行时           ← 宿主原生：linux 用 FS，windows 用 GS；epoll/IOCP；
  │                         信号抢占、arena、auxv、GC 全部是 Go 自己的、免费的
  ├─ PAL 实现（宿主原生 API：Linux syscall / Win32）
  ├─ 纯 Go 模块加载器（ELF/PE 解析 + 重定位 + 双命名空间符号解析）
  ├─ Registry / Supervisor / Upgrader
  └─ 用户编排代码（加载顺序、灰度、签名、热更策略）← 用户自行定制编译
        │（我的世界：模块 = GOOS=myos，**不含运行时**）
        ▼
  std.myx（myos 标准库，全局仅一份）+ 业务模块 *.myx
```

**关键点**：`GOOS=myos` **只用于模块**，而**模块里没有 Go 运行时**。运行时永远由 hostloader 以宿主原生形态提供。因此：

| v2 的难题 | 更正后 | 为什么 |
|---|---|---|
| 段寄存器 TLS 跨宿主冲突（FS vs GS） | **消失** | 模块无运行时 → 无 `get_tls`；运行时用宿主的原生 TLS |
| arena / 堆基址随机化 / `physPageSize` | **消失** | 堆属于 hostloader 的原生运行时 |
| stage0 合成 auxv / vDSO | **消失** | auxv 由宿主 loader 给 hostloader，常规路径 |
| 自建异步抢占原语 | **消失** | hostloader 是原生 Go → `SIGURG` / `SuspendThread` 抢占天然可用（**G4 免费达成**） |
| netpoller / `pal_ev_*` | **大幅简化** | 模块的 `internal/poll` 调 `runtime_pollOpen` 等 → 解析到宿主 runtime 的原生 netpoller |
| 自建 `.pal_imp`/`.pal_mod` 自定义 section | **删除** | 用 Go 已有的 `.dynsym` + `moduledata.pluginpath` + `pkghashes` |
| 自建异常桥（VEH/ucontext） | **消失** | 故障处理是宿主运行时的事 |

### 0.3 更正所依据的实测证据（新增，本次核验）

| # | 事实 | 证据 |
|---|---|---|
| F1 | **宿主原生 Go 二进制有完整 `.symtab` 与纯 Go 符号名，但没有 `.dynsym`** | 用 `debug/elf` 解析本次构建的 linux/amd64 `hello`：`SHT_SYMTAB` 64,536 B / 2,688 个符号（`runtime.mallocgc=0x477e80`、`runtime.gopark=0x4793e0`、`runtime.newobject=0x41d860`）；`f.DynamicSymbols()` 返回 **`no symbol section`** |
| F2 | 因此**上游 `plugin` 只能靠 cgo**（`dlopen` + `-rdynamic`/外部链接才产生 `.dynsym`） | `plugin/plugin_dlopen.go:5` 构建标签 `(linux && cgo) \|\| ...`；`cmd/link/internal/ld/lib.go:1777` 的 `-rdynamic` 仅在外部链接路径；`go.go:236/251` 的 `dynexp` 只由 `cgo_export_*` 驱动 |
| F3 | **Go 运行时自带"模块注册"入口，且是 linkname 公开的** | `runtime/plugin.go:12` `//go:linkname plugin_lastmoduleinit plugin.lastmoduleinit`：它完成"取最后一个 moduledata → 查重（`pluginpath`）→ 区段重叠检查 → `pkghashes` 版本校验 → 建 `typemap` → `itabAdd` → `modulesinit()` → 返回 `inittasks`" |
| F4 | **`plugin.Open` 的完整步骤已知，可逐段替换** | `plugin/plugin_dlopen.go:77-124`：`dlopen` → `lastmoduleinit()` → **`doInit(initTasks)`** → 逐符号 `dlsym` 回填。**我们只需替换 `dlopen` 与 `dlsym`，其余全部复用** |
| F5 | **`pluginpath` 由 linker 写入 `moduledata`** | `cmd/link/internal/ld/main.go:70` `-pluginpath`；`symtab.go:722` 写 `go:link.thispluginpath` |
| F6 | **`addmoduledata` 只在动态链接构建里生成 `.init_array` 入口** | `cmd/link/internal/ld/ld.go:214-260` `PrepareAddmoduledata`：`if !ctxt.DynlinkingGo() { return nil,0 }`；但 `runtime/asm_amd64.s:1777-1785` 的 `runtime·addmoduledata` 函数本身**无条件存在** |
| F7 | 段寄存器 TLS 是**编译期**固化（v2 据此做了移除，v3 不需要） | `cmd/internal/obj/x86/asm6.go:2495-2610` `prefixof`：`Hlinux→0x64(FS)`、`Hdarwin→0x65(GS)`、`default→log.Fatalf` |
| F8 | `moduledata` **只增不删**（v2 的 E2 成立，v3 保留该结论） | `runtime/asm_amd64.s:1777-1785` 仅链表追加；全树无 `delmoduledata` |
| F9 | 39 个 `SYSCALL` 点是闭集（用于 C1 门禁与"模块不含运行时"的验证） | linux/amd64 hello 与 http 服务端均 39 个；windows/amd64 为 0 个（§1） |

---

## 1. 实证基线

（沿用 v2 §0 的测量，并新增 F1–F9。）

### 1.1 测量命令（可复现）

```bash
curl -O https://dl.google.com/go/go1.26.0.src.tar.gz   # 34,095,450 B；go/VERSION=go1.26.0
curl -O https://dl.google.com/go/go1.26.0.windows-amd64.zip
GOOS=linux  GOARCH=amd64 go build -o hello_linux . ; go tool objdump hello_linux   | grep -c SYSCALL   # 39
GOOS=windows GOARCH=amd64 go build -o hello_win.exe; go tool objdump hello_win.exe | grep -c SYSCALL   # 0
```

### 1.2 39 个 `SYSCALL` 点（闭集，逐函数）

`runtime.raise`(3)、`runtime.clone`(3)、`time.now`(2)、`runtime.raiseproc`(2)、`runtime.write1`、`runtime.usleep`、`runtime.timer_settime`、`runtime.timer_delete`、`runtime.timer_create`、`runtime.tgkill`、`runtime.sysMunmap`、`runtime.sysMmap`、`runtime.sigreturn__sigaction`、`runtime.sigaltstack`、`runtime.settls`、`runtime.sched_getaffinity`、`runtime.rtsigprocmask`、`runtime.rt_sigaction`、`runtime.read`、`runtime.osyield`、`runtime.open`、`runtime.nanotime1`、`runtime.mincore`、`runtime.madvise`、`runtime.gettid`、`runtime.getpid`、`runtime.futex`、`runtime.exitThread`、`runtime.exit`、`runtime.closefd`、`syscall.rawVforkSyscall`、`syscall.rawSyscallNoError`、`internal/runtime/syscall/linux.Syscall6`（合计 39）。

> **在 v3 中，这 39 个点全部属于 hostloader 的 Go 运行时**（宿主原生，合法使用宿主 syscall），**不属于 guest**。C1 只约束 `.myx` 模块：**模块内 `SYSCALL` 计数必须为 0**。

### 1.3 GOOS 标签暴露面（生态约束，v2 §11 结论保留）

`runtime` 213/579、`syscall` 255/298、`internal/poll` 32/54、`os` 95/160、`net` 108/229、`internal/syscall/unix` 62/86、`os/exec` 12/25、`os/signal` 6/11、`os/user` 11/21；`syscall` linux/amd64 实现体量 6,113 行。`go/build/build.go:1955-1966` 的别名只有 android→linux、illumos→solaris、ios→darwin 三对。

---

## 2. 产物模型（更正后的唯一正确形态）

| 产物 | 是什么 | 用什么编译 | 谁构建 | 频率 | 平台相关 |
|---|---|---|---|---|---|
| **A** `go-myos` 工具链 | 编译器 + linker（新增 `GOOS=myos` 与 `-buildmode=myosmodule`） | 上游 Go + patch | 平台方 | 每 Go 版本 | 否 |
| **B** `hostloader` | **主程序**：原生 Go 程序，含运行时 + PAL 实现 + 模块加载器 + 编排 | `go build`（**宿主原生 GOOS**：`linux` 或 `windows`） | **用户可自行定制编译**（import `myos.dev/loader` SDK + 自己的编排） | 每次发布/每宿主 | **是**（每宿主一个） |
| **C** `std.myx` | myos 标准库模块（`os`/`net`/`syscall`/`internal/poll` 的 myos 实现 + 共享类型），**全局仅一份** | `go-myos`，`GOOS=myos -buildmode=myosmodule` | 平台方 | 跟 Go 版本 | **否**（跨宿主同一文件） |
| **D** 业务模块 `*.myx` | 全部业务代码（既无"主程序"概念，也无 `init.myx` 特殊地位） | 同上 | 用户/业务方 | 日常 | **否**（跨宿主同一文件） |

**结论**：**没有 `stage0`，没有 `loader.myx`，没有 `app.myx` 主程序模块**。运行时的宿主形态由 B 提供；跨宿主的只有 C 与 D。

**依赖方向**：A 编译 C/D；B 加载运行 C/D；**A 与 B 之间没有构建依赖**——B 只需要 PAL 契约（一份 `.h`/Go 接口），不需要 A。

### 2.1 进程内结构（两个"世界"共享一个运行时）

```
进程 = hostloader（原生 Go 程序）
├── 宿主世界（原生 GOOS=linux|windows）
│     ├── Go 运行时：GMP、GC、sysmon、netpoller（epoll/IOCP）、信号/抢占、arena、auxv
│     ├── 原生标准库（hostloader 自己用的 fmt/os/net/http…）
│     └── PAL 实现：pal_file_*、pal_socket、pal_aio_*、pal_syscall6 …
│
├── 我的世界（GOOS=myos，全部 dynlink）
│     ├── std.myx：myos 版 os/net/syscall/internal/poll/time + 共享类型（**唯一一份**）
│     └── 业务模块：只含自身代码、类型、pclntab、`moduledata`
│
└── 符号解析（模块 → 两个命名空间）
      ├── `runtime.*`, `internal/runtime/*`, `runtime/*`  → **宿主世界**（原生运行时）
      └── 其余（含 `pal_*`、`os.*`、`net.*`…）            → **std.myx**（我的世界）
```

**为什么必须"两个世界"**：
1. 运行时**不能**跨宿主（F7：TLS 前缀编译期固化；arena/auxv 同理）→ 必须由 B 以原生形态提供。
2. 标准库**不能**用宿主原生形态：模块的 `os`/`net` 若解析到宿主原生版，行为是 linux/windows 绑定的，跨宿主即失真；而且 Windows 宿主的 `syscall.Read` 与 Linux 签名/语义不同（§1.3 的 syscall 面）→ 必须由 C 提供 myos 版。
3. 若每个模块各自带一份标准库，则**同名类型跨模块不互操作**（Go 的 type identity）→ 必须全局一份（C）。

### 2.2 类型身份与版本一致性（由 Go 自身机制保证）

`runtime/plugin.go:13-60` 的 `plugin_lastmoduleinit` 已经实现了：

- `moduledata.pluginpath` 空 → `throw`；重复 `pluginpath` → 拒绝（`plugin already loaded`）；
- 与已加载模块的 `text/bss/data/types` 区段重叠 → `throw`；
- **`pkghashes` 校验**：模块携带它依赖的每个包的 `linktimehash`，与宿主（或 std 模块）里 `runtimehash` 的指针值比对，不等 → `plugin was built with a different version of package <name>`。

→ **我们直接复用**，无需自造版本协议。业务侧约束与原生 `plugin` 相同：`Migrate`/接口类型必须来自 `std.myx` 或双方共依赖的模块。

---

## 3. 与 v2 的差异清单（逐章：保留 / 删除 / 重写）

| v2 章节 | v3 处置 | 原因 |
|---|---|---|
| §0 实证基线 | **保留**（并入 §1） | 测量有效 |
| §1 E1（TLS 跨宿主） | **撤销** | 模块无运行时 → 不存在该问题 |
| §1 E2（模块不可卸载） | **保留**（→ v3 §7.1） | `moduledata` 只增不删（F8） |
| §1 E3（plugin 需 cgo） | **保留并升级**（→ v3 §4） | F1/F2 证明：需替换的是**加载器**而非插件机制 |
| §1 E4（42 原语漏通用出口） | **保留**（→ v3 §5.3） | `syscall.Syscall6` 仍是任意 syscall 通道 |
| §1 E5（静态改写误判） | **保留**（→ v3 §10.2） | 39 点闭集；改写降级为安全网 |
| §1 E6（零修改边界夸大） | **保留**（→ v3 §9.1） | GOOS 编译期语义仍在 |
| §1 E7（poll 语义 ET） | **删除** | 事件系统归宿主原生 netpoller，ABI 不再暴露 `pal_ev_*` |
| §1 E8（全异步 vs futex 悖论） | **部分保留** | aio 仅文件数据面（→ v3 §8.2）；futex 归运行时，无需决策 |
| §1 E9（reaper 惊群） | **保留**（→ v3 §8.4） | 分区仍必要 |
| §1 E10（文件 poll 恒就绪） | **删除** | 无 `pal_poll`；Deadline 语义由宿主 netpoller + `pal_file_set_deadline` 决定 |
| §1 E11（6 个隐式原语） | **删除**（mmap/madvise/mincore/affinity/timer 归运行时） | 只有 `pal_getrandom` 保留 |
| §1 E12（arena/堆随机化） | **删除** | 归宿主运行时 |
| §2 目标与约束 | **重写**（→ v3 §6） | G1/G3/G4 的达成路径完全改变 |
| §3 总体架构 | **重写**（→ v3 §2） | 产物模型更正 |
| §4 PAL ABI（78 原语） | **重写为 47 原语**（→ v3 §5） | 运行时类原语全部消失 |
| §5 工具链 fork（含 18 注册点、TLS 移除、`.pal_imp`） | **重写**（→ v3 §4） | 无运行时 port、无自定义 section |
| §6 stage0 | **删除** | 无 stage0 |
| §7 线程/抢占 | **删除**（仅留 §7.5 的"模块不得创建线程"约束） | 抢占归原生运行时 |
| §8 内存模型 | **删除** | 归原生运行时 |
| §9 I/O 模型 | **保留但重写执行位置**（→ v3 §8） | aio 执行在宿主，决策在 std.myx |
| §10 模块系统 | **保留**（→ v3 §7） | 不可卸载 + 代际封存 + apply 状态机仍有效 |
| §11 兼容性与审计 | **保留**（→ v3 §9） | L-A/L-B/L-C 与 `myos-audit` 仍有效 |
| §12 构建分发 | **重写**（→ v3 §10） | 三条构建线改为"工具链 / hostloader / 模块" |
| §13 里程碑 | **重写**（→ v3 §11） | 关键路径改变（M2 大幅提前） |
| §14 风险/决策 | **重写**（→ v3 §12） | 新增"无运行时 port"带来的新风险 |
| §15 附录 | **重写**（→ v3 §13） | ABI/加载器/模块元数据 |

---

## 4. 工具链 fork 规范（`go-myos`）

### 4.1 `GOOS=myos` 的定位（只影响模块，不影响运行时）

`GOOS=myos` 的编译目标**只为 `std.myx` 与业务模块**服务。因此不需要任何 `runtime/*_myos.go`、`os_myos.go`、`sys_myos_*.s`。

**关键机制（实测证据驱动）**：
- 模块构建采用 **"插件语义 + 内部链接 + 显式共享包清单"**：
  - `DynlinkingGo()` 为真（`cmd/link/internal/ld/lib.go:285`：`BuildModeShared || linkShared || BuildModePlugin || canUsePlugins`）；
  - 被 std/host 提供的包**不进入链接**（对应 `data.go:229-233`：`rs` 类型为 `Sxxx`/`SXREF` 且 `target.IsPlugin()` 时置 `SDYNIMPORT`）→ 模块内**只有自己的代码**；
  - 输出 `ET_DYN` + `.dynsym`/`.dynstr`/`.rela.dyn`/`DT_*`，`moduledata.pluginpath` 由 `-pluginpath` 写入（`main.go:70`、`symtab.go:722`）；
  - `runtime.addmoduledata` 与 `go:link.addmoduledata` 由 `PrepareAddmoduledata` 生成（`ld.go:214-260`，条件恰为 `DynlinkingGo()`）。

**共享包清单从哪来**：`std.myx` 与 hostloader 各自在构建时导出一份 **导出符号清单**（`*.myexport`，由 `myos-audit export` 从 `.symtab` 生成，格式见 §13.3）。模块构建时 `cmd/go` 把这些包从 `importcfg` 中剔除（等价于 `-linkshared` 的 cfg 效果），于是它们成为未定义符号，由加载器在装载期解析。

> **这就是 F1/F2 的工程结论**：上游 `plugin` 之所以离不开 cgo，只是因为它用 `dlopen`/`dlsym` 做"映射 + 符号解析"这两件事。我们把这两件事换成纯 Go 实现，**其余（`lastmoduleinit`、`doInit`、types/itabs 注册、`pkghashes` 版本校验）全部复用 Go 运行时**（F3/F4）。

### 4.2 注册点清单（相对 v2 大幅缩减）

| # | 文件 | 改动 |
|---|---|---|
| 1 | `src/internal/goos/gengoos.go` | GOOS 列表加 `myos`，`go generate` 产出 `zgoos_myos.go`（`GOOS="myos"`） |
| 2 | `src/internal/goos/unix.go` 语义 | 把 `myos` 归入 `UnixOS` 集合（使 `//go:build unix` 文件参与编译，这是 `os`/`net`/`internal/poll` 复用 unix 变体的前提） |
| 3 | `src/go/build/build.go:1955-1966` `matchTag` | 新增 `if ctxt.GOOS == "myos" && name == "linux" { return true }`；**并且**同步 `goodOSArchFile`（`build.go:1993-2003`） |
| 4 | `src/internal/platform/supported.go` | 加入 `{myos,amd64}`、`{myos,arm64}`；`BuildModeSupported` 新增 `case "myosmodule"`；**不**改 `plugin` 白名单（我们不使用标准 plugin） |
| 5 | `src/cmd/dist/build.go:89-105` `okgoos` | 追加 `"myos"` |
| 6 | `src/cmd/dist/build.go:620` `mustLinkExternal` | `myos` 恒返回 `false`（内部链接） |
| 7 | `src/cmd/dist/build.go:1767` `cgoEnabled` | 不加 `myos`（`CGO_ENABLED=0` 恒成立） |
| 8 | `src/cmd/internal/objabi/head.go:44,50,67,79` | 新增 `Hmyos` 与 `"myos"→Hmyos` |
| 9 | `src/cmd/link/internal/ld/config.go:26,51,75,157` | 新增 `BuildModeMyosModule`，**语义映射到 `BuildModePlugin` 的全部代码路径**（这样 `DynlinkingGo`/`IsPlugin()`/`PrepareAddmoduledata` 全部自动生效），`BuildModePlugin` 原有的 cgo 相关行为不动 |
| 10 | `src/cmd/go/internal/work/init.go:301-311` | 新增 `case "myosmodule"`：`pkgsFilter=oneMainPkg`、`ExeSuffix=".myx"`、`ldBuildmode="myosmodule"`、`codegenArg="-dynlink"`（**不**设任何 cgo 相关） |
| 11 | `src/cmd/go/internal/work/exec.go` 的 `go_$GOOS_$GOARCH_exec` | 放 `misc/myos/go_myos_amd64_exec`（内容 `exec "$MYOS_HOSTLOADER" "$@"`），使 `go test` 可用 |
| 12 | **Go 自身 `linux` 文件的排除** | 对 `syscall/*_linux*.go|s`、`internal/syscall/unix/*_linux*.go`、`internal/poll/fd_unix*`（保留）、`os/file_linux.go`、`net/*_linux.go` 等**仅在我们提供 myos 替代文件的目录**加 `&& !myos`（清单见 §4.3，共 **19 个文件**） |
| 13 | **不给 `runtime` 加任何 myos 文件，也不给 runtime 的 linux 文件加 `&& !myos`** | runtime 的 linux 代码在模块构建中**不进入链接**（§4.1），因此不会产生 `SYSCALL`；由 §9.4 的审计门禁保证 |

### 4.3 myos 标准库（`std.myx`）的文件清单

**新增（myos 专有）**：

| 目标包 | 新增文件 | 说明 | 预估行数 |
|---|---|---|---|
| `syscall` | `syscall_myos.go`、`zsyscall_myos.go`（生成）、`zerrors_myos.go`、`ztypes_myos.go`、`zsysnum_myos.go`（生成） | 全部 `Syscall*` 转发 `pal_syscall6`；常量表复用 linux 定义 | 生成 ~2,900 / 手写 ~300 |
| `internal/runtime/syscall` | `syscall_myos.go` | `Syscall6` → `pal_syscall6` | ~40 |
| `internal/poll` | `fd_myos.go`（或复用 `fd_unix.go` + `fd_poll_runtime.go`） | `runtime_poll*` 走宿主 netpoller（运行时函数，动态解析）；文件 fd 分类见 §8.1 | ~250 |
| `os` | `file_myos.go`、`stat_myos.go`、`dir_myos.go`、`exec_myos.go`、`signal_myos.go`、`user_myos.go`、`path_myos.go`（如需） | `os/exec` → `-ENOSYS`；`os/signal` 仅 `SIGINT/SIGTERM` 进程级；`os/user` 固定值 | ~520 |
| `net` | `fd_myos.go`、`sock_myos.go`、`interface_myos.go`、`zonecache_myos.go` | sockaddr 转换、`sysSocket` → `pal_socket` | ~430 |
| `time` | `zoneinfo_myos.go` | 读 `$MYOS_ZONEINFO` 或内嵌 UTC+local 偏移；默认 UTC | ~80 |
| `crypto/rand` | 无需新文件（`getRandomData` 走 `pal_getrandom` 通过 `syscall` 层） | 由 `syscall.getrandom` → pal | 0 |
| `myos.dev/pal` | `pal.go`（`//go:linkname` 声明全部 `pal_*` 为外部符号） | 唯一与宿主耦合的接口 | ~240 |

**需要加 `&& !myos` 的既有文件（19 个）**：`syscall/syscall_linux.go`、`syscall/zsyscall_linux_*.go`、`syscall/ztypes_linux_*.go`、`syscall/zerrors_linux_*.go`、`syscall/asm_linux_*.s`、`syscall/syscall_unix.go`（保留，因为语义相同）、`os/file_linux.go`、`os/stat_linux.go`、`os/dir_linux.go`、`os/exec_linux.go`、`os/signal_linux.go`、`os/zero_copy_linux.go`、`os/user_linux.go`、`net/sock_linux.go`、`net/interface_linux.go`、`net/zonecache_linux.go`、`internal/syscall/unix/*_linux*.go`。

> **与 v2 的差别**：v2 需要 23 个文件 + 一个完整的 runtime port（~2,500 手写行 + 3 个汇编文件 + 抢占 + aio runtime 集成）。v3 只需 19 个 `&& !myos` + ~1,860 手写行 + ~2,940 生成行，**没有 runtime port、没有汇编**。

### 4.4 模块构建规则（`-buildmode=myosmodule`）

```bash
# std.myx（平台方，跟 Go 版本）
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule \
  -ldflags="-pluginpath=myos.dev/std" -o dist/std.myx ./std
myos-audit export dist/std.myx > dist/std.myexport     # 生成共享包清单

# 业务模块（日常）
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule \
  -ldflags="-pluginpath=example.com/acme/feat@1.3.0" \
  -myshared=dist/std.myexport -o dist/modules/feat_v2.myx ./modules/feat
```

**硬性规则**：

| # | 规则 | 校验点 |
|---|---|---|
| M1 | 模块必须设置 `-pluginpath`（唯一字符串，含版本） | 加载时 `lastmoduleinit` 会 `throw` 空 path（`runtime/plugin.go:25-27`） |
| M2 | 模块与 `std.myx`、hostloader 必须由**同一** `go-myos` 版本编译 | `pkghashes` 校验（`runtime/plugin.go:51-56`） |
| M3 | 模块的 `.myx` 内 `SYSCALL`/`SVC` 计数必须为 0 | `myos-audit link`（C1） |
| M4 | 模块不得导入 `runtime/cgo`、`plugin` | `myos-audit deps` |
| M5 | 模块不得声明 `func main`（它是库） | 链接器 `pkgsFilter=oneMainPkg` + 审计 |
| M6 | 每个模块导出 `NewModule`/`ModInfo`（§7.2） | 审计 |

---

## 5. PAL ABI v1（`PAL_ABI_VERSION = 1`，**47 个原语**）

### 5.1 定位：PAL 不再是"虚拟 OS"，而是"标准库的宿主后端"

v2 的 PAL 承担了内存、线程、同步、时间、抢占、异常、netpoller 等**运行时职责**（78 个原语）。v3 中这些职责全部归宿主 Go 运行时，**PAL 只承载 `std.myx` 的 `syscall`/`internal/poll`/`os`/`net` 后端**。

```c
/* 47 个原语，分 6 组 */
/* ① 版本与诊断（3） */
const pal_caps_t* pal_query_caps(void);
int32_t  pal_diagnostic(const char* code, const char* detail);
int32_t  pal_version_string(char out[64]);              /* hostloader build id + abi */

/* ② 文件（20） */
int32_t pal_file_open(const char* path, int32_t flags, int32_t mode);
int32_t pal_file_close(int32_t fd);
int32_t pal_file_read(int32_t fd, void* buf, int32_t n);
int32_t pal_file_write(int32_t fd, const void* buf, int32_t n);
int32_t pal_file_pread(int32_t fd, void* buf, int32_t n, int64_t off);
int32_t pal_file_pwrite(int32_t fd, const void* buf, int32_t n, int64_t off);
int32_t pal_file_seek(int32_t fd, int64_t off, int32_t whence, int64_t* out);
int32_t pal_file_fsync(int32_t fd);
int32_t pal_file_ftruncate(int32_t fd, int64_t len);
int32_t pal_file_fcntl(int32_t fd, int32_t cmd, int64_t arg, int64_t* out);
int32_t pal_file_dup(int32_t fd, int32_t* out);
int32_t pal_file_fstat(int32_t fd, pal_stat_t* out);
int32_t pal_file_stat(const char* path, pal_stat_t* out);
int32_t pal_file_readdir(int32_t fd, pal_dirent_t* out, int32_t max, int32_t* count);
int32_t pal_file_mkdir(const char* path, int32_t mode);
int32_t pal_file_unlink(const char* path);
int32_t pal_file_rename(const char* from, const char* to);
int32_t pal_file_link(const char* oldp, const char* newp);
int32_t pal_file_symlink(const char* target, const char* linkp);
int32_t pal_file_readlink(const char* path, char* out, int32_t max);
int32_t pal_fd_kind(int32_t fd, int32_t* kind);           /* §8.1 分类 */

/* ③ 网络（12） */
int32_t pal_socket(int32_t domain, int32_t type, int32_t proto);
int32_t pal_bind(int32_t fd, const pal_sockaddr_t* sa);
int32_t pal_listen(int32_t fd, int32_t backlog);
int32_t pal_accept(int32_t fd, pal_sockaddr_t* sa);
int32_t pal_connect(int32_t fd, const pal_sockaddr_t* sa);
int32_t pal_send(int32_t fd, const void* buf, int32_t n);
int32_t pal_recv(int32_t fd, void* buf, int32_t n);
int32_t pal_shutdown(int32_t fd, int32_t how);
int32_t pal_getsockname(int32_t fd, pal_sockaddr_t* sa);
int32_t pal_getpeername(int32_t fd, pal_sockaddr_t* sa);
int32_t pal_setsockopt(int32_t fd, int32_t level, int32_t opt, const void* val, int32_t len);
int32_t pal_getsockopt(int32_t fd, int32_t level, int32_t opt, void* val, int32_t* len);

/* ④ 时间与随机（3） */
int64_t pal_walltime(void);                               /* nanotime 由运行时提供，无需 PAL */
int32_t pal_getrandom(void* buf, int32_t n);
int32_t pal_nanosleep(int64_t ns);                        /* 仅 std.myx 的少量场景 */
/* 注：socket 就绪等待不走 PAL——模块的 internal/poll 调 runtime_poll*（宿主 netpoller） */

/* ⑤ 异步 I/O（5，可选能力） */
int32_t pal_aio_create(int32_t shards);
int32_t pal_aio_submit(int32_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t pal_aio_wait(int32_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t pal_aio_cancel(int32_t ctx, int32_t shard, uint64_t user_data);
int32_t pal_aio_wakeup(int32_t ctx, int32_t shard);

/* ⑥ 兼容与控制（4） */
int64_t pal_syscall6(int64_t trap, int64_t a0, int64_t a1, int64_t a2,
                     int64_t a3, int64_t a4, int64_t a5);  /* Level 2，§9.3 */
int32_t pal_set_path_root(const char* root, int32_t mode); /* §5.3 */
int32_t pal_get_pid(void);
int32_t pal_isatty(int32_t fd);                            /* 供 os.File.Stat 的 ModeCharDevice */
```

### 5.2 与 39 个 `SYSCALL` 点的关系（为什么 v3 不需要那 33 个具名原语）

v2 §4.2 把 39 个点逐一映射成 PAL 原语。**v3 中这些点全部属于宿主运行时**，由 hostloader 的 Go 运行时按宿主原生方式执行（Linux 直接 syscall；Windows 走 Win32）。**它们不属于 PAL**，因此：

- `pal_mmap/munmap/mprotect/madvise/mincore/pagesize` —— **删除**（GC 堆归宿主运行时）
- `pal_thread_create/exit/join/detach/yield/cpu_count/thread_self_id` —— **删除**（GMP 归宿主运行时）
- `pal_futex_wait/wake/requeue` —— **删除**（`sync`/`runtime` 归宿主）
- `pal_nanotime/monotonic_resolution` —— **删除**（运行时提供 `nanotime`，且含 vDSO 等价物）
- `pal_ev_create/arm/disarm/wait/break` —— **删除**（netpoller 归宿主：epoll/IOCP 原生）
- `pal_thread_preempt/resume`、`pal_exception_*`、`pal_profiler_*` —— **删除**（抢占与故障处理归宿主）
- `pal_module_open/sym/retire/iterate` —— **删除**，改为 hostloader 内的 Go 实现（§6）
- `pal_exit_group/fatal/getrandom` 中的前两个 —— **删除**（`os.Exit`/`runtime.exit` 归宿主）；`pal_getrandom` **保留**（`crypto/rand` 需要 OS 熵）

**净效果**：78 → 47 个，且**没有任何 boot-critical 原语**——hostloader 启动完全不依赖 PAL，PAL 只为模块服务。这是 v3 相对于 v2 的最大结构收益。

### 5.3 路径命名空间（与 v2 §6.5 相同，此处定稿）

```c
#define PAL_FS_ROOTED   0   /* 默认：guest 的 "/" 映射到 root；".." 越界 → -PAL_EACCES */
#define PAL_FS_NATIVE   1   /* 直通：guest 路径原样给宿主；Windows 上 "C:/x" 可用 */
#define PAL_FS_ALLOWLIST 2  /* 仅放行 --fs-allow 前缀 */
int32_t pal_set_path_root(const char* root, int32_t mode);  /* loader 启动时调用一次 */
```
- 路径一律 **UTF-8 + `/`**；Windows 侧 `MultiByteToWideChar(CP_UTF8)` 转换，**禁用 ANSI API**。
- 壳层与 `filepath` 的语义差异（`C:/x` 不是绝对路径）列入 §9.1 的 L-B 清单。

### 5.4 能力位与错误码

```c
#define PAL_CAP_HAS_AIO         (1u<<0)   /* 文件 aio 真异步 */
#define PAL_CAP_HAS_AIO_IORING  (1u<<1)   /* Windows: CreateIoRing 可用（Win11 22000+ / Server 2022） */
#define PAL_CAP_HAS_LEVEL2      (1u<<2)   /* Level 2 兼容层可用 */
#define PAL_CAP_HAS_TTY         (1u<<3)
#define PAL_CAP_IS_WINDOWS      (1u<<4)
```
错误码沿用 v2 §4.6 的 `PAL_E*`（与 Linux `errno` 对齐，从 200 起为 myos 私有）。**`PAL_ENOSYS`（38）是 Level 2 未实现的标准返回**。

---

## 6. 模块加载器（纯 Go，无 cgo）

### 6.1 为什么必须自建（证据）

`plugin/plugin_dlopen.go:5` 的构建标签要求 cgo；`lib.go:1777` 的 `-rdynamic` 只走外部链接；`go.go:236/251` 的 `dynexp` 只由 `cgo_export_*` 驱动；实测宿主二进制**没有 `.dynsym`**（F1）。因此"用 `dlopen` 解析符号"这条路在 `CGO_ENABLED=0` 下不可用。

**但我们只需要自己实现两件事**，其余复用（F3/F4）：

```
plugin.Open 的原步骤                      v3 的替换
────────────────────────────────────     ─────────────────────────────────────
C.pluginOpen(path)          ← dlopen      → myos 的 ELF/PE 映射 + 重定位（Go 实现）
lastmoduleinit()            ← runtime     → 直接复用（//go:linkname）
doInit(initTasks)           ← runtime     → 直接复用（//go:linkname runtime.doInit）
C.pluginLookup(h, sym)      ← dlsym       → myos 自己的符号解析（两个命名空间，§6.3）
```

### 6.2 加载步骤（`std.myx` 与业务模块同流程）

```
myosload(path) :
 1. 打开文件，`debug/elf`（Linux 宿主）或 `debug/pe`+自定义 ELF 解析（Windows 宿主读 ELF 模块）
    —— 统一：始终解析 **ELF**（模块格式与宿主格式无关），Windows 侧用 `debug/elf` 读文件即可
 2. 校验：ET_DYN、Machine 与宿主架构一致（EM_X86_64/EM_AARCH64）、存在 .dynsym/.rela.dyn(或 .rel.dyn)
 3. 计算装载基址：mmap PROT_NONE 预留 (p_vaddr 范围) → 逐 PT_LOAD 提交（W^X 分离）
    Windows：VirtualAlloc(MEM_RESERVE) + MEM_COMMIT 分段；Linux：mmap + mprotect
 4. 应用重定位（相对基址）：
      R_X86_64_RELATIVE / R_X86_64_GLOB_DAT / R_X86_64_JUMP_SLOT / R_X86_64_64 / R_X86_64_NONE
      R_AARCH64_RELATIVE / ABS64 / GLOB_DAT / JUMP_SLOT / NONE
 5. 符号解析（§6.3）：对每个未定义符号，按命名空间规则查 addr
      ── 解析失败 → 记录 {name, namespace} 后 **unmap 并返回错误**（此时尚未 addmoduledata，安全）
 6. 填 GOT：把解析到的 addr 写入模块的 GOT 槽（等价于 dlsym 回填）
 7. 调用模块的 `go:link.addmoduledata`（或直接调用 DT_INIT_ARRAY 中的该项）
      → 执行 `runtime.addmoduledata(md)`：把模块的 moduledata 挂入链表（**不可逆**，F8）
 8. 调用 `lastmoduleinit()`（linkname `plugin.lastmoduleinit`）：
      → 校验 pluginpath 非空/不重复、区段不重叠、pkghashes 版本一致
      → 建 typemap、把模块的 itab 注册进全局 itabTable、`modulesinit()` 重建 activeModules
      → 返回 inittasks 与 syms 描述
 9. 调 `doInit(inittasks)`（linkname `runtime.doInit`）→ 跑模块的包 init()
10. 返回 handle（含 base、导出表、pluginpath）
```

**失败语义**：第 1–6 步失败 → 可安全 `unmap`；**第 7 步之后永不 `unmap`**（F8，`moduledata` 只增不删）。这与 v2 的 E2/D-4 结论一致（模块永不卸载，代际封存）。

### 6.3 两个命名空间的符号解析（v3 的核心算法）

```go
// 解析顺序（对每个未定义符号 name）：
// ① runtime 命名空间 → 宿主（hostloader 自身）
if isRuntimeNamespace(name) {            // 前缀: "runtime.", "internal/runtime/", "runtime."，以及
                                         //       "type:", "go:itab.", "go:string.", "go:func.", "go:dict." 等
    if addr, ok := hostSyms[name]; ok { return addr }
    return ErrUnresolved
}
// ② 我的世界命名空间 → std.myx（若已在加载中则查其导出表；否则递归先加载 std.myx）
if addr, ok := stdSyms[name]; ok { return addr }
// ③ 模块自身的符号（本地定义）由重定位直接处理，不到这里
// ④ 其余 → 若 hostSyms 有（少量跨世界符号，如 runtime 交互必需的），用之；否则 ErrUnresolved
```

**`hostSyms` 从哪来（F1 的用法）**：hostloader 启动时**解析自己的可执行文件**：
- Linux：`os.Executable()` → `debug/elf` → `.symtab`/`.strtab` → `map[name]uintptr`（**必须保留符号表，禁止 `-ldflags=-s`**，写进构建禁令）；
- Windows：`debug/pe` 读自身 `.exe` 的 COFF 符号表（同样禁止 `-s`）；若某些 Go 版本 PE 符号表不完整，则回退到 `--hostsyms=<file>`（构建期由 `myos-audit hostsyms` 生成）。

**`stdSyms` 从哪来**：`myos-audit export std.myx` 在**构建期**生成 `std.myexport`（§13.3 格式），hostloader 以嵌入资源（`//go:embed`）带入，或运行时从 `<dir>/std.myexport` 读取（默认嵌入，保证一致性）。

**安全性**：模块的未定义符号清单在**构建期**即可计算，`myos-audit check-imports` 用 `std.myexport` + hostloader 的 `hostsyms` 静态判定"是否可解析"，从而把"装载期才发现缺符号"前移到 CI。

### 6.4 `runtime` 的 linkname 接口（hostloader 必须声明的全部符号）

```go
package hostrt

//go:linkname addmoduledata runtime.addmoduledata
func addmoduledata(md unsafe.Pointer)

//go:linkname doInit runtime.doInit
func doInit(t unsafe.Pointer)          // 实际签名 []*initTask，按 ABI 传 slice header

//go:linkname lastmoduleinit plugin.lastmoduleinit
func lastmoduleinit() (path string, syms map[string]any, inittasks []*initTask, errstr string)

//go:linkname modulesinit runtime.modulesinit
func modulesinit()

//go:linkname moduledataverify runtime.moduledataverify
func moduledataverify()
```
**可达性强制**：`var _ = []any{addmoduledata, doInit, ...}` 不足以保留；需用 `//go:keepalive` 风格的可达引用（实际做法：把它们的函数值存入一个 `var keep []any` 并在 `init()` 中读取一次，或放入 `runtime.KeepAlive`）。**实现细节**：Go 的死代码消除以"被引用"为根；把函数值放入包级变量并在 `init()` 中 `_ = keep[0]` 即可保留（M1 阶段用 `go tool nm hostloader | grep addmoduledata` 验证）。

> **风险提示**：`plugin.lastmoduleinit` 的签名含 `map[string]any` 与 `[]*initTask`（未导出类型），linkname 到含未导出类型的函数在跨版本时脆弱。**缓解**：CI 对每个 Go 版本用"linkname 签名断言测试"（用一个只调用它并打印 errstr 的测试二进制）验证 ABI 未变；若变化，改用**反射-free 的 `unsafe` 调用契约**或直接 patch `runtime/plugin.go` 暴露一个稳定签名的导出包装（推荐后者：在 fork 里新增 `runtime/plugin_for_myos.go`，导出 `RuntimeLastModuleInit() (path string, syms map[string]any, inittasks []*initTask, errstr string)`，避免 linkname 脆弱性）。

---

## 7. 模块系统与热更新

### 7.1 不可卸载（F8）与代际封存

**结论不变（沿用 v2 §10.1）**：`moduledata` 只增不删（`runtime/asm_amd64.s:1777-1785`、全树无 `delmoduledata`），且模块的 `typelinks`/`itablinks`/`pclntable`/`gcdata` 被运行时永久引用，`itabTable` 无删除路径。因此：

```
状态机：absent → CURRENT → CURRENT+PREV → CURRENT+PREV+RETIRED
硬规则：
 R1 每个模块名最多 2 个可服务代际；第 3 代把最老者移入 RETIRED
 R2 RETIRED 永不释放（进程生命周期内单调增长）
 R3 同名同版本禁止二次加载（pluginpath 不重复 → lastmoduleinit 拒绝）
 R4 retire 仅在 active_services==0 && inflight_calls==0
 R5 ABI 中不存在 unload；"卸载" = Registry 摘除条目
 R6 quarantine_budget_bytes（release.toml）超限 → 拒绝加载，要求蓝绿重启
```

**v3 新增的有利点**：因为 `pluginpath` 由 linker 写入且 `lastmoduleinit` 自己做查重（`runtime/plugin.go:34-45`），**"同名同版本禁止二次加载"由 Go 运行时强制，不需要我们的协议**。

### 7.2 模块契约（业务侧 API）

```go
package service                                      // 位于 std.myx，全局唯一实例

type Context interface {
    Done() <-chan struct{}
    Logger() Logger
    Registry() Registry
}

// 模块必须导出（由 hostloader 用 §6 的导出表查找）：
//   NewModule func() service.Module
//   ModInfo   func() service.Info     // {Name, Version, Deps []Require}
type Module interface {
    Start(ctx Context) error
    Stop(ctx Context) error
    Migrate(old State) (State, error)   // 可选
}
```

**类型身份**：`State` 与跨模块接口**必须**定义在 `std.myx` 或双方共同依赖的模块中（原因：Go 的 type identity 由 `*_type` 地址决定，见 v2 §10.4 的论证；`pkghashes` 校验会拦住"同名不同版本"）。

**交互纪律（iso/val/tag，沿用 v2 §10.5）**：`tag` = Service 句柄只可 `Send`；`iso` = `Send` 时所有权转移（内部清零 + `-tags myos_race_send` 构建下的二次访问检测）；`val` = 只读快照可自由共享。

### 7.3 加载编排由 hostloader 决定（这就是"用户可自定义 hostloader"的意义）

```go
// 用户自己的 hostloader main（import 平台 SDK）
package main

import (
    "myos.dev/loader"        // 平台 SDK：PAL 实现 + 模块加载器 + Registry/Supervisor/Upgrader
    "myos.dev/service"
)

func main() {
    l := loader.New(loader.Options{
        FSRoot:    "/var/lib/myos/fs",
        AdminAddr: "127.0.0.1:9600",
        AioShards: 4,
    })
    defer l.Close()

    l.MustLoad("dist/std.myx")                     // 唯一标准库实例
    sup := l.Supervisor(loader.OneForOne)
    sup.Add("feat", "dist/modules/feat_v1.myx", loader.RestartPermanent)
    sup.Add("db",   "dist/modules/db_v1.myx",   loader.RestartTransient)

    l.Watch("dist/modules", l.ApplyOnChange)        // 或走 admin 端口的 POST /apply
    l.Run()
}
```

**用户可编排**：条件加载（按 `caps`/硬件选模块）、灰度（v1/v2 并行切流）、签名校验、自定义热更策略、自定义 PAL 覆写（`loader.Options.Override`，允许用 Go 函数替换任一 `pal_*` 以适配特殊宿主）。

### 7.4 `release apply` 状态机与回滚（沿用 v2 §10.6，10 个阶段）

`PREPARE → DIFF → TOPOSORT → OPEN → PREPARE_STOP → INSTANTIATE → MIGRATE → COMMIT → START → FINALIZE`，每阶段有明确失败语义与回滚动作。**v3 的唯一差异**：`OPEN` 阶段即 §6.2 的第 1–9 步；`COMMIT` 之后**不卸载旧代际**（R5）。

**"换处理器不换邮箱"**：Service 的邮箱是框架持有、与模块名绑定的持久队列；`COMMIT` 只切换 `current` 实例指针，邮箱对象不变 → 迁移窗口零消息丢失。

### 7.5 Supervisor 与熔断

`one_for_one`/`one_for_all`/`rest_for_one` + `RestartPermanent/Transient/Temporary`；**60s 内重启 >5 次 → 标记 `failed` 并暂停该模块的消息路由**（返回 `PAL_EBUSY`），同时 `pal_diagnostic("supervisor_crashloop", name)`。这是 v2 补充的熔断，Erlang 有 `max_restarts/max_seconds` 对应。

**隔离级别声明**：panic 级（`recover` + Supervisor），**不是**内存级；共享堆意味着数据竞争写坏内存无法隔离。需要硬隔离只能多进程。

### 7.6 模块不得做的事（运行时约束的具体化）

| 禁止 | 原因 | 检测 |
|---|---|---|
| 创建 OS 线程 | 单 runtime 模型；GMP 归宿主 | `myos-audit deps` 检查 `runtime.LockOSThread`/`syscall` 线程原语；运行期无法直接拦截（Go 无 API）→ 由审计 + 代码评审 |
| 调用 `runtime.GOMAXPROCS` | 影响全局 | 审计告警 |
| 定义 `func main` | 模块是库 | M5 |
| 导入 `plugin`/`runtime/cgo`/`unsafe` 依赖 GOOS 布局 | 不可移植 | M4 |
| 持有跨代际的模块私有类型指针 | type identity | 文档 + `pkghashes` |

---

## 8. I/O 模型

### 8.1 fd 分类（`pal_fd_kind` 的语义，沿用 v2 §9.1）

| kind | 事件系统 | 读写模型 | Deadline |
|---|---|---|---|
| `PAL_FD_REGULAR` | 不进 netpoller | 默认 aio；小 I/O 同步 | `-PAL_ENOTSUP`（与上游 Windows 对常规文件一致） |
| `PAL_FD_SOCKET` | **宿主 netpoller**（`runtime_poll*` → epoll/IOCP） | 事件驱动 | 支持 |
| `PAL_FD_PIPE` | 宿主 netpoller | 事件驱动 | 支持 |
| `PAL_FD_DEVICE` | 不进 | 同步 | `-PAL_ENOTSUP` |

**关键更正（相对 v2）**：socket 就绪**不经过 PAL**。`std.myx` 的 `internal/poll` 的 `fd_poll_runtime.go` 调用 `runtime_pollOpen`/`runtime_pollWait` 等——这些是**运行时符号**，按 §6.3 解析到宿主运行时的**原生 netpoller**。因此 v2 的 `pal_ev_*` 系列整体删除，而 Go 的 `netpoll` 契约（`runtime/netpoll.go:17-19` 的 edge-triggered 要求）由宿主运行时自己满足。

### 8.2 异步文件 I/O（aio 保留，执行位置改为宿主）

```
模块（std.myx 的 internal/poll）：
   f.Read(buf) → useAIO(fdkind, len)? 否 → entersyscall + pal_file_pread + exitsyscall
                                      是 → pal_aio_submit(ctx, req{user_data=getg()})
                                         → gopark(aioWait)        ← 运行时函数（宿主提供）
宿主 hostloader 的 reaper（普通 goroutine，每 shard 一个）：
   entersyscall → pal_aio_wait(ctx, shard, cqes, 128, -1, &woke) → exitsyscall
   → 对每个 cqe：g := (*g)(cqe.user_data) → runtime.goready(g, 0)   ← 运行时函数（宿主提供）
```

- **`pal_aio_*` 的实现全在宿主**：Linux 用 `io_uring`（SQE/CQE + `IORING_OP_*`），Windows 用 IoRing（文件，Win11 22000+）或 IOCP（`ReadFile` + `OVERLAPPED`），无真异步时退回**宿主私有线程池**（`PAL_CAP_HAS_AIO=0` 如实上报）。
- **`user_data` 仍是 `*g`**，但宿主是 Go 代码，可直接 `goready`（不需要跨语言约定）。这是 v3 的又一简化。
- **分区（CQ sharding）保留**（v2 §9.4 的 E9 结论）：`pal_aio_create(shards)`，`shard = hash(g) % shards`，同 fd 顺序由 `PAL_AIO_LINK` 保证；避免 io_uring 多线程竞争同一 CQ、`GetQueuedCompletionStatusEx` 多线程收割的惊群。
- **`useAIO` 判定**（v2 §9.4 的 D-16 保留）：`aioOff/On/Auto` 三档 + **启动期一次性标定**阈值（4KB/16KB/64KB/256KB/1MB 各 200 次对比 `pal_file_pread` 与 aio 的 P50）+ 并发因子 `aioInFlight >= shards*32`。**不采用 sysmon EMA**。

### 8.3 buf 生命周期、取消

- `runtime.KeepAlive(buf)` 到 `gopark` 之后；GC 不移动堆对象，堆上 buf 可安全传入。
- **禁止把栈上 buf 交给 aio**（`internal/poll` 的实现必须先提升到堆或走同步路径）。
- `pal_aio_cancel` 尽力而为；**CQE 仍可能返回成功**，以 CQE 为准。`close` 时对在飞请求先 cancel 再延迟释放 fd。

### 8.4 验收（G6）

| 用例 | 期望 |
|---|---|
| 10k 并发 1MB 文件读 | `runtime/metrics` `/sched/threads:threads` ≤ `GOMAXPROCS+8` |
| 4KB 单线程 10 万次读，`auto` vs `off` | 差异 ≤10% |
| 突发 10k CQE | CQE→`goready` P99 < 100µs |
| `close` 时有 3 个在飞 | 全部取消或完成，不崩溃、不泄漏 |

---

## 9. 兼容性契约与生态治理

### 9.1 三级兼容（沿用 v2 §11.1，边界更清晰）

| 级别 | 定义 | 保证 |
|---|---|---|
| **L-A** | 传递依赖不含 `syscall`/`x/sys`/`unsafe`-GOOS-布局/`plugin`/`cgo` | **零修改** |
| **L-B** | 依赖 `os`/`net`/`os/exec`/`os/signal`/`time`（由 `std.myx` 提供） | 代码不变，语义差异见下表 |
| **L-C** | 依赖 `syscall` 具体语义、`x/sys` 原始 syscall、ioctl/netlink、cgo、`_linux.go` 内联汇编 | 不支持（需 myos 移植） |

**L-B 语义差异清单（最终版）**：

| 项 | 行为 |
|---|---|
| `os.PathSeparator` / `filepath` | `/`；`filepath.IsAbs("C:/x")` = false（Pn-2 模式下仍可用，但需业务侧避免 `IsAbs`） |
| `os/exec` | `-ENOSYS`（v1 不做 `pal_spawn`） |
| `os/signal` | 仅 `SIGINT`/`SIGTERM` 的进程级模拟，**无 `SIGUSR1` 等** |
| `os/user` | 固定值（uid/gid=1000，用户名 `myos`） |
| 常规文件 `SetDeadline` | `ErrNoDeadline`（与上游 Windows 一致） |
| `runtime.GOOS` | `"myos"`（业务若分支 `case "linux"` 需注意） |
| `os.Getpid` | 宿主的真实 pid（`pal_get_pid`） |
| CPU profile | **可用**（由宿主原生运行时提供，v2 的"Windows 不可用"限制在 v3 中消失） |

### 9.2 `x/sys` 移植（唯一升格通道）

`golang.org/x/sys/unix` 的 `asm_linux_amd64.s` 含原始 `SYSCALL`。提供 `x/sys@myos` 分支（**只改一处**：新增 `asm_myos_amd64.s` 把 `Syscall*` 转发到 `syscall.Syscall6` → `pal_syscall6`，并把 `asm_linux_amd64.s` 标签改为 `linux && !myos`）。用户侧 `replace`。

**注意**：因为 `myos` 别名到 `linux`（§4.2 #3），`x/sys/unix` 的 `*_linux.go` 会自动参与编译；只有汇编文件需要替换。

### 9.3 Level 2 白名单（Windows 宿主必须实现）

沿用 v2 §11.3 的分组（文件/进程/内存/时间/事件/网络/随机），约 60 个 trap。**未列入 → `-PAL_ENOSYS` + `pal_diagnostic("level2_unsupported", name)`**。

**在 v3 中 Level 2 的重要性下降**：模块的 `os`/`net`/`internal/poll` 都走 myos 实现（PAL 具名原语），**只有业务代码直接 `import "syscall"` 时才会打到 `pal_syscall6`**。因此 Level 2 从"启动必需"降级为"生态兼容可选"。

### 9.4 审计器 `myos-audit`（五个子命令）

```
myos-audit deps ./...                 # L-A/L-B/L-C 分级（go list -deps + 后缀/标签解析）
myos-audit link  app.myx              # .text 中 SYSCALL/SVC 计数 == 0（amd64: 0F05；arm64: D4000001）
myos-audit export app.myx            # 生成 *.myexport（共享包/符号清单，供 -myshared）
myos-audit check-imports app.myx      # 用 std.myexport + hostsyms 静态判定模块未定义符号可解析
myos-audit level2 app.myx             # 可达 trap 号 ⊂ 白名单
```
**CI 门禁**：`deps` 必须为 L-A/L-B；`link` 必须 0；`check-imports` 必须全解析。

### 9.5 hostloader 的构建禁令（必须写进文档与 CI）

| 禁令 | 原因 | 校验 |
|---|---|---|
| **不得使用 `-ldflags=-s` 或 `-w`** | 需要自身 `.symtab` 做符号解析（F1） | `myos-audit hostsyms` 检查 `.symtab` 存在且含 `runtime.mallocgc` |
| 不得 `CGO_ENABLED=1` | 模块加载器是纯 Go；cgo 会引入 `.dynsym` 混乱 | 构建脚本断言 |
| 必须为 `linux`/`windows`（amd64/arm64），不得为 `myos` | hostloader 是宿主原生程序 | `go env GOOS` |
| 必须引入 `myos.dev/hostrt` 的 linkname 包 | 保留 `addmoduledata`/`doInit`/`lastmoduleinit` 可达 | `go tool nm hostloader \| grep addmoduledata` |

---

## 10. 构建、分发与运维

### 10.1 三条构建线（更正后）

```
A. 工具链（平台方，低频，跟 Go 版本）
   git checkout go1.26.0 && git apply myos-port.patch && ./make.bash  →  go-myos/bin/go
B. hostloader + std.myx（平台方发布 SDK；用户可定制 B 的 main）
   平台方：go-myos 编 std.myx；原生 go 编 hostloader 的 SDK（myos.dev/loader）
   用户  ：GOOS=linux|windows go build -o hostloader ./cmd/hostloader（import SDK + 自己的编排）
C. 模块（业务方，日常）
   GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule -myshared=std.myexport -o feat.myx ./modules/feat
```

```bash
# 一次一条命令即可验证"跨宿主"
./dist/linux-amd64/hostloader        # 加载 std.myx + modules/*.myx
dist/windows-amd64/hostloader.exe    # 加载**完全相同**的 std.myx 与 modules/*.myx
```

### 10.2 分发

```
dist/linux-amd64/    hostloader        + std.myx + std.myexport + modules/*.myx + release.toml
dist/windows-amd64/  hostloader.exe    + 同上（std.myx 与 modules 逐字节相同）
```

### 10.3 运维通道（沿用 v2 §10.7）

`GET /health`、`GET /modules`、`POST /apply`（release.toml）、`GET /apply/{id}`、`POST /rollback`、`POST /calibrate-aio`、`GET /dump?kind=goroutine|heap`。Bearer token（`--admin-token`），无 token 时仅 loopback + 仅 GET。

---

## 11. 里程碑（关键路径已大幅缩短）

| # | 交付 | 验收 | 备注 |
|---|---|---|---|
| **M0** | `myos-port.patch` 的注册点（§4.2 的 13 项）+ `GOOS=myos` 能编出一个**纯模块**（空 `NewModule`） | `GOOS=myos go build -buildmode=myosmodule -o empty.myx .` 成功 | 产 `ET_DYN`，`myos-audit link` = 0 |
| **M1** | hostloader 的 linkname 桥 + 纯 Go ELF 加载器（映射/重定位/双命名空间解析） | 在 Linux 上加载并跑通 `std.myx` 的最小桩（`NewModule` 打印 `hi`） | **v2 的 M2 需要 runtime port；v3 的 M1 不需要**——这是本次更正的直接收益 |
| **M2** | `std.myx` 的最小标准库：`syscall`（文件/时间/随机）+ `os`（文件）` + PAL 的 Linux 实现 | 模块内 `os.ReadFile`/`os.WriteFile`/`os.Stat` 通过；`go test -short os`（子集） | |
| **M3** | 网络：`net` + `internal/poll`（宿主 netpoller）+ PAL socket + `http` 服务跑通 | `curl` 200；`go test -short net/http`（子集） | |
| **M4** | 模块系统：Registry/Supervisor/Upgrader/admin + 代际封存 | `release apply v2` 零失败请求、v2 panic 自动回滚 | v2 的 M6 |
| **M5** | aio：io_uring + 分区 + 标定 | §8.4 的 4 项 | v2 的 M5 |
| **M6** | Windows 宿主：PAL 的 Win32 实现（VirtualAlloc 不需要，只需 Win32 文件/socket/UTF-16/fd 表 + IoRing/IOCP） | **同一批 `.myx`** 过 M2–M5 | **显著小于 v2 的 M6**（无 VEH 崩溃桥、无 SuspendThread 抢占、无 arena/auxv） |
| **M7** | 生态治理：`x/sys@myos`、审计器五子命令、L-A/L-B/L-C 回归（20 个流行库） | 审计全绿 | v2 的 M8 部分 |

**相对 v2 的工期影响（按交付物计数）**：v2 的 M2（最小 runtime）需要 runtime port + stage0 + PAL 的运行时原语；v3 的 M1 只需"linkname 桥 + 纯 Go ELF 加载器"。**v2 中最大的两块（runtime port 与 stage0/抢占/异常桥）整体消失**。

---

## 12. 风险与决策记录（v3 版）

### 12.1 新增风险（v3 特有，必须正视）

| # | 风险 | 等级 | 检测 | 缓解 |
|---|---|---|---|---|
| R-A | **linkname 到 `plugin.lastmoduleinit` 的签名脆弱**（含未导出类型 `*initTask`） | **高** | 每 Go 版本跑"linkname 契约测试" | **首选**：fork 中新增 `runtime/plugin_for_myos.go` 导出稳定签名的包装（避免 linkname）；次选：版本适配层 |
| R-B | 纯 Go 重定位实现的正确性（`R_X86_64_*`/`R_AARCH64_*` 全集） | **高** | 与 `readelf -r` 对拍 + 加载 500 个模块的 fuzz | 只支持 `.rela.dyn` 的 4 类重定位；对不支持类型**拒绝加载**而非猜测 |
| R-C | 模块未定义符号在某些宿主上不可解析（如 runtime 的 OS 专有符号泄漏） | 中 | `myos-audit check-imports` + 装载期明确报错 | 双命名空间规则 + 白名单；失败即拒绝加载（尚未 addmoduledata，可安全回滚） |
| R-D | `std.myx` 与 hostloader 的 `pkghashes` 不匹配（版本漂移） | 中 | 启动即报 `different version of package` | 发布包整体原子升级（std.myx + modules + hostloader 同版本） |
| R-E | hostloader 必须保留 `.symtab`，与"减小体积"冲突 | 低 | 构建禁令 + `hostsyms` 生成 | 可选 `--hostsyms=file` 外置 |
| R-F | 模块携带自己的 `unsafe`/ioctl 代码导致宿主行为不确定 | 中 | `myos-audit deps` 标 L-C | 降级为 L-C 不支持 |
| R-G | Windows PE 自身符号表不完整 | 中 | `myos-audit hostsyms` 在 Windows 上自检 | 构建期生成 `hostsyms` 外置文件作为回退 |

**沿用 v2 的风险**（仍有效）：模块累积内存（R-6，代际封存 + 预算）、跨版本 State 类型身份（R-7）、Go 版本 rebase（R-1）、`myos→linux` 别名带入第三方 `SYSCALL`（R-2，由汇编器禁用 + `link` 审计双重拦截）。

### 12.2 决策记录（v3）

| ID | 决策 | 备选与否决理由 |
|---|---|---|
| **D-20** | **无 stage0、无 `loader.myx`**；hostloader = 宿主原生 Go 主程序 = 运行时持有者 | v2 的 stage0+loader.myx → 迫使运行时跨宿主，自造 TLS/arena/auxv/抢占（§0.1） |
| **D-21** | 模块 = `-buildmode=myosmodule`（插件语义 + 内部链接 + `-myshared` 清单），**不含运行时** | 每模块带运行时 → 多 runtime 冲突（GC/TLS/调度） |
| **D-22** | **双命名空间符号解析**（`runtime.*`→宿主；其余→`std.myx`） | 单命名空间 → 要么标准库被宿主原生版污染（跨宿主失真），要么每模块各自一份（type identity 崩） |
| **D-23** | **`std.myx` 全局唯一一份标准库** | 见 D-22；`pkghashes` 由 Go 运行时强制一致性 |
| **D-24** | 复用 `runtime.plugin_lastmoduleinit` + `doInit`，只替换 `dlopen`/`dlsym` 两段 | 自己重写 types/itabs/init 注册 → 与运行时内部结构耦合更深、更易碎 |
| **D-25** | PAL 缩减为 47 个、**无 boot-critical 原语** | v2 的 78 个含运行时职责 → 自造运行时 |
| **D-26** | socket 就绪走宿主原生 netpoller（`runtime_poll*`），PAL 不提供事件原语 | v2 的 `pal_ev_*` → 需要复刻 ET/one-shot 契约 |
| **D-27** | aio 保留但执行在宿主，分区 CQ，启动期标定阈值 | v2 的执行在 guest runtime → 需要 runtime aio 集成 |
| **D-28** | 模块永不卸载（代际封存 + 预算） | 真卸载需改 `moduledata` 链表/itabTable/GC 位图，风险不可控 |
| **D-29** | `os/exec` v1 不支持 | 需要 `pal_spawn`（Windows `CreateProcess` 模拟 `posix_spawn`） |
| **D-30** | `myos→linux` 标签别名启用，配"汇编器禁用 `SYSCALL` + `link` 审计" | 禁用 → 生态几乎不可用 |

### 12.3 "不做"清单（v3）

1. 不做 stage0；不做 `loader.myx`；不做 `app.myx` 主程序模块。
2. 不做 `GOOS=myos` 的 runtime port（无 `os_myos.go`、无 `sys_myos_*.s`、无 TLS 改造）。
3. 不做 `.pal_imp`/`.pal_mod` 自定义 section（用 `.dynsym` + `moduledata`）。
4. 不做模块卸载。
5. 不做 `fork`/`os/exec`（v1）。
6. 不做 POSIX 信号语义。
7. 不做 cgo。
8. 不做跨 CPU（每 `GOARCH` 一份模块与 hostloader）。
9. 不做 WASM/解释器路径。

---

## 13. 附录

### 13.1 `pal_abi.h`（v3 版，47 原语，可编译）

```c
#ifndef PAL_ABI_H
#define PAL_ABI_H
#include <stdint.h>
#include <stddef.h>

#define PAL_ABI_VERSION 1
#define PAL_MAX_FD      4096

typedef struct {
    uint32_t abi_version; uint32_t caps;
    const char* host_os;      /* "linux" / "windows" */
    const char* host_arch;    /* "amd64" / "arm64" */
    const char* build_id;     /* hostloader 的 Go build id */
    uint32_t host_cpu_count; uint32_t host_ptr_size;
} pal_caps_t;

typedef struct {
    int64_t dev, ino, size, blocks, blksize;
    uint32_t mode, nlink, uid, gid;
    int64_t atime_sec, mtime_sec, ctime_sec;
    int32_t atime_nsec, mtime_nsec, ctime_nsec;
    uint32_t is_dir, is_regular, is_symlink, is_device;
} pal_stat_t;

typedef struct { uint64_t ino; uint32_t type; uint32_t namelen; char name[256]; } pal_dirent_t;
typedef struct { uint16_t family; uint16_t port; uint8_t addr[16]; char path[108]; } pal_sockaddr_t;

enum { PAL_AIO_NOP=0, PAL_AIO_READ=1, PAL_AIO_WRITE=2, PAL_AIO_PREAD=3, PAL_AIO_PWRITE=4,
       PAL_AIO_FSYNC=5, PAL_AIO_OPEN=6 };
#define PAL_AIO_LINK          0x01u
#define PAL_AIO_CQE_MORE      0x01u
#define PAL_AIO_CQE_CANCELLED 0x02u
#define PAL_AIO_CQE_WAKEUP    0x04u
typedef struct { uint32_t opcode; int32_t fd; void* buf; uint32_t len;
                 int32_t r0; int64_t offset; uint64_t user_data; uint32_t flags; int32_t r1; } pal_aio_req;
typedef struct { uint64_t user_data; int32_t result; uint32_t flags; } pal_aio_cqe;

/* 47 个声明（顺序即语义分组，见 §5.1） */
/* ① */ const pal_caps_t* pal_query_caps(void);
int32_t pal_diagnostic(const char*, const char*);
int32_t pal_version_string(char out[64]);
/* ② */ int32_t pal_file_open(const char*,int32_t,int32_t); int32_t pal_file_close(int32_t);
int32_t pal_file_read(int32_t,void*,int32_t); int32_t pal_file_write(int32_t,const void*,int32_t);
int32_t pal_file_pread(int32_t,void*,int32_t,int64_t); int32_t pal_file_pwrite(int32_t,const void*,int32_t,int64_t);
int32_t pal_file_seek(int32_t,int64_t,int32_t,int64_t*); int32_t pal_file_fsync(int32_t);
int32_t pal_file_ftruncate(int32_t,int64_t); int32_t pal_file_fcntl(int32_t,int32_t,int64_t,int64_t*);
int32_t pal_file_dup(int32_t,int32_t*); int32_t pal_file_fstat(int32_t,pal_stat_t*);
int32_t pal_file_stat(const char*,pal_stat_t*); int32_t pal_file_readdir(int32_t,pal_dirent_t*,int32_t,int32_t*);
int32_t pal_file_mkdir(const char*,int32_t); int32_t pal_file_unlink(const char*);
int32_t pal_file_rename(const char*,const char*); int32_t pal_file_link(const char*,const char*);
int32_t pal_file_symlink(const char*,const char*); int32_t pal_file_readlink(const char*,char*,int32_t);
int32_t pal_fd_kind(int32_t,int32_t*);
/* ③ */ int32_t pal_socket(int32_t,int32_t,int32_t); int32_t pal_bind(int32_t,const pal_sockaddr_t*);
int32_t pal_listen(int32_t,int32_t); int32_t pal_accept(int32_t,pal_sockaddr_t*);
int32_t pal_connect(int32_t,const pal_sockaddr_t*); int32_t pal_send(int32_t,const void*,int32_t);
int32_t pal_recv(int32_t,void*,int32_t); int32_t pal_shutdown(int32_t,int32_t);
int32_t pal_getsockname(int32_t,pal_sockaddr_t*); int32_t pal_getpeername(int32_t,pal_sockaddr_t*);
int32_t pal_setsockopt(int32_t,int32_t,int32_t,const void*,int32_t);
int32_t pal_getsockopt(int32_t,int32_t,int32_t,void*,int32_t*);
/* ④ */ int64_t pal_walltime(void); int32_t pal_getrandom(void*,int32_t); int32_t pal_nanosleep(int64_t);
/* ⑤ */ int32_t pal_aio_create(int32_t); int32_t pal_aio_submit(int32_t,const pal_aio_req*,int32_t,int32_t*);
int32_t pal_aio_wait(int32_t,int32_t,pal_aio_cqe*,int32_t,int64_t,int32_t*);
int32_t pal_aio_cancel(int32_t,int32_t,uint64_t); int32_t pal_aio_wakeup(int32_t,int32_t);
/* ⑥ */ int64_t pal_syscall6(int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,int64_t);
int32_t pal_set_path_root(const char*,int32_t); int32_t pal_get_pid(void); int32_t pal_isatty(int32_t);
#endif
```
（错误码 `PAL_E*` 与 v2 §4.6 完全相同，此处不再重复。）

### 13.2 `std.myx` 的导出与共享包清单

`std.myexport` 文本格式（`myos-audit export` 生成，宿主与模块构建共用）：

```
# myos export manifest v1
abi 1
host-arch amd64
go-version go1.26.0
build-id <hostloader build id>
[packages]
os net internal/poll syscall time encoding/json fmt ...   # 逐行一个
[symbols]
runtime.mallocgc
runtime.gopark
...
```
模块构建时 `-myshared=std.myexport` 把 `[packages]` 中的包从 `importcfg` 剔除（成为 `SDYNIMPORT`）；`check-imports` 用 `[symbols]` + hostloader 的 `hostsyms` 做静态可解析性判定。

### 13.3 模块元数据（不新增 section，用 sidecar）

**不再有 `.pal_mod` section**。模块名/版本/依赖放在：
1. `-ldflags=-pluginpath=<name>@<version>`（进入 `moduledata.pluginpath`，由运行时查重）；
2. 伴随文件 `<file>.myx.json`：`{"name","version","deps":[{"name","min","max"}],"sha256","signature"?}`；
3. `release.toml`（§7.4）作为**唯一权威**加载清单。

### 13.4 测试矩阵

| 维度 | 用例 |
|---|---|
| 加载器 | 500 模块 fuzz；重定位对拍；未解析符号的拒绝语义；重复 `pluginpath` 拒绝（运行时自身） |
| 标准库 | `go test -short os net syscall internal/poll`（myos 目标，经 `go_myos_amd64_exec`） |
| 热更 | §7.4 十阶段各注入一次失败 |
| aio | §8.4 四项 |
| 兼容 | 20 个流行库的 L-A/L-B/L-C 分级回归 |
| 平台 | Linux 5.4/5.15/6.6；Windows 10 1809+/11 22000+（IoRing） |
| 门禁 | §9.4 五命令 + §9.5 四条禁令 |

### 13.5 术语更新

| 术语 | v3 含义 |
|---|---|
| hostloader | **主程序**，宿主原生 Go 程序，唯一运行时持有者（v2 的错误：把它拆成 stage0 + loader.myx） |
| 宿主世界 / 我的世界 | 原生 OS 世界 / `GOOS=myos` 世界，共享同一运行时，符号解析按双命名空间 |
| std.myx | myos 标准库模块，全局唯一一份 |
| hostloader SDK | `myos.dev/loader` + `myos.dev/service` + `myos.dev/pal`，用户在自己 main 中编排 |
| 代际封存 | CURRENT/PREV/RETIRED 三态，永不 unmap（§7.1） |

---

## 14. 需用户确认的决策点（v3，K1–K8 已按更正后架构重排）

| # | 决策 | 默认 | 否决后果 |
|---|---|---|---|
| **K1** | **无 `stage0`、无 `loader.myx`**；hostloader = 宿主原生 Go 主程序（D-20） | **采用**（这是本次更正的核心） | 若保留 v2 形态，则必须做 `GOOS=myos` 的 runtime port（TLS/arena/auxv/抢占），并接受"一产物含运行时"的不可行性 |
| **K2** | 模块**不含运行时**，双命名空间解析（D-21/D-22） | **采用** | 若模块带运行时 → 多 runtime 冲突（GC/TLS/调度），不可行 |
| **K3** | `std.myx` 作为**唯一**标准库实例（D-23） | **采用** | 若每模块自带 → 跨模块类型不互操作 |
| **K4** | 复用 `runtime.plugin_lastmoduleinit`（linkname），并在 fork 中优先导出稳定包装（R-A 缓解） | **采用"fork 导出包装"优先** | 若只用 linkname → 每 Go 版本有断裂风险（R-A 高） |
| **K5** | `myos→linux` 标签别名 + 汇编器禁用 `SYSCALL` + `link` 审计 | **采用** | 禁用 → 生态几乎不可用 |
| **K6** | 模块永不卸载（代际封存 + 预算 + 蓝绿重启） | **采用** | 真卸载需改运行时内部，风险不可控 |
| **K7** | `os/exec` v1 不支持；`os/signal` 仅 SIGINT/SIGTERM | **采用** | 需加 `pal_spawn`（Windows `CreateProcess` 模拟），M6 增加一个里程碑 |
| **K8** | aio 保留但**执行在宿主**、仅文件数据面、分区 CQ、启动期标定 | **采用** | 若不做 aio → G6 无法达成（10k 并发文件读会撑爆线程） |

**开工顺序**：K1–K3 立即确认（决定 patch 与目录结构）→ K4 在 M1 前（决定是否 fork 导出包装）→ K5 在 M0 前 → K6/K7/K8 在 M4–M5 前。

---

*本文件为唯一权威版本；v2 已作废，其仍有效的章节（§10 模块系统状态机、§11 兼容分级、§13 里程碑骨架）已按更正后架构并入本文。*
