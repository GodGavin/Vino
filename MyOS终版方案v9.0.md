# MyOS 跨宿主 Go 模块系统方案 v9.0（同进程加载研究稿，当前评审见 [v11.0](<MyOS终版方案v11.0.md>)）

> **设计基线（按用户原始目标重做）**：
> - host / hostloader 按 Linux、Windows 等操作系统分别构建；host 本身不限定用官方 Go，允许 fork/改造 Go 或使用更合适的实现。
> - 用户业务代码只编译一次；交付的**同一个已编译业务模块文件**必须可由支持的各 OS host 加载运行（首期同一 CPU 架构，例如 amd64）。
> - 标准库产物允许按 OS 分开构建；其面对业务模块的共同公开 API、调用/类型 ABI 与元数据合同必须一致。文件系统、权限、网络错误等依原生 OS 可观察语义允许不同。
> - 最大化复用 Go 编译器、runtime、GC、调度、标准库实现；只在可证明必要处改造。
> - 研究并争取模块热卸载。任意 unrestricted Go 模块不能无条件承诺 unload 成功；可实现受约束、检查引用、必要时返回 `busy` 的卸载合同。
>
> 本文撤销 v8.0 的架构结论。v8.0 将跨平台模块错误改成源码分别编译，根本改变了项目目标，已标记为撤回，仅保留错误记录。[撤回说明](<MyOS终版方案v8.0.md>)

## 0. 目标和不可混淆的术语

### 0.1 产物定义

| 产物 | 编译次数 | OS 相关性 | 内容/职责 |
|---|---:|---|---|
| `host` / `hostloader` | 每个目标 OS 各一份 | OS-specific | 进程本体、OS loader、宿主 Go runtime（若采用 native profile）、标准库 OS 后端、PAL/backend、模块管理。 |
| `std.myx.<os>` | 每个 OS 可各一份 | 可 OS-specific | 标准库实现/适配；不要求二进制跨 OS。对业务模块的公共包 API、类型 ABI、导入符号和元数据必须与共同模块 ABI 相容。 |
| `business.myx` | **一次** | **必须 OS-neutral** | 同一字节文件被多个 host 加载；同一 GOARCH；只依赖共同 portable ABI。 |
| SDK/manifest | 版本化 | ABI-neutral 或 ABI 明确 | build fingerprint、包/符号导出清单、caps、release 和签名信息。 |

“同一业务模块”明确指**编译产物逐字节相同**，不仅是同一源码、同一版本或同一测试套件。

### 0.2 业务目标与标准库的关系

模块要能在两个 OS 上运行，就不能在模块机器码中固化 Linux 或 Windows 的 syscall、TLS 规则、OS 文件布局和 OS 私有调用约定。模块应以共同 portable target 编译，其 OS 能力由该 OS host 和对应的 `std.myx.<os>` 提供。

标准库每 OS 单独构建是允许且有用的：例如 Linux `os` 后端可用 `openat`，Windows 后端可用 `CreateFileW`；双方都必须实现同一套业务模块可见的函数符号、公共数据类型布局及共同 API 合同。路径、权限、符号链接、错误细节等依原生 OS/Go 合同可不同，必须分别与该 OS 的原生 Go 对照。内部后端可不同，公共 ABI 不得不同。

### 0.3 完整纯 Go 兼容的精确定义与逻辑边界

这里的“纯 Go”若指不使用 cgo，仍可能依赖 `GOOS` build tags、`runtime.GOOS`、`syscall`/`x/sys`、`unsafe` 结构布局、汇编、原始 OS 语义。任何此类代码都可能在编译期选择不同实现或把宿主假设编码进二进制。**同一已编译二进制跨 OS 与对任意 OS 专用纯 Go 代码保持其原生 OS 语义，在逻辑上不能同时无条件保证。**

因此本方案的强兼容合同应命名为 **Portable-Go profile**，拆成：

1. **Portable-Go profile 的 Go 语言与 runtime 语义**：普通 Go 语言特性、goroutine/channel、GC、panic/recover、reflect、泛型、栈增长、抢占等，由 Go fork/runtime 实测支持；目标不是解释器子集。
2. **共同 portable 标准库 ABI**：模块编译可见且每宿主 stdlib 实现都满足的 API；包含业务常用 `os`/`io`/`net`/`time`/`sync`/`crypto` 等时，必须逐包定义 API、类型布局和语义合同。
3. **OS 专属能力**：允许 host-specific 标准库实现；以能力 ABI 映射，但不能要求 Linux syscall 行为在 Windows 伪装成立。
4. **不可承诺同产物通用的源码**：读取 OS 编译期常量/专属 build tags、直接引用 syscall 号/私有结构、内联 OS 指令、按宿主要求不同方法集的第三方库。它们必须改成 portable API 或另编不同产物；后一种不属于跨 OS 同一模块保证。

这不是把项目目标降成“源码跨平台”，而是明确同一二进制的编译边界：模块本身只包含共同目标代码；Host/stdlib 承担 OS 差异。若用户所谓“完整兼容所有纯 Go 项目”包含任意 Linux-only / Windows-only 纯 Go 源码，则该目标与同一二进制矛盾，必须由业务需求方在该定义上作取舍，不能用工具链 patch 消除逻辑矛盾。

## 1. 总体架构选择

### 1.1 主路线：Native Canonical Go Module ABI（先原型、后冻结）

首选验证一个 native、同指令集的 OS-neutral Go 模块格式（暂称 **GCM：Go Canonical Module**）：

```text
业务源码 --gc 编译器/Go fork，GOOS=myos, GOARCH=amd64--> business.myx (GCM)
                                                            │
                           ┌────────────────────────────────┴────────────────────────────┐
                           ▼                                                             ▼
                Linux hostloader + std.myx.linux                           Windows hostloader + std.myx.windows
                native runtime/OS backend                                  native runtime/OS backend
```

模块是可重定位、带 Go 元数据和显式导入/导出表的 arch-specific native code object；不是 Windows host 上装 ELF，也不是 Linux ELF 硬塞入 Windows 原生动态加载器。Linux 与 Windows host 分别用 `mmap/mprotect`、`VirtualAlloc/VirtualProtect` 映射同一 GCM 内容，并使用同一条 canonical module ABI。每个 host 的 runtime/stdlib native binary 可不同。

**重要：这只是最符合复用目标的候选架构，不是已证明可行的既成事实。** 上游 `plugin` 格式/API 不能直接提供它。必须先完成 §14 的 GO/NO-GO 原型，尤其验证跨目标调用、g/TLS、GC 元数据、Windows 映射和栈/抢占。不得在原型没过时先实现全套 PAL、VKL 或服务框架。

### 1.2 备选路线：WASM/WASI Guest

WASM 是 OS-neutral 二进制容器及实例销毁的自然备选；Go compiler/runtime/stdlib 源码可大量复用。但 Go 1.26.0 `wasip1` runtime 明确记录 wasm 尚无 OS threads、无 preemption（`research/go/src/runtime/lock_wasip1.go:9-12`；`runtime/proc.go:6480-6481`），`syscall/net_wasip1.go` 多项操作返回 `ENOSYS`。因此不能直接把现有 WASM target 宣称为完整 native Go 功能。

WASM profile 的优势是 instance memory/table 一次销毁、宿主可通过 WASI imports 提供平台能力；但销毁前必须撤销该 instance 注册的 host callback、timer、socket、fd 和异步请求，instance destroy 不会自动撤回宿主持有的引用。代价是要 fork wasm runtime 增加并发/抢占/网络/OS 能力，Go 值和类型不与 host Go runtime 共享，native Go module 间接调用和 stdlib 兼容都要重新定义。只有 native canonical ABI 原型在共享 runtime/portable ABI 上遇到无法接受的障碍，或产品优先级改为强沙箱/可卸载性时，才切换该路线。两条路线不得混成一个 ABI。

### 1.3 不采用 v7 直接映射路径

不直接把上游 `BuildModePlugin` 改名后假定可以 internal-link 产出 ET_DYN：Go 1.26 linker 的 `mustLinkExternal` 对 `BuildModePlugin` 明确返回 external link required（`research/go/src/cmd/link/internal/ld/config.go:143-160`）；上游 plugin 支持矩阵不含 Windows（`internal/platform/supported.go:204-212`），plugin loader 依赖 cgo `dlopen/dlsym`（`plugin/plugin_dlopen.go:5-34`）。应定义独立 GCM linker mode 和明确产物结构，由 linker 输出 manifest/relocations，而非让 loader 猜 ELF 语义。

## 2. Canonical Module ABI 设计要求

### 2.1 共同目标

- `GOOS=myos` 是新目标，不是 `myos→linux` 别名；不会允许编译器把 Linux 文件/系统调用假装为 portable。
- `GOARCH` 固定，例如首期 amd64。模块机器码、指针宽度、字节序、ABI revision 由 manifest 固定；跨 CPU 需另编产物。
- Go 语言调用约定采用同一 Go fork、同一架构定义的 **Canonical Go ABI**。版本化并绑定 compiler/runtime build fingerprint；不承诺上游 Go 版本间 ABI 稳定。
- 模块中禁止硬编码 OS syscall、OS TLS 前缀、host 句柄类型和 OS 私有结构布局。通过 host-provided symbols/imports 调用抽象能力。
- 标准库由每宿主 stdlib 实现提供，但编译模块时使用 `std.myexport` 中的共同 export data，公开类型必须固定布局/方法集；平台后端细节不得泄漏到公开类型。

### 2.2 Go Runtime 集成模型

主候选是**每个进程一个宿主 Go runtime，GCM 模块代码在宿主 runtime 管理的 goroutine 上执行**，以最大程度复用 Go scheduler/GC/抢占/栈和 reflect。模块不自带第二份 runtime，避免两个 Go runtime 管理同一 Go 堆/OS 线程。

必须由 fork 的 compiler+linker+runtime 协同定义：

1. 模块入口 trampoline：仅由 host 在有效 Go G 上调用；遵循 canonical Go ABI，模块代码继续在同一 g/m/p 上运行。
2. `getg`/stack guard：模块代码不得按 Linux FS 或 Windows GS 生成 host TLS 读取。编译器必须生成统一且两 OS host runtime 明确支持的取 g 方式。可验证候选是在 amd64 Go ABI 内固定保留寄存器（当前 Go runtime `g` 寄存器约定需从两宿主实际汇编确认），但**不能把候选当作既定事实**。
3. 调 runtime 的外部调用：通过 linker 产生的 canonical import table/PLT trampoline；导入目标是宿主 runtime 的经审计稳定包装，避免直接绑定未经审核的非导出内部符号。
4. moduledata：linker 输出完整且版本化 descriptor，包括 text/data/bss/type/pclntab/gcdata/itab/init ranges 和 relocations；loader 验证后通过 fork 内 runtime API 注册。不可手工拼接未核对的 Go struct。
5. 类型 identity：标准库公开类型采用统一 ABI layout；业务模块私有类型是否可跨模块传递必须有规则。runtime `typelinksinit` 当前通过 `typemap` 对重复类型去重（`runtime/type.go:435-507`），必须在 Linux/Windows 模块集上用 reflect/interface/type assertion 测试。
6. code metadata：所有 host 的 runtime lookup（findfunc、PCValue、栈回溯、GC stack map、异步抢占）需识别 GCM 中的函数与元数据。

如果 Go compiler 的标准调用约定和 runtime g/TLS/栈 ABI不能用有限、结构清晰的修改兼容两个 host，应停掉 native 路线，重新评估 WASM/其他 VM，而不是继续堆平台特例。

**M0 必须先冻结的 runtime bridge 决策**：

| 边界 | 候选合同 | 必须验证/失败条件 |
|---|---|---|
| 当前 G 获取 | amd64 GCM 编译器禁止发出 FS/GS TLS 指令；候选为固定保留 Go `g` register（R14）并由 host trampoline 在进入模块前保证有效 | 对 Linux/Windows fork compiler 汇编逐指令比对；若 host 进入 Go 函数时不能统一保证该寄存器，改为唯一显式 `getg` bridge call 或 native ABI no-go。 |
| Go 函数 ABI | 模块内部使用固定版本的 Go amd64 ABIInternal；所有 host/runtime/std 边界通过 linker 生成的 canonical thunk，消除 ABI0/ABIInternal 未声明混用 | 保存每个导入/导出的签名 digest、寄存器参数分类、stack map；一项差异即拒绝加载。ABI 只对同一 fork fingerprint 有效。 |
| runtime 调用 | 只导出一组人工审核 wrapper：module register/unregister、current-g/park/ready、type resolve、GC/module descriptor publish、module gate/owner tracking | Wrapper 由 Go fork 每个 GOOS 构建；模块不得直接绑定任意 `runtime.*` 符号。变更需提高 runtime bridge ABI。 |
| write barrier/stack map | 模块对象进入宿主 Go heap 时必须走该 host runtime write barrier；module compiler 输出与 host runtime 可解释的统一 stack maps/PC metadata | 强制 GC、stack growth、async preempt、panic/reflect 压测；若任何 metadata 解释差异则 no-go。 |
| 版本耦合 | 固定 Go fork source commit、compiler/linker build id、GCM ABI revision、GOARCH 和 std ABI digest | 不承诺跨 Go 版本装载；manifest 不匹配在映射/注册前拒绝。 |

这些是规范候选而不是已证明事实。M2 前要有双 host 汇编/metadata diff 和运行结果；不能仅靠符号名相同推断 ABI 相同。

### 2.3 文件格式 GCM

GCM 采用 arch-specific、OS-neutral container。建议由 linker 直接产生以下 sections/records：

- 固定 magic/version/arch/ABI revision/Go fork build fingerprint/std ABI ID。
- RX text、RO metadata、RW data、BSS ranges 和对齐/权限；映射后 enforce W^X。
- undefined imports：符号名、版本、ABI class、调用签名/类型摘要、capability 类别。
- exports：模块入口、服务入口、允许的跨模块 API。
- relocation：由原型观测到的精确集合；不支持项一律 link-time 报错，不允许 loader 猜。首期 GCM 禁止 OS TLS relocation；仅允许 linker 明确枚举且双 host 都实现的 amd64 relocation（候选包括 relative base fixup、PC-relative import thunk、数据绝对地址 fixup，最终以 prototype dump 定版）。
- Windows ABI side data：定义 GCM 代码的 Windows exception/unwind 规则；若由 host Go runtime 的 Go pclntab 接管 Go 栈回溯，也必须验证 Windows SEH/崩溃路径与 `pdata/xdata` 需求。缺少可验证的 unwind 路径时禁止加载。
- moduledata 描述：pclntab、ftab、funcdata、GC bitmap、typelinks、itab、init tasks、global roots。
- build id、依赖包 fingerprint、feature/capability requirement、签名范围。

Linux/Windows loader 共用格式验证和 relocation **语义**；具体页保护、cache flush、OS code registration、CFG/执行权限策略由各 OS backend 实现。loader 必须校验长度溢出、section overlap、权限与 relocation target，拒绝 W+X 和未解析 imports。`pdata/xdata`、CFG 与异常路径处理在 M2/M4 做实证，不预设自动兼容。

## 3. 工具链与构建线

### 3.1 三条构建线

```text
A: Go fork（compiler + linker + host runtime support + myos target + GCM mode）
B-Linux: 原生 GOOS=linux 编译 hostloader/runtime；以 GOOS=myos + `myos_host_linux` 后端选择构建 std.myx.linux
B-Windows: 原生 GOOS=windows 编译 hostloader/runtime；以 GOOS=myos + `myos_host_windows` 后端选择构建 std.myx.windows
C: GOOS=myos GOARCH=amd64 编译业务 GCM 一次
```

- B 两条线分别产出原生 host/runtime；对应 OS 的 std module 由同一 portable `GOOS=myos` 编译 ABI 编译，只通过显式 host backend tags 选择 OS 实现文件。
- 业务模块只用线 A 和共同 `std.myexport`/SDK ABI 描述；绝不读任何 host binary、OS stdlib binary 或当前机器运行时产物。
- 同一个 GCM 作为强门禁：Linux 与 Windows test host 加载的应为同一 SHA-256。

### 3.2 标准库构建

约束是两份都由 GCM portable ABI export manifest 编译，公共 export ABI 一致。OS 后端文件必须采用显式 `myos_host_<os>` build constraints；`GOOS=myos` 下的文件选择规则只接受 `myos` 通用文件和显式 host-backend 文件，**不隐式满足 `linux`、`windows`、`unix` 标签，也不按 `_linux.go`/`_windows.go` 后缀自动选文件**。port tool 可将 OS 后端文件放在独立目录或生成受控 overlay，并在编译清单中记录选中的每个源文件。每个 OS stdlib build 要审计最终文件列表和导入图。实现内部可以使用 OS-specific files/build tags，但不能改变模块已编译引用的导出符号签名、类型 layout 或共同 API 合同。

每个支持的 portable public package 在发布前生成并签名 canonical API manifest，至少覆盖：共同 Go export data hash、导出符号完整签名、包级/类型级 ABI digest、公开类型字段/布局/对齐/方法集、泛型字典/类型实例化策略、itab/type metadata contract、portable constants/build settings、公共 init contract、依赖 ABI fingerprint。OS 后端实现另生成独立 backend manifest，记录 GOOS=myos + host tag、所选文件、实现 build id 和内部 host imports；该 backend manifest 可以不同。Linux/Windows 的 canonical API manifest 必须逐项相等，平台扩展 API 单列 capability namespace，portable 模块不能引用平台扩展。仅有 `provided-packages` 或符号清单不构成 ABI 证明。不得要求含 OS-specific implementation 的 std 二进制/build-id 逐字节相同。

Public type 分级：① **POD/value**：可跨模块按值传递，布局纳入 digest；② **opaque handle**：对象由提供方持有，仅传 generation-tagged ID；③ **module-private**：禁止出现在跨模块 export signature。`os.File` 等若内部字段随 OS 变化，必须采用统一外壳+opaque backend state；不得将 host native `os.file`/`poll.FD` 暴露为 portable 类型。Go 1.26 `os.file` 在 Unix 与 Windows 源码字段本就不同（`os/file_unix.go:55-66`、`os/file_windows.go:23-32`），所以这是编译 ABI 设计，不是加载期对比 manifest 就能补救的差异。

`syscall` 和 `x/sys/unix` 不能伪装成跨 OS 公共兼容包。模块引用 portable `os/net/io` 可跨宿主；引用 OS syscall、host 专属结构或 build-tag 分支的模块视作非 portable，不得进入 GCM 发布流程。审计器必须读取实际 build file list、import graph、link imports 和 compiler directives；仅 grep 源码不足以覆盖生成代码/间接依赖。

### 3.3 Host 实现灵活

- **首期 host 必须由同一 Go fork 按目标 OS 构建并持有 runtime**，因为 GCM Go goroutine、GC、栈和 moduledata 将交给该 runtime 管理。hostloader 不是只需映射代码的通用 OS loader。
- 其它语言实现 host 属于未来独立 profile：必须嵌入或实现等价 canonical Go runtime bridge、scheduler/GC/stack metadata/module registry，且通过完整 GCM conformance；只实现 loader/PAL 不足以运行 GCM。

## 4. PAL：仅作为内部能力边界

PAL 保留概念，但不再照 v7 冻结未经闭环验证的 45 个 C 原语。先从共同 stdlib 真实调用图导出能力清单，再定义版本化 host bridge。PAL 不是“Linux syscall ABI”，而是模块 portable OS 能力到宿主实现的接口。

### 4.1 原语分组（必须按调用图增删）

- 文件/目录：open/read/write/pread/pwrite/seek/stat/readdir/rename/link/symlink/permissions/flush。
- 时间/随机：monotonic/realtime/resolution/random。
- 网络：socket/listen/accept/connect/send/recv/shutdown、deadline 与错误状态。
- 进程/环境：args/env/cwd；exec 是否进入 portable contract 单独裁定，不能返回 ENOSYS 后还称完全兼容。
- poll/events：仅在 Go `internal/poll`/netpoll bridge 真需要时提供，并明确 LT/ET/one-shot、rearm、userdata、cancel 和 fd generation。
- async：可选 opcode/提交完成协议，与同步 API 的语义逐条一致。

### 4.2 ABI 规则

- 整数宽度、结构体对齐、字符串编码和生命周期都在 ABI 机器可读 schema 中定义；不用 `void*` 未定义 layout。
- 错误采用 MyOS 稳定错误码，再由各 OS stdlib shim 映射到 `syscall.Errno`/`PathError` 等包语义；不能假称 Windows errno 等于 Linux errno。
- 路径统一编码不代表文件系统语义统一。权限、大小写、符号链接、锁、rename/replace 等按 OS 行为记录并与原生 Go 对照。
- 能力协商：host 声明 `caps`；必需能力缺失时 loader 明确拒绝或 stdlib 返回符合标准库合同的错误，不静默降级。
- ABI 只增不改；改变语义必须新增版本/名称，旧模块加载失败可解释。

## 5. 加载、初始化与调用

加载器与 Go runtime 的 module registry 是协作实现，不能把 `runtime.plugin_lastmoduleinit` 当作跨平台模块标准。Go 1.26 上游 `plugin_lastmoduleinit` 依赖 moduledata 已在链上，执行 module init 之前会处理 typelinks/itab（`runtime/plugin.go:12-97`）；上游 linker 的 `addmoduledata` 生成条件仅在 `DynlinkingGo`（`cmd/link/internal/ld/ld.go:213-253`）。GCM fork 必须明确提供自己的 mode 和注册时序。

建议流程：

1. 验签、检查 host/module/std ABI、架构、Go fork fingerprint、包版本与 caps。
2. 解析 GCM、校验 segment/reloc/import/type metadata；此时失败可完全回滚。
3. 预留地址、映射 pages、应用 relocation、建立 RX/RO/RW 权限。
4. linker metadata 自校验、解析 imports 到 host/runtime/std exports。
5. 在 runtime module lock 下注册 descriptor；建立 findfunc/GC/type/itab/trace metadata。
6. 校验 moduledata 与每个 section 的边界、GC maps、stack maps、函数范围和 relocation 完整性。
7. 执行 package init。runtime 的 init task 是同步执行，goroutine timeout 不能取消它。`init` 必须属于有界初始化合同，不得启动未登记后台任务或做不可补偿全局注册；发生 panic/失败时，新模块保持映射且标记 `INIT_FAILED_MAPPED`，不可执行/不可卸载，host 记录故障并按预算蓝绿重启。不得继续初始化依赖它的模块，也不得仅停止等待就声称超时隔离成功。对无法满足有界 init 合同的 unrestricted module，host 只能在独立进程尝试运行。
8. 完成 exports、生命周期入口登记，置为 ACTIVE，才对 host 暴露调用句柄。

模块入口只能经 runtime-owned gate/trampoline 调用。符号解析和“直接拿地址调用任意函数”分离；导出的 callable 必须参与活动调用计数和所有权跟踪。

## 6. 热更新与卸载

### 6.1 两种模式，不能混淆

- **Unrestricted-Go mode**：允许任意纯 Go 语义、unsafe、reflect、后台 goroutine、任意函数值/类型交互。该模式可做代际切换/逻辑退役，但不能承诺同进程 unload 成功；必要时 host 蓝绿重启。
- **Unloadable-Go mode（推荐的卸载研究目标）**：Go 语言主体与 runtime 功能尽量完整，但模块边界/资源所有权被 compiler、linker、runtime 强制约束。每次卸载只能在严格 quiescent 且无 escape 引用时成功，否则返回 `Busy`，不可强制 munmap。

### 6.2 Unloadable 模式的强制边界

必须禁止或 owner-track：cgo、任意 assembler、裸 syscall、任意 `go:linkname`、把模块 PC 转 uintptr 后泄漏、模块函数值逃逸到不受控宿主状态、reflect.Type/Value 对外逃逸、模块定义类型/对象以非 opaque 值跨模块保存、未登记 goroutine/timer/netpoll/callback/finalizer/cleanup、无归属的全局注册。

业务调用经 module gate；所有 goroutine、timer、I/O、回调与对象区域有 module ID/generation。跨模块只允许 schema/opaque handles 或由加载依赖 pinning 规则控制的类型引用。上述限制需由编译器/linker diagnostics + runtime checks + myos-audit 强制，不能只靠文档约定。

### 6.3 卸载状态机

```text
ACTIVE -> QUIESCING -> STOPPING -> QUIESCENT -> PURGING -> UNMAPPED
              │            │             │
              └────────────┴─────────────┴-> BUSY/FAILED (仍映射，不强卸)
```

1. 原子关闭新入口，等待活动调用数归零。
2. 调 `PrepareUnload/Stop`，禁止新 goroutine 与注册；取消 module-owned timer/poll/aio/signal/callback，排空完成队列。
3. 等所有 owner goroutine、syscall、finalizer/cleanup callback 和 deferred work 退出；有永久阻塞任务则返回 Busy。
4. runtime safepoint/STW，检查所有 G 栈、saved PC/SP、defer/panic、M syscall/context、timer/event 记录无目标 module code range；检查 host 和其它 module 不持有该模块的类型/funcval/数据引用。
5. 清理 runtime 全部 module-owned roots/索引：active module snapshot、moduledata 链、typemap/pinned typemap、itab table、reflect type/address caches、pcvalue/findfunc caches、GC globals/masks/counters、profile/trace caches、finalizer/cleanup queues、callback registry、module type caches。
6. 建立 reader quiescence/epoch：确认 signal/async preempt/stackwalk/GC/trace lookup 没有读旧 metadata 后，发布不含模块的新快照。
7. 在 runtime lock/safepoint 保护下撤销 descriptor，再释放映射；记录 generation tombstone 防止旧 PC 或地址复用被误认作新 module。
8. 任何检查不能证明无引用时返回 Busy，模块进入 `RETIRED_MAPPED`：入口保持关闭，代码与 metadata 继续映射；不允许自动重新 ACTIVE。只有 Stop 被声明且验证为可逆、资源副作用成功回滚、重新通过入口/依赖检查时，host 才可显式恢复 ACTIVE；否则只能延迟重试卸载或蓝绿重启。任何情况下都不允许试着 munmap 再观察是否崩溃。

### 6.4 事实依据与可行性裁定

上游 `moduledata` 有 pclntab/ftab、代码 ranges、GC data/bss、types、typelinks、itablinks、inittasks、typemap、链指针（`runtime/symtab.go:402-450`）；`modulesinit` 生成活动快照和 GC roots（`:526-578`）；`typelinksinit` 通过 typemap 去重并把 map 保活（`runtime/type.go:435-507`）；itab table、reflect caches、G stack、finalizer/cleanup 还会继续引用模块对象/函数。`funcval.fn` 是 uintptr（`runtime/runtime2.go:179-182`），`unsafe` 可隐藏代码地址，普通 GC 不能据此证明无引用。

因此 **任意 unrestricted Go 模块的完全卸载不能保证**。这不是不愿 fork，而是任意地址隐藏与任意 callback escape 使完整可达性证明不成立。Fork 可实现的是受限 ABI 下“有证明才卸载、否则 busy”的合同；需要较大 compiler/runtime/reflect/stdlib 改造，不是 v7 所估算的 900 行 loader。成功卸载需达到 §14 的 prototype gates 后才承诺。

### 6.5 热更新协议

- PREPARE：验证新 GCM/stdlib/host ABI、签名、依赖和预算。
- LOAD：映射、注册、初始化新 generation；失败且未发布 moduledata 时回滚映射，发布后只能按 unload 状态机清理。
- START：启动新 service；健康/ready 成功后才能承接请求。
- SWITCH：原子切换 module/service registry 和 mailbox/router；定义在途请求、消息确认、幂等和状态 schema。
- DRAIN：停止旧 generation 新请求；等待 active calls/工作排空。
- UNLOAD：Unloadable-Go mode 尝试卸载；Busy 则留旧映像/延迟重试，达到预算触发 host 蓝绿重启。Unrestricted mode 直接退休/蓝绿，不称物理卸载。
- ROLLBACK：切回旧 generation，外部副作用仍由业务补偿事务处理。

## 7. VKL：透明真异步文件 I/O

VKL 保留为目标，但不得先于 M2 cross-host runtime bridge 成功而冻结请求格式或实现。GCM bridge 首期必须先证明 waiter/goroutine 所有权：由 host runtime 分配 waiter token、记录 module ID/generation，guest 只能持有 opaque token；completion 仅由创建该 G 的 host runtime Ready。buffer lifetime 由 runtime Pinner 或 staging copy 明确实现，Close/Cancel 必须得到后端不再访问 buffer 的确认后才释放。否则 VKL 不进入实现。

### 7.1 分层

```text
business.myx -> std.myx.<os>/internal-poll facade -> VKL guest state
             -> host async bridge -> Linux io_uring / Windows IOCP or IoRing
             -> completion queue -> host runtime Ready(goroutine)
```

`Park/Ready/Cancel` 是 canonical Go runtime bridge ABI 的固定版本部分；Linux/Windows host runtime 可有各自实现，但必须由相同 Go fork/bridge revision 构建并符合 GCM manifest，不能把未版本化的 `gopark/goready` 当稳定 ABI。需 fork 提供 ABI wrapper 或让模块 wait/yield 机制由 GCM runtime contract 定义。强制避免一个模块内 runtime 和宿主 runtime 双重调度同一 goroutine。

### 7.2 异步硬约束

- 同步与异步行为一致：short I/O、offset、append 原子性、EINTR、close/cancel 顺序、errors.Is、文件锁、deadline。
- buffer 需要 pin 或 staging copy；裸 Go pointer 不能在请求结束前失效。取消请求后要等待不再被后端访问的确认。
- fd 使用 generation 防止旧 completion 命中新句柄；waiter 状态机保证丢失唤醒防护。
- futex/runtime 自身等待不走 VKL；socket 初期复用 OS-specific Go netpoll，VKL socket 是否纳入后续版本。
- `auto` 降级线程池必须报告非 kernel async；`required` 不满足能力时拒绝启动/执行，不把线程池宣传为真异步。
- Linux io_uring 和 Windows IOCP/IoRing 不同；每个平台独立 conformance，不能只验一个 mock host。

## 8. 平台 host 与标准库后端

### 8.1 host/hostloader

- **首期 Linux/Windows host/hostloader 必须由同一 Go fork 按目标 OS 分别构建并持有 runtime**，因为 GCM goroutine、GC、栈和 moduledata 将交给该 runtime 管理。
- 其它语言实现 host 属于未来独立 profile：必须嵌入或实现等价 canonical Go runtime bridge、scheduler/GC/stack metadata/module registry，且通过完整 GCM conformance；只实现 loader/PAL 不足以运行 GCM。
- 启动时校验 CPU/OS capability、module ABI、stdlib ABI、Go fork/build fingerprint 和签名；拒绝不兼容包，不静默加载。

### 8.2 stdlib 各 OS 分编

- 每 OS std module 可通过 `myos_host_linux` / `myos_host_windows` 等受控后端标签选择 OS-specific 实现文件及 syscall/Win32 shim；最终仍由 GOOS=myos 的 canonical 编译模式产出，以保持共同 module ABI。
- 业务模块编译期依赖共同 canonical export data；Linux/Windows std manifests 的公共 `export data + symbols + type layout + calling ABI + constants + init/type metadata` 必须匹配。文件系统、权限、symlink、rename、网络错误等 OS-native 行为单独与各自同版本 Go oracle 比较，差异可不同。
- 可将不适合跨 OS 的包划为 host-only，业务模块 portable import checker 禁止引用；不能用同名包但不等价 API 假装满足。
- `runtime.GOOS` 在 GCM 不能是编译期 host 常量。提供 runtime host caps（如 `myos.HostOS()`）供显式选择；portable module 若依赖编译期 GOOS 分支则不能生成跨 OS GCM。

### 8.3 文件/网络语义

目标是“每宿主尽可能与同版本 Go 原生标准库一致”，不是 Linux 与 Windows 互相伪装。PAL conformance 要分 OS 保存 golden diff：路径编码、大小写、权限、symlink、rename、锁、网络错误和 signal 语义。公共 API、参数/类型 ABI 必须共同；平台特有能力以 capabilities 表示。

## 9. 版本、身份和安全

- ABI tuple：`gcm_format`、`canonical_go_abi`、`arch`、`go_fork_commit`、`compiler_build_id`、`runtime_metadata_rev`、`std_public_abi`、`pal_abi`、`vkl_abi`。
- 每包 fingerprint 包括源码内容、编译 flags、build tags、导出数据和 ABI digest；仅比 `go-version` 不够。
- module ID 不复用，`generation` 单调增加；旧 generation 的 callback/token 永不映射到新对象。
- GCM 签名覆盖 descriptor/relocations/import list/content; 加载器防止 TOCTOU：校验后映射同一 immutable bytes。
- Loader input fuzz、长度/对齐/重定位边界、W^X、签名、导入允许列表、文件权限、路径根和 admin auth 是发布门禁。
- host 与模块共用地址空间时，进程内模块不是安全沙箱。恶意/不可信模块必须另进程或 WebAssembly sandbox profile。

## 10. 验证与测试

### 10.1 同产物证明（G1）

构建一次 `business.myx`，记录 SHA256；分别在 Linux amd64 和 Windows amd64 host 运行。要求测试日志明确报告输入模块哈希相同。不是在两 OS 上重新编译后比“源码版本相同”。

### 10.2 Native canonical ABI 的第一组硬门禁

最小模块逐步覆盖：

1. 导入 host API，`func main`/init 生命周期与 module gate。
2. 同一 machine code 在两个 OS host 映射与 reloc，数据全局、TLS/getg、栈增长。
3. goroutine/channel/map/interface/panic/recover/defer/reflect/type assertion/泛型。
4. GC 堆指针与 global roots、stack maps、finalizer、async preemption、stackwalk/panic trace。
5. OS-specific std modules 提供同 ABI exports；统一类型布局和 package fingerprint。
6. 模块互相引用 shared public type 的行为；拒绝任何布局/类型不一致。
7. 失败注入：非法 relocation、坏 metadata、未解析符号、重复 module ID、init panic/死循环、host ABI 不匹配。

任何 getg/TLS、runtime ABI、type identity、GC、preemption 核心测试在任一 OS 失败即停止扩大架构。

### 10.3 热卸载验证

`Unloadable-Go` 需反复 load/run/quiesce/unload ×10^6 或合理高压轮次；每次 unload 后触发 GC、reflect、interface checks、stackwalk、panic、timers、poll、finalizer/cleanup、代码地址复用测试；证明所有 owner g/callback roots 清空且 Busy 路径安全。不可用“未崩溃”替代引用证明，必须 runtime assertions + invariant tests。

### 10.4 标准库/兼容测试

- OS std module 与该平台同版本上游 stdlib 测试、差分测试。
- portable dependency corpus：模块构建只读 portable export data；禁止 host OS-specific 包、raw syscall、cgo、asm、编译期 GOOS 分支和未声明 unsafe。
- 运行测试：同一模块在 Linux/Windows 执行相同 logical conformance cases；每个 OS 对照其 native Go oracle，OS 差异保留记录。
- API source compatibility、binary ABI compatibility、behavioral compatibility 分开报告；不使用笼统“完全兼容”单指标遮盖边界。

## 11. 里程碑（全局架构先冻结，阶段可并行）

| 阶段 | 内容 | 停止/通过条件 |
|---|---|---|
| **M0 ABI 决策包** | 冻结用户要求与本节 GCM 候选 ABI、portable API 策略；go/no-go 对比 native 与 wasm。 | owner 确认目标是同一模块文件；scope/平台/架构无歧义。 |
| **M1 GCM linker prototype** | fork compile/link mode 产出 hello 模块，machine code/reloc/import/type/metadata dump 固化。 | 两 OS host 能读取相同格式；不要求尚能跑复杂 stdlib。 |
| **M2 Cross-host runtime bridge** | host module map/register/execute；验证 getg/stack/GC/调用。 | §10.2 项 1–4 双 OS 全通过；否则 native no-go。 |
| **M3 OS stdlib pair** | `std.myx.linux/windows` 各构建，共同 export ABI；文件、time、rand、net基本集。 | 两 ABI manifest 完全通过公开布局检查；同模块哈希双 OS conformance。 |
| **M4 loader/security** | W^X、签名、fuzz、依赖/版本、并发加载串行化、初始化失败处理。 | 恶意 malformed artifact 不崩 host；错误发生在 runtime publish 前可回滚。 |
| **M5 service 热更** | Registry、service API、apply/rollback、message/state migration、generation 生命周期。 | 故障注入与流量切换合同通过。 |
| **M6 restricted unload research** | owner tracking、runtime purge、Busy semantics、stress proof。 | 若无法证明引用闭包，交付“busy+retire/restart”，不得宣称成功 unload。 |
| **M7 VKL async** | Linux io_uring、Windows IOCP/IoRing；buffer protocol、fallback 和指标。 | sync/async 等价、UAF/race/fuzz/线程门禁全过。 |
| **M8 ecosystem/productization** | portable packages/依赖审计、release、docs、support matrix、长稳。 | G1–G9 全有可复现 CI evidence。 |

所有阶段都建立在同一总体架构和 ABI 上；阶段不是允许后期再改变“同一模块跨 OS”目标的理由。

## 12. 风险与明确的 No-Go 条件

### 12.1 最大技术风险

- native GOARCH machine code 是否可在 Linux/Windows host runtime 共享 canonical Go ABI：最核心风险；Go 官方 plugin ABI 不回答这个问题。
- `getg`/TLS/register、调用约定、runtime 内部符号、Go funcval 和 panic/stack map 是否能被两 host 接受。
- Go moduledata/type/itab/GC metadata 是否有可扩展、可卸载的 runtime registry 合同。
- stdlib 的 OS-specific 内部实现能否维持稳定公开 Go type layout 与 API export ABI。
- unrestricted pure Go 与 portable binary 的边界是否满足产品预期。
- Windows executable memory、CFG/code signing/exception unwinding/stack walking 实现是否可维护。
- 真异步 I/O buffer pinning、Cancel/Close 与 runtime scheduler 对接。

### 12.2 强制 No-Go

若下列任何一项在小原型下无法以有限、结构清楚、可跟版的 Go fork 实现，则 native canonical ABI 不得进大规模开发：

1. 同一 amd64 GCM 字节文件（无需针对 OS 重编译/重写）能在 Linux、Windows host 分别执行相同 native Go function；host/runtime 后端本身可以按 OS 分开构建。
2. 模块代码获得正确 g/current goroutine，stack growth/panic/recover 正确。
3. 模块 type/GC metadata 被两 host runtime 精确识别并经 GC 压力测试。
4. 模块中 Go 调用/host import 符合统一 ABI，Windows stackwalk/exception 路径有效。
5. 两份 host stdlib 的公开 types/exports 可符合同一 ABI contract。

转 WASM 时要更新目标：接受完整并发/preemption/OS compatibility 的 fork 工作和性能成本；不能暗示它天然满足全部 native Go 纯 Go兼容。

## 13. v7 方案重新裁定

| v7 主张 | 新裁定 |
|---|---|
| business module 同一 `.myx` 跨 Linux/Windows | **保留为硬目标**，但 GCM 文件须 OS-neutral，不能假定上游 plugin/ELF 成品即可跨 OS。 |
| Host 每个 OS 独立构建 | **保留并突出**；不要求 host 是官方 Go，但 native profile 首期使用 Go fork host/runtime 是最强复用路径。 |
| std.myx 必须唯一且跨 OS | **撤销**；可产生每 OS stdlib binary；但共同 module-visible public ABI/layout 必须一致。 |
| `GOOS=myos` 简单别名 Linux | **否决**；需真正 portable target，禁止 Linux syscall/build-tag leakage。 |
| `BuildModePlugin` 映射 + 自研 ELF loader | **不视为可交付规范**；plugin强制 external link、Windows不支持，须独立 GCM linker mode/container。 |
| 直接解析 host `.symtab` 绑定所有 Go 符号 | **降为原型问题**；优先由 linker manifest + 显式 allowlisted host exports，避免 deadcode/ABI 名字碰撞。 |
| runtime plugin APIs可复用 | **部分保留**；source code可借用 typelinks/init/register机制，但不是跨 OS ABI、稳定模块 ABI或unload API。 |
| 绝对不能卸载 | **不再作永久定论**；unrestricted Go 不能无条件证明，restricted ABI 可实现成功/Busy；启动程内退化/重启机制。 |
| 45 原语 PAL + VKL | **PAL/VKL目标保留，ABI重审**；从实际标准库调用图与OS语义定义，不沿用未闭合C接口。 |
| “完整 pure-Go 兼容” | **定义边界**：完整 Go语言/runtime和共同 portable stdlib；OS专属build tags/syscall代码不能在一个相同二进制中同时具有互斥宿主语义。 |
| 按阶段交付 | **保留，但先做全局 ABI 和跨 OS go/no-go**；阶段不可改变目标，不可绕过硬停止条件。 |

## 14. 当前阶段需要直接做的最小实验

**这是开工首件，不是先写 loader/VKL。** 在同一 Go 1.26.0 fork 分支完成以下两个 prototype track：

### Track A：Native GCM

- `GOOS=myos GOARCH=amd64` 编一个 `hello.myx`；产物含 hello、runtime import、data、type、GC map、pclntab 与简单 relocation。
- Linux hostloader 和 Windows hostloader 分别加载**同一 hash**文件。
- 先验证入口返回 `hi`；再逐步加 goroutine、channel、map、interface、GC、stack growth、panic/recover、reflect/type assertion、preemption。
- 输出两宿主的 PC/symbol/import/relocation/metadata diff；差异必须只存在 host backend，不得改变模块文件。

### Track B：WASM/WASI

- 用现有 Go 1.26 `GOOS=wasip1 GOARCH=wasm` 编同一业务最小例，分别由 Linux/Windows 相同 WASI engine 执行同一 artifact。
- 实测 threads/preemption, fs, net, time, random, os/exec, GC, panic, reflect, module instance destroy。
- 统计为了满足 G3/G7 要 fork 的 runtime/stdlib 范围与性能成本。

### 选择规则

- 若 Track A 在合理 fork 修改面内通过 §12.2 核心门禁，Native GCM 做主线。
- 若 A 失败，且 B 的限制可以通过 fork 扩展满足用户合同，则转 WASM，记录明确功能/成本差异。
- 若两者均不能满足“同一编译后二进制 + 所要求的 Go 功能集合”，必须如实提出产品级取舍；不可再把目标改成源码跨平台，也不可宣称虚假的完整兼容。

## 15. Go 1.26.0 源码核验证据

本次审阅基于工作区 `research/go`，`VERSION` 为 `go1.26.0`。关键事实：

- `src/plugin/plugin_dlopen.go:5-34`：标准 plugin 使用 cgo 的 dlopen/dlsym；`src/internal/platform/supported.go:204-212`：plugin 平台矩阵不含 Windows。
- `src/cmd/link/internal/ld/config.go:143-160`：BuildModePlugin 要 external linking。
- `src/runtime/plugin.go:12-97`：lastmoduleinit 从 moduledata 链读取最后模块，执行重复路径/overlap/版本/type/itab/init metadata 处理。
- `src/runtime/symtab.go:402-450,526-578`：moduledata 包含 code、GC、type、itab、init metadata；modulesinit 建 active module snapshot 与 GC roots。
- `src/runtime/type.go:435-507`：跨模块重复类型通过 typemap 去重；类型身份建立依赖运行时元数据。
- `src/runtime/asm_amd64.s:1776-1783`：上游 addmoduledata 只把新模块接到 moduledata 链尾。
- `src/runtime/runtime2.go:179-182`：funcval 函数 PC 存在 uintptr 字段，任意地址逃逸不一定可由 GC 引用扫描识别。
- `src/runtime/lock_wasip1.go:9-12`、`src/runtime/proc.go:6480-6481`：Go wasm/wasip1 当前无 OS threads、无 sysmon/preemption路径。
- `src/runtime/os_wasip1.go:14-21`：WASI pointer ABI 与 Go wasm 64-bit pointer 不同，需要显式布局/KeepAlive。
- `src/cmd/compile/internal/amd64/ssa.go:191-215`、`src/cmd/internal/obj/x86/asm6.go:2516-2564`：编译器 TLS 取 g 与 OS target/汇编 target相关，必须为 portable module mode 明确解决。

这些证据可证明 v7 简单复用上游 plugin/GOOS alias 的推论不足；不证明 GCM 或 WASM fork 的 prototype 已完成。本文把核心技术可行性作为硬实验，而非虚构“终版已实证”。

---

**条件性架构决策**：项目目标固定为“同一已编译业务模块跨 Linux/Windows”，host/hostloader 按 OS 独立构建，stdlib 允许按 OS 生成不同实现。为最大化复用 Go runtime/stdlib，Native GCM 是首要候选；它只有在 M1/M2 双宿主硬门禁全部通过后才可冻结为主架构。在此之前，GCM 的 getg/runtime bridge、标准库 ABI、Windows unwind、relocation 和 moduledata 注册都属于未证明项，本方案不是已验证可交付实现。WASM 是独立备选 profile，不等价于当前 Go native runtime。任意 unrestricted Go 模块不能承诺强制 unload；restricted profile 只有在证明无逃逸引用时才成功卸载，否则 Busy 并保持映像。
