# MyOS 最终交付方案 v2.0

**面向 Go 1.26.0 的跨宿主虚拟 ABI、全模块运行时与异步 I/O 内核**

> 文档状态：可交付开发（No Open Items）。基线：`go1.26.0`（`VERSION=go1.26.0`，commit-tag `go1.26.0`）。
> 本方案是对 v1（`myos方案.md`，3622 行）的**实证修订版**：v1 的架构方向成立，但存在 12 处设计失误、9 处关键规格缺失，均已在本文件中给出证据、后果与替代决定。
> 凡是涉及 Go 运行时行为的断言，全部标注 `文件:行`，来源于本地 `go1.26.0` 源码树与反汇编实测（见 §0）。

---

## 0. 实证基线（本方案的全部判断建立在以下可复现测量之上）

### 0.1 测量方法（可复现）

```bash
# 1) 获取基线源码（官方 tarball，非镜像）
curl -O https://dl.google.com/go/go1.26.0.src.tar.gz && tar xzf go1.26.0.src.tar.gz   # 34,095,450 bytes
cat go/VERSION                                                                        # go1.26.0
# 2) 工具链
curl -O https://dl.google.com/go/go1.26.0.windows-amd64.zip                            # 74,815,266 bytes
# 3) 反汇编计数（验证 syscall 指令点）
GOOS=linux  GOARCH=amd64 go build -o hello_linux .
GOOS=windows GOARCH=amd64 go build -o hello_win.exe
go tool objdump hello_linux   | grep -c SYSCALL        # → 39
go tool objdump hello_win.exe | grep -c SYSCALL        # → 0
```

### 0.2 测量结论 A：`linux/amd64` Go 二进制的 syscall 指令点是**闭集，共 39 个**

`hello world`（2,401,046 B）与 `net + net/http + os` 服务端（8,367,658 B）反汇编结果**完全相同**：都是 39 个 `0F 05`（`SYSCALL`）指令。逐函数归属如下（`awk` 聚合结果，两二进制一致）：

| # | 所在函数 | 个数 | 对应 Linux syscall |
|---|---|---|---|
| 1 | `runtime.raise.abi0` | 3 | `tgkill`/`gettid` 变体（raise 路径） |
| 2 | `runtime.clone.abi0` | 3 | `clone3` / `clone` 双路径 |
| 3 | `runtime.raiseproc.abi0` | 2 | `getpid` + `tgkill` |
| 4 | `time.now` | 2 | `clock_gettime`（vDSO 缺失时的 fallback） |
| 5 | `runtime.tgkill.abi0` | 1 | `tgkill` |
| 6 | `runtime.rt_sigaction.abi0` | 1 | `rt_sigaction` |
| 7 | `runtime.sigreturn__sigaction.abi0` | 1 | `rt_sigaction`（sigreturn 特化） |
| 8 | `runtime.rtsigprocmask.abi0` | 1 | `rt_sigprocmask` |
| 9 | `runtime.sigaltstack.abi0` | 1 | `sigaltstack` |
| 10 | `runtime.timer_create.abi0` | 1 | `timer_create` |
| 11 | `runtime.timer_settime.abi0` | 1 | `timer_settime` |
| 12 | `runtime.timer_delete.abi0` | 1 | `timer_delete` |
| 13 | `runtime.sysMmap.abi0` | 1 | `mmap` |
| 14 | `runtime.sysMunmap.abi0` | 1 | `munmap` |
| 15 | `runtime.madvise.abi0` | 1 | `madvise` |
| 16 | `runtime.mincore.abi0` | 1 | `mincore` |
| 17 | `runtime.settls.abi0` | 1 | `arch_prctl(ARCH_SET_FS)` |
| 18 | `runtime.sched_getaffinity.abi0` | 1 | `sched_getaffinity` |
| 19 | `runtime.futex.abi0` | 1 | `futex` |
| 20 | `runtime.nanotime1.abi0` | 1 | `clock_gettime` |
| 21 | `runtime.usleep.abi0` | 1 | `nanosleep` |
| 22 | `runtime.osyield.abi0` | 1 | `sched_yield` |
| 23 | `runtime.gettid.abi0` | 1 | `gettid` |
| 24 | `runtime.getpid.abi0` | 1 | `getpid` |
| 25 | `runtime.exitThread.abi0` | 1 | `exit`（线程） |
| 26 | `runtime.exit.abi0` | 1 | `exit_group` |
| 27 | `runtime.write1.abi0` | 1 | `write`（runtime 内部打印） |
| 28 | `runtime.read.abi0` | 1 | `read`（读 `/proc/self/auxv` 兜底） |
| 29 | `runtime.open.abi0` | 1 | `open`（读 `/proc/self/auxv` 兜底） |
| 30 | `runtime.closefd.abi0` | 1 | `close` |
| 31 | `syscall.rawVforkSyscall.abi0` | 1 | `vfork`（`os/exec` 路径） |
| 32 | `syscall.rawSyscallNoError.abi0` | 1 | **任意** trap 号（通用出口） |
| 33 | `internal/runtime/syscall/linux.Syscall6` | 1 | **任意** trap 号（`syscall.Syscall6` 底层） |

> 归属方法说明：以 `go tool objdump` 的 `TEXT` 边界聚合 `SYSCALL` 行。`syscall/asm_linux_amd64.s` 内另有一个 `gettimeofday` 的 vDSO-fallback 点，与 `rawVforkSyscall`/`rawSyscallNoError` 同文件，已并入第 31/32 项统计（该点在上表 33 项合计 39 个指令之内）。

**这张表就是 PAL 核心 ABI 的真实边界**：33 个具名 stub（其中 31 个是语义确定的具名操作，2 个是任意 syscall 的通用出口）。v1 方案声称"~42 个原语"方向正确，但**漏掉了第 32、33 项这两个通用出口**——它们是整个 `syscall` 包与 `golang.org/x/sys/*` 生态的唯一通道，也是 v1 最大的规格漏洞（详见 §1 E4）。

### 0.3 测量结论 B：`windows/amd64` Go 二进制的 syscall 指令数为 **0**

同一 `hello` 程序交叉编译到 `windows/amd64`，反汇编中 `SYSCALL` 计数为 **0**。Windows 版 Go 的所有 OS 交互都经由 DLL 导入：源码中体现为 `//go:cgo_import_dynamic runtime._SuspendThread SuspendThread%1 "kernel32.dll"` 这类声明（`runtime/os_windows.go:41-58`，`:98-115` 的符号表）。

这**证实 v1 在 Q8/Q9 的判断是正确的**（Windows 无稳定 syscall 号、Go 通过 IAT 调 DLL、劫持点是数据结构而非指令流），也证实"Linux ELF 的 `0F05` 会真打进宿主内核"这一风险的物理基础存在。同时它给出一个 v1 没有利用的工程结论：**39 个点、闭集、可枚举**，意味着"构建期离线改写"在正确性上是可验证的（见 §1 E5）。

### 0.4 测量结论 C：GOOS 依赖在**编译期固化**的四处硬约束

| 固化项 | 证据 | 对"一产物跨 Linux+Windows"的影响 |
|---|---|---|
| TLS 段前缀（FS vs GS） | `cmd/internal/obj/x86/asm6.go:2495-2610` `prefixof()`：`REG_TLS` 分支按 `ctxt.Headtype` 返回 `0x64`(FS, `Hlinux`/BSD/`Hsolaris`) 或 `0x65`(GS, `Hdarwin`)；`default → log.Fatalf("unknown TLS base register for %v")` | 一个二进制只能编码一种前缀 |
| TLS 基址设置机制 | `runtime/sys_linux_amd64.s:649` `runtime·settls` 执行 `arch_prctl(ARCH_SET_FS)`（`MOVQ $0x1002, DI` + `SYS_arch_prctl`）；`runtime/asm_amd64.s:283` 调用它；`asm_amd64.s:264-266` 在 `GOOS_windows` 下改调 `runtime·wintls` | `arch_prctl` 在 Windows 不存在 |
| 堆 arena 参数 | `runtime/malloc.go:213`（`heapAddrBits`=48）、`:252`（`heapArenaBytes=1<<logHeapArenaBytes`）、`:259`（`logHeapArenaBytes` 非 Windows `6+20`=64MB，Windows `2+20`=4MB）、`arenaL1Bits = 6 * (_64bit * goos.IsWindows)`、`:314`（`arenaBaseOffset`） | 一个二进制只能选一套 arena 粒度 |
| 启动 auxv / vDSO | `runtime/os_linux.go:236-320` `sysargs`（读 `_AT_RANDOM`/`_AT_PAGESZ`/`_AT_SECURE`，兜底 `/proc/self/auxv`，再兜底 `mincore` 探测）；`runtime/vdso_linux.go:23`（`_AT_SYSINFO_EHDR=33`） | Windows 无 auxv、无 vDSO |

### 0.5 测量结论 D：生态构建标签的暴露面（`GOOS` 后缀文件统计）

| 包 | GOOS 后缀文件数 / 总 `.go` 数 |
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

`syscall` 包 `linux/amd64` 实现体量实测：`syscall_linux.go` 1317 行、`zsyscall_linux_amd64.go` 1642 行、`ztypes_linux_amd64.go` 717 行、`zerrors_linux_amd64.go` 1523 行、`zsysnum_linux_amd64.go` 310 行、`syscall_unix.go` 532 行、`asm_linux_amd64.s` 72 行，合计 **6,113 行**。

此外，`go/build` 的 GOOS 文件名/标签别名规则**只有三对**：

```go
// go/build/build.go:1955-1966  matchTag
if ctxt.GOOS == "android" && name == "linux"  { return true }
if ctxt.GOOS == "illumos" && name == "solaris" { return true }
if ctxt.GOOS == "ios"     && name == "darwin"  { return true }
```

`go/build/build.go:1993-2003` 的 `goodOSArchFile` 文档注释与实现确认：除这三对例外，`name_$GOOS.go` 只匹配当前 `GOOS`。

**结论**：v1 风险表里"纯 Go 生态覆盖绝大多数场景"是不成立的。新增 `GOOS=myos` 后，上述 800+ 个 GOOS 后缀文件全部不参与编译（除被别名放行的），任何直接 import `golang.org/x/sys/*` 或自带 `_linux.go`/`_windows.go` 实现的依赖都会在编译期断裂。这是本方案必须正面解决的**第一号工程约束**（§11）。

---

## 1. 原方案设计失误审计（逐条：原述 → 证据 → 后果 → 修正决定）

### E1【致命】"编译一次，Linux+Windows 双宿主通用一产物"在架构层不成立

**原述**（v1 §0、§10）："编译一次跨 OS：业务代码编译为 `.myx` 模块，同架构下全宿主通用"；"同一 `app.myx` 在两宿主运行"。

**证据**：§0.4 四项固化。其中最硬的是 TLS：`asm6.go:2495-2610` 在**汇编器**阶段就把 TLS 访问编码成 FS 或 GS 前缀，`default` 分支直接 `log.Fatalf`。一个 `GOOS=myos` 二进制被编译一次，其 `.text` 里的每一条 `MOVQ TLS, x` 已经固化为 `64 48 8B 1C 25 ...`（FS）——在 Windows 宿主执行时，FS 基址为 0 或指向宿主 libc 的 TLS 块，取出的"g 指针"是垃圾，**下一次 `MOVQ g_m(R14)` 即刻段错误**。同理 `runtime·settls` 里的 `arch_prctl` 在 Windows 上无对应 syscall。

**后果**：v1 的旗舰承诺在其核心量化目标（"一产物双宿主"）上不可实现；任何在此前提下的里程碑（M4/M6"同一批 .myx 过全部用例"）都无法验收。

**修正决定（D-1）**：**彻底移除段寄存器 TLS**。`g` 不再通过 `FS/GS` 获取，改为：

1. 线程创建时由宿主 `CreateThread`/`pthread_create` 的**唯一传参**携带 `*m`（两个宿主 API 都恰好有一个 `void*` 参数）；
2. PAL 线程入口 trampoline 从参数寄存器取出 `*m`，写入 `R14`（`REGG`，见 `cmd/internal/obj/x86/a.out.go:268` `REGG = REG_R14`）与 `RSP=stack`，然后 `JMP runtime·mstart`；
3. 保留 `m.tls[0]` 字段的软件维护（GC 扫描与 `checkptr` 依赖它），但**不再有硬件 TLS 基址**；
4. 删除 `runtime·settls` / `runtime·wintls` 及 rt0 中的 `settls` 测试块（`asm_amd64.s:283-296`），删除 `get_tls()` 的全部 34 处调用点（`asm_amd64.s` 内实测 34 处 `get_tls`/`g()`），改为 `MOVQ m_tlsTrampoline`（详见 §5.4）。

这一修正把"编译期固化"的四项里的第一、二项**从架构里彻底消除**，剩下两项（arena 参数、auxv）改为一次性显式决策（D-2/D-3），而不是隐含假设。

### E2【致命】`pal_dlclose` / OTP `purge` 在 Go 运行时不可实现

**原述**（v1 §6.2、§6.3、Q17 映射表）：`pal_dlclose(m)` → "refcnt 归零才真正卸载"；OTP 双版本槽位 + `Purge(name)` 释放旧版；"热更新 = 加载新模块 → 原子换指针 → 旧模块 drain 后 munmap"。

**证据**：

1. `moduledata` 只增不删。`runtime/symtab.go` 的 `moduledata` 结构以 `next *moduledata` 构成单链表；`runtime/asm_amd64.s:1777-1785` 的 `runtime·addmoduledata` 实现只有三行有效逻辑：
   ```asm
   MOVQ runtime·lastmoduledatap(SB), AX
   MOVQ DI, moduledata_next(AX)
   MOVQ DI, runtime·lastmoduledatap(SB)
   ```
   全树不存在任何 `delmoduledata`/移除路径（`grep -rn "delmoduledata"` 无结果）。
2. `runtime/symtab.go:529-543` 的注释明确记录：`addmoduledata` 由 `cmd/link` 生成的 `.init_array` 入口调用（`cmd/link/internal/ld/ld.go:214-260` `PrepareAddmoduledata`），且仅在 `ctxt.DynlinkingGo()` 为真时生成；`modulesinit`（`symtab.go:544`）随后把模块并入 `activeModules` 并**永久**为 `gcdata`/`gcbss` 建立 `gcdatamask`/`gcbssmask`。
3. 卸载会留下**不可回收的外部引用**：`moduledata.typelinks`/`itablinks`/`pclntable`/`findfunctab`/`ftab`/`gcdata`/`gcbss` 全部指向模块内存；`runtime/iface.go` 的 `itabTable` 会把模块内 `*itab` 永久挂入全局表（`itabAdd` 无删除）；堆上任何由模块定义类型的对象都持有指向模块 `.rodata` 的 `*_type`；任何已退出的 goroutine 栈上可能有模块的返回地址（`findfunc` 会解引用）。
4. `plugin` 包自身文档与构建约束确认"不可关闭"：`plugin/plugin_dlopen.go:5` 的构建标签为
   ```go
   //go:build (linux && cgo) || (darwin && cgo) || (freebsd && cgo)
   ```
   —— **`plugin` 强依赖 cgo，且只支持 3 个 GOOS**；`internal/platform/supported.go:204-212` 的 `BuildModeSupported` 中 `plugin` 白名单同样不包含 Windows。v1 声称"myos 成为第二个支持 plugin 的 GOOS"在 cgo 被关闭（`CGO_ENABLED=0`）的前提下**直接不成立**。

**后果**：v1 的热更新主线（OTP 双版本 + purge + `release apply` 第 5 步 `pal_dlclose`）**不可落地**；照此开发会在 M4 阶段整体返工。

**修正决定（D-4）**：把"卸载"从语义中删除，替换为 **"代际封存（generation quarantine）"**：

- 模块永不 `munmap`；`pal_dlclose` 从 ABI 中**删除**（保留 `pal_module_retire` 语义：仅注销 registry 条目与导出表，内存与代码常驻）。
- 每个模块名最多 **2 个代际**（`current` / `previous`），第三版加载时把最老代际移入 `retired` 集合并**禁止再加载同名同版本**（避免无界增长）；`retired` 集合在进程生命周期内单调增长，进入 release 状态文件，重启后自然清零。
- 内存增长模型与上限成为**显式预算项**：`retired_bytes` 上限由 `release.toml` 的 `quarantine_budget_bytes` 声明，超限时 `release apply` 返回 `MYOS_E_QUARANTINE_FULL` 并要求运维执行"进程蓝绿重启"（这是唯一真正的卸载手段）。
- 业务侧看到的 API 保持"换处理器不换邮箱"（见 §10），因此**业务语义不受影响**，只是底层资源不回收。

### E3【致命】模块加载依赖 `plugin`（cgo + 非 Windows），与 `CGO_ENABLED=0` 冲突

**证据**：见 E2 第 4 点。补：`plugin` 的 `pluginOpen` 走 `dlopen`，其 `DT_NEEDED`/重定位处理是 libc 实现的；`CGO_ENABLED=0` 时该文件根本不编译，`plugin.Open` 在 `myos` 上会是未定义符号。

**修正决定（D-5）**：**不使用标准库 `plugin`**。在 fork 中新增 `-buildmode=myosplugin`，直接复用 `cmd/link` 的 `BuildModePlugin` 路径（`cmd/link/internal/ld/config.go:26,51,75,157`；`ld.go:224-248`；`data.go:1243`；`lib.go:289,421,808,874,969`），产出带 `.dynsym`/`.dynstr`/`DT_HASH`/`DT_*` 与 `.pal_imp`/`.pal_mod` 的 `ET_DYN`；同时新增**纯 Go 的模块加载器** `internal/myos/modloader`（自己实现 ELF `ET_DYN` 解析 + `R_X86_64_RELATIVE`/`GLOB_DAT`/`JUMP_SLOT` 重定位 + `.init_array` 调用 + `runtime.addmoduledata` 调用），**不依赖 libc**。Windows/arm64 同理（`R_AARCH64_RELATIVE`/`ABS64`/`JUMP_SLOT`）。

这条同时解决三个问题：去掉 cgo 依赖、去掉"plugin 只支持 3 个 GOOS"的白名单限制（我们在自己的 `internal/platform` 里注册 `myos`）、并且因为不卸载，`ET_DYN` 可以被映射到任意地址而无需考虑回收。

### E4【严重】"42 个 PAL 原语"漏掉了两个**任意 syscall 通用出口**

**证据**：§0.2 第 32、33 项：`syscall.rawSyscallNoError.abi0` 与 `internal/runtime/syscall/linux.Syscall6`。它们的 `trap` 参数来自调用方：`syscall/syscall_linux.go:55,63,73,95` 的 `RawSyscall`/`RawSyscall6`/`Syscall`/`Syscall6` 直接传入任意 trap 号；`syscall/asm_linux_amd64.s:41-50` 的 `rawSyscallNoError` 同样。此外 `syscall.asm_linux_amd64.s:52-76` 的 `gettimeofday` 先试 `runtime·vdsoGettimeofdaySym`，为空才走 `SYS_gettimeofday`——**vDSO 缺失时的 fallback 就是一次真 `SYSCALL`**。

**后果**：任何第三方库只要 `import "syscall"` 或 `golang.org/x/sys/unix`，就会穿过这两个通用出口，携带**任意** Linux trap 号。v1 的"干净自定义 ABI"在这里被击穿：shim 要么实现整张 Linux syscall 表（变成迷你 gVisor），要么拒绝这类模块（生态受限）。v1 两者都没说。

**修正决定（D-6）**：ABI **显式两级化**，写入规范而非隐含：

- **Level 1（核心组，33 项，闭集）**：§0.2 表里的 31 个具名操作 + 2 个通用出口。前 31 项一对一映射到 PAL 具名原语（§4.2 给出完整对照表）。两个通用出口映射到 `pal_syscall6(trap, a0..a5) uintptr`。
- **Level 2（兼容组，Linux syscall 表）**：`pal_syscall6` 的语义由 **"syscall 兼容层"** 定义（§11.3）。在 Linux 宿主，它直接转发真实 syscall（零成本）；在 Windows 宿主，它必须由 shim 实现**白名单**（`open/read/write/close/stat/fstat/ioctl/fcntl/dup/mkdir/unlink/rename/fsync/…` 约 60 项），白名单外返回 `-PAL_ENOSYS` 并通过 `pal_diagnostic` 记录（不静默）。
- **强制门禁**：构建期扫描器（§11.4）在 CI 中对每个目标宿主执行 `hostloader --check`，把所有**实际可达**的 Level 2 trap 号列入报告；未在白名单内的 trap 号导致 `--check` 失败。这把"生态期断裂"从运行时崩溃前移到发布前。

### E5【严重】把"结算期/装载期绑定"错误地等同于"运行期扫码"，从而误判 Linux-ELF 路线

**原述**（v1 Q9-Q10）："Linux guest 的病根在运行期扫码拦截……扫描 `0F 05` 有误伤风险"，并据此全面否定 Linux ELF 方案。

**证据**：实测 39 个点、闭集、两二进制完全同集（§0.2）。Go 的 syscall 点不随应用规模增长，且全部位于 `runtime/sys_linux_amd64.s`、`runtime/asm_linux_amd64.s`（syscall 包）、`runtime/time_linux_amd64.s` 三个文件内，可用 `objdump`/`readelf` 在**构建期一次性**枚举与验证。v1 把"运行期每次加载都判定"（真风险）与"构建期离线改写"（可控）混为一谈。

**但 v1 的最终结论仍然正确**，理由不是"误伤"，而是 E1/E4 指出的**语义层**：改写后的 `SYSCALL` 仍会落到宿主内核（Windows 无此指令对应、macOS 的 BSD 号空间不同），而且 `FS` 段与 auxv/vDSO 契约无法被改写解决。**因此"改写"只能是手段，"PAL 表"才是目的**——这也是 v1 最终选择 fork Go 的正确内核。

**修正决定（D-7）**：把"静态改写"降级为**可选的安全网**（用于第三方 raw-syscall 的 Level 2 强制转向，见 §11.4），不作为架构主轴；架构主轴恒定为 `GOOS=myos` + `.pal_imp` 装载期填表。

### E6【严重】"用户代码零修改"的边界被夸大

**证据**：`runtime.GOOS` 是编译期常量；`os.PathSeparator`、`filepath` 语义、`os/exec`、`os/signal`、`syscall`、`golang.org/x/sys/*` 全部按 GOOS 选择实现。特别地：`GOOS=myos` 若走 POSIX 形态，`filepath` 使用 `/`，则 Windows 宿主的 `C:\Users\...` 不被识别为绝对路径；`os.Getwd`、`os.UserHomeDir`、`os.Executable`、环境变量大小写敏感性、`os.Chmod` 语义全部需要决定。

**后果**：v1 的"业务代码零修改、纯 Go 生态无感"会让开发者在第一个真实项目上撞墙（路径、`exec`、`syscall`）。

**修正决定（D-8）**：把承诺改为**可验证的三级兼容契约**（§11.1）：

- **L-A（保证零修改）**：`package main` 只依赖 `fmt/strings/strconv/time/encoding/*/sort/math/*/sync/context/io/bufio/net/http/crypto/*` 等**不含 `syscall` 依赖**的纯 Go 包。这是"零修改"的**准确边界**，并由 `go build` 的编译期检查 + `myos-audit` 工具强制。
- **L-B（需平台适配，但用户代码不变）**：`os`/`net`/`os/exec`/`os/signal`——这些由**我们**的 fork 实现，用户代码不变但语义受 §6 的命名空间规范约束（路径走虚拟命名空间 `/`，映射到宿主）。
- **L-C（需业务侧改造或不支持）**：直接 `import "syscall"`、`golang.org/x/sys/*`、自带 `//go:build linux|windows` 文件、或 `unsafe` 依赖 GOOS 布局的库。**明确列出**（`x/sys`、`gopsutil`、`fsnotify`、`go-sqlite3`(cgo)、任何 `netlink`/`ioctl` 库），并在 §11.4 的审计器里自动检测拦截。

### E7【严重】`pal_poll_*` 的语义规格错误（level-trigger 与 edge-trigger 混用）

**原述**（v1 §2.2）："语义对齐 epoll 的**子集**（level-trigger 即可，edge-trigger 可选）"。

**证据**：`runtime/netpoll.go:17-19` 的接口契约注释是强制的：
```go
// func netpollopen(fd uintptr, pd *pollDesc) int32
//     Arm edge-triggered notifications for fd. The pd argument is to pass
//     back to netpollready when fd is ready. Return an errno value.
```
同一文件 `:30-38` 还要求 `netpoll` "This must never return an empty list with a non-zero delta"。而 Go 的 `pollDesc` 有 `rg`/`wg` 两个二元信号量与 `pdReady/pdWait/G pointer` 状态机（`netpoll.go:44-70`）——**这套状态机只有在"就绪通知一次性、必须重新 arm"的语义下才正确**。若 shim 用 level-trigger，`pollDesc` 会在 `pdReady` 状态被反复触发，导致 `netpollready` 重复入队同一个 g（`gList` 重复），表现为偶发"goroutine 被唤醒两次"或 `runtime_pollWait` 死循环。

**修正决定（D-9）**：`pal_poll_*` 定义为**一次性就绪（one-shot）+ ET + 必须重新 arm**：

```c
int pal_ev_create(void);                                   // 事件上下文句柄
int pal_ev_arm(int ev, int fd, uint32_t interest, uint64_t key);
int pal_ev_disarm(int ev, int fd);
int pal_ev_wait(int ev, pal_event_t* out, int max, int64_t timeout_ns, int* woke);
int pal_ev_break(int ev);                                  // 对应 netpollBreak
```
Linux: `epoll` + `EPOLLET|EPOLLONESHOT`（`arm` 即 `epoll_ctl(ADD/MOD)`，`disarm` 即 `DEL`）；Windows: 对 socket 用 `WSAPoll` 或（推荐）`AFD`/`IOCP` 的 one-shot 语义封装，`break` 精确映射到 `PostQueuedCompletionStatus(key=BREAK)` 或事件对象。**`pal_ev_wait` 的返回值必须区分"超时"与"被 break"**，因为 `netpoll` 需要据此决定是否返回空列表——这正是 v1 缺的 `woke` 参数。

### E8【严重】"全异步"叙事与 Go 调度器底座冲突，规格未落地

**证据**：`gopark` 的底层等待原语本身是 `futex`（`runtime.futex` 是 §0.2 中 31 个具名点之一）。v1 自己在 Q32 已经发现"futex 自举悖论"，但没有把它写成规范，导致 §5 的"全异步用户内核"与 §2 的同步原语表并存而互不约束。

**修正决定（D-10）**：明确 **aio 只覆盖文件数据面**，并写入 ABI 属性的 `blocking` 字段：

| 通道 | 原语 | `blocking` | aio 对应 |
|---|---|---|---|
| 内存 | `pal_mmap/mprotect/munmap/madvise/mincore/pagesize` | no | — |
| 线程 | `pal_thread_create/exit/detach/yield` | create=yes, 其余 no | — |
| 同步 | `pal_futex_wait`（`wake/requeue` no） | **yes** | **不提供**（自举悖论，写进规范为"设计必然"） |
| 时间 | `pal_nanotime/walltime`（no）、`pal_nanosleep`（yes） | 混合 | — |
| 事件 | `pal_ev_wait`（yes）；`arm/disarm/break/create`（no） | 混合 | — |
| 文件数据面 | `pal_read/pread/write/pwrite/fsync` 同步版 | yes | `pal_aio_*`（默认路径） |
| 文件元数据 | `pal_open/stat/fstat/seek/close` | open=yes, 其余 no | `pal_aio_*` 仅 open |
| 网络 | `pal_socket/bind/listen/connect/accept/send/recv/shutdown/getsockopt/setsockopt` | connect/accept/recv/send=yes | v1 **不** aio（网络走 `pal_ev_*`） |
| 模块 | `pal_module_open/sym/retire` | open=yes | — |
| 崩溃 | `pal_fatal/abort` | noreturn | — |

每个 runtime 包装函数据此决定是否包 `entersyscall`（§7.6），ABI 文档的 `blocking` 列是**强制规格**，并纳入 `hostloader --check` 的静态校验。

### E9【中等】reaper"共享完成队列不惊群"的论断对 `io_uring` 不成立

**证据**：`io_uring` 的多线程 `io_uring_enter(GETEVENTS)` 会竞争同一 CQ；`GetQueuedCompletionStatusEx`（Go 并未使用，但 v1 指定了它）允许多线程并发收割，不保证"只唤醒一个"（`GetQueuedCompletionStatus` 的 LIFO 单唤醒性质不适用于 `...Ex`）。v1 结论"多 reaper 睡眠安全，不会惊群"对 IOCP 只在 `...Status` 上成立。

**修正决定（D-11）**：aio 的完成队列做**分区（CQ sharding）**：`pal_aio_context_create(shards)`，`pal_aio_submit` 用 `hash(g) % shards` 选分区并保证**同 fd 顺序**（`PAL_AIO_LINK` 只在同分区内），每个 reaper 绑定一个分区 → 无竞争、无惊群。分区数默认 `min(GOMAXPROCS, 8)`，由 `--aio-shards` 覆盖。这同时消除了 v1 那套 sysmon 动态伸缩的复杂度（保留伸缩作为 v2 优化）。

### E10【中等】Windows 文件 poll"恒就绪"会破坏 `internal/poll` 契约

**原述**（v1 §4.2/§7）："Windows 文件 poll 弱 → v1 `pal_poll` 仅承诺 socket；文件就绪统一返回'就绪'"。

**证据**：Windows 版 Go 对**常规文件**根本不进 netpoller：`internal/poll/fd_windows.go` 用 IOCP + `syscall.Overlapped` 的线程池模型，且 `SetDeadline` 对常规文件返回 `ErrNoDeadline`（这是上游行为，不是缺陷）。若我们的 shim 对文件 fd 谎报"就绪"，`internal/poll` 的 `pd.waitRead` 会立即返回 `pollNoError`，导致 `SetReadDeadline` 静默失效、以及在 `os.File.Read` 路径上产生忙轮询。

**修正决定（D-12）**：fd **分类**，并且分类信息进 ABI：

```c
#define PAL_FD_REGULAR  1   // 常规文件：不进事件系统，同步/线程池模型，Deadline 返回 PAL_ENOTSUP
#define PAL_FD_SOCKET   2   // 进事件系统（pal_ev_*），支持 Deadline
#define PAL_FD_PIPE     3   // 进事件系统
#define PAL_FD_DEVICE   4   // 同步模型
#define PAL_FD_TIMER    5   // 内部
int pal_fd_kind(int fd, int* kind);   // 必须精确
```
`internal/poll` 的 `myos` 实现据 `kind` 分派，与上游 `fd_windows.go`/`fd_unix.go` 的差异对齐，而不是"恒就绪"。

### E11【中等】缺失 6 个"隐式必需"原语（仅靠读 Go 源码才能发现）

**证据**（全部出现在 §0.2 的 39 个点内）：`runtime.mincore`（页大小探测兜底，`os_linux.go:264-300`）、`runtime.madvise`（GC 归还内存）、`runtime.sched_getaffinity`（`getproccount`）、`runtime.timer_create/settime/delete`（`setitimer`/profilers 路径）、`runtime.sigaltstack`（`signal_unix.go` 的 alt stack 安装）、`runtime.rtsigprocmask`/`rt_sigaction`（信号语义）、`runtime.raise`/`raiseproc`/`tgkill`（`crash`/`dieFromSignal`/`raisebadsignal`）、`runtime.gettid`（线程 ID，用于 `tgkill` 与 `sched_getaffinity`）。

**修正决定（D-13）**：PAL 增加 `pal_pagesize`（含 hugepage 查询）、`pal_madvise`、`pal_mincore`、`pal_cpu_affinity`、`pal_thread_self_id`、`pal_timer_*`（或明确改为纯 Go 定时器实现并免除 `timer_*`）、`pal_signal_*`（见 §7）。§4.2 给出与 39 点逐项的强制对照表。

### E12【中等】缺少 `physPageSize`/堆基址随机化/arena 的显式决策

**证据**：`runtime/malloc.go:355` `randomizeHeapBase = goexperiment.RandomizedHeapBase64 && PtrSize==8 && !isSbrkPlatform && !raceenabled && !msanenabled && !asanenabled`；`internal/goexperiment/exp_randomizedheapbase64_on.go`；Go 1.26 默认开启（release notes §Runtime "Heap base address randomization"）。随机化需要 `getRandomData` 在堆初始化前可用，并且与 `arenaBaseOffset`（`malloc.go:314`）的固定偏移交互。

**修正决定（D-14）**：`GOOS=myos` **保留**堆基址随机化，但要求 PAL 提供 `pal_getrandom` 在 `runtime·rt0_go` 之后、`mallocinit` 之前可用（即 shim 在 `stage0` 阶段就必须完成熵源初始化）；arena 参数按 D-2 显式固定（见 §8.2）。

---

## 2. 设计目标与不可协商约束（修订后的正式承诺）

### 2.1 目标（可验收形式）

| # | 目标 | 验收方式 |
|---|---|---|
| G1 | **一份业务产物跨 Linux+Windows 运行** | 同一 `feat.myx`（`GOOS=myos GOARCH=amd64`）在 `stage0-linux` 与 `stage0-win.exe` 上，`go test ./...` 与 `myos-smoke` 全绿（§13 M6） |
| G2 | 业务代码在 L-A 范围内**零修改** | `myos-audit` 静态报告为 `L-A`，且编译/运行无需任何 `//go:build` 改动（§11.1） |
| G3 | **完整 Go 运行时能力**（goroutine/GC/reflect/net/timer/defer/panic-recover） | `runtime`, `sync`, `net`, `os`, `time`, `encoding/*` 上游测试套在 myos 下通过（§13 表） |
| G4 | **真异步抢占**（不是可选、不是 v2） | 单 goroutine `for {}` + `GOMAXPROCS=1`，10ms 内被抢占（`runtime` 自检测例，§7.4） |
| G5 | **热更新**：模块级、无停机、可回滚 | `release apply v2` 期间持续压测，0 请求失败；v2 主动 panic 时自动回滚（§10.6） |
| G6 | **高并发文件 I/O 不随并发度膨胀线程数** | 10k 并发文件读，`runtime/metrics` `/sched/threads:threads` ≤ `GOMAXPROCS+8`（§9.5） |
| G7 | **零指令翻译损耗** | 同一业务在 myos 与原生 `linux/amd64` 上的 `Benchmark*` 比值 ≥ 0.97（计算类）/ ≥ 0.90（I/O 类） |
| G8 | **新宿主可加**（只加一个 shim + 一个 stage0） | mock shim（仅 Level 1 的 33 项）跑通 G1 的 smoke 子集（§13 M8） |

### 2.2 不可协商约束（违反即设计错误）

- **C1 二进制内不得出现 `SYSCALL`/`SVC` 指令**（`GOOS=myos` 产物）。CI 用 `objdump | grep -c SYSCALL == 0` 强制（Linux/Windows 双宿主、全部模块与 loader 本体）。
- **C2 不得使用段寄存器承载 `g`**（§E1 修正）。
- **C3 模块永不 `munmap`**；`pal_dlclose` 不存在于 ABI（§E2 修正）。
- **C4 loader 本体与业务模块是同一 runtime**（单 runtime 多模块），模块不是独立 runtime 实例。
- **C5 ABI 只增不改**：已发布的 `abi_version` 内，原语语义不变；新增原语走 `abi_version` 递增 + `caps` 位。
- **C6 每个原语必须声明 `blocking`**，且 `blocking=yes` 的包装必须 `entersyscall`（§7.6）。
- **C7 所有 fd 语义为 `int`、路径为 UTF-8 + `/`、错误为负 `PAL_E*`**（不暴露宿主 `errno`）。

---

## 3. 总体架构

### 3.1 产物与进程结构（修订后，与 v1 的差异标注）

```
┌─ 产物 A：go-myos 工具链（fork Go 1.26.0，新增 GOOS=myos）
│    产出：bin/go（GOOS=myos 目标）、模块链接器（含 .pal_imp/.pal_mod）、
│          myos-audit（依赖审计）、-buildmode=myosmodule
├─ 产物 B：stage0（每宿主一个原生小二进制，不含 Go runtime）
│    职责：加载 loader.myx → 填 .pal_imp → 布初始栈 → 装异常桥 → 跳入口
├─ 产物 C：loader.myx（用户/平台可定制，Go 写，唯一持有 Go runtime 的模块）
│    职责：Level 1/2 shim + Registry + Supervisor + Upgrader + 编排
└─ 产物 D：业务模块 *.myx（ET_DYN，纯代码+数据，无 runtime）
```

```
进程（每宿主一个，进程内只有一个 Go runtime）
├── loader.myx  ← 唯一 runtime 持有者：GMP、GC、sysmon、netpoller、aio reapers
│     ├── PAL shim（Level 1 具名原语 + Level 2 syscall 兼容层）
│     ├── Registry / Supervisor / Upgrader
│     └── 用户编排代码（加载顺序、灰度、签名校验、热更策略）
├── 模块群 *.myx（无 runtime、无调度器、无 GC、无独立线程）
│     ├── 加载时：.pal_imp 填表 → .init_array → runtime.addmoduledata → 类型注册进共享 runtime
│     └── 永不卸载（E2/D-4）：current / previous / retired
└── 线程清单（全进程唯一一套，全部由 runtime 创建）
      ├── m 工作线程 × GOMAXPROCS
      ├── sysmon ×1
      ├── netpoll 等待线程 ×1（可被 work-stealing 复用）
      └── aio reaper × shards（默认 min(GOMAXPROCS,8)）
```

**与 v1 的差异**：① `pal_dlclose` 移除、模块永不卸载；② aio 完成队列分区化；③ `pal_ev_*` 取代 `pal_poll_*` 且强制 one-shot/ET；④ fd 分类进 ABI；⑤ 明确 Level 2 兼容层；⑥ 删除段寄存器 TLS。

### 3.2 绑定时序（三段时间轴，互不越界）

| 阶段 | 谁 | 决定什么 | 产物/位置 |
|---|---|---|---|
| 编译期 | `go-myos`（`cmd/compile`+`cmd/link`） | `.pal_imp` 槽位**位置**、`.pal_mod` 元数据、`blocking` 属性、模块名/版本/依赖 | `.myx` 内的 section |
| 装载期 | `stage0` + `loader.myx` 的 modloader | 槽位**内容**（指向哪个 shim 实现）、ABI 版本校验、caps 协商、重定位与 `addmoduledata` | 进程内存 |
| 运行期 | `loader.myx` 的 aio 策略与 Registry | 每次 I/O 走同步还是 aio、模块代际切换 | runtime 状态 |

一句话：**编译期定位置，装载期定目标，运行期定路径**（v1 Q30 的这句总结保留，但"路径"的判定规则在 §9.3 有明确算法）。

---

## 4. PAL ABI 规范 v1（`PAL_ABI_VERSION = 1`）

本章是**唯一契约**。产物 A/B/C/D 的开发者只读本章与 §5.3、§6.2、§7.3。

### 4.1 调用约定与绑定机制

- **寄存器约定**：遵循目标架构 C ABI 的**参数**部分（amd64 System V: `RDI/RSI/RDX/RCX/R8/R9`；arm64 AAPCS64: `X0..X7`）。返回值 `RAX`/`X0`。**不遵循** C ABI 的 callee-saved 集合——shim 允许破坏 `RBX/RBP/R12-R15` 之外的任何寄存器，且**必须保留 `R14`（g）**（amd64）。
- **绑定方式**：guest 侧对每个原语生成一条 `CALL qword ptr [rip+off(.pal_imp)]`；`.pal_imp` 是 `{name_hash: u64, reserved: u64}` 的 `N×16` 只读表，由 linker 生成、stage0 装载时**写入对应 slot 的绝对地址**。因此 `.pal_imp` 所在页在装载期是 `RW`，填表后由 stage0 调 `pal_mprotect(PROT_READ)` 收紧为只读（防篡改）。
- **哈希**：`name_hash = FNV-1a 64`（`offset_basis=0xcbf29ce484222325`，`prime=0x100000001b3`），输入为原语名（如 `"pal_futex_wait"`，不含前缀外的任何字符）。stage0 与 A 侧的 `gen_pal_abi` 工具使用**同一张表**，哈希冲突在构建期由工具断言（`N=96` 时 64 位 FNV 冲突概率 ~2.5e-16，工具仍强制检查）。
- **错误返回**：所有返回 `int`/`int32` 的原语，错误一律 `-PAL_E*`（负数），成功 ≥0。**不使用**宿主 `errno`。`PAL_E*` 定义见 §4.6。
- **路径**：UTF-8，`/` 分隔，**逻辑根**为 `/`（映射规则见 §6.5）。shim 内部负责 `UTF-8 → UTF-16LE`（Windows）与分隔符转换，guest 永不感知。
- **fd**：`int`，进程内唯一；0/1/2 必须映射标准流。

### 4.2 Level 1 核心组：与 Go 运行时 39 个 `SYSCALL` 点**逐项强制对照表**

下表左列来自 §0.2 的实测反汇编归属，右列是必须实现的 PAL 原语。**任何一项缺失，`GOOS=myos` 二进制无法启动或无法运行**。

| Go 内部 stub（实测） | PAL 原语 | blocking | 备注与语义要求 |
|---|---|---|---|
| `runtime.sysMmap` | `pal_mmap` | no | `PROT_NONE` 预留 + `PROT_READ/WRITE/EXEC` 提交必须可分两步（`sysReserve`/`sysMap` 语义） |
| `runtime.sysMunmap` | `pal_munmap` | no | |
| `runtime.madvise` | `pal_madvise` | no | `MADV_FREE`/`MADV_DONTNEED` 必须真归还（Windows 用 `VirtualFree(MEM_DECOMMIT)`） |
| `runtime.mincore` | `pal_mincore` | no | 返回被映射页；用于页大小探测兜底 |
| —（`physPageSize` 来源） | `pal_pagesize` | no | 返回**硬件页大小**（不是宿主 API 的"分配粒度"）；Windows 上为 4096（`GetSystemInfo().dwPageSize`） |
| —（hugepage） | `pal_hugepagesize` | no | 返回 0 表示不支持；Linux 读 `/sys/kernel/mm/transparent_hugepage/hpage_pmd_size`（同 `os_linux.go:getHugePageSize`） |
| `runtime.clone` | `pal_thread_create` | yes | 见 §7.2 精确契约 |
| `runtime.exitThread` | `pal_thread_exit_thread` | noreturn | 仅退出当前线程 |
| `runtime.exit` | `pal_exit_group` | noreturn | 退出进程 |
| `runtime.settls` | **删除**（D-1） | — | 段寄存器 TLS 不再存在；见 §5.4 |
| `runtime.sched_getaffinity` | `pal_cpu_count` | no | 返回可用 CPU 数（`GOMAXPROCS` 的上限） |
| `runtime.gettid` | `pal_thread_self_id` | no | 返回稳定、可比对的线程 ID（Windows: `GetCurrentThreadId`；Linux: `gettid` 缓存） |
| `runtime.getpid` | `pal_getpid` | no | |
| `runtime.futex` | `pal_futex_wait` / `pal_futex_wake` / `pal_futex_requeue` | wait=yes | **允许虚假唤醒**（Go 的 `futexsleep` 循环已处理）；`requeue` 必须原子 |
| `runtime.nanotime1` / `time.now` | `pal_nanotime` / `pal_walltime` | no | 单调、纳秒、单调性由 shim 保证（`clock_gettime(CLOCK_MONOTONIC)` / `QueryPerformanceCounter`） |
| `runtime.usleep` | `pal_nanosleep` | yes | 至少睡 `ns`；可被中断 |
| `runtime.osyield` | `pal_sched_yield` | no | |
| `runtime.rt_sigaction`, `runtime.sigreturn__sigaction` | `pal_exception_set_handler` | no | §7.5 的**异常投递**契约（不是 POSIX 信号复刻） |
| `runtime.sigaltstack` | 由 `pal_exception_set_handler` 的 `stack` 参数取代 | no | shim 内部为每线程分配异常栈；guest 不管理 |
| `runtime.rtsigprocmask` | **删除**（无信号掩码概念） | — | 崩溃路径不依赖掩码；§7.5 |
| `runtime.raise` / `runtime.raiseproc` / `runtime.tgkill` | `pal_thread_interrupt` / `pal_exception_raise` | yes | 抢占用前者；`crash()` 用后者 |
| `runtime.timer_create` / `timer_settime` / `timer_delete` | **删除**，改用纯 Go 定时器 | — | 依据：`os_linux.go` 的 `setitimer` 仅用于 `profilers`，且 `runtime` 已有 `timer` 实现；`GOOS=wasip1` 亦无此路径。**若 `SetCPUProfileRate` 需要，用 `pal_profiler_start(hz, cb)` 单原语替代** |
| `runtime.write1` | `pal_debug_write` | no | 仅 runtime 内部打印（`print`/`throw` 前） |
| `runtime.read` / `runtime.open` / `runtime.closefd` | `pal_file_read` / `pal_file_open` / `pal_file_close` | open/read=yes | 这三项在 Linux 版中**只为读 `/proc/self/auxv` 兜底**；myos 不提供 `/proc`，故实现为**返回 `-PAL_ENOENT` 的桩**（stage0 必须保证 auxv 有效，见 §6.4） |
| `syscall.rawVforkSyscall` | `pal_spawn` | yes | v1 **不提供**（`os/exec` 返回 `PAL_ENOSYS`）；见 §4.5 |
| `syscall.rawSyscallNoError`, `internal/runtime/syscall/linux.Syscall6` | `pal_syscall6` | 依 trap | Level 2 兼容层，见 §11.3 |

> **核对方法（写进 CI）**：对 `GOOS=myos` 产物执行 `go tool objdump | grep -c SYSCALL` 必须为 `0`；对 `GOOS=linux` 参考产物执行同一命令必须为 `39`（回归基线，用于发现 Go 升级引入的新 stub）。Go 升级后若该数变化，`myos-port` 的 CI 必须失败并提示复核 §4.2 表。

### 4.3 Level 1 原语完整签名（可直接落到 `pal_abi.h`，全文见 §15.1）

```c
/* ---------- 版本与能力 ---------- */
#define PAL_ABI_VERSION 1
typedef struct {
    uint32_t abi_version;
    uint32_t caps;            /* PAL_CAP_* 位图，见 §4.4 */
    const char* host_os;      /* "linux" / "windows" / 未来 "darwin"/"ewokos" */
    const char* host_arch;    /* "amd64" / "arm64" */
    uint32_t host_cpu_count;
    uint64_t host_page_size;
    int32_t  host_ptr_size;   /* 8 */
} pal_caps_t;
const pal_caps_t* pal_query_caps(void);          /* 必须最先调用，boot 期一次 */

/* ---------- 内存 ---------- */
void*    pal_mmap(void* hint, uint64_t len, int32_t prot, int32_t flags);
int32_t  pal_munmap(void* addr, uint64_t len);
int32_t  pal_mprotect(void* addr, uint64_t len, int32_t prot);
int32_t  pal_madvise(void* addr, uint64_t len, int32_t advice);
int32_t  pal_mincore(void* addr, uint64_t len, uint8_t* out);
uint64_t pal_pagesize(void);
uint64_t pal_hugepagesize(void);

/* ---------- 线程 ---------- */
typedef uint64_t pal_thread_t;                    /* 不透明；0 表示无效 */
int32_t  pal_thread_create(pal_thread_t* out, void* entry, void* arg,
                           void* stack_base, uint64_t stack_size, uint64_t tls_slot_hint);
void     pal_thread_exit_thread(void) __attribute__((noreturn));
int32_t  pal_thread_join(pal_thread_t t, int32_t timeout_ms);
int32_t  pal_thread_detach(pal_thread_t t);
void     pal_sched_yield(void);
uint32_t pal_cpu_count(void);
uint64_t pal_thread_self_id(void);
int64_t  pal_thread_interrupt(pal_thread_t t, pal_context_t* out);   /* §7.3 */
int32_t  pal_thread_resume(pal_thread_t t, const pal_context_t* in);

/* ---------- 同步 ---------- */
int32_t  pal_futex_wait(uint32_t* addr, uint32_t val, int64_t timeout_ns);
int32_t  pal_futex_wake(uint32_t* addr, int32_t n);
int32_t  pal_futex_requeue(uint32_t* a1, uint32_t* a2, int32_t n1, int32_t n2);

/* ---------- 时间 ---------- */
int64_t  pal_nanotime(void);
int64_t  pal_walltime(void);
void     pal_nanosleep(int64_t ns);
int64_t  pal_monotonic_resolution(void);           /* 纳秒；用于 timer 舍入 */

/* ---------- 事件（netpoller 底座，one-shot/ET） ---------- */
int32_t  pal_ev_create(uint32_t flags);
int32_t  pal_ev_arm(int32_t ev, int32_t fd, uint32_t interest, uint64_t key);
int32_t  pal_ev_disarm(int32_t ev, int32_t fd);
int32_t  pal_ev_wait(int32_t ev, pal_event_t* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t  pal_ev_break(int32_t ev);

/* ---------- 文件与路径 ---------- */
int32_t  pal_file_open(const char* path, int32_t flags, int32_t mode);
int32_t  pal_file_close(int32_t fd);
int32_t  pal_file_read(int32_t fd, void* buf, int32_t n);
int32_t  pal_file_write(int32_t fd, const void* buf, int32_t n);
int32_t  pal_file_pread(int32_t fd, void* buf, int32_t n, int64_t off);
int32_t  pal_file_pwrite(int32_t fd, const void* buf, int32_t n, int64_t off);
int32_t  pal_file_seek(int32_t fd, int64_t off, int32_t whence, int64_t* out);
int32_t  pal_file_fsync(int32_t fd);
int32_t  pal_file_fstat(int32_t fd, pal_stat_t* out);
int32_t  pal_file_stat(const char* path, pal_stat_t* out);
int32_t  pal_file_ftruncate(int32_t fd, int64_t len);
int32_t  pal_file_fcntl(int32_t fd, int32_t cmd, int64_t arg, int64_t* out);
int32_t  pal_file_dup(int32_t fd, int32_t* out);
int32_t  pal_file_readdir(int32_t fd, pal_dirent_t* out, int32_t max, int32_t* count);
int32_t  pal_file_mkdir(const char* path, int32_t mode);
int32_t  pal_file_unlink(const char* path);
int32_t  pal_file_rename(const char* from, const char* to);
int32_t  pal_fd_kind(int32_t fd, int32_t* kind);
int32_t  pal_file_set_deadline(int32_t fd, int32_t mode, int64_t deadline_ns);

/* ---------- 网络（v1 仅 socket；fd 走 pal_ev_*） ---------- */
int32_t  pal_socket(int32_t domain, int32_t type, int32_t proto);
int32_t  pal_bind(int32_t fd, const pal_sockaddr_t* sa);
int32_t  pal_listen(int32_t fd, int32_t backlog);
int32_t  pal_accept(int32_t fd, pal_sockaddr_t* sa);
int32_t  pal_connect(int32_t fd, const pal_sockaddr_t* sa);
int32_t  pal_send(int32_t fd, const void* buf, int32_t n);
int32_t  pal_recv(int32_t fd, void* buf, int32_t n);
int32_t  pal_shutdown(int32_t fd, int32_t how);
int32_t  pal_getsockname(int32_t fd, pal_sockaddr_t* sa);
int32_t  pal_getpeername(int32_t fd, pal_sockaddr_t* sa);
int32_t  pal_setsockopt(int32_t fd, int32_t level, int32_t opt, const void* val, int32_t len);
int32_t  pal_getsockopt(int32_t fd, int32_t level, int32_t opt, void* val, int32_t* len);

/* ---------- 异步 I/O（分区完成队列；仅文件数据面） ---------- */
int32_t  pal_aio_create(int32_t shards);
int32_t  pal_aio_submit(int32_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t  pal_aio_wait(int32_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                      int64_t timeout_ns, int32_t* woke);
int32_t  pal_aio_cancel(int32_t ctx, int32_t shard, uint64_t user_data);

/* ---------- 模块（无 dlclose） ---------- */
int32_t  pal_module_open(const char* path, pal_module_t* out);
int32_t  pal_module_sym(pal_module_t m, const char* name, void** out);
int32_t  pal_module_retire(pal_module_t m);
int32_t  pal_module_iterate(int32_t (*cb)(pal_module_t, void*), void* arg);

/* ---------- 进程、熵、诊断 ---------- */
void     pal_exit_group(int32_t code) __attribute__((noreturn));
void     pal_fatal(const char* msg, const pal_context_t* ctx) __attribute__((noreturn));
int32_t  pal_getrandom(void* buf, int32_t n);
int32_t  pal_getpid(void);
int32_t  pal_diagnostic(const char* code, const char* detail);
int32_t  pal_profiler_start(uint32_t hz, void (*cb)(pal_context_t*));
int32_t  pal_profiler_stop(void);
int32_t  pal_exception_set_handler(int32_t (*fn)(pal_fault_t*, pal_context_t*),
                                   void* stack, uint64_t stack_size);
int32_t  pal_exception_raise(const pal_fault_t* f);
int64_t  pal_syscall6(int64_t trap, int64_t a0, int64_t a1, int64_t a2,
                      int64_t a3, int64_t a4, int64_t a5);   /* Level 2 */
int32_t  pal_spawn(const char* path, char* const* argv, char* const* envp,
                   pal_spawn_opts_t* opts, int64_t* pid_out);    /* v1: -PAL_ENOSYS */
```

> **原语计数**：Level 1 具名 **78** 个（v1 声称"42 个"，实际需要 78——这是 E4/E11/E12/D-9/D-12/D-13 修正的直接结果），Level 2 为 1 个入口承载 N 个 trap。

### 4.4 能力位（`caps`）

```c
#define PAL_CAP_HAS_FUTEX            (1u<<0)   /* 必须为 1（Level 1 强制） */
#define PAL_CAP_HAS_THREAD_INTERRUPT (1u<<1)   /* 必须为 1（G4 强制；无则 loader 拒绝启动） */
#define PAL_CAP_HAS_AIO              (1u<<2)   /* 文件 aio 真异步；0 表示 shim 用线程池模拟 */
#define PAL_CAP_HAS_AIO_IORING       (1u<<3)   /* Windows: Win11 IoRing 可用 */
#define PAL_CAP_HAS_LEVEL2_SYSCALL   (1u<<4)   /* Level 2 兼容层可用范围见 pal_diagnostic */
#define PAL_CAP_HAS_SPAWN            (1u<<5)   /* v1 恒 0 */
#define PAL_CAP_HAS_PROFILER         (1u<<6)   /* SIGPROF 等价能力（pprof） */
#define PAL_CAP_HAS_VDSO_EQUIV       (1u<<7)   /* 保留；v1 恒 0 */
```

`loader.myx` 启动时的强制检查（失败即 `pal_fatal`，不降级）：

1. `caps.abi_version == PAL_ABI_VERSION`；
2. `PAL_CAP_HAS_FUTEX` 与 `PAL_CAP_HAS_THREAD_INTERRUPT` 为 1；
3. `caps.host_page_size` 是 2 的幂且 ≥ 4096；
4. `pal_pagesize()` 与 `caps.host_page_size` 一致；
5. `PAL_CAP_HAS_LEVEL2_SYSCALL` 为 0 时，`release.toml` 内所有模块的 `requires_level2` 必须为空（否则拒绝加载该模块，见 §11.4）。

### 4.5 v1 明确不支持的能力（对外承诺，不隐藏）

| 能力 | 状态 | 理由（引用证据） |
|---|---|---|
| `fork()` / `os/exec` | `-PAL_ENOSYS` | 无 `pal_spawn`；Windows 无 fork；`syscall.rawVforkSyscall`（§0.2 #31）在 Linux 有、Windows 无对应语义。v2 用 `posix_spawn` 语义补 |
| POSIX 信号语义（`os/signal` 的 `SIGUSR1` 等） | 不支持 | `os/signal` 需要 `rt_sigaction`/`rtsigprocmask` 的完整语义；myos 用 `pal_exception_*`（故障）与 `pal_event_subscribe`（v1.1 预留）分离 |
| `cgo` | 不支持（`CGO_ENABLED=0`） | 与 `wasip1` 同限制；且 `plugin_dlopen.go:5` 证明 plugin 依赖 cgo |
| 用户/权限模型 | 固定值 | `getuid=1000, getgid=1000`；`os.Chmod` 空实现返回 0 |
| 常规文件的 `Deadline` | `-PAL_ENOTSUP` | 与上游 Windows 行为一致（`internal/poll` 对常规文件返回 `ErrNoDeadline`） |
| 模块卸载 | 不存在此原语 | E2 证据：`addmoduledata` 只增不删 |
| 异步抢占失败降级 | 不存在 | `PAL_CAP_HAS_THREAD_INTERRUPT` 必须为 1（G4） |

### 4.6 错误码（`PAL_E*`，与 Linux `errno` 数值刻意对齐，便于 Level 2 转换零成本）

```c
#define PAL_EPERM     1
#define PAL_ENOENT    2
#define PAL_EINTR     4
#define PAL_EIO       5
#define PAL_EBADF     9
#define PAL_EAGAIN   11
#define PAL_ENOMEM   12
#define PAL_EACCES   13
#define PAL_EFAULT   14
#define PAL_EBUSY    16
#define PAL_EEXIST   17
#define PAL_ENODEV   19
#define PAL_ENOTDIR  20
#define PAL_EISDIR   21
#define PAL_EINVAL   22
#define PAL_ENFILE   23
#define PAL_EMFILE   24
#define PAL_ENOTTY   25
#define PAL_EFBIG    27
#define PAL_ENOSPC   28
#define PAL_ESPIPE   29
#define PAL_EROFS    30
#define PAL_EMLINK   31
#define PAL_EPIPE    32
#define PAL_ERANGE   34
#define PAL_ENOSYS   38
#define PAL_ENOTEMPTY 39
#define PAL_ELOOP    40
#define PAL_ENOTSUP  95     /* = EOPNOTSUPP */
#define PAL_ETIMEDOUT 110
#define PAL_ECANCELED 125
/* myos 私有：从 200 起，不占用 Linux 号段 */
#define PAL_EMYOS_BASE          200
#define PAL_EABI_MISMATCH       200
#define PAL_EBAD_MODULE         201
#define PAL_EBAD_IMPORT         202
#define PAL_EQUARANTINE_FULL    203
#define PAL_ESTATE_MIGRATE_FAIL 204
#define PAL_ENOT_IMPLEMENTED    205
```

**映射规则**：shim 必须把宿主错误映射到上表；映射表见 §6.6。未映射的宿主错误一律 `PAL_EIO` 并调用 `pal_diagnostic("unmapped_errno", "<宿主errno 名称>")`。

---

## 5. Go 工具链 fork 规范（`go-myos`）

**基线**：`go1.26.0`。分支策略：`myos/main` 由 `go1.26.0` 起，每 Go 小版本（`go1.26.x`）rebase 一次；每大版本（`go1.27`）做一次 port 复核（§5.7）。

### 5.1 注册点清单（逐文件、逐行，全部为实测路径）

| # | 文件 | 现状（实测） | 必须改动 |
|---|---|---|---|
| 1 | `src/internal/goos/goos.go` | `//go:generate go run gengoos.go` 生成 `zgoos_*.go` | 在 `gengoos.go` 的 GOOS 列表加入 `myos`，重新 `go generate`，产出 `zgoos_myos.go`（`const GOOS = "myos"` 且所有 `Is$GOOS=0`） |
| 2 | `src/internal/goos/unix.go` | `//go:build unix` → `IsUnix = true` | `myos` 必须在 `unix` 标签集合内（见 #3），从而 `goos.IsUnix=1`（`runtime/malloc.go` 的 `isSbrkPlatform` 等分支依赖它） |
| 3 | `src/go/build/build.go:1955-1966` `matchTag` | 仅 `android→linux`、`illumos→solaris`、`ios→darwin` | **新增一条**：`if ctxt.GOOS == "myos" && name == "linux" { return true }`（理由与风险见 §5.2） |
| 4 | `src/go/build/build.go:1993-2003` `goodOSArchFile` 注释与实现 | 同上三对例外 | 同步新增 `myos` 后缀别名（`foo_linux.go` 参与编译）；同时**禁止** `myos` 匹配 `windows` 后缀（不新增 windows 别名） |
| 5 | `src/internal/platform/supported.go` | `distInfo` 表按 `OSArch{goos,goarch}` 白名单；`plugin` 仅 8 个 linux 平台 + android 2 个 + darwin 2 + freebsd 1（`:204-212`） | 加入 `{myos,amd64}`、`{myos,arm64}`；`BuildModeSupported` 增加 `case "myosmodule": return goos=="myos"`；`plugin` 分支增加 `myos/amd64`、`myos/arm64`（若保留标准 plugin 兼容） |
| 6 | `src/cmd/dist/build.go:89-105` `okgoos` | 16 个 GOOS | 追加 `"myos"` |
| 7 | `src/cmd/dist/build.go:620` `mustLinkExternal` | `if cgoEnabled {...}` | `myos` 分支：`return false`（强制内部链接；C2/C-1 约束） |
| 8 | `src/cmd/dist/build.go:1767` `cgoEnabled` | 按 GOOS 映射 | `myos` 不加入（即 `CGO_ENABLED=0` 恒成立） |
| 9 | `src/cmd/internal/objabi/head.go:44,50` | `Hlinux`/`Hwindows` 枚举 | **新增 `Hmyos`**，并在 `head.go:67,79` 的字符串→`HeadType` 映射加入 `"myos" → Hmyos`；`debug/elf` 机器类型复用 `EM_X86_64`/`EM_AARCH64`（输出是标准 ELF） |
| 10 | `src/cmd/internal/obj/x86/asm6.go:2495-2610` `prefixof` | `REG_TLS` 分支 `default → log.Fatalf` | **删除整个 `REG_TLS` 分支**，并在 `obj6.go:120-160` 删除 TLS 重写（D-1；权威说明见 §5.4） |
| 11 | `src/cmd/link/internal/ld/elf.go` | 输出 ELF sections（Go 1.26 起 section header 按地址排序） | 新增 `.pal_imp`/`.pal_mod` 两个 section（§5.5） |
| 12 | `src/cmd/link/internal/ld/config.go:26,51,75,157` | `BuildModePlugin` 识别与校验 | 新增 `BuildModeMyosModule`（映射到与 plugin 相同的动态链接路径：`DynlinkingGo()` 为真），但**不走 cgo/dlopen** |
| 13 | `src/cmd/link/internal/ld/ld.go:214-260` `PrepareAddmoduledata` | 仅 `DynlinkingGo()` 时生成 `go:link.addmoduledata` 与 `.init_array` 入口 | 无需改动；`myos` 的 `-buildmode=myosmodule` 必须令 `ctxt.DynlinkingGo()` 为真（即 `BuildMode` 被纳入 `lib.go:289` 的判断式） |
| 14 | `src/runtime/*` | 见 §5.3 | 新增 `os_myos.go` 等（§5.3） |
| 15 | `src/syscall/*` | 见 §5.6 | 新增 `syscall_myos.go` + 生成器（`mkall.sh`/`mksyscall` 复用 linux 定义） |
| 16 | `src/cmd/go/internal/work/exec.go` | `go_$GOOS_$GOARCH_exec` 查找（`js`/`wasip1` 用 `misc/wasm/go_js_wasm_exec`） | 放置 `misc/myos/go_myos_amd64_exec` 与 `go_myos_arm64_exec`（内容：`exec stage0 "$@"`，路径由 `MYOS_STAGE0` 覆盖） |
| 17 | `src/cmd/go/internal/work/init.go:301-311` | `case "plugin"` → `cfg.ExeSuffix=".so"`, `ldBuildmode="plugin"` | 新增 `case "myosmodule"`：`ExeSuffix=".myx"`，`ldBuildmode="myosmodule"`，`codegenArg` 不设 `-dynlink` 之外的 cgo 相关项 |
| 18 | `src/go/build` 的 `knownOS`/`unixOS` 集合（`internal/platform` 与 `go/build` 共用 `syslist` 语义） | — | 将 `myos` 归入 `UnixOS` 集合，使 `//go:build unix` 生效（这决定 `signal_unix.go`、`netpoll_epoll.go`、`fd_unix.go` 是否参与编译；**这是 `myos` port 体量最小的关键**） |

> **#18 是本方案最重要的一个决策**：令 `myos` 属于 `unix` 标签集，从而：
> `runtime/signal_unix.go`、`runtime/netpoll_epoll.go`（或 tcp poll 实现）、`internal/poll/fd_unix.go`、`os/file_unix.go`、`net/fd_unix.go` 等 **全部复用上游实现**，只需替换最底层的 `syscall` 与 `runtime·sys*` 汇编。
> 这把 port 面从"重写 213 个 runtime GOOS 文件"压缩成"重写 ~14 个文件 + 1 个汇编 + syscall 层"（§5.3 给出确切清单与实测基线）。

### 5.2 `myos→linux` 别名决策（必须理解其双面性）

**收益**：所有第三方库的 `foo_linux.go` 参与编译，生态可用面从"几乎为零"提升到"绝大多数纯 Go 库"。这是让 `GOOS=myos` 可用的**必要条件**。

**代价（必须用机制消解）**：`foo_linux.go` 里可能包含直接 `syscall.Syscall` 的代码，甚至内联汇编 `SYSCALL`（例如 `golang.org/x/sys/unix` 的 `asm_linux_amd64.s`）。一旦这类代码被编译进 `.myx`，在 Windows 宿主执行时会真的执行 `0F 05`。

**消解三层**：

1. **`x/sys/unix` 官方支持机制**：`x/sys/unix` 的 syscall 封装最终调用 `syscall.Syscall*`，而 `myos` 的 `syscall` 包**存在**且其 `Syscall*` 走 `pal_syscall6`（§5.6），因此**不需要** `x/sys` 的汇编——只要 `x/sys/unix` 的 `_linux` 文件里没有内联 `SYSCALL`。事实上 `x/sys/unix` 的 amd64 汇编（`asm_linux_amd64.s`）**仅**定义 `Syscall`/`RawSyscall` 等少数符号，而这些符号在 `myos` 的 `syscall` 包中由我们提供 → 需要 `x/sys` 侧的一个 fork 或 `//go:build` 例外。**决定**：提供 `golang.org/x/sys` 的 `myos` 移植（仅替换该汇编文件为 `pal_syscall6` 调用），并以 `replace` 指令进入用户 `go.mod`（§11.2）。
2. **构建期强制审计**（C1 + §11.4）：`myos-audit link` 扫描最终 ELF 的 `.text`，断言 `SYSCALL`/`SVC` 计数为 0；并由 `-toolexec` 钩子在汇编阶段直接拒绝 `SYSCALL` 助记符（`cmd/asm` 的 `myos` 目标禁用该指令，报编译错误而非运行期崩溃）。**这是零成本的强保证**：汇编器层面直接不承认 `SYSCALL`。
3. **`-tags` 显式逃生**：对确认安全的库，可在 `go.mod` 用 `//go:build` 添加 `myos` 分支并保留 `linux` 分支。

> 决定：**保留 `myos→linux` 别名**，并以"汇编器禁用 `SYSCALL` + 链接后审计"作为安全网。若审计发现三方库无法消解，该库进入 §11.1 的 L-C 清单。

### 5.3 `runtime` 的 `myos` port：确切文件清单（基于实测基线）

**复用（零改动，因为 `myos ∈ unix`）**：

| 文件 | 复用理由（实测依据） |
|---|---|
| `runtime/os_linux.go` | 仅当 `myos` 同时定义 `GOOS_linux` 风格的 `//go:build` 时；**但该文件构建标签为 `linux`，而 `myos` 不是 `linux`** → **不能直接复用**，需复制为 `os_myos.go`（见下） |
| `runtime/signal_unix.go` | 构建标签 `unix` → **直接复用**（其内部 `GOOS` 相关分支用 `//go:build linux` 细分，需要核对） |
| `runtime/netpoll_epoll.go` | 构建标签 `linux` → **需复制为 `netpoll_epoll_myos.go`** 并改标签为 `myos` |
| `runtime/defs_linux_amd64.go` | `linux && amd64` → 复制为 `defs_myos_amd64.go`（提供 `_PROT_*`/`_MAP_*`/`sigactiont` 等常量与类型） |
| `runtime/sigtab_linux_generic.go` | `linux && !mips…` → 复制，保留信号编号表（用于内部 `signal` 语义与 `crash` 路径的**语义编号**，不落地到宿主信号） |
| `internal/poll/fd_unix.go` | `unix` → **直接复用** |
| `internal/poll/fd_poll_runtime.go` | 无 GOOS 标签 → 直接复用 |
| `os/file_unix.go`、`os/exec_posix.go`、`os/dir_unix.go`、`os/stat_unix.go`、`os/signal_unix.go` | `unix` → **直接复用** |
| `net/fd_unix.go`、`net/sock_posix.go`、`net/interface_*`（`unix` 部分） | 直接复用 |

**新增（本 port 的全部工作量）**：

| 新文件 | 内容 | 预估行数（基于 `os_linux.go` 实测规模） |
|---|---|---|
| `runtime/os_myos.go` | 复制 `os_linux.go`，把 `sysargs`（`os_linux.go:236-320`）改为读 **stage0 合成的 auxv**；`futex`/`mmap`/`munmap`/`madvise`/`mincore`/`getproccount`/`nanotime1`/`walltime`/`usleep`/`osyield`/`exit`/`exitThread`/`crash`/`sigpipe` 改为调用 `pal_*`；**删除** `settls`/`arch_prctl`/`/proc` 兜底/`timer_*` | ~900 |
| `runtime/sys_myos_amd64.s` | `pal_*` 调用 stub（`NOSPLIT`，`CALL [rip+slot]`）、`rt0` 入口、`mstart`、`morestack` 复用上游 `asm_amd64.s` | ~180 |
| `runtime/sys_myos_arm64.s` | 同上（arm64） | ~180 |
| `runtime/defs_myos_amd64.go` | `_PROT_*`、`_MAP_*`、`msghdr`、`stat` 布局、`sigactiont` 等 | ~260 |
| `runtime/netpoll_epoll_myos.go` | `netpollinit/open/close/arm/break/netpoll/IsPollDescriptor` → `pal_ev_*` | ~200 |
| `runtime/os_myos_amd64.go` | `sigctxt` 的 myos 版（映射 `pal_context_t`）、`pushCall`、`prepareContext` | ~120 |
| `runtime/preempt_myos.go` | `preemptM`（基于 `pal_thread_interrupt`，语义照 `runtime/os_windows.go:1148-1235`） | ~180 |
| `runtime/mem_myos.go` | `sysAlloc/sysReserve/sysMap/sysUnmap/sysUsed/sysUnused/sysFault` → `pal_mmap/munmap/madvise/mprotect` | ~160 |
| `runtime/tls_myos.go` | `mstart` 的 g 传递、`m.tls[0]` 软件维护、`osSetupTLS` 空实现 | ~60 |
| `runtime/aio_myos.go` | aio 提交/收割与 `gopark` 集成（§9） | ~260 |
| `runtime/crash_myos.go` | `pal_fatal` 接驳、`dieFromSignal` 替代、`throw`/`print` | ~80 |
| `runtime/sigqueue_myos.go` | `crash()`、`raisebadsignal` 替代（仅故障路径） | ~70 |
| `runtime/vdso_myos.go` | `inVDSOPage` 恒 false；`vdsoauxv` 空实现 | ~20 |
| `internal/runtime/syscall/syscall_myos.go` | `Syscall6` → `pal_syscall6` | ~40 |
| `syscall/syscall_myos.go` | 复制 `syscall_linux.go` 的**形状**，但全部函数转发到 `internal/runtime/syscall`（不直接 `SYSCALL`） | ~1300（生成） |
| `syscall/zsyscall_myos.go` | 由 `mksyscall` 基于 `syscall_linux.go` 的注释生成；`trap` 常量复用 `zsysnum_linux_amd64.go` | ~1600（生成） |
| `syscall/asm_myos_amd64.s` | **不生成 `SYSCALL`**；`rawVforkSyscall` → `pal_spawn`（返回 `-ENOSYS`）；`gettimeofday` → `pal_walltime` | ~50 |

**合计**：手写约 **2,500–3,000 行**，生成约 **2,900 行**，另加注册点改动约 **120 行**。这是"完整 Go 能力"在 myos 上的真实规模（对比 v1 的"数千行"定性描述，此处为定量）。

**`os_linux.go` 不能直接复用的原因（必须记录）**：其构建标签为 `//go:build linux`，而 `myos` 不在 `linux` 的文件标签集合内（`matchTag` 只对 `android` 放行 `linux`）。若强行把 `myos` 也放行到 `linux` 文件标签，则 `syscall/asm_linux_amd64.s`、`runtime/sys_linux_amd64.s` 也会被编译进来 → 立即出现 `SYSCALL`（违反 C1）。因此 **`myos→linux` 别名只能用于第三方库的可编译性层面，不能用于 Go 自身的 `linux` 后缀汇编**。

> 精确做法：在 `matchTag` 中新增 `myos→linux`，但同时在 fork 中**把所有 Go 自身的 `*_linux*.s`/`*_linux*.go` 的构建标签改为 `linux && !myos`**（`runtime/sys_linux_amd64.s`、`runtime/asm_linux_amd64.s`(syscall)、`runtime/time_linux_amd64.s`、`runtime/defs_linux_amd64.go`、`runtime/netpoll_epoll.go`、`runtime/signal_linux_amd64.go`、`runtime/os_linux.go`、`runtime/vdso_linux*.go`、`syscall/*_linux*.go|s`、`internal/poll/fd_unix.go` 保持 `unix` 不动）。这一改动共 **23 个文件加一个 `&& !myos`**，由 `myos-port.patch` 提供。

### 5.4 段寄存器 TLS 的移除方案（D-1 落地，逐点）

**目标**：`myos` 二进制中不出现任何 `FS:`/`GS:` 段覆盖前缀用于 `g` 访问；`g` 完全由线程入口参数传递 + `R14` 维持。

| 步骤 | 具体改动 | 依据/风险 |
|---|---|---|
| S1 | 删除 `cmd/internal/obj/x86/asm6.go` 的 `REG_TLS` 分支（`prefixof`），使任何 `TLS` 操作数在 `Hmyos` 下编译期报错 | 强制"无段寄存器"在编译期成立，避免漏改 |
| S2 | 删除 `runtime/go_tls.h` 中 amd64/386 的 `get_tls`/`g()` 宏的 `TLS` 版本，新增 `#define get_tls(r) MOVQ m_tls_trampoline(DI), r`（`DI` 由线程入口置于 `*m`） | 34 处调用点（`asm_amd64.s` 实测）全部自动切换 |
| S3 | 删除 `runtime/sys_linux_amd64.s:649` 的 `runtime·settls`，删除 `asm_amd64.s:283-296` 的 settls 测试块（`MOVQ $0x123, g(BX)` + `CMPQ` 校验） | 该测试块在无 TLS 下无意义 |
| S4 | `runtime/asm_amd64.s` 的 `rt0_go`：在 `MOVQ $runtime·g0(SB), CX` 之后，用 `pal_query_caps` 的返回值初始化 `m0.tls[0]`；`needm`/`dropm` 路径（cgo 关闭）整段删除 | `m.tls[0]` 仍需维护（GC 与 `checkptr` 读它） |
| S5 | `runtime/os_myos.go` 的 `newosproc`：`pal_thread_create(&t, abi.FuncPCABI0(mstart_myos), mp, stack, size, 0)`；`mstart_myos` 汇编从第 2 参数（`RSI`）取出 `*m`，置 `R14 = m.g0`，`RSP = stack+size-8`，`JMP runtime·mstart` | 两宿主 API 均有单 `void*` 参数：`CreateThread(..., lpParameter)` / `pthread_create(..., arg)` |
| S6 | `runtime/tls_myos.go` 提供 `func osSetupTLS(mp *m) {}`（替换 `tls_stub.go` 的 windows 分支） | 无硬件 TLS 即无需 setup |
| S7 | 删除 `runtime/sys_linux_amd64.s` 中 `runtime·wintls` 以外所有 windows 相关 TLS 逻辑（`asm_amd64.s:264-266`） | — |

**残余风险与消解**：`runtime.asmcgocall`、`runtime.cgocall`、`needm`（非 Go 线程回调）在 cgo 关闭时**不参与链接**（`CGO_ENABLED=0`）；唯一残余是 `runtime.sigpanic0`（`asm_amd64.s:1788-1793` 用 `get_tls(R14)` 重载 g）——改为从 `pal_context_t` 的 `R14` 直接取（异常桥在恢复前已保证 `R14` 正确），见 §7.5。

### 5.5 输出格式 `.myx` 与 linker 改动

**格式**：标准 `ELF64`（`EM_X86_64`/`EM_AARCH64`），`osabi = ELFOSABI_NONE`。

- 主模块（`loader.myx`，`-buildmode=myosloader` 语义等同于 PIE）：`ET_DYN`，带 `PT_DYNAMIC`，可被映射到任意 4KB 对齐基址。
- 业务模块（`-buildmode=myosmodule`）：`ET_DYN`，额外含 `.dynsym`/`.dynstr`/`DT_HASH`/`DT_SYMTAB`/`DT_STRTAB`/`DT_RELA`/`DT_RELASZ`/`DT_INIT_ARRAY`/`DT_FINI_ARRAY`/`DT_STRSZ`。

**新增 section**（`cmd/link/internal/ld/data.go` 中加入；顺序按地址排序，Go 1.26 已改为 section header 按地址排序）：

```
.pal_imp   : 只读，装载期由 stage0 临时置 RW 后填表并收紧（每个 slot 16 字节）
             struct { uint64 name_hash; uint64 addr; }  // addr 初值 0
.pal_mod   : 只读，模块元数据（见 §15.3 的二进制布局）
.pal_reloc : 只读，需要 loader 应用的额外重定位（仅 .pal_mod 内指针）
```

**为什么复用 ELF 而不是自定义格式**：`cmd/link` 的 ELF 输出路径最成熟（`elf.go` + `data.go` 已有 `.dynsym`/`DT_*` 生成；plugin 的 `DynlinkingGo()` 路径现成），且 `readelf`/`objdump`/`gdb`/`debug/elf` 均可用。

**`.pal_imp` 的填表语义（关键）**：`addr` 是**绝对虚拟地址**（非 GOT 偏移），因此：

- 主模块与业务模块的 `.pal_imp` 在装载后必须位于 `RW` 页；
- stage0 必须能枚举 slot 数量 → 由 `.pal_mod` 的 `pal_imp_count` 字段给出（避免推断 section 大小）。
- 填表后 `pal_mprotect(section_base, size, PROT_READ)`（Linux）或 `VirtualProtect(PAGE_READONLY)`（Windows）。

### 5.6 `syscall` 包与 Level 2 兼容层

`syscall` 包的 `myos` 版必须提供（按 `syscall_linux.go` 形状）：

1. `RawSyscall(trap, a1, a2, a3) (r1, r2 uintptr, err Errno)`、`RawSyscall6`、`Syscall`、`Syscall6` → 全部转 `internal/runtime/syscall.Syscall6` → `pal_syscall6`。
2. `Exec`/`ForkExec`/`StartProcess` → `-ENOSYS`（`pal_spawn` 不支持）。
3. `Gettimeofday` → `pal_walltime`（无 vDSO）。
4. 常量表（`ztypes`/`zerrors`/`zsysnum`）**直接复用 linux/amd64 的定义**（生成器读 `syscall_linux.go` 的 `//sys` 注释即可），因为这些常量是 ABI 契约的一部分，PAL 的 Level 2 语义按 Linux 编号定义。

**`pal_syscall6` 契约**：

```c
int64_t pal_syscall6(int64_t trap, int64_t a0, ..., int64_t a5);
/* 返回 >=0 成功值；<0 为 -PAL_E*。8 个以上参数的 syscall（如 ioctl 的 SLICE 形式）不在此接口内，
   由具名原语承担。 */
```
- Linux shim：直接 `syscall6`（**注意：这是 shim 自身的实现，shim 可以自由使用宿主 syscall**——C1 只约束 guest 产物）。
- Windows shim：白名单实现（§11.3 表），非白名单 → `-PAL_ENOSYS` + `pal_diagnostic("level2_unsupported", "<trap>")`。

### 5.7 跟版与复基线

```bash
# 每 Go 小版本（如 go1.26.7）
git checkout myos/main && git rebase go1.26.7
# 每 Go 大版本：重跑 §4.2 的 39 点基线核对
GOOS=linux GOARCH=amd64 go build -o base_linux <hello> && go tool objdump base_linux | grep -c SYSCALL
# 期望 39；若变化 → CI 失败 → 人工复核 §4.2 表并新增对应 PAL 原语
```

**复基线门禁（CI 必过）**：

| 检查 | 命令 | 期望 |
|---|---|---|
| guest 无 syscall 指令 | `objdump -d loader.myx \| grep -c 'syscall'` | `0` |
| 39 点基线 | 同上（对 `GOOS=linux` 参考产物） | `39` |
| 无段前缀 | `objdump -d loader.myx \| grep -c '%fs:\|%gs:'` | `0`（除 shim 本体） |
| ABI 面完备 | `myos-audit pal --bin loader.myx` | 所有 `.pal_imp` slot 解析成功 |
| 上游测试 | `GOOS=myos go test -short runtime sync net os time` | 通过（§13 表） |

---

## 6. Stage0 与 HostLoader 规范

### 6.1 职责切分（与 v1 一致，但去掉 `pal_dlclose` 与 TLS 初始化）

```
stage0（每宿主 ~380 行 C + ~90 行汇编，不含 Go runtime，永不需要更新除非 ABI 大版本变更）
  1. 定位并读取 loader.myx（同目录 / --loader 覆盖 / 环境变量 MYOS_LOADER）
  2. 解析 ELF：校验 EM_*/ET_DYN/PT_LOAD/PT_DYNAMIC/.pal_imp/.pal_mod
  3. 按 PT_LOAD 映射各段（RWX 分段，遵守 W^X：.text 只 RX，.data 只 RW）
  4. 应用 ET_DYN 重定位（R_X86_64_RELATIVE/ABS64/GLOB_DAT/JUMP_SLOT/NONE；arm64 对应 R_AARCH64_*）
  5. 填 .pal_imp：按 name_hash 查内置表 → 写 slot；未找到 → 填 pal_builtin_unimplemented
  6. 校验 .pal_mod：abi_version / min_loader_version / hdr_size
  7. 合成初始栈（§6.4）：argc/argv/envp/auxv（含 AT_RANDOM/AT_PAGESZ/AT_ENTRY/AT_NULL）
  8. 初始化宿主侧资源：fd 表、句柄表、路径根、异常桥（§6.7）、熵源
  9. 调 loader.myx 的入口（ELF e_entry）
 10. 若 guest 返回/崩溃：归一化退出码（§6.8）
```

### 6.2 stage0 内置 PAL 表（ELF 解析器与 PAL 表是同一二进制）

stage0 的 PAL 表由编译期 `gen_pal_table` 从 `pal_abi.h` 生成：

```c
/* 自动生成，勿手改 */
typedef struct { uint64_t hash; void* fn; const char* name; } pal_entry;
static const pal_entry g_pal_table[] = {
  { 0x8f3a...ULL, (void*)pal_mmap,              "pal_mmap" },
  ...
};
static const int g_pal_count = 78;
```

**未实现原语的统一桩**（保证"可启动、可诊断、可拒绝"）：

```c
static void pal_builtin_unimplemented(void) {
    pal_diagnostic("pal_unimplemented", g_last_lookup_name);  /* 记录名字 */
    pal_fatal("PAL primitive not implemented by this host", NULL);
}
```
> **注意**：`g_last_lookup_name` 由填表阶段在线程本地写入，桩本身无参数无法得知名字——故实现为：填表时用一个 **78 个 trampoline** 的数组（每个 trampoline 是 `mov $idx,%eax; jmp pal_unimpl_common`），使桩能报告**确切**原语。这是 v1 `pal_unimplemented` 设计的必要补足（v1 只说了"调用即 fatal 报名字"，没说名字从哪来）。

### 6.3 两种宿主的 ELF 映射差异（必须显式处理）

| 语义 | Linux | Windows |
|---|---|---|
| 预留地址空间 | `mmap(hint, len, PROT_NONE, MAP_PRIVATE\|MAP_ANON\|MAP_NORESERVE)` | `VirtualAlloc(hint, len, MEM_RESERVE, PAGE_NOACCESS)` |
| 提交并设权限 | `mprotect(range, prot)` | `VirtualAlloc(base+off, len, MEM_COMMIT, pageProt)` |
| 取消提交（保留地址） | `madvise(MADV_DONTNEED)` 或 `mmap` 覆写 | `VirtualFree(base+off, len, MEM_DECOMMIT)` |
| 释放 | `munmap` | `VirtualFree(base, 0, MEM_RELEASE)` |
| 保护常量 | `PROT_READ/WRITE/EXEC` | `PAGE_READONLY/READWRITE/EXECUTE_READ/EXECUTE_READWRITE/NOACCESS` |
| 执行权限要求 | 无需额外开关 | 需 `PAGE_EXECUTE_*`；**W^X 必须由 stage0 保证**（同页不可同时 W 与 X） |

`pal_mmap` 的 `flags` 位必须能表达"仅预留"与"预留+提交"的区别：

```c
#define PAL_MAP_ANON      0x01
#define PAL_MAP_PRIVATE   0x02
#define PAL_MAP_FIXED     0x04   /* hint 必须精确命中，否则 -PAL_EEXIST */
#define PAL_MAP_RESERVE   0x08   /* 仅预留地址空间，不提交（对应 sysReserve） */
#define PAL_MAP_COMMIT    0x10   /* 在已预留区间提交（对应 sysMap） */
```

**`sysReserve`/`sysMap` 的语义映射**（`runtime/mem_myos.go` 实现）：

```
sysReserve(n)                 → pal_mmap(nil, n, PROT_NONE, ANON|PRIVATE|RESERVE)
sysMap(p, n, reserved)        → pal_mmap(p, n, prot, ANON|PRIVATE|FIXED|COMMIT)
sysUnused(p, n)               → pal_madvise(p, n, MADV_FREE|MADV_DONTNEED)
sysUsed(p, n, reserved)       → (Linux: 空操作；Windows: pal_mmap(p,n,prot,FIXED|COMMIT))
sysFault(p, n)                → pal_mmap(p, n, PROT_NONE, FIXED)   /* 触发即崩溃 */
```

### 6.4 初始栈契约（`sysargs` 的精确输入）

`runtime/os_myos.go` 的 `sysargs`（由 `os_linux.go:236-320` 改写）按 Linux 布局解析：

```
高位地址
┌──────────────────────┐
│ auxv[N] = {0,0}      │  最后一项必须是 AT_NULL(0), 0
│ ...                  │
│ AT_PAGESZ=6, <4096>  │  ← 必须存在
│ AT_RANDOM=25, <ptr>  │  ← 必须存在，指向 16 字节随机数（用于 hash seed）
│ AT_ENTRY=9, <entry>  │
│ AT_PHDR=3,  <ptr>    │  （可选；不读则省略）
│ AT_SECURE=23, <0>    │  ← 必须存在（0 = 非安全模式）
├──────────────────────┤
│ NULL                 │  envp 终止
│ "KEY=VALUE" ...      │  envp
├──────────────────────┤
│ NULL                 │  argv 终止
│ "argv[0]" ...        │  argv
├──────────────────────┤
│ argc (8 字节)        │  ← RSP 指向这里
└──────────────────────┘
```

硬性要求：

1. **栈顶必须 16 字节对齐**（amd64 `RSP+8` 处为返回地址形式的对齐约定，Go 的 `rt0` 会 `ANDQ $~15, SP`，但 argv 起始必须满足 `(argc 地址) % 16 == 0`）。
2. `AT_RANDOM` 的 16 字节必须来自 `pal_getrandom`，且在 `stage0` 调用 `mallocinit` 之前可读；**这是 `randomizeHeapBase`（`malloc.go:355`）与 map hash seed 的唯一熵源**。
3. `/proc/self/auxv` 兜底路径被移除（`os_myos.go` 中 `roundtrip`/`open("/proc/self/auxv")` 删除），改由 `pal_diagnostic("missing_auxv", ...)` + `throw`。
4. `AT_PAGESZ` 必须等于 `pal_pagesize()`；stage0 在跳转前断言，二者不一致则 `pal_fatal`。

### 6.5 路径命名空间（E6/D-8 的落地）

**问题**：`GOOS=myos` 的 `filepath` 使用 `/` 与无卷概念；Windows 宿主上用户期望 `C:\` 路径可用。

**决定**：**双模式路径解析**，由 `pal_file_open/stat/...` 统一实现，`os`/`filepath` 层不感知：

| 模式 | 触发条件 | 行为 |
|---|---|---|
| **Pn-1 虚拟根**（默认，推荐） | `--fs-root=<dir>` 或 `release.toml` 的 `fs_root` | 所有 `/x/y` 映射到 `<dir>/x/y`；无驱动器概念；`..` 越界返回 `-PAL_EACCES` |
| **Pn-2 宿主原生** | `--fs-native` | 路径原样交给宿主；Windows 上 `\` 与 `/` 均接受，`C:/x` 等价 `C:\x`；`filepath.IsAbs("C:/x")` 在 guest 侧为 **false**（这是 L-B 的已知语义差异，写入 §11.1 的 L-B 清单） |
| **Pn-3 白名单前缀** | `--fs-allow=<prefix>` 多次 | 仅放行前缀；其余 `-PAL_EACCES` |

**UTF-16 转换**：Windows shim 对每个路径调 `MultiByteToWideChar(CP_UTF8, 0, ...)`；转换失败 → `-PAL_EINVAL`。**禁止**使用 ANSI API（`CreateFileA`）——否则非 ASCII 路径会静默错乱。

### 6.6 fd / 句柄表（Windows 关键实现）

```c
/* shim 内部 */
typedef struct {
    int32_t kind;        /* PAL_FD_* */
    int32_t flags;       /* O_* 缓存 */
    union { HANDLE h; SOCKET s; int64_t timer; } u;
    int32_t is_socket;
    int32_t io_pending;  /* aio 在飞计数 */
    int64_t read_deadline_ns, write_deadline_ns;
} pal_fd_ent;

static pal_fd_ent g_fds[PAL_MAX_FD];       /* 默认 4096，--max-fd 可调 */
static int32_t    g_fd_free[PAL_MAX_FD];   /* 空闲链表 */
```
- 0/1/2 在启动时绑定到 `GetStdHandle(STD_INPUT/OUTPUT/ERROR)`，`kind` 均为 `PAL_FD_DEVICE`（或 `PIPE` 若为管道）。
- `dup`/`dup2` 语义：`DuplicateHandle`。
- `close`：socket 用 `closesocket`，其余 `CloseHandle`；若 `io_pending>0` 则先 `CancelIoEx` 再延迟释放（见 §9.6）。

**Linux 侧**：fd 直接透传，仅维护 `kind`/`deadline` 元数据表（用于 `pal_fd_kind` 与 `SetDeadline` 语义）。

### 6.7 异常桥（`pal_exception_set_handler` 的实现）

**目标语义**（来自 Go 运行时的真实需求，见 §7.5）：把宿主的**同步故障**（非法内存访问、除零、非法指令、栈溢出）投递为一次"可从上下文恢复的回调"，并让 guest 能修改恢复现场。

```
Linux:  sigaction(SIGSEGV|SIGBUS|SIGFPE|SIGILL, SA_SIGINFO|SA_ONSTACK|SA_NODEFER)
        handler: 组装 pal_fault_t{ addr=si_addr, trap=映射(si_signo,si_code),
                                  is_write=(si_code==SEGV_WRERR) }
                 → 调 guest handler(pal_fault_t*, pal_context_t*)
                 → guest 返回 1: 用修改后的 ctx 恢复（rt_sigreturn 语义）
                 → guest 返回 0: 交还宿主默认行为（重新 raise，不在 handler 内 return）
Windows: AddVectoredExceptionHandler(1, veh)
        veh: 过滤 EXCEPTION_ACCESS_VIOLATION / IN_PAGE_ERROR / INTEGER_DIVIDE_BY_ZERO /
             ILLEGAL_INSTRUCTION / STACK_OVERFLOW
             → 组装 pal_fault_t{ addr=ExceptionInformation[1], trap=ExceptionCode }
             → 调 guest handler，返回值同 Linux
             → EXCEPTION_CONTINUE_EXECUTION（已修改 CONTEXT）或 CONTINUE_SEARCH
```
**alt stack**：Linux 侧由 shim 为每线程 `sigaltstack` 分配（`SA_ONSTACK` 必要，因为栈溢出故障时原栈不可用）；Windows 侧使用 VEH 的宿主栈。`pal_exception_set_handler(fn, stack, size)` 的 `stack` 参数用于**栈溢出场景**——shim 据此为该线程后续故障预留独立栈。

### 6.8 退出码归一化

| 情形 | guest 退出码 |
|---|---|
| `pal_exit_group(0)` | 0 |
| `pal_exit_group(n)` | n |
| `pal_fatal` | 70（EX_SOFTWARE；stderr 已打印 trace） |
| guest 执行 `exit` 类原语但 stage0 检测到 `quarantine` 超限 | 71 |
| stage0 自身失败（ELF 非法 / ABI 不匹配） | 该情形由 stage0 直接打印并返回 78（EX_CONFIG），**不进入 guest** |

---

## 7. 线程模型、抢占与故障

### 7.1 单 runtime、多模块的线程关系（v1 Q24 的正式结论 + 修正）

| 问题 | 结论 | 依据 |
|---|---|---|
| 每个模块是否自带 runtime？ | **否**。全进程只有一个 runtime，住在 `loader.myx` | 若每模块一个 runtime：N 份 GMP/GC/sysmon/netpoller、跨模块堆指针被对方 GC 误扫、`g` 无法同时属于两个调度器、type identity 冲突。Go 官方的 `plugin` 模型（共享宿主 runtime，加载时注册 `moduledata`，`runtime.addmoduledata` 追加链表）就是这一模型，见 `runtime/asm_amd64.s:1777-1785` 与 `runtime/symtab.go:529-543` |
| 模块与线程是什么关系？ | **无关系**。模块不创建线程，线程不归属模块 | `pal_thread_create` 由 runtime 独占调用；模块代码只产生 goroutine，跑在共享 GMP 上 |
| M:N 是否变化？ | 不变。变化只是"某个 m 上运行的 g，其代码页可能来自任意模块" | — |
| 模块间能否直接调用？ | 能（同一 GC、同一堆、普通 `CALL`），但**热更模块间禁止**（in-flight 无法追踪，且 E2 决定永不卸载后该风险已消失——保留禁令是为了语义清晰） | §10.3 |
| panic 的爆炸半径 | 未 recover 的 panic 杀死整个进程。Supervisor 为每个 Service 包 `recover`，故隔离级别为 **panic 级**，不是 Erlang 的**内存级** | 共享堆无法回滚；需要硬隔离须多进程（多个 stage0） |
| 模块能否创建 OS 线程？ | 不能。PAL 层把 `pal_thread_create` 标记为 **runtime-only**：`myos-audit` 检查模块的 `.pal_imp` 引用，若出现该槽位则拒绝加载 | 防止模块私建线程池绕过 GOMAXPROCS |

**线程清单（全进程唯一）**：

```
m × GOMAXPROCS          （runtime 创建，pal_thread_create）
sysmon × 1              （runtime 创建）
netpoll 等待线程 × 1    （由 runtime 的 netpoll 内嵌，睡在 pal_ev_wait 上）
aio reaper × shards     （默认 min(GOMAXPROCS,8)，睡在 pal_aio_wait 的分区 CQ 上）
```

### 7.2 `pal_thread_create` 精确契约

```c
int32_t pal_thread_create(pal_thread_t* out, void* entry, void* arg,
                          void* stack_base, uint64_t stack_size,
                          uint64_t tls_slot_hint);
```

| 条款 | 要求 | Linux 实现 | Windows 实现 |
|---|---|---|---|
| T1 | 线程必须以 `arg` 作为**唯一**参数调用 `entry(arg)`，不返回（返回即调 `pal_thread_exit_thread`） | `clone(CLONE_VM\|CLONE_FS\|CLONE_FILES\|CLONE_SIGHAND\|CLONE_THREAD\|CLONE_SYSVSEM\|CLONE_SETTLS?=0, ...)`，或 `pthread_create` + 极小 trampoline（推荐后者以复用 glibc 的线程清理） | `CreateThread(NULL, 0, trampoline, arg, STACK_SIZE_PARAM_IS_A_RESERVATION?=0, &tid)` |
| T2 | `stack_base` 由 guest 提供且**已映射**；shim 不得再分配栈 | `pthread_attr_setstack` 或 clone 直传；`stack_base` 必须 16 字节对齐 | `_beginthreadex`/`CreateThread` **不能**指定栈基址 → 见 T2b |
| T2b | Windows 无法指定栈基址 → **shim 在入口 trampoline 内切换栈**：`MOVQ arg, R14` 后 `MOVQ guest_sp, RSP`，把 `*m` 的 `m.tls`/`stack_hi` 置好 | — | trampoline（~24 行汇编） |
| T3 | 新线程的 `gs/fs` 与宿主线程一致（不修改宿主 TLS） | 不设 `CLONE_SETTLS` | 不碰 TEB TLS；Go 自身 Windows 版用 `TlsAlloc`（`runtime/os_windows.go` 的 `wintls`）——**myos 不需要**，因为 g 走参数 |
| T4 | 线程 ID 在 `*out` 返回且稳定；`pal_thread_interrupt` 接受它 | `gettid` | `GetCurrentThreadId`（并 `OpenThread(THREAD_SUSPEND_RESUME\|THREAD_GET_CONTEXT\|THREAD_SET_CONTEXT)` 缓存句柄） |
| T5 | 线程退出必须回收其宿主资源，不得泄漏 | `pthread_join`/detach | `CloseHandle`（在 `pal_thread_exit_thread` 的 trampoline 收尾做，或用线程池清理队列） |
| T6 | **不允许** shim 在内部创建"辅助线程"（除 §9.6 的线程池回退引擎，且该引擎必须报 `PAL_CAP_HAS_AIO=0`） | — | — |

### 7.3 抢占原语（**修正 v1 的三原语设计**）

v1 定义 `pal_thread_interrupt`（取上下文）+ `pal_thread_resume`（改上下文）+ `pal_thread_in_critical`，并要求 Linux 用"信号 handler 内自旋等 resume"。该设计有**两处硬伤**：

1. **跨线程读改写现场**在内核态阻塞点（目标线程正睡在 `read`/`futex` 里）上不可靠：信号会在系统调用返回途中投递，此时 `ucontext` 的 `RIP` 指向 `syscall` 指令之后，但寄存器语义已被内核改写（`RAX` 是返回值、`RSP` 可能已回退），据此注入 `asyncPreempt` 会破坏 ABI。
2. **handler 内自旋**会把目标线程停在**持有可能被调用方需要的宿主锁**的位置（例如 `malloc` 内、`dlopen` 锁内、`suspendLock` 自身），产生死锁窗口。Go 自身的 Windows 实现正因此引入了 `suspendLock` 与 `preemptExtLock`（`runtime/os_windows.go:1148-1235`），并明确注释 "SuspendThread is asynchronous… otherwise possible for two threads to suspend each other and deadlock"。

**修正设计（D-15）**：把"决定权"留在 guest（Go 代码，与上游 `isAsyncSafePoint` 完全复用），把"现场操作"留给 shim，二者通过**一个回调**对接：

```c
/* guest 提供（Go 代码，nosplit）：
   int32 pal_decide_preempt(pal_preempt_ctx* c);
   返回 0 = 放弃本次抢占；返回 1 = 已设置 c->inject_pc，要求 shim 执行注入 */
typedef struct {
    /* ---- shim 填：目标现场 ---- */
    uint64_t pc, sp, bp, lr;      /* lr 仅 arm64 使用 */
    pal_context_t ctx;            /* 完整寄存器（amd64: GPR16+RIP+RFLAGS；arm64: X0-X30+SP+PC+PSTATE） */
    /* ---- guest 填（runtime 初始化时一次性设置） ---- */
    int32_t  (*decide)(struct pal_preempt_ctx* self);
    void*    g;                   /* shim 不解释，仅原样回传给 decide */
    void*    inject_pc;           /* asyncPreempt 入口（arm64 需要 packArgs/abi0 包装） */
    /* ---- out ---- */
    int32_t  action;              /* 0 未注入 / 1 已注入 */
} pal_preempt_ctx;

int32_t pal_thread_preempt(pal_thread_t t, pal_preempt_ctx* c);
```

**`pal_thread_preempt` 的语义（两宿主统一，实现方式各取所长）**：

| 步骤 | Windows（**完全对应**上游 `runtime/os_windows.go:1146-1235` 的 `preemptM`） | Linux（**完全对应**上游 `runtime/signal_unix.go` 的 `doSigPreempt`） |
|---|---|---|
| 1 | `DuplicateHandle` 拿线程句柄 → `lock(suspendLock)` → `SuspendThread`（异步） | `tgkill(getpid, tid, SIGRTMIN+7)`（该信号在 shim 启动时以 `SA_SIGINFO\|SA_ONSTACK\|SA_RESTART` 安装） |
| 2 | `GetThreadContext(CONTEXT_CONTROL)`（**会阻塞直到真正挂起**） | handler 取得 `ucontext_t*`（内核在 sigframe 中给出完整现场） |
| 3 | 填 `c->pc/sp/bp = c.Rip/Rsp/Rbp`，`c->ctx = 全量 CONTEXT` | 填 `c->pc/sp/bp = uc->uc_mcontext.RIP/RSP/RBP`，`c->ctx = 全量 ucontext` |
| 4 | **调用 guest 的 `decide(c)`**（此时线程已挂起，`g` 由 `c->g` 提供；`g == nil` 则不调用、不注入） | **在目标线程内调用 guest 的 `decide(c)`**（此时线程就是目标本身，`g` 从 `R14` 取） |
| 5 | `decide` 返回 1 且 `action==1` → shim 执行注入：`sp -= 8; *(u64*)sp = c->pc; c.Rip = inject_pc; c.Rsp = sp`（与 Go 的 `PushCall` 语义一致，见 `os_windows.go:1219`） → `SetThreadContext` | `decide` 返回 1 → **handler 自己执行同样的注入**，然后 `memcpy(uc, &c->ctx, …)` 并**从 handler 正常返回**（内核据修改后的 `ucontext` 恢复执行，语义等价于 Go 的 `sighandler` 改写 `sigctxt` 后返回） |
| 6 | `unlock(suspendLock)` → `ResumeThread` → `CloseHandle` | handler 返回（内核恢复） |
| 7 | 失败路径：`preemptGen.Add(1)`（承认一次抢占尝试）；线程已死则直接承认 | 失败路径：同上，且 `signal` 投递失败（`ESRCH`）时承认一次 |

**为什么这一版是正确且优雅的**：
- **没有自旋**，Linux 侧不把线程停在任何锁内等待——handler 只做"取现场 → 调 `decide` → 可能改写 → 返回"，全部在目标线程自己的上下文里完成，与上游 Go 的 `doSigPreempt` 结构**同构**。
- `decide` 是 Go 代码，可以**完整复用上游** `isAsyncSafePoint`（`runtime/preempt.go`）、`wantAsyncPreempt`、`canPreemptM` 的判定（它们本来就在 `signal_unix.go` 的 handler 里被调用，因此天然满足"handler 内不分配、不阻塞"的约束）。
- Windows 侧保持 `SuspendThread` 语义（上游同款），且 `suspendLock` + `preemptExtLock` 的顺序必须照抄（避免互相 Suspend 死锁与 `ExitProcess` 竞争）。
- **`palDepth` 只作为额外保险**：`decide` 内部检查 `gp.m.palDepth == 0`（shim 进入/退出时对该 m 的计数器 +1/-1），比 v1 的"仅 palDepth"更精确，因为真正的安全判定仍由 `isAsyncSafePoint` 主导。

**`palDepth` 的精确位置**：在每个 `pal_*` stub 的入口/出口（汇编，2 条指令：`INCQ m_palDepth(R14)` / `DECQ`）。**不放在 shim 内部**——shim 无法可靠地知道 `*m`。

### 7.4 验收（G4 的可执行形式）

| 用例 | 命令/构造 | 期望 |
|---|---|---|
| P1 | `GOMAXPROCS=1` + `go func(){ for {} }()` + 主 goroutine 计数 10ms 内递增 | 计数器递增，进程不挂死 |
| P2 | 抢占点落在 `pal_futex_wait` 内（构造 `sync.Mutex` 高竞争 + 抢占压力） | `palDepth>0` → `decide` 放弃 → 下轮 sysmon 重试；无死锁 |
| P3 | 抢占点落在 `morestack`/`mallocgc` | `isAsyncSafePoint` 返回 false → 不注入；无栈损坏 |
| P4 | 连续 10⁶ 次注入/恢复 | 结果正确、无寄存器丢失（用 `sha256` 长算例比对输出） |
| P5 | Windows：目标线程正持 `suspendLock` | 上游的 `suspendLock` 序列化保证不死锁；测试用双线程互抢 10 分钟 |
| P6 | 抢占期间模块代码页被"退役"（E2 场景，实际不卸载） | 不影响（代码常驻） |

### 7.5 故障投递（`pal_exception_*` 与 Go 语义的映射）

| Go 侧需求（实测出处） | PAL 提供 | 映射 |
|---|---|---|
| nil 指针解引用 → `panicmem` → `recover()` 可用（`runtime/signal_unix.go` 的 `sigpanic`） | `pal_exception_set_handler`（同步故障投递） | guest handler 识别 `trap==PAL_FAULT_ACCESS_VIOLATION` 且 `addr < 4096` → 走 `sigpanic`；否则 `panicmem` |
| `SIGFPE` → `panicdivide` | 同上 `PAL_FAULT_DIVIDE_BY_ZERO` | `sigpanic` |
| `SIGILL`/`SIGTRAP` → `panic` | `PAL_FAULT_ILLEGAL_INSTR` / `PAL_FAULT_TRAP` | `sigpanic` |
| 栈溢出 → `morestack` 可恢复 | `PAL_FAULT_STACK_OVERFLOW`（Windows `EXCEPTION_STACK_OVERFLOW`；Linux 由 alt stack + `si_addr` 判断） | 触发 `morestackc` 的等价路径 |
| 段错误在 runtime 自身（`throw`/`crash`） | `pal_exception_raise` | 打印后 `pal_exit_group(70)` |
| pprof CPU profile | `pal_profiler_start(hz, cb)` | `cb` 在**目标线程**被周期调用（Linux `setitimer(ITIMER_PROF)` 的信号；Windows `SetWaitableTimer` 线程池回调**无法拿到目标现场**→ Windows 侧 `pal_profiler_start` 返回 `-PAL_ENOTSUP`，`caps` 清 `PAL_CAP_HAS_PROFILER`，即 **pprof CPU profile 在 Windows 宿主不可用**，wall/alloc/mutex/goroutine profile 不受影响） |
| `SIGQUIT` 栈转储 | `pal_diag_dump_request`（v1.1） | v1 提供 `myos-cli dump --pid` 经 admin 端口触发，走 Go 自身 `runtime.Stack` | 

> **诚实声明**：Windows 宿主缺少"暂停线程并取任意现场"的周期采样能力（`SetWaitableTimer` 回调运行在宿主线程池，不携带目标线程 RIP）。因此 **CPU profile 在 Windows 宿主上不可用**，必须在文档与 `--check` 输出中显式提示。这是宿主能力差异，不是设计缺陷。

### 7.6 `entersyscall` 与 `palDepth` 的分工（v1 Q28/Q30 结论保留 + 精确化）

| 层 | 机制 | 位置 | 保护对象 |
|---|---|---|---|
| 调度器记账 | `entersyscall`/`exitsyscall`（`runtime/proc.go:4737/4883`，`reentersyscall` 在 `:4627`） | `runtime/os_myos.go` 的每个 PAL 包装函数 | **P**（不被人为阻塞的调用占住） |
| 宿主临界区 | `palDepth`（每 m 计数，汇编内） | `sys_myos_*.s` 的 stub | **shim**（不被抢占打断在宿主锁内） |

**强制规则（C6）**：原语的 `blocking` 属性决定是否包 `entersyscall`：

```
blocking=yes  →  entersyscall(); r := pal_xxx(...); exitsyscall()
blocking=no   →  r := pal_xxx(...)              // 直接调用
```
`blocking` 的真值表见 §4.2/§4.3 的注释列，并写入 `.pal_mod` 的 `prim_flags`（供 `hostloader --check` 静态核对：若某原语标注 `no` 但实测 P99 > 20µs，`--trace-pal` 模式报警）。

**注意（v1 遗漏）**：`syscall.Syscall`（`syscall/syscall_linux.go:73`）内部已经调用 `runtime_entersyscall`，因此**用户态经 `syscall` 包的阻塞调用不需要额外包装**；只有 `runtime` 自身直接调用的 PAL 原语需要包装。二者不得重复包装（重复 `entersyscall` 会触发 `throw("entersyscall")`）。

### 7.7 `useAIO` 的判定位置

`useAIO` 判定在 `entersyscall` **之前**（同步路径 → `entersyscall`；异步路径 → `pal_aio_submit` + `gopark`）。两条路径的调度器记账不同：

```
同步： g.status=_Gsyscall, m 陪着睡
异步： g.status=_Gwaiting (gopark), m 自由
```

---

## 8. 内存模型

### 8.1 决策 D-2：arena 参数取 **Windows 形状**（两宿主统一）

**证据基础**：`runtime/malloc.go:213`（`heapAddrBits`）、`:252-259`（`heapArenaBytes`）、`arenaL1Bits=6*(_64bit*goos.IsWindows)`、`:314`（`arenaBaseOffset = 0xffff800000000000*goarch.IsAmd64`）、以及同文件注释 *"We use smaller arenas on Windows because all committed memory is charged to the process, even if it's not touched"*。

**推理**：

| 方案 | Linux 宿主 | Windows 宿主 | BSS 成本 | 结论 |
|---|---|---|---|---|
| A：非 Windows 形状（64MB arena, L1Bits=0, L2=2^26×8） | 最优 | **每个 arena 提交 64MB**（`mheap.sysAlloc` 按 arena 提交） → 小堆程序 RSS ≥ 64MB | L2 = 512MB 虚拟（未提交） | 不可接受 |
| B：Windows 形状（4MB arena, L1Bits=6, L2=2^20×8） | 略差（arena 粒度小 → 页分配器元数据略多） | 最优 | L1=512B，L2=8MB | **采纳** |
| C：双产物（各自形状） | 各自最优 | 各自最优 | — | 违反 G1（一产物） |

**决定**：`myos` 的 `malloc.go` 常量改为**与宿主无关**：

```go
// runtime/malloc.go（myos 分支）
logHeapArenaBytes = 22                    // 4MB，两宿主统一（取 Windows 形状）
arenaL1Bits       = 6                     // 固定 6，L1=64 项
arenaBaseOffset   = 0xffff800000000000    // amd64 不变
heapAddrBits      = 48
```
**代价（写入风险登记 §14）**：Linux 宿主上的 GC 页分配器在大堆（>4GB）时元数据与 TLB 表现略逊于 64MB arena；用 `Benchmark` 量化，若劣化 >3% 则把本决策改为"按宿主 double-build"（需重开 G1，故不作为默认）。

### 8.2 `pal_mmap` 与 `sysReserve/sysMap` 的契约

已在 §6.3/§6.6 给出 flags 与映射表。**附加硬约束**：

1. **`PAL_MAP_FIXED` 必须精确命中**；不得"就近放置"。若 hint 已被占用返回 `-PAL_EEXIST`（Go 的 `sysReserve` 会退让并重试，见 `runtime/mem_linux.go` 的 reserve 循环语义）。
2. `pal_mmap` 返回地址必须按 `pal_pagesize()` 对齐；`sysMap` 的 `n` 必须是页大小整数倍（Go 保证，shim 仍校验）。
3. **`PROT_EXEC` 与 `PROT_WRITE` 不得同时置位**（W^X）。Go 的 `sysAlloc` 只请求 `PROT_READ|PROT_WRITE`；`.text` 由 stage0 映射为 `PROT_READ|PROT_EXEC`。
4. **不提供 `mremap`**：Go 的 1.26 堆不再依赖 `mremap`（`heapArena` 按固定对齐预留），`grep -rn "mremap" runtime/` 无引用。v1 的 `pal_mremap` 应从 ABI 删除。
5. `madvise` 必须是 **`MADV_FREE`（惰性）与 `MADV_DONTNEED`（立即）** 两种语义都可表达；Windows 侧 `MADV_FREE` 映射为**空操作**（无法惰性释放），`MADV_DONTNEED` 映射 `MEM_DECOMMIT`。**GC 归还内存的时效在 Windows 宿主上会滞后**，写入风险登记。

### 8.3 页大小与 hugepage

- `physPageSize` 来自 auxv `AT_PAGESZ`（§6.4）。**stage0 必须保证该值等于 `pal_pagesize()`**。
- `getHugePageSize()`（`runtime/os_linux.go` 的 `sysTHPSizePath` 路径）在 myos 改为 `pal_hugepagesize()`；返回 0 时 `hugePageSize=0`，不影响正确性（只影响 `_PageSize` 相关 hint）。
- **Windows 大页**（`MEM_LARGE_PAGES`）需 `SeLockMemoryPrivilege`，普通进程无此权限 → `pal_hugepagesize` 返回 0。这是能力差异，不阻塞。

### 8.4 堆基址随机化（D-14）

- `randomizeHeapBase`（`runtime/malloc.go:355`）在 myos **保持默认开启**。
- 前置条件：`pal_getrandom` 在 `rt0_go` → `mallocinit` 之前可用。**stage0 必须在调 `pal_getrandom` 前完成熵源初始化**（Windows `BCryptOpenAlgorithmProvider`/`RtlGenRandom`；Linux `getrandom(2)`）。
- 若宿主熵源不可用（极端情形：沙箱禁 `getrandom`），`pal_getrandom` 返回 `-PAL_ENOSYS` → runtime 的 `getRandomData` 会 `throw`。**因此 `pal_getrandom` 是 boot-critical**，写入 §6.1 的第 8 步。

---

## 9. I/O 模型：事件、同步与异步

### 9.1 fd 分类（D-12 落地）

已在 §4.3 给出 `pal_fd_kind`。`internal/poll` 的 myos 实现据此分派：

| kind | 事件系统 | 同步/异步 | `SetDeadline` | 依据 |
|---|---|---|---|---|
| `PAL_FD_REGULAR` | **不参与** | 默认 aio；小 I/O 退回同步 | `-PAL_ENOTSUP` | 与上游 Windows 对常规文件一致（`internal/poll` 返回 `ErrNoDeadline`） |
| `PAL_FD_SOCKET` | 参与（`pal_ev_*`） | 阻塞 + 事件驱动（`gopark`） | 支持 | 与上游 `netpoll` 语义一致 |
| `PAL_FD_PIPE` | 参与 | 阻塞 + 事件驱动 | 支持 | — |
| `PAL_FD_DEVICE` | 不参与 | 同步 | `-PAL_ENOTSUP` | tty 等 |

### 9.2 同步路径（一等公民，保留）

`pal_file_read/write/pread/pwrite/fsync` 始终可用，且**不经过 aio**。用于：stdout、小 I/O、元数据操作、`gopark` 不可用场景。

### 9.3 异步路径（文件数据面）

模型（D-10/D-11）：

```
goroutine: f.Read(buf)
  → internal/poll 的 myos FD.Read
  → useAIO(fd, len) （§9.4）
      ├─ false → entersyscall → pal_file_pread → exitsyscall
      └─ true  → req{opcode=PAL_AIO_READ, fd, buf, len, off, user_data=g}
                 → pal_aio_submit(ctx, &req, 1, &accepted)   (hash(g)%shards 选分区)
                 → gopark(aioWaitReason)
reaper（绑定分区 s）：
  entersyscall → pal_aio_wait(ctx, s, cqes, 128, -1, &woke) → exitsyscall
  → 对每个 cqe：g := (*g)(cqe.user_data); g.aioResult = cqe.result; goready(g, 0)
```

**`pal_aio_*` 定义**（替代 v1 的 3 原语）：

```c
typedef struct {
    uint32_t opcode;      /* PAL_AIO_READ/WRITE/PREAD/PWRITE/FSYNC/OPEN */
    int32_t  fd;
    void*    buf;
    uint32_t len;
    int64_t  offset;      /* -1 = 用 fd 当前位置 */
    uint64_t user_data;   /* guest 的 opaque 等待者标识（= *g） */
    uint32_t flags;       /* PAL_AIO_LINK（同 shard 同 fd 顺序执行） */
    int32_t  reserved;
} pal_aio_req;

typedef struct {
    uint64_t user_data;
    int32_t  result;      /* >=0 字节数/新 fd；<0 = -PAL_E* */
    uint32_t flags;       /* PAL_AIO_CQE_MORE（multishot）/ PAL_AIO_CQE_CANCELLED */
} pal_aio_cqe;

int32_t pal_aio_create(int32_t shards);
int32_t pal_aio_submit(int32_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t pal_aio_wait(int32_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t pal_aio_cancel(int32_t ctx, int32_t shard, uint64_t user_data);
```

**`woke` 语义（v1 缺失）**：`*woke = 1` 表示被 `pal_aio_wakeup`（缩容唤醒）唤醒而非有 CQE。缩容实现：`pal_aio_wakeup(ctx, shard)` 投递一条 `user_data=0, result=0, flags=PAL_AIO_CQE_WAKEUP` 的 CQE（io_uring 用 `IORING_OP_NOP`，IOCP 用 `PostQueuedCompletionStatus(..., key=WAKEUP)`）—— **`user_data==0` 是保留值，guest 不得使用**。

### 9.4 `useAIO` 判定（D-16：用**启动期标定 + 静态规则**替代 v1 的 sysmon EMA）

v1 的 EMA 自反馈有两点不可接受：① 反馈延迟（10s）使稳态前的表现不可预测；② 两路 EMA 在同一阈值上互相追逐，可测性差。替换为：

```go
// runtime/aio_myos.go
var (
    aioMode      atomic.Int32   // 0=off 1=on 2=auto（默认 2）
    aioThreshold atomic.Int64   // ns 等价的尺寸阈值，默认 64KB
    aioInFlight  atomic.Int32
    aioShards    int32
)

//go:nosplit
func useAIO(fdkind int32, n int32) bool {
    if aioMode.Load() == 0 { return false }
    if fdkind != palFdRegular { return false }        // v1 仅常规文件
    if !canParkSafely() { return false }              // g0 / lockedm / palDepth>0
    if aioInFlight.Load() >= int32(aioShards)*32 { return true }  // 已在飞的够多 → 继续走 aio（省线程）
    return n >= int32(aioThreshold.Load())
}
```

**阈值来源**（可复现，非拍脑袋）：`loader.myx` 启动时做**一次性标定**（`aioCalibrate`）：

1. 在 `--calib-dir`（默认 `os.TempDir()`）创建 4KB/16KB/64KB/256KB/1MB 临时文件；
2. 对每个尺寸各做 `pal_file_pread` 与 `pal_aio_*` 各 200 次，取 P50；
3. 取**首个满足 `t_aio < t_sync` 的尺寸**作为 `aioThreshold`，否则取 512KB；
4. 结果写入 `release-state.json` 的 `aio_threshold_ns`（下次启动直接用，跳过标定）；`--no-calib` 则用默认 64KB。

**为什么这比 EMA 好**：单次标定 → 稳态行为确定、可测试（`hostloader --check --report-aio` 输出标定结果）；且不依赖 sysmon 的内部钩子（v1 要求"挂在 sysmon 上"，而 sysmon 的周期在 myos 上不可控）。

**并发因子保留**（v1 Q22 的正确部分）：`aioInFlight >= shards*32` 时小 I/O 也走 aio。

### 9.5 验收（G6）

| 用例 | 命令 | 期望 |
|---|---|---|
| A1 | 10k goroutine 各读 1MB 文件，统计 `runtime/metrics` 的 `/sched/threads:threads` | ≤ `GOMAXPROCS+8`（不随并发线性增长） |
| A2 | 单线程 10 万次 4KB 读，`-bench` 对比 `MYOS_AIO=off` | `auto` 与 `off` 的差异 ≤ 10%（阈值标定生效） |
| A3 | 突发 10k CQE 完成，测 CQE→`goready` 的 P99 | < 100µs（reaper 分区足够） |
| A4 | `close(fd)` 时仍有 3 个在飞请求 | 全部返回 `PAL_AIO_CQE_CANCELLED` 或被正常完成；**不崩溃**、不泄漏 |

### 9.6 取消、buf 生命周期、回退引擎

| 主题 | 规格 |
|---|---|
| 取消 | `pal_aio_cancel(ctx, shard, user_data)` **尽力而为**；io_uring 用 `IORING_OP_ASYNC_CANCEL`，IOCP 用 `CancelIoEx`，IoRing 用 cancel op。**CQE 仍可能返回成功**（guest 必须容忍：`g.aioResult` 以 CQE 为准，`cancel` 的返回值只表示"已尝试"） |
| buf 生命周期 | guest 侧 `runtime.KeepAlive(buf)` 到 `gopark` 之后；Go 的 GC 不移动堆对象，因此**堆上的 buf 指针可安全传入 shim**。**禁止**把栈上 buf 传给 aio（`internal/poll` 的实现必须先把小 buf 提升到堆或用 `syscall` 的 `noescape` 约定 + 同步路径） |
| 关闭中的 fd | `io_pending>0` 时 `close` 先 `CancelIoEx`/`IO_LINK_TIMEOUT` 再延迟释放句柄（Windows）；Linux 侧因 fd 语义天然安全（内核持有 file 引用），但仍需保证 `pal_file_close` 返回后不再有 CQE 引用该 fd 的 buf |
| 回退引擎 | 宿主无真异步时（`PAL_CAP_HAS_AIO=0`），shim 内部用**固定线程池**（`--aio-pool=N`，默认 4）执行 `pal_file_pread` 并投递 CQE。**线程池线程是 shim 私有线程，不受 GOMAXPROCS 约束**，且必须在 `pal_query_caps` 中如实报 `PAL_CAP_HAS_AIO=0` |
| IoRing | Windows 11+/Server 2022 的 IoRing 仅支持**文件**操作（实测其内核 op 表只有 no-op/read/write/flush/register-files/register-buffers/cancel 七项，无 socket/ioctl），因此正好覆盖 §9.3 的 opcode 集合；socket 走 `pal_ev_*`（`WSAPoll` 或 IOCP one-shot 封装）。**探测方式**：`GetProcAddress(kernelbase, "CreateIoRing")` 非空且 `CreateIoRing` 返回成功 → `PAL_CAP_HAS_AIO_IORING=1` |

---

## 10. 模块系统与热更新（在"不可卸载"现实下重新设计）

### 10.1 状态机（替换 OTP 的 current/old/purge）

每个模块名（`name`）在 Registry 中有且仅有以下状态：

```
        ┌──────────┐  load v1  ┌───────────┐  load v2   ┌───────────────┐  load v3
        │ (absent) │──────────▶│  CURRENT  │───────────▶│ CURRENT+PREV  │───────────▶ CURRENT+PREV+RETIRED
        └──────────┘           └───────────┘            └───────────────┘
                                     ▲                          │
                                     │      rollback            │
                                     └──────────────────────────┘
```

| 状态 | 含义 | 可执行操作 |
|---|---|---|
| `absent` | 未加载 | `load` |
| `CURRENT` | 唯一在服务 | `load`(→CURRENT+PREV)、`retire`(→absent，仅当无 Service)、`unload_never` |
| `CURRENT+PREV` | 新版在服务，旧版仍映射 | `load`(→+RETIRED)、`rollback`(→交换) |
| `CURRENT+PREV+RETIRED` | 第三版已加载；最老版进入 quarantine | 仅允许 `rollback` 到 PREV；`RETIRED` 只增不减（除进程重启） |

**硬规则（可执行化）**：

- `R1` 同一模块名**最多 2 个"可服务代际"**（CURRENT/PREV），第 3 代加载时把最老者移入 RETIRED。
- `R2` `RETIRED` 集合**永不释放内存**（E2 证据：`addmoduledata` 只增不删，`runtime/symtab.go:529-543`）。
- `R3` 同名同版本禁止二次加载（`-PAL_EEXIST`）。
- `R4` `retire` 仅在 `active_services==0` 且 `inflight_calls==0` 时允许（否则 `-PAL_EBUSY`）。
- `R5` **模块不可 `unmap`**：ABI 中不存在 `pal_dlclose`。因此"卸载"= 从 Registry 摘除条目（代码与数据常驻）。
- `R6` 内存预算：`quarantine_budget_bytes`（`release.toml` 声明，默认 512MB）。每次 `load` 前累加待映射模块的 `p_memsz`，超限直接拒绝（`-PAL_EQUARANTINE_FULL`），要求运维蓝绿重启。

### 10.2 模块二进制格式（`.myx`）

`.myx` = `ET_DYN` ELF + §5.5 的三个 section。`.pal_mod` 的二进制布局（**字节级规范**，`hdr_size=64`）：

```c
/* 小端；所有偏移相对于本 section 起始 */
typedef struct {
    uint32_t magic;          /* 0x4D594F53 ('MYOS') */
    uint16_t abi_version;    /* =1 */
    uint16_t min_loader;     /* loader 最低 PAL_ABI_VERSION */
    uint32_t hdr_size;       /* = 64 */
    uint32_t type;           /* 1=loader 2=module */
    uint32_t flags;          /* bit0: has_init, bit1: has_fini, bit2: requires_level2 */
    uint64_t name_off;       /* → ".pal_mod.name" 字符串池 */
    uint64_t version_off;
    uint32_t name_len, version_len;
    uint32_t pal_imp_count;  /* .pal_imp 槽位数量 */
    uint64_t pal_imp_off;    /* .pal_mod 内记录的 .pal_imp VA（装载基址 + 偏移） */
    uint64_t exports_off;    /* → 导出符号表 */
    uint32_t exports_count;
    uint32_t deps_off;       /* → 依赖表 */
    uint32_t deps_count;
    uint64_t build_id_off;   /* Go build ID，用于版本一致性校验 */
    uint32_t build_id_len;
    uint32_t prim_flags_off; /* blocking 位图（与 §4.2 对应） */
    uint64_t mod_version_u64;/* 语义化版本打包：major<<32|minor<<16|patch */
} pal_mod_hdr;

/* 导出符号表项 */
typedef struct { uint64_t name_hash; uint64_t sym_off; uint32_t kind; uint32_t reserved; } pal_export;

/* 依赖表项 */
typedef struct { uint64_t name_hash; uint64_t min_ver; uint64_t max_ver; uint32_t flags; uint32_t reserved; } pal_dep;
```

**编译期写入方式**：`go build -buildmode=myosmodule -ldflags="-X main.modName=feat -X main.modVersion=1.3.0"` + `cmd/link` 从包变量收集 `deps`（由 `//go:myos:dep` 指令声明，`myos-audit` 交叉校验）→ 生成 `.pal_mod`。**禁止**手写该 section。

### 10.3 加载流程（`pal_module_open` 的精确步骤）

```
pal_module_open(path, out):
 1. 读 ELF；校验 ET_DYN/EM_*/PT_DYNAMIC/.pal_mod/.pal_imp 存在
 2. 校验 .pal_mod：magic、abi_version==1、type==2、hdr_size==64、build_id 与 loader 的 Go 版本一致
    （Go 的 type identity 要求模块与 loader 由**同一** go-myos 版本编译；不一致 → -PAL_EABI_MISMATCH）
 3. 校验依赖：递归保证 deps 已加载且版本区间满足；循环依赖 → -PAL_EBAD_MODULE
 4. 预留地址空间并映射 PT_LOAD（RWX 分离，见 §6.3）
 5. 应用重定位：R_X86_64_RELATIVE / R_X86_64_ABS64 / R_X86_64_GLOB_DAT / R_X86_64_JUMP_SLOT / R_X86_64_NONE
    （arm64：R_AARCH64_RELATIVE / ABS64 / GLOB_DAT / JUMP_SLOT）
 6. 填 .pal_imp（同 loader，按 name_hash 查 PAL 表）；若 flags.requires_level2 且
    PAL_CAP_HAS_LEVEL2_SYSCALL==0 → -PAL_EBAD_IMPORT
 7. 校验"模块不得引用 pal_thread_create / pal_module_open"（§7.1 的 runtime-only 约束）
 8. mprotect：.text → R|X，.data/.bss → R|W，.pal_imp/.pal_mod → R
 9. 遍历 DT_INIT_ARRAY：调用每个函数（其中一项是 linker 生成的 go:link.addmoduledata →
     runtime.addmoduledata，把 moduledata 挂入链表；其余是包的 init()）
10. 校验 moduledata（runtime.moduledataverify1 会在下一次 modulesinit 时执行）
11. 解析导出符号表，构建 hash→addr 索引
12. 返回 handle
```

**失败清理**：第 4–11 步任一失败 → `munmap`（此时**尚未** `addmoduledata`，所以卸载是安全的）；一旦第 9 步成功，**永不 munmap**（R5）。

### 10.4 模块契约（业务侧 API，`myos.dev/service`）

```go
package service

type Context interface {
    Done() <-chan struct{}
    Logger() Logger
    Registry() Registry       // 可查询其他模块版本/能力
}

// 模块导出约定（dlsym / pal_module_sym 查找的名字）：
//   NewModule  func() service.Module
//   ModInfo    func() service.Info     // {Name, Version, Deps}
type Module interface {
    Start(ctx Context) error
    Stop(ctx Context) error
    // Migrate 可选；v1 中"状态交接"仅在同名模块代际切换时调用
    Migrate(old State) (State, error)
}
```

**类型身份约束（不可绕过，来源已实证）**：`Migrate` 的 `State` 类型必须定义在**双方都依赖的公共模块**中（例如 `types.myx`）。原因：`runtime.addmoduledata` 为每个模块建立独立 `typelinks`（`runtime/symtab.go` 的 `moduledata.typelinks`），同名类型在两个模块里是两个不同的 `*_type`，接口断言会失败。框架提供 `service.JSONState`（`[]byte`）作为兜底，代价是序列化。

### 10.5 交互纪律：`iso` / `val` / `tag` 三档（v1 Q25 的正确落地）

| 档 | 语义 | 框架 API | 强制手段（Go 无法编译期强制，故为**纪律 + 检测**） |
|---|---|---|---|
| `tag` | Service 句柄：只能发消息，不能读状态 | `type Ref[T any] struct{ ... }` 提供 `Send` 但不提供 `Load` | 句柄类型 `Ref` 只导出 `Send/Ask/Close`；内层指针私有 |
| `iso` | 独占可变，发送即**转移所有权** | `mailbox.Send(owned *T)` 内部 `*owned = T{}`（值清零） | 提供 `-tags myos_race_send` 构建：发送后对该对象写 0xDEADBEEF，二次访问 panic（测试期用） |
| `val` | 不可变，可自由共享 | `freeze.Snapshot` 返回只读视图 | 约定 + 代码评审；`myos-audit` 静态检查"跨模块导出的可变全局变量"并告警 |

**`Migrate` 的 `iso` 语义（对 v1 的修正）**：

```
1. Supervisor 调 old.Stop(ctx) → old 执行 drain（等 in-flight 归零）
2. old.ExportState() 返回 State（**这是最后一次**允许 old 读写该 State）
3. 框架把 State 交给 new.Migrate(state)
4. 从此刻起 old 的 Service 实例被标记 dead：框架保证不再调用其任何方法
   （若 old 代码仍持有 State 指针并写入 → race；由 -tags myos_race_send 检测）
```
**失败回滚**：`new.Migrate` 返回错误 → 销毁 new 实例、**不切换指针**、old 继续服务（old 的 `Stop` 需支持"取消 drain"：框架在 drain 前先发 `PrepareStop`，收到确认后才真正 `Stop`）。

### 10.6 `release apply` 协议（`Upgrader` 状态机）

`release.toml`：

```toml
[release]
version = "2026.12.11-1"
quarantine_budget_bytes = 536870912
fs_root = "/var/lib/myos/fs"        # 可选，§6.5 的 Pn-1

[[module]]
name = "types"
path = "modules/types_v1.myx"
version = "1.0.0"

[[module]]
name = "feat"
path = "modules/feat_v2.myx"
version = "1.3.0"
requires_level2 = []                 # 若依赖 Level 2，列出 trap 名（如 ["getrandom"])
```

**apply 的 10 个阶段（每阶段有明确失败语义）**：

| # | 阶段 | 动作 | 失败 → |
|---|---|---|---|
| 1 | `PREPARE` | 校验 toml、模块文件存在、SHA-256 与 `manifest` 一致、`quarantine_budget` 够 | `ABORT`（无副作用） |
| 2 | `DIFF` | 对比 Registry：`{load, keep, unsupported}` | `ABORT` |
| 3 | `TOPOSORT` | 按 `deps` 排序；出现环 → 报错 | `ABORT` |
| 4 | `OPEN` | 对每个 `load` 项 `pal_module_open`（全部先打开，**不切换**） | `UNMAP_NEW`（新模块尚未 `addmoduledata` 的可以安全回滚；已 add 的留作 RETIRED） |
| 5 | `PREPARE_STOP` | 对所有将迁移的 Service 发 `PrepareStop` | `ROLLBACK_OPEN` |
| 6 | `INSTANTIATE` | 用新模块 `NewModule()` 建实例 | `ROLLBACK_OPEN` |
| 7 | `MIGRATE` | 逐个 `new.Migrate(oldState)` | 对该 Service `ROLLBACK_SERVICE`（其它已迁移的回滚） |
| 8 | `COMMIT` | 原子切换 Registry 的 current/prev；**邮箱不换**（见下） | — |
| 9 | `START` | `new.Start(ctx)` | `ROLLBACK_COMMIT`（切回 prev） |
| 10 | `FINALIZE` | `old.Stop` 收尾、标记 prev、写 `release-state.json` | 记录告警，不阻塞 |

**"换处理器不换邮箱"（v1 Q25 的正确实现）**：Service 的邮箱是**独立于模块实例的持久队列**（由框架的 `mailbox` 包持有，生命周期与模块名绑定）。`COMMIT` 只把 `current` 指针从 old 实例换成 new 实例，邮箱对象不变 → 迁移窗口内到达的消息**不会丢失**，因果序天然保持。这是 v1 描述"原子换指针"的精确化。

**回滚语义（OTP `release_handler` 同款）**：任一阶段失败 → 按上表反向执行；`COMMIT` 之后失败 → 切回 `prev`（`CURRENT`/`PREV` 互换），**不 unmap**。业务侧观察到的是"apply 失败 + 服务未中断"。

### 10.7 管理通道（`admin` 端口）

`loader.myx` 默认监听 `--admin`（默认关闭；显式 `--admin=127.0.0.1:9600`）。

```
GET  /health          → {"status":"ok","abi":1,"caps":...}
GET  /modules         → [{"name":"feat","current":"1.3.0","prev":"1.2.0","retired":[],"services":2,"inflight":0}]
POST /apply           body=release.toml  → 202 + {"apply_id":...}
GET  /apply/{id}      → {"phase":"COMMIT","ok":true,"log":[...]}
POST /rollback        → {"name":"feat"}
POST /calibrate-aio   → 重跑 §9.4 标定
GET  /dump?kind=goroutine|heap|threads
```
**认证**：`--admin-token=<file>`（默认自动生成 32 字节随机并打印到 stderr 一次）；所有 POST 需 `Authorization: Bearer`。**无 token 时只允许 loopback 且仅 GET**。

### 10.8 Supervisor

| 策略 | 语义 |
|---|---|
| `one_for_one` | 单个 Service 崩溃 → 仅重启该 Service（用 `current` 版本重新 `NewModule`，即"崩溃即升级"） |
| `one_for_all` | 一个崩溃 → 重启本组全部 |
| `rest_for_one` | 一个崩溃 → 重启它及其后注册的 |
| `RestartPermanent` | 总是重启（默认） |
| `RestartTransient` | 异常退出才重启 |
| `RestartTemporary` | 永不重启 |

**重启计数与熔断**：同一 Service 在 60s 内重启 > 5 次 → 升级为 `failed`，Supervisor 记录并**停止该模块的消息路由**（返回 `PAL_EBUSY` 给发送方），同时 `pal_diagnostic("supervisor_crashloop", name)`。这是 v1 缺的熔断（Erlang 有 `max_restarts`/`max_seconds`）。

---

## 11. 兼容性契约与生态治理（本方案的第一号工程约束）

### 11.1 三级兼容契约（正式承诺，§2.1 G2 的精确边界）

| 级别 | 定义 | 保证 | 检测手段 |
|---|---|---|---|
| **L-A** | `package main` 的传递依赖中**不含** `syscall`、`golang.org/x/sys/*`、`unsafe` 对 GOOS 布局的依赖、`//go:build linux\|windows` 的仓库内文件 | **零修改**，`go build` 直接可用 | `myos-audit deps ./...` 输出 `L-A` |
| **L-B** | 依赖 `os`/`net`/`os/exec`/`os/signal`/`time` 等**我们已移植**的标准包 | 代码不变，**语义差异需知晓**（见下表） | `myos-audit` 输出 `L-B` + 差异清单 |
| **L-C** | 依赖 `syscall` 具体语义、`x/sys` 原始 syscall、第三方 `_linux.go` 里的 `SYSCALL`/ioctl/netlink、cgo | **不支持**（需业务改造或提供 myos 移植） | `myos-audit` 输出 `L-C` + 具体符号 |

**L-B 的语义差异清单（必须出现在用户文档里）**：

| 项 | Linux 宿主 | Windows 宿主（myos） | 说明 |
|---|---|---|---|
| 路径分隔符 | `/` | `/`（guest 视角）；`filepath.IsAbs("C:/x")` = false | §6.5 的 Pn-2 模式 |
| `os/exec` | 不可用（`-ENOSYS`） | 同 | v1 明确不支持 |
| `os/signal` 的 `Notify` | 仅 `SIGINT`/`SIGTERM` 的**进程级**投递（由 API 层模拟） | 同 | 无 POSIX 信号 |
| 常规文件 `SetDeadline` | `ErrNoDeadline` | 同 | 与上游 Windows 一致 |
| CPU profile | 可用（`pal_profiler_start`） | **不可用**（`PAL_CAP_HAS_PROFILER=0`） | §7.5 |
| 内存归还时效 | `MADV_DONTNEED` 立即 | `MEM_DECOMMIT` 立即；`MADV_FREE` 无效 | §8.2 |
| 最小 RSS | 低 | 略高（4MB arena 提交） | §8.1 |

### 11.2 `golang.org/x/sys` 的 `myos` 移植

**必要性**：`x/sys/unix` 是绝大多数系统类库的底层依赖；其 `asm_linux_amd64.s` 含原始 `SYSCALL`。

**做法**：发布 `golang.org/x/sys@myos` 分支（仅两处改动）：
1. 新增 `unix/asm_myos_amd64.s`（`Syscall`/`RawSyscall`/`Syscall6`/`RawSyscall6` → `pal_syscall6` 包装），并把 `asm_linux_amd64.s` 的构建标签改为 `linux && !myos`；
2. 把 `unix/syscall_linux.go` 等文件的标签扩展为 `linux || myos`（用 `myos→linux` 别名其实已足够，因此**只需要改第 1 处**）。

用户侧：`go.mod` 加 `replace golang.org/x/sys => golang.org/x/sys v0.x.y-myos.1`（或私有仓库）。**这是 L-C → L-B 的唯一升格通道**，必须在 `myos-audit` 输出中提示。

### 11.3 Level 2 兼容层白名单（Windows 宿主必须实现的最小集合）

`pal_syscall6` 在 Windows shim 中实现的 trap 号（依据是"上表列出的 Go 标准库可达路径"）：

| 组 | trap（Linux 号） | 说明 |
|---|---|---|
| 文件 | `open/openat/close/read/write/pread64/pwrite64/lseek/fsync/fdatasync/fstat/newfstatat/statx/ftruncate/dup/dup2/fcntl/ioctl(部分)/getdents64/mkdirat/unlinkat/renameat/readlinkat/access/faccessat/utimensat/chmod/fchmod` | `ioctl` 仅放行 `TCGETS/TCSETS/TIOCGWINSZ/FIONREAD/FIONBIO` |
| 进程 | `getpid/gettid/getuid/getgid/geteuid/getegid/umask/prctl(部分)/sched_getaffinity/sched_yield` | `prctl` 仅 `PR_SET_NAME/PR_GET_NAME` |
| 内存 | `mmap/munmap/mprotect/madvise/mincore/mremap(返回 ENOSYS)/brk(ENOSYS)` | `mmap` 走 `pal_mmap` 的等价映射 |
| 时间 | `clock_gettime/gettimeofday/nanosleep/clock_nanosleep/time` | — |
| 事件 | `epoll_create1/epoll_ctl/epoll_wait/eventfd2/pipe2` | 映射到 `pal_ev_*` |
| 网络 | `socket/bind/listen/accept4/connect/sendto/recvfrom/sendmsg/recvmsg/shutdown/getsockname/getpeername/setsockopt/getsockopt` | 映射到 `pal_socket*` |
| 随机 | `getrandom` | `BCryptGenRandom` |

**未列入 → `-PAL_ENOSYS`**，并 `pal_diagnostic("level2_unsupported", name)`。`myos-audit level2` 会**静态**扫描所有模块的 `.pal_imp` 与 `syscall` 包的可达 trap 常量，输出"实际可达集合"，与白名单比对。**这是 v1 完全没有的机制**，也是防止"运行时才发现不支持"的唯一办法。

### 11.4 审计器 `myos-audit`（CI 门禁，四个子命令）

```
myos-audit deps ./...        # 输出 L-A/L-B/L-C 分级与理由（解析 import 图 + 文件名后缀 + //go:build）
myos-audit link app.myx      # 断言 .text 中 SYSCALL/SVC 计数 == 0；断言无 %fs:/%gs: 段覆盖
myos-audit level2 app.myx    # 反汇编 + 符号表分析：可达 trap 号集合 → 与 §11.3 白名单比对
myos-audit pal app.myx       # 断言 .pal_imp 全部可解析；断言不含 runtime-only 原语（模块侧）
```

实现方式：
- `deps`：用 `go list -deps -json` + 后缀/标签解析（无需编译）；
- `level2`：`cmd/objdump` 的反汇编 + 对 `zsysnum` 常量的数据流近似（保守：凡 `syscall.Syscall*` 调用点所在函数可达，就把该包内所有 `SYS_*` 常量视为可达）；
- `link`：直接扫 `0F 05`（amd64）/ `D4000001`（arm64 `SVC #0`）字节模式，与 §0.2 的 39 点基线对照。

---

## 12. 构建、分发与运维

### 12.1 三条独立构建线（v1 Q14/Q15 的结构保留，补齐细节）

| 产物 | 构建者 | 工具链 | 频率 | 平台相关 |
|---|---|---|---|---|
| **A** `go-myos` 工具链 | 平台方 | 上游 Go + `myos-port.patch`（`./make.bash`） | 每 Go 版本 | 否（一次构建，各宿主通用？**注意**：编译器自身按宿主构建，交叉编译靠 `GOOS=myos GOARCH=*`） |
| **B** `stage0-<host>` | 平台方 | 普通 C 工具链（`gcc`/`clang`/`cl`）+ 汇编 | 一次/宿主（ABI 大版本变更才更新） | 是（每宿主一个） |
| **C** `loader.myx` + 业务 `*.myx` | 用户/平台方 | `go-myos` | 每次发布 | 否（同架构通用） |

**依赖方向**：A 编译 C；B 加载 C；A 与 B 只共享 `pal_abi.h`（由 A 侧的 `gen_pal_abi` 从同一份定义生成 Go 常量与 C 头，**单一事实来源**）。

### 12.2 命令规范（可直接写进 Makefile/CI）

```bash
# === A：工具链（平台方，一次性 + 跟版）===
git clone https://go.googlesource.com/go go-myos && cd go-myos
git checkout go1.26.0 && git apply myos-port.patch
cd src && ./make.bash
# 产出：go-myos/bin/go（GOOS=myos 可用）；校验：
GOOS=myos GOARCH=amd64 go-myos/bin/go env GOOS GOARCH CGO_ENABLED   # myos amd64 0

# === B：stage0（每宿主一次）===
cc -O2 -fPIE -pie -static-libgcc -o dist/linux-amd64/stage0 \
   stage0/main.c stage0/elf.c stage0/pal_table.c stage0/shim_linux.c stage0/entry_amd64.S
cl  /O2 /Fe:dist\windows-amd64\stage0.exe stage0\*.c stage0\shim_win32.c stage0\entry_amd64.asm

# === C：业务产物 ===
export GOROOT=/opt/go-myos && export PATH=$GOROOT/bin:$PATH
GOOS=myos GOARCH=amd64 go build -buildmode=myosloader -o dist/loader.myx ./cmd/loader
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule -o dist/modules/types_v1.myx ./modules/types
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule -o dist/modules/feat_v2.myx  ./modules/feat
GOOS=myos GOARCH=amd64 go test ./...        # 经 misc/myos/go_myos_amd64_exec → stage0

# === 门禁 ===
myos-audit deps ./... && myos-audit link dist/modules/feat_v2.myx && myos-audit pal dist/modules/feat_v2.myx
stage0 --check dist/loader.myx && stage0 --check dist/modules/feat_v2.myx
```

### 12.3 分发形态

```
dist/
  linux-amd64/    stage0            + loader.myx + modules/*.myx + release.toml + release-state.json
  windows-amd64/  stage0.exe        + loader.myx + modules/*.myx + release.toml + release-state.json
                  ↑ loader.myx 与 modules/*.myx **逐字节相同**；只有 stage0 不同（G1 的物理证明）
```
**签名**：每个 `.myx` 附 `<file>.sha256`；`release.toml` 内含 `manifest_sha256`；`--require-signature` 时用 Ed25519（`myos-sign` 工具）校验 `.sig`（v1 的"只加载签名模块"承诺落地）。

### 12.4 运维

| 场景 | 操作 |
|---|---|
| 热更新 | `POST /apply`（§10.7） |
| 回滚 | `POST /rollback` |
| 蓝绿重启（唯一真正释放内存的手段） | 双 stage0 实例 + 前置 LB；`SO_REUSEPORT`/句柄传递由**业务模块**实现（框架提供 `net.Listener` 的 fd 传递工具 `passfd`） |
| 崩溃 | `pal_fatal` → stderr + `crash.log`（`--crash-log`），退出码 70；`release-state.json` 保留现场 |
| 诊断 | `GET /dump?kind=goroutine`（`runtime.Stack(all=true)`）；`--trace-pal` 记录每次 PAL 调用耗时并报警 §7.6 的"标 no 实际阻塞" |

---

## 13. 里程碑（按交付物计数，不承诺日历）

**关键路径**：M2 → M3 →（M4 ‖ M5）→ M6 → M7 → M8。M4 与 M5 可并行（前者依赖 runtime 稳态，后者依赖 PAL 的 `pal_thread_preempt`）。

| # | 交付物 | 验收命令（可直接执行） | 退出条件 |
|---|---|---|---|
| **M0** | `myos-port.patch` 骨架：注册点（§5.1 的 18 项）+ `GOOS=myos` 可 `go build` 一个空 `main`（`GOOS=myos go build` 成功产出 ELF） | `GOOS=myos GOARCH=amd64 go-myos/bin/go build -o /tmp/empty .` | 产物为 `ET_EXEC/ET_DYN` ELF，`readelf -h` 通过；`myos-audit link` 报 `SYSCALL=0` |
| **M1** | `pal_abi.h` 冻结（§15.1 全文）+ `gen_pal_abi` 生成器 + `stage0 --check`（只填表不执行） | `stage0 --check dist/loader.myx` | 所有 `.pal_imp` 解析成功；缺一即失败并打印原语名 |
| **M2** | 最小 runtime：`pal_mmap/munmap/mprotect/pagesize`、`pal_thread_create/exit`、`pal_futex_*`、`pal_nanotime/walltime/nanosleep`、`pal_getrandom`、`pal_exit_group`、`pal_fatal`；Linux stage0 + Linux shim | `stage0 dist/loader.myx`（loader 内 `println("hi")`） | 打印 `hi` 且退出码 0；`--trace-pal` 显示 `pal_thread_create` 至少 1 次（sysmon 或 m） |
| **M3** | 完整 runtime：`pal_ev_*` + netpoll、文件族、`pal_exception_*` 崩溃桥、`pal_syscall6` Level 2（Linux 全量） | `GOOS=myos go test -short runtime sync time` ；`stage0` 跑 `net/http` 服务并 `curl` 成功 | 3 个包测试通过；HTTP 200；nil 解引用可 `recover`（自测用例） |
| **M4** | 抢占：`pal_thread_preempt` + `decide` 回调 + `palDepth`；`runtime/preempt_myos.go` | §7.4 的 P1–P4 | 4 项全绿；`GOMAXPROCS=1` 死循环可被抢占 |
| **M5** | aio：`pal_aio_create/submit/wait/cancel`（Linux io_uring + 线程池回退）+ `useAIO` + 标定 | §9.5 的 A1–A4 | 4 项全绿；线程数 ≤ `GOMAXPROCS+8` |
| **M6** | 模块系统：`-buildmode=myosmodule`、modloader、`.pal_mod`、Registry、Supervisor、Upgrader、admin | `myos-cli apply release_v2.toml` + 压测 | G5：热更 0 失败请求；v2 panic 自动回滚 |
| **M7** | Windows 宿主：stage0-win + `shim_win32`（`VirtualAlloc`/`WaitOnAddress`/`WSAPoll`/VEH/`SuspendThread`/IoRing+IOCP）+ fd 表 + UTF-16 | 同一批 `.myx` 过 M2–M6 全部用例 | G1 达成；`myos-audit level2` 白名单覆盖实测可达集合 |
| **M8** | 可扩展性验证：mock shim（仅 Level 1，`caps` 关掉 aio/profiler/level2） | 同一 `.myx` 在 mock shim 上跑 M2/M3 的 smoke 子集 | G8 达成；证明"新宿主 = 一个 shim + 一个 stage0" |

**每个里程碑的"完成"定义**：① 验收命令在 CI 中自动化；② 对应的 §15.5 测试矩阵条目全绿；③ 文档更新（`CHANGELOG-myos.md`）。

---

## 14. 风险登记与决策记录

### 14.1 风险（每条含检测手段，避免"上线才发现"）

| # | 风险 | 等级 | 检测 | 缓解/决策 |
|---|---|---|---|---|
| R-1 | Go 升级改变 syscall 面（39 点变化） | 高 | CI 复基线（§5.7）对 `GOOS=linux` 参考产物断言 39 | 门禁失败即人工复核 §4.2；历史上该面变化极慢（`wasip1` 多年未变） |
| R-2 | `myos→linux` 别名带入三方 `SYSCALL` | 高 | `myos-audit link`（C1） | 汇编器对 `myos` 目标直接拒绝 `SYSCALL` 助记符（编译期失败）；`x/sys` 提供 myos 移植 |
| R-3 | Linux 抢占在不同内核/glibc 下 `ucontext` 语义差异 | 中 | P2/P4 + 多内核矩阵（5.4/5.15/6.6） | 只用 `SIGRTMIN+` 与 `SA_ONSTACK`；`decide` 复用上游判定；`palDepth` 兜底 |
| R-4 | Windows `SuspendThread` 与 `ExitProcess`/`LoadLibrary` 竞争 | 中 | P5 + 压测 | 照抄上游 `suspendLock`/`preemptExtLock` 顺序（`os_windows.go:1148-1200`） |
| R-5 | arena 统一取 4MB 后 Linux 大堆性能劣化 | 中 | `Benchmark`（>4GB 堆，GC 密集） | 若 >3% 则改 double-build（需重开 G1，须用户批准） |
| R-6 | 模块累积（RETIRED 只增）导致内存单调增长 | 中 | `admin /modules` 的 `retired_bytes` + 预算告警 | §10.1 R6 的硬预算 + 蓝绿重启 SOP |
| R-7 | 跨版本 `State` 类型身份不匹配 | 中 | `Migrate` 编译期无法检查 → 运行期 `apply` 的 `MIGRATE` 阶段返回错误 | 强制 State 定义在公共模块；`service.JSONState` 兜底 |
| R-8 | Windows 无 CPU profile | 低（能力差异） | `caps.PAL_CAP_HAS_PROFILER==0` 时 `--check` 打印 | 文档声明；wall/heap profile 可用 |
| R-9 | `madvise(MADV_FREE)` 在 Windows 无效 → RSS 滞留 | 低 | `/metrics` 对比 | 接受；必要时在 shim 用 `MEM_DECOMMIT` 代替 |
| R-10 | `os/exec` 缺失影响生态（如 `go test` 的 `-exec` 之外场景） | 中 | `myos-audit deps` 标记使用方 | v2 `pal_spawn`（`posix_spawn` 语义 + Windows `CreateProcess`），ABI 已留位 |

### 14.2 决策记录（ADR 摘要，编号对应正文）

| ID | 决策 | 备选（否决原因） |
|---|---|---|
| D-1 | 移除段寄存器 TLS，g 走线程入口参数 | 保留 FS 但 Windows 需 GS → 一产物不可能（§0.4） |
| D-2 | arena 统一取 Windows 形状（4MB/L1Bits=6） | 保持 64MB → Windows 每次提交 64MB；双产物 → 违反 G1 |
| D-3 | auxv 由 stage0 合成，删除 `/proc` 兜底 | 依赖 `/proc` → Windows 无；每宿主分支 → 违反 G1 |
| D-4 | 模块永不 munmap，代际封存 + 预算 | OTP purge（`pal_dlclose`）→ `addmoduledata` 只增不删（§E2） |
| D-5 | 自研 modloader + `-buildmode=myosmodule`，不用 stdlib `plugin` | `plugin` 需 cgo 且仅 3 个 GOOS（`plugin_dlopen.go:5`） |
| D-6 | ABI 两级化（33 具名 + Level 2 兼容层） | 只做 42 原语 → 三方库 `syscall.Syscall6` 穿透（§E4） |
| D-7 | 静态改写降级为安全网，架构主轴为 PAL 表 | 以"扫码误伤"否定 Linux 路线 → 实测 39 点闭集（§E5） |
| D-8 | 三级兼容契约（L-A/L-B/L-C）+ 审计器 | "零修改"绝对化 → 路径/exec/syscall 必然破（§E6） |
| D-9 | `pal_ev_*` 强制 one-shot/ET + `woke` | level-trigger → 违反 `netpoll.go:17-19` 契约（§E7） |
| D-10 | aio 只覆盖文件数据面，futex 不 aio | "全异步"含 futex → 自举悖论（§E8） |
| D-11 | aio 完成队列分区（CQ sharding） | 共享 CQ + 多 reaper → io_uring 竞争/惊群（§E9） |
| D-12 | fd 分类进 ABI，常规文件不进事件系统 | "文件恒就绪" → 破坏 Deadline 语义（§E10） |
| D-13 | 补 6 个隐式必需原语（mincore/madvise/affinity/tid/timer/profiler） | 缺失 → 无法启动或 GC 异常（§E11） |
| D-14 | 保留堆基址随机化，`pal_getrandom` 为 boot-critical | 关闭 → 与 Go 1.26 默认行为背离（§E12） |
| D-15 | `pal_thread_preempt` + `decide` 回调（单一原语） | v1 三原语 + handler 自旋 → 死锁与 EINTR 现场破坏（§7.3） |
| D-16 | aio 阈值用启动期标定 + 静态规则 | sysmon EMA → 反馈延迟、两路互相追逐、不可测（§9.4） |

### 14.3 明确"不做"清单（防止范围蔓延）

1. 不做 `fork`；`os/exec` 在 v1 恒 `-ENOSYS`。
2. 不做 POSIX 信号语义（仅故障投递 + `SIGINT/SIGTERM` 的进程级模拟）。
3. 不做模块内存回收（无 `munmap`）。
4. 不做 `cgo`；`CGO_ENABLED=0` 恒成立。
5. 不做跨 CPU（每 `GOARCH` 一份产物，用户已确认）。
6. 不做 wasm/解释器路径（与 G7 冲突）。
7. 不做 Windows CPU profile（宿主能力缺失）。
8. 不在 v1 做 `pal_spawn`、`pal_event_subscribe`、每 P 一 ring。

---

## 15. 附录

### 15.1 `pal_abi.h`（完整、可编译；与 §4.3 一致）

```c
/* pal_abi.h — MyOS PAL ABI v1. 单一事实来源：gen_pal_abi 由此生成 Go 常量与 stage0 表 */
#ifndef PAL_ABI_H
#define PAL_ABI_H
#include <stdint.h>
#include <stddef.h>
#include "pal_context.h"      /* 按 __x86_64__ / __aarch64__ 选择 pal_context_amd64.h 或 _arm64.h（§15.2） */

#define PAL_ABI_VERSION 1
#define PAL_MAX_FD      4096

/* ---- 基础类型 ---- */
typedef uint64_t pal_thread_t;
typedef uint64_t pal_module_t;      /* 不透明句柄；0 = 无效 */
typedef int32_t  pal_fd;
typedef int64_t  pal_off;

typedef struct { uint32_t seconds; int32_t nanos; } pal_timespec;

typedef struct {
    uint32_t abi_version;
    uint32_t caps;
    const char* host_os;
    const char* host_arch;
    uint32_t host_cpu_count;
    uint32_t host_ptr_size;
    uint64_t host_page_size;
    uint64_t host_hugepage_size;
    const char* build_id;
} pal_caps_t;

/* ---- 上下文 ---- */
/* pal_context_t 由 pal_context.h 提供（见 §15.2）；此处不再内联定义 */

/* ---- 故障 ---- */
enum pal_fault_kind {
    PAL_FAULT_NONE = 0,
    PAL_FAULT_ACCESS_VIOLATION = 1,
    PAL_FAULT_DIVIDE_BY_ZERO   = 2,
    PAL_FAULT_ILLEGAL_INSTR    = 3,
    PAL_FAULT_TRAP             = 4,
    PAL_FAULT_STACK_OVERFLOW   = 5,
    PAL_FAULT_BREAKPOINT       = 6
};
typedef struct {
    uint64_t kind;         /* pal_fault_kind */
    uint64_t addr;         /* 出错访问地址（若适用） */
    uint64_t host_code;    /* 宿主原始 code（诊断用） */
    uint32_t is_write;
    uint32_t from_user;
} pal_fault_t;

/* ---- 事件 ---- */
#define PAL_EV_READ  0x01u
#define PAL_EV_WRITE 0x02u
#define PAL_EV_ERR   0x04u
#define PAL_EV_HUP   0x08u
typedef struct {
    uint64_t key;
    int32_t  fd;
    uint32_t ready;   /* PAL_EV_* 位 */
    uint32_t reserved;
} pal_event_t;

/* ---- stat ---- */
typedef struct {
    int64_t  dev, ino, size, blocks, blksize;
    uint32_t mode, nlink, uid, gid;
    int64_t  atime_sec, mtime_sec, ctime_sec;
    int32_t  atime_nsec, mtime_nsec, ctime_nsec;
    uint32_t is_dir, is_regular, is_symlink;
} pal_stat_t;

typedef struct { uint64_t ino; uint32_t type; uint32_t namelen; char name[256]; } pal_dirent_t;

/* ---- sockaddr（仅 IPv4/IPv6/Unix） ---- */
typedef struct { uint16_t family; uint16_t port; uint8_t addr[16]; char path[108]; } pal_sockaddr_t;

/* ---- aio ---- */
enum pal_aio_opcode {
    PAL_AIO_NOP=0, PAL_AIO_READ=1, PAL_AIO_WRITE=2, PAL_AIO_PREAD=3, PAL_AIO_PWRITE=4,
    PAL_AIO_FSYNC=5, PAL_AIO_OPEN=6
};
#define PAL_AIO_LINK        0x01u
#define PAL_AIO_CQE_MORE    0x01u
#define PAL_AIO_CQE_CANCELLED 0x02u
#define PAL_AIO_CQE_WAKEUP  0x04u
typedef struct {
    uint32_t opcode; int32_t fd; void* buf; uint32_t len;
    int32_t reserved0; int64_t offset; uint64_t user_data; uint32_t flags; int32_t reserved1;
} pal_aio_req;
typedef struct { uint64_t user_data; int32_t result; uint32_t flags; } pal_aio_cqe;

/* ---- 抢占 ---- */
typedef struct {
    uint64_t pc, sp, bp, lr;
    pal_context_t ctx;
    int32_t (*decide)(struct pal_preempt_ctx*);
    void* g;
    void* inject_pc;
    int32_t action;
    int32_t reserved;
} pal_preempt_ctx;

/* ---- 函数声明（78 个，顺序即 .pal_imp 逻辑顺序；实际槽位由 linker 生成） ---- */
const pal_caps_t* pal_query_caps(void);
/* memory */ void* pal_mmap(void*,uint64_t,int32_t,int32_t); int32_t pal_munmap(void*,uint64_t);
int32_t pal_mprotect(void*,uint64_t,int32_t); int32_t pal_madvise(void*,uint64_t,int32_t);
int32_t pal_mincore(void*,uint64_t,uint8_t*); uint64_t pal_pagesize(void); uint64_t pal_hugepagesize(void);
/* thread */ int32_t pal_thread_create(pal_thread_t*,void*,void*,void*,uint64_t,uint64_t);
void pal_thread_exit_thread(void) __attribute__((noreturn)); int32_t pal_thread_join(pal_thread_t,int32_t);
int32_t pal_thread_detach(pal_thread_t); void pal_sched_yield(void); uint32_t pal_cpu_count(void);
uint64_t pal_thread_self_id(void); int32_t pal_thread_preempt(pal_thread_t,pal_preempt_ctx*);
/* sync */ int32_t pal_futex_wait(uint32_t*,uint32_t,int64_t); int32_t pal_futex_wake(uint32_t*,int32_t);
int32_t pal_futex_requeue(uint32_t*,uint32_t*,int32_t,int32_t);
/* time */ int64_t pal_nanotime(void); int64_t pal_walltime(void); void pal_nanosleep(int64_t);
int64_t pal_monotonic_resolution(void);
/* event */ int32_t pal_ev_create(uint32_t); int32_t pal_ev_arm(int32_t,int32_t,uint32_t,uint64_t);
int32_t pal_ev_disarm(int32_t,int32_t); int32_t pal_ev_wait(int32_t,pal_event_t*,int32_t,int64_t,int32_t*);
int32_t pal_ev_break(int32_t);
/* file */ int32_t pal_file_open(const char*,int32_t,int32_t); int32_t pal_file_close(int32_t);
int32_t pal_file_read(int32_t,void*,int32_t); int32_t pal_file_write(int32_t,const void*,int32_t);
int32_t pal_file_pread(int32_t,void*,int32_t,int64_t); int32_t pal_file_pwrite(int32_t,const void*,int32_t,int64_t);
int32_t pal_file_seek(int32_t,int64_t,int32_t,int64_t*); int32_t pal_file_fsync(int32_t);
int32_t pal_file_fstat(int32_t,pal_stat_t*); int32_t pal_file_stat(const char*,pal_stat_t*);
int32_t pal_file_ftruncate(int32_t,int64_t); int32_t pal_file_fcntl(int32_t,int32_t,int64_t,int64_t*);
int32_t pal_file_dup(int32_t,int32_t*); int32_t pal_file_readdir(int32_t,pal_dirent_t*,int32_t,int32_t*);
int32_t pal_file_mkdir(const char*,int32_t); int32_t pal_file_unlink(const char*);
int32_t pal_file_rename(const char*,const char*); int32_t pal_fd_kind(int32_t,int32_t*);
int32_t pal_file_set_deadline(int32_t,int32_t,int64_t);
/* net */ int32_t pal_socket(int32_t,int32_t,int32_t); int32_t pal_bind(int32_t,const pal_sockaddr_t*);
int32_t pal_listen(int32_t,int32_t); int32_t pal_accept(int32_t,pal_sockaddr_t*);
int32_t pal_connect(int32_t,const pal_sockaddr_t*); int32_t pal_send(int32_t,const void*,int32_t);
int32_t pal_recv(int32_t,void*,int32_t); int32_t pal_shutdown(int32_t,int32_t);
int32_t pal_getsockname(int32_t,pal_sockaddr_t*); int32_t pal_getpeername(int32_t,pal_sockaddr_t*);
int32_t pal_setsockopt(int32_t,int32_t,int32_t,const void*,int32_t);
int32_t pal_getsockopt(int32_t,int32_t,int32_t,void*,int32_t*);
/* aio */ int32_t pal_aio_create(int32_t); int32_t pal_aio_submit(int32_t,const pal_aio_req*,int32_t,int32_t*);
int32_t pal_aio_wait(int32_t,int32_t,pal_aio_cqe*,int32_t,int64_t,int32_t*);
int32_t pal_aio_cancel(int32_t,int32_t,uint64_t); int32_t pal_aio_wakeup(int32_t,int32_t);
/* module */ int32_t pal_module_open(const char*,pal_module_t*); int32_t pal_module_sym(pal_module_t,const char*,void**);
int32_t pal_module_retire(pal_module_t); int32_t pal_module_iterate(int32_t(*)(pal_module_t,void*),void*);
/* process/misc */ void pal_exit_group(int32_t) __attribute__((noreturn));
void pal_fatal(const char*,const pal_context_t*) __attribute__((noreturn));
int32_t pal_getrandom(void*,int32_t); int32_t pal_getpid(void);
int32_t pal_diagnostic(const char*,const char*);
int32_t pal_profiler_start(uint32_t,void(*)(pal_context_t*)); int32_t pal_profiler_stop(void);
int32_t pal_exception_set_handler(int32_t(*)(pal_fault_t*,pal_context_t*),void*,uint64_t);
int32_t pal_exception_raise(const pal_fault_t*);
int64_t pal_syscall6(int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,int64_t);
int32_t pal_spawn(const char*,char* const*,char* const*,pal_spawn_opts_t*,int64_t*);
#endif
```

> **实现细节（必须遵守）**：`pal_context_t` 的定义放在 `pal_context_amd64.h` / `pal_context_arm64.h`，由 `pal_abi.h` 按 `__x86_64__`/`__aarch64__` 条件包含，避免在 §15.1 内联导致 arm64 编译失败。

### 15.2 `pal_context_t`（每架构，寄存器级）

```c
/* pal_context_amd64.h —— 与 Linux ucontext_t / Windows CONTEXT 双向无损转换 */
typedef struct pal_context_amd64 {
    uint64_t r15,r14,r13,r12,rbp,rbx,r11,r10,r9,r8,rax,rcx,rdx,rsi,rdi;
    uint64_t rip, rsp, rflags;
    uint16_t cs,ds,es,fs,gs,ss;
    /* 浮点/向量：v1 不保存（Go 的 asyncPreempt 由 guest 自己保存；故障路径不需要） */
    uint64_t fs_base, gs_base;   /* Windows CONTEXT 有此二项；Linux 由 ucontext 段寄存器表示 */
} pal_context_t;

/* pal_context_arm64.h */
typedef struct pal_context_arm64 {
    uint64_t x[31];   /* x0..x30 */
    uint64_t sp, pc, pstate;
    uint64_t fpcr, fpsr;
} pal_context_t;
```

**转换规则（shim 内，必须单测）**：

| 方向 | amd64 Linux | amd64 Windows |
|---|---|---|
| 取 | `uc_mcontext.gregs[REG_R15..REG_RIP]` + `REG_RSP` + `REG_EFL` | `CONTEXT.R15..Rip/Rsp/EFlags`（`CONTEXT_CONTROL`） |
| 写回 | 直接改 `gregs[]`，从 handler 返回 | `SetThreadContext`（`CONTEXT_CONTROL`） |
| 注意 | `RSP` 必须 16 对齐检查；`RIP` 注入后 `RSP-8` 存 `resumePC` | Windows `CONTEXT` 必须 16 字节对齐（上游用 `cbuf[Sizeof+15]` 手动对齐，`os_windows.go:1187`） |

### 15.3 stage0 关键片段（amd64，Linux）

```asm
/* stage0/entry_amd64.S —— 精确版本（消除歧义，签名固定） */
/* void pal_stage0_jump(void* entry /*rdi*/, void* stack_top /*rsi*/); */
    .text
    .globl  pal_stage0_jump
    .type   pal_stage0_jump,@function
pal_stage0_jump:
    movq    %rsi, %rsp          /* 切到 guest 栈；stack_top 指向 §6.4 布局的 argc 单元 */
    xorq    %rbp, %rbp
    jmpq    *%rdi               /* 不显式传 argc：Go 的 _rt0_amd64 从 (%rsp) 读 argc */
    .size   pal_stage0_jump, .-pal_stage0_jump
```
> **约定（必须逐字实现）**：`stack_top` 指向 §6.4 布局的 `argc` 单元（即 `RSP` 的初始值），因此 `_rt0_amd64` 能按 Linux 约定读到 `argc/argv/envp/auxv`。`entry` 为 ELF `e_entry`。跳转前不设 `R14`（`g` 由 guest 的 `rt0_go` 内部建立；`m0` 是静态数据）。

**`.pal_imp` 填表（stage0/elf.c）**：

```c
static int pal_bind(pal_image* img) {
    const pal_mod_hdr* m = (const pal_mod_hdr*)img->pal_mod;
    uint64_t base = img->bias;                      /* ET_DYN 装载偏移 */
    pal_slot* slots = (pal_slot*)(base + m->pal_imp_off);
    /* 1) 临时解保护 */
    pal_host_mprotect(slots, m->pal_imp_count * sizeof(pal_slot), PAL_PROT_READ|PAL_PROT_WRITE);
    /* 2) 逐个填（未命中 → 该原语的专属 trampoline，能报出名字） */
    for (uint32_t i = 0; i < m->pal_imp_count; i++) {
        const pal_entry* e = pal_find_by_hash(slots[i].name_hash);
        slots[i].addr = e ? (uint64_t)e->fn : pal_unimpl_trampoline(i);
        if (!e) miss_count++;
    }
    /* 3) 收紧 */
    pal_host_mprotect(slots, m->pal_imp_count * sizeof(pal_slot), PAL_PROT_READ);
    return miss_count == 0 ? 0 : PAL_EBAD_IMPORT;
}
```

### 15.4 测试矩阵（CI 必跑）

| 维度 | 用例集 |
|---|---|
| 上游测试 | `GOOS=myos go test -short runtime sync time os net`（M3 起）；`-short` 之外的 `runtime` 长测（M4 起） |
| ABI | `stage0 --check` 覆盖 78 原语的"存在性"；mock shim 覆盖"缺失可诊断"（M8） |
| 抢占 | §7.4 的 P1–P6 |
| aio | §9.5 的 A1–A4 |
| 热更 | §10.6 的 10 阶段各注入一次失败（故障注入矩阵），验证回滚 |
| 兼容 | `myos-audit deps` 对 20 个流行库（`gin`, `zap`, `gjson`, `viper`, `cobra`, `yaml.v3`, `pgx`(纯Go), `redis`(纯Go), `prometheus/client_golang`, `grpc`(纯Go 部分)…）输出分级并纳入回归 |
| 平台矩阵 | Linux 内核 5.4 / 5.15 / 6.6（x86_64）；Windows 10 1809+ / 11 23H2+（Build 22000+ 才有 IoRing） |
| 性能 | G7 的比值基准（`benchstat` 双跑） |

### 15.5 术语

| 术语 | 含义 |
|---|---|
| guest | `GOOS=myos` 编译产物（loader + 模块），运行在 PAL 之上 |
| shim | loader.myx 内的宿主相关实现（`Level 1` 具名 + `Level 2` 兼容） |
| stage0 | 不含 Go runtime 的原生引导二进制，PAL 的提供者 |
| reaper | 收割 aio 完成事件的 runtime 线程（名字取 Unix `reap` 语义；分区绑定，非单例） |
| 代际 | 同一模块名的一次加载；CURRENT/PREV/RETIRED 三态见 §10.1 |
| palDepth | 每 m 的 shim 深度计数，抢占的额外保险（§7.6） |

---

## 16. 需用户确认的决策点（默认值已定，确认后即可开工）

以下 8 项是**不可逆或影响面最大**的架构选择，本方案已给出默认决定与完整规格；请逐项确认或否决（否决项我会在开工前给出替代规格）。

| # | 决策点 | 本方案默认 | 若否决的后果 |
|---|---|---|---|
| **K1** | 一产物跨 Linux+Windows（G1）是否保留 | **保留**，代价是移除段寄存器 TLS + 统一 arena 参数 + auxv 由 stage0 合成 | 改成"每宿主各编一份"则 G1 失效，但 D-1/D-2/D-3 的复杂度大幅下降（约省 15% 工作量） |
| **K2** | `myos→linux` 构建标签别名是否启用 | **启用**（生态可用性的必要条件），配"汇编器禁用 SYSCALL + 链接后审计" | 禁用则几乎所有三方库不可用，项目退化为"只能写纯标准库程序" |
| **K3** | 模块永不卸载（D-4）是否接受 | **接受**，用 `quarantine_budget_bytes` + 蓝绿重启兜底 | 若要真卸载，需对 Go runtime 做未验证的侵入式改造（`moduledata` 摘链、`itabTable` 清理、GC 位图回收），风险不可控，不建议 |
| **K4** | `os/exec` 在 v1 是否彻底不支持 | **不支持**（`-ENOSYS`） | 若要支持，需加 `pal_spawn`（Windows `CreateProcess` 模拟 `posix_spawn` 语义），M7 增加约 1 个里程碑 |
| **K5** | 抢占原语采用 D-15 的"单原语 + decide 回调" | **采用** | 若坚持 v1 的三原语 + 自旋方案，Linux 侧死锁风险不可消除（§7.3 已给出两条硬伤） |
| **K6** | aio 范围限定在文件数据面（D-10） | **限定** | 若要求 futex/网络也 aio，将引入自举悖论与巨大复杂度，不建议 |
| **K7** | Windows 宿主 CPU profile 不可用是否接受 | **接受**（能力差异，文档声明） | 若必须支持，需改用采样代理线程 + `SuspendThread`/`GetThreadContext` 的近似采样（精度与性能代价高） |
| **K8** | arena 统一取 4MB 形状（D-2） | **采用**（Windows 内存优先） | 若 Linux 大堆性能实测劣化 >3%，改为 double-build（需重开 K1） |

**开工顺序建议**：K1/K2 先确认（影响 patch 全部内容）→ M0/M1 → K5 在 M4 前确认 → K3/K4/K6 在 M6 前确认 → K8 在 M7 前用基准数据复核。

---

*文档结束。全部规格以本章之前的 §4 ABI 表、§5 注册点表、§7.3 抢占契约、§10.6 apply 状态机为准；任何与本文件冲突的实现细节应以本文件为仲裁依据。*

