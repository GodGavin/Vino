# MyOS 最终交付方案 v3.1（最小 fork / 最大复用版）

**在 v3 架构更正的基础上，按"尽可能少自行实现、尽最大可能复用原生代码"原则重做的最简落地方案**

> 本文替代 v3 的 §2（产物模型）、§4.3（文件清单）、§5（PAL 规格）、§9.3（Level 2 定位）、§14（决策点）。
> **v3 的 §0（更正声明）、§6（模块加载器）、§7（模块系统）、§8（I/O 模型）、§9.1/§9.2/§9.4/§9.5、§13 保持有效。**
> 基线仍为 `go1.26.0`（源码 + 反汇编实测）。

---

## 0. 三条被修正的认识（对应用户提出的三个问题）

| # | 问题 | 结论 | 本版的处理 |
|---|---|---|---|
| Q1 | hostloader 是原生 Go 程序吗？ | **不是"原生 Go"，是"用 go-myos fork 编译、目标为宿主原生 GOOS 的二进制"** | §1：hostloader 由 fork 提供 `myos.dev/loader` SDK 与 `runtime` 稳定导出包装，用户用 go-myos 以 `GOOS=linux\|windows` 编译 |
| Q2 | `std.myx` 到底解决什么、能否减少改动、能否适应 Go 版本变动 | **能，而且它把"标准库移植"从"改写"降级为"零改写"**：`std.myx` 里几乎 100% 是**上游 linux/unix 源码原样编译**，只在最底层 3 条汇编 + 9 个桥函数换成 PAL | §2：逐层论证"为什么 std.myx 让版本迁移只需 0 行标准库改动" |
| Q3 | PAL 与二者的关系 | **PAL = myos 这个 GOOS 的"系统调用指令"**，被替换的只有两处不可再降的抽象点；其余（运行时、绝大多数标准库）全部复用 | §3：三方关系图 + 15 个原语 + 不可降点的证明 |
| P | 重要原则：最小自行实现 | **落地为硬指标**：fork 改动 **525 行**、生成物 0 份、自研运行时 0 行、自研标准库 ~0 行；重量级工作全部移到"与 Go 版本无关"的宿主侧 SDK | §4：patch 预算表 + 每版本 rebase 流程 |

---

## 1. hostloader：由 go-myos 编译的宿主原生二进制

### 1.1 它是什么（精确定义）

```
hostloader = go-myos 以 GOOS=<宿主> GOARCH=<宿主> 编译出的普通可执行文件
             ├─ 宿主原生 Go 运行时（linux: FS+epoll；windows: GS+IOCP）
             ├─ 宿主原生标准库（hostloader 自身编排代码用的 fmt/os/net/http…）
             ├─ myos.dev/loader SDK：
             │    ├─ PAL 实现（Linux: syscall 透传 / Windows: Win32 + Linux syscall 仿真）
             │    ├─ 纯 Go 模块加载器（ELF 映射、重定位、双命名空间符号解析）
             │    ├─ Registry / Supervisor / Upgrader / admin
             │    └─ pal 导出表（供模块解析 pal_* 符号）
             └─ 用户编排 main（import SDK，写加载顺序/灰度/策略）
```

**它为什么必须用 fork 编译（而不是上游 Go）**——三个不可绕过的理由：

| # | 理由 | 证据/后果 |
|---|---|---|
| H1 | 需要 `runtime` 的**稳定签名导出**：`lastmoduleinit`（模块注册）、`doInit`（跑模块 init）、`modulesinit`（重建 activeModules）、`moduledataverify` | `runtime/plugin.go:12` 的 `plugin_lastmoduleinit` **签名含未导出类型 `*initTask`**；用 `//go:linkname` 到上游版本跨版本必碎（v3 R-A）。fork 中新增 `runtime/plugin_for_myos.go` 导出稳定包装（~50 行），把易碎点消掉 |
| H2 | 需要让 `pal_*` 成为**宿主可导出符号**，且与模块侧 `//go:linkname` 名字一致 | 模块的 `syscall` 需要引用 `pal_syscall6`；上游 Go 无此符号体系。fork 统一生成"名字→签名"表（§3.3） |
| H3 | 需要 `-buildmode=myosmodule`（模块侧）与模块加载器依赖的内部常量/布局 | 见 v3 §4.1；`moduledata` 布局、`pcHeader`、`pluginpath` 的写入点在 `cmd/link` 内 |

**结论**：hostloader 是"宿主原生目标的 fork 产物"，**不是**"原生 Go 能直接编出来的东西"。上游 Go 只能编出它的"外壳"，缺 H1/H2 两处胶水。

### 1.2 用户如何定制它（这是"用户可自行定制 hostloader"的落地形态）

```bash
# 平台方发布：go-myos 工具链 + myos.dev/loader SDK（作为普通 Go module 分发）
# 用户侧（在自己的仓库）：
export PATH=/opt/go-myos/bin:$PATH
GOOS=linux   GOARCH=amd64 go build -o dist/linux-amd64/hostloader    ./cmd/hostloader
GOOS=windows GOARCH=amd64 go build -o dist/windows-amd64/hostloader.exe ./cmd/hostloader
```

```go
// cmd/hostloader/main.go —— 用户的编排代码（这就是"可定制"的全部内容）
package main

import (
    "myos.dev/loader"          // 平台 SDK：PAL + 加载器 + Registry/Supervisor
    _ "myos.dev/loader/stdexport" // 保证 runtime 导出包装可达（H1）
)

func main() {
    l := loader.New(loader.Options{
        FSRoot: "/var/lib/myos/fs", AdminAddr: "127.0.0.1:9600",
        AioShards: 4, ModuleDir: "dist/modules",
    })
    defer l.Close()

    l.MustLoad("dist/std.myx")                  // 唯一标准库实例
    sup := l.Supervisor(loader.OneForOne)
    sup.Add("feat", "feat_v1.myx", loader.RestartPermanent)
    sup.Add("db",   "db_v1.myx",   loader.RestartTransient)
    l.Watch(l.Options.ModuleDir, l.ApplyOnChange)
    l.Run()
}
```

**定制能力**（都在 SDK 层，不需要用户碰 fork）：加载顺序、条件加载（按 caps/硬件）、灰度（v1/v2 并行）、签名校验、热更策略、`loader.Options.Override`（用 Go 函数覆盖任一 `pal_*` 以适配特殊宿主）。

---

## 2. `std.myx`：它是什么、为什么能大幅减少实现量、为什么能扛住 Go 版本变动

### 2.1 先讲清"为什么需要一个共享的标准库"

三个事实共同决定：

| 事实 | 证据 | 推论 |
|---|---|---|
| 模块**不含** Go 运行时 | v3 §4.1（`DynlinkingGo` + `-myshared` 使未提供的包成为 `SDYNIMPORT`） | 模块的 `runtime.*` 由宿主提供 |
| 若每个模块自带一份 `os`/`net`，则同名类型跨模块**不互操作** | Go 的 type identity 由 `*_type` 地址决定；`runtime/plugin.go:51-56` 的 `pkghashes` 只校验版本、不合并类型 | 跨模块传 `*http.Client`、实现同一 `http.Handler`、共享 `context.Context` 全部失败 |
| 若模块的 `os`/`net` 用**宿主原生**版本，则行为被宿主污染 | Windows 宿主的 `syscall.Read` 与 Linux 签名/常量不同；`os.PathSeparator`/`fd 语义`/`filepath` 全不同 | 同一 `.myx` 在两宿主行为不一致 → G1（跨宿主）失效 |

→ **必须有且仅有一份"myos 的标准库"**，位置由 `std.myx` 承担。这是 `std.myx` 存在的**唯一原因**（不是架构装饰）。

### 2.2 `std.myx` 里到底装了什么

| 内容 | 是否在 `std.myx` | 说明 |
|---|---|---|
| `os`、`net`、`syscall`、`internal/poll`、`internal/syscall/unix` | ✅ | 标准库的 OS 交互层 |
| `time`、`crypto/rand`、`internal/chacha8rand` 的熵获取 | ✅ | 走同一个 syscall/PAL 层 |
| 全部纯计算包（`fmt`、`encoding/*`、`sort`、`math`、`regexp`、`crypto/*`、`compress/*`…） | ✅（**原样上游代码**） | 放进来是为了"共享一份、跨模块类型可互操作"，不是因为需要改 |
| Go 运行时 `runtime` / `internal/runtime/*` | ❌ | 由 hostloader 提供（宿主原生） |
| 业务/第三方库 | ❌ | 编进各自模块；**若需跨模块共享类型，必须也放进共享模块**（见 §2.5 规则） |
| `myos.dev/pal`（`pal_*` 的 `//go:linkname` 声明） | ✅（很小，~30 行） | 模块侧唯一与宿主耦合的接口 |

### 2.3 关键：`std.myx` 里**几乎没有一行是"我们写的"**

这是本节的核心。要做到"最小自行实现"，必须让 `GOOS=myos` 的标准库**直接复用上游 linux/unix 源码**，只在不可再降的两处替换。逐层证明：

**层 1 —— `syscall` 包（6,113 行 linux/amd64 实现）：整包复用**

| 事实（本次实测） | 数值/出处 | 结论 |
|---|---|---|
| `syscall/asm_linux_amd64.s` 只有 **3 个** `TEXT` 函数 | `rawVforkSyscall`(:15)、`rawSyscallNoError`(:38)、`gettimeofday`(:49) | 只需替换这 3 个 |
| `zsyscall_linux_amd64.go`（1,642 行）只是"调 `RawSyscall6`"的生成物 | 35 处 `RawSyscall6/Syscall6` 调用 | **一行都不用改** |
| `syscall_linux.go` 的 `Syscall/RawSyscall/Syscall6` 都收敛到 `RawSyscall6` | `:63`、`:95` | 只需 `RawSyscall6` 指向 PAL |

→ `myos` 的 `syscall` 包 = **上游 linux 包原样编译** + 新增 `asm_myos_amd64.s`（~50 行，3 个函数实现为 `CALL [pal_syscall6]`）。

**层 2 —— `os` / `net` / `internal/poll`：整包复用（除事件桥）**

| 文件 | 行数 | 复用性 |
|---|---|---|
| `internal/poll/fd_unix.go` | 743 | ✅ 原样（只调 `syscall.*`，实测 67 处） |
| `internal/poll/fd_poll_runtime.go` | 180 | ⚠️ **事件桥**，需替换（见层 3） |
| `os/file_unix.go`、`dir_unix.go`、`stat_unix.go`、`exec_posix.go` | — | ✅ 原样 |
| `net/fd_unix.go`、`sock_posix.go`、`interface_*` | — | ✅ 原样 |
| `os/exec` | — | ✅ 原样；`syscall.ForkExec` 在 PAL 下返回 `ENOSYS`，`os/exec` 自然报错，**不需要改代码** |

**层 3 —— 事件桥（唯一必须替换的标准库内部点）**

`internal/poll` 与 `runtime` 之间有 **9 个** linkname 桥（`runtime/netpoll.go:213-451` 实测）：

```
runtime_pollServerInit / isPollServerDescriptor / pollOpen / pollClose / pollReset
pollWait / pollWaitCanceled / pollSetDeadline / pollUnblock
```

**为什么不能直接用宿主 runtime 的这 9 个函数**：它们以 **fd 数值** 为参数，而 fd 在 Windows 宿主上必须是"宿主的 HANDLE"，与我们要求的"`0/1/2` 为标准流、其余为虚拟 fd、且跨宿主语义一致"冲突（HANDLE 值形态不受控，`GetStdHandle` 也可能是 12 这样的值）。因此模块侧必须把这 9 个桥换成抽象事件接口：

→ 新增 `internal/poll/fd_poll_myos.go`（~150 行，9 个桥 + `pollDesc` 的 myos 版），调用 PAL 的 5 个事件原语。

**层 4 —— 运行时：0 行**

模块不含运行时（v3 §4.1），所以**没有** `os_myos.go`、`sys_myos_*.s`、`mpreempt_myos.go`。

### 2.4 结论：`std.myx` 的实现量 = 非复用部分的总和

| 项 | 行数 | 性质 |
|---|---|---|
| `syscall/asm_myos_amd64.s` | ~50 | 3 个函数 |
| `syscall/asm_myos_arm64.s` | ~55 | 3 个函数 |
| `syscall/pal_myos.go`（linkname 声明） | ~30 | 声明 |
| `internal/poll/fd_poll_myos.go` | ~150 | 9 桥 + pollDesc |
| `runtime/plugin_for_myos.go`（**hostloader 用**，非 std.myx） | ~50 | 稳定导出包装 |
| GOOS/`myosmodule` 注册与 buildmode 改动 | ~200 | 一次性 |
| **合计 fork 改动** | **≈ 525 行** | 其中"标准库"仅 ~230 行 |
| 需重写的标准库既有代码 | **0 行** | 全部复用上游 linux/unix 源码 |
| 需重写的运行时 | **0 行** | 不在 guest 内 |

> 对比 v2：v2 需要"运行时 port 2,500 行 + 3 个汇编 + 抢占 + 异常桥 + TLS 改造 + arena 决策 + 23 个 `&& !myos`"。v3.1 是 **525 行、零重写**。

### 2.5 它如何适应 Go 版本变动（这是你关心的第二问的核心）

**版本迁移只需做 4 件事，且都不涉及"重新实现标准库"**：

| 步骤 | 动作 | 自动化程度 |
|---|---|---|
| S1 | `git rebase` 525 行的 patch 到新 tag | `myos-port.patch` 按文件分组（注册点/asm/poll/runtime 导出），冲突面 < 10 个文件 |
| S2 | 跑 §5 的**结构断言测试**：确认 9 个事件桥的函数名/签名未变、`plugin.lastmoduleinit` 签名未变、`syscall` 的 3 个 asm 符号未变、`zsyscall` 生成物仍是"调 RawSyscall6" | 脚本化；失败即定位到具体文件（不是全树 diff） |
| S3 | 若上游把新的 OS 交互塞进标准库（如某包新增 `os_linux` 专有调用），`myos-audit` 会因"新增未定义符号"在 `check-imports` 阶段报错 → 我们在 `pal_syscall6` 的 Level 2 表里加一条 | 增量 |
| S4 | 若上游改动 `internal/poll` 的桥名字/签名（罕见但可能），只需改 `fd_poll_myos.go` 的声明部分（~30 行） | 局部 |

**为什么"标准库改动"在我们这里几乎为零**：因为我们没有 fork 标准库代码——我们只是让 `myos` 命中 `linux`/`unix` 的文件标签（`go/build/build.go:1955-1966` 新增 `myos→linux`），于是：

- 上游**改了** `syscall_linux.go` → 我们自动跟上（零成本）；
- 上游**新增**了 linux 专有的 syscall 常量/包装 → 自动跟上；
- 上游**改了** `os/file_unix.go` → 自动跟上；
- 唯一可能断的是"3 个 asm 符号 + 9 个桥"，而这正是 S2 断言覆盖的面。

**对比"自研标准库"方案**：如果我们在 GOROOT 里写一份 `os_myos.go`/`syscall_myos.go`（v2 的做法），那么**每次 Go 版本变动都要重放一遍上游 diff**，且上游每加一个新 API 我们都要补——这是最坏的维护模型。v3.1 明确回避。

### 2.6 `std.myx` 的边界规则（必须写进业务规范）

| 规则 | 内容 | 校验 |
|---|---|---|
| R1 | 标准库全部由 `std.myx` 提供（模块不重复链接） | `-myshared=std.myexport` 强制；`myos-audit check-imports` 验证 |
| R2 | **跨模块共享的类型/接口必须定义在 `std.myx` 或独立的共享模块**；否则两个模块各有一份 → 类型不互操作 | `myos-audit deps --shared-types` 检测"模块 A 与 B 都链接了同一第三方包"并告警 |
| R3 | 第三方库默认编进各自模块（可复制的纯函数库无害；有全局状态或跨模块类型的库需升格为共享模块） | 同上 |
| R4 | 共享模块的集合是**发布版本的一部分**，与 `std.myx` 一起原子升级（`pkghashes` 会拦住版本漂移） | `release.toml` 的 `[[shared]]` 段 |

---

## 3. PAL 与 hostloader、std.myx 的关系（"系统完整"的解释）

### 3.1 一句话定位

> **PAL 就是 `GOOS=myos` 的"系统调用指令"。**
> 上游 linux 版的 Go 标准库用 `SYSCALL` 指令进入内核；`myos` 版的标准库用 `pal_*` 函数进入宿主。**这是两者唯一的区别。**

因此 PAL 不是一个"新操作系统抽象层"，而是**一条指令的替代品**。这一定位直接导出"最小原语数"。

### 3.2 三方关系图

```
┌─────────────────────────── go-myos（fork，525 行）───────────────────────────┐
│  ① 让 myos 命中 linux/unix 文件标签（1 处 matchTag 改动）                     │
│  ② syscall 的 3 个 asm 函数 → pal_syscall6（2 个 .s + 1 个 linkname 文件）    │
│  ③ internal/poll 的 9 个事件桥 → pal_ev_*（1 个 .go）                          │
│  ④ runtime 的稳定导出包装（1 个 .go，hostloader 用）                          │
│  ⑤ GOOS=myos 注册 + -buildmode=myosmodule（注册点 ~200 行）                    │
└───────────────┬─────────────────────────────────────┬────────────────────────┘
                │ 编译（GOOS=linux|windows）             │ 编译（GOOS=myos）
                ▼                                     ▼
┌────── hostloader（宿主原生二进制）──────┐   ┌──── std.myx / 业务模块 ────┐
│ 宿主 Go 运行时（GMP/GC/netpoll/抢占）   │   │ 上游 linux 标准库原样      │
│ myos.dev/loader SDK                     │   │  + 3 个 asm 换成 pal_      │
│   ├─ PAL 实现（Linux 透传 / Win 仿真）  │   │  + 9 个桥换成 pal_ev_      │
│   ├─ 模块加载器（ELF/重定位/符号解析）  │   │  （不含运行时）            │
│   └─ Registry/Supervisor/Upgrader      │   └───────────┬───────────────┘
└──────────────┬─────────────────────────┘               │
               │  提供符号（hostSyms）                    │ 需要符号（未定义）
               │  提供 PAL 实现（pal_*）                 │ 引用 pal_*
               └────────────────┬────────────────────────┘
                                ▼
                    模块加载器的双命名空间解析（v3 §6.3）
                    runtime.*  → 宿主运行时
                    pal_*      → 宿主 SDK 的 PAL 实现
                    其余       → std.myx 的导出表
```

**三段耦合只通过"符号"连接**：

- `std.myx` **声明** `pal_*`（`//go:linkname`），**不实现**；
- `hostloader` **实现** `pal_*` 并导出符号；
- 加载器在装载期把两边的名字对上（v3 §6.3）。

没有任何自定义二进制段、没有 `.pal_imp`、没有 ABI 版本文件——**契约就是 Go 的符号名与函数签名**（由 fork 的 ③/② 生成保证一致）。

### 3.3 PAL 原语清单（**15 个**，收敛过程有据）

**推导**：模块需要的 OS 能力 = `syscall` 包全部函数。它们最终分为三类，每类的下界就是 PAL 的原语数：

| 类 | 下界 | PAL 表达 |
|---|---|---|
| 普通系统调用（~350 个 trap） | **1** | `pal_syscall6(trap, a1..a5)` —— 与 Linux 同号同语义 |
| 事件就绪（`internal/poll` 的 9 桥无法用 trap 表达，因为 `fd` 语义与宿主句柄不同） | **5** | `pal_ev_create/arm/disarm/wait/break` |
| 文件异步提交（io_uring/IOCP 是"队列"而非 syscall） | **5** | `pal_aio_create/submit/wait/cancel/wakeup` |
| 控制面 | **4** | `pal_query_caps`、`pal_diagnostic`、`pal_version_string`、`pal_set_path_root` |

```c
/* pal_abi.h —— 15 个，全部可编译 */
#define PAL_ABI_VERSION 1
typedef struct { uint32_t abi_version, caps; const char* host_os, *host_arch, *build_id;
                 uint32_t host_cpu_count, host_ptr_size; } pal_caps_t;
#define PAL_CAP_HAS_AIO        (1u<<0)
#define PAL_CAP_HAS_AIO_IORING (1u<<1)
#define PAL_CAP_HAS_LEVEL2     (1u<<2)
#define PAL_CAP_IS_WINDOWS     (1u<<3)

const pal_caps_t* pal_query_caps(void);
int32_t  pal_version_string(char out[64]);
int32_t  pal_diagnostic(const char* code, const char* detail);
int32_t  pal_set_path_root(const char* root, int32_t mode);     /* 0 rooted / 1 native / 2 allowlist */

/* 核心：所有 syscall（Linux 号 + Linux 语义；返回 >=0 或 -PAL_E*） */
int64_t  pal_syscall6(int64_t trap, int64_t a0, int64_t a1, int64_t a2,
                      int64_t a3, int64_t a4, int64_t a5);

/* 事件：fd 为**虚拟 fd**（int64；0/1/2 = 标准流） */
#define PAL_EV_READ  0x1u
#define PAL_EV_WRITE 0x2u
#define PAL_EV_ERR   0x4u
#define PAL_EV_HUP   0x8u
typedef struct { uint64_t key; int64_t fd; uint32_t ready, reserved; } pal_event_t;
int32_t  pal_ev_create(void);
int32_t  pal_ev_arm(int64_t ev, int64_t fd, uint32_t interest, uint64_t key);
int32_t  pal_ev_disarm(int64_t ev, int64_t fd);
int32_t  pal_ev_wait(int64_t ev, pal_event_t* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t  pal_ev_break(int64_t ev);

/* 文件异步（分区完成队列） */
enum { PAL_AIO_NOP=0,PAL_AIO_READ=1,PAL_AIO_WRITE=2,PAL_AIO_PREAD=3,PAL_AIO_PWRITE=4,
       PAL_AIO_FSYNC=5,PAL_AIO_OPEN=6 };
#define PAL_AIO_LINK 0x1u
typedef struct { uint32_t opcode; int32_t r0; int64_t fd; void* buf; uint32_t len;
                 uint32_t flags; int64_t offset; uint64_t user_data; } pal_aio_req;
typedef struct { uint64_t user_data; int32_t result; uint32_t flags; } pal_aio_cqe;
int32_t  pal_aio_create(int32_t shards);
int32_t  pal_aio_submit(int64_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t  pal_aio_wait(int64_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                      int64_t timeout_ns, int32_t* woke);
int32_t  pal_aio_cancel(int64_t ctx, int32_t shard, uint64_t user_data);
int32_t  pal_aio_wakeup(int64_t ctx, int32_t shard);
```

**注意关键决策**：**fd 类型一律 `int64`**（不是 v3 草稿的 `int32`）。理由：Windows 侧虚拟 fd 需要能承载 `HANDLE` 的完整宽度与"标准流 0/1/2"的映射；`int32` 在 `GetStdHandle`/`CreateFile` 返回值上会截断。Linux 侧无影响。

**为什么不是 v3 的 47 个/V2 的 78 个**：因为"文件/网络/时间/随机"的全部具名操作都可以由 `pal_syscall6(SYS_read/…/SYS_socket/…/SYS_clock_gettime/…/SYS_getrandom)` 表达（Linux 号 + Linux 语义）。把它们做成具名原语等于**重复实现**，违反最小原则。唯一无法用 trap 表达的是事件桥（fd 语义冲突）与 aio（队列语义）。

### 3.4 宿主侧实现的规模（重量级工作在这里，且与 Go 版本无关）

| 宿主 | PAL 实现 | 规模 | 说明 |
|---|---|---|---|
| Linux | `pal_syscall6` **透传**；`pal_ev_*` = epoll（`EPOLLET\|EPOLLONESHOT`）；`pal_aio_*` = io_uring + 线程池回退 | **≈ 700 行 Go** | 几乎免费 |
| Windows | `pal_syscall6` = **Linux syscall 仿真**（白名单 ~70 个 trap：文件/目录/stat/fcntl/dup/pipe/socket/时间/随机/内存少量）；`pal_ev_*` = `WSAPoll`(socket) + IOCP one-shot；`pal_aio_*` = IoRing(文件) / IOCP 线程池 | **≈ 2,200 行 Go + 200 行汇编** | 一次性成本，**不受 Go 版本影响** |

**这就是"最小自行实现"的实质**：把工作量搬到"一次写、长期不变"的宿主侧 SDK，而不是"每版本都要重放"的 GOROOT 里。

---

## 4. patch 预算与 rebase 流程（硬指标）

### 4.1 fork 改动清单（逐文件，含行数）

| # | 文件 | 改动 | 行数 |
|---|---|---|---|
| 1 | `src/internal/goos/gengoos.go` | GOOS 列表加 `myos`（生成 `zgoos_myos.go`） | 1 |
| 2 | `src/go/build/build.go:1955-1966` | `matchTag` 加 `myos→linux` 一条 | 3 |
| 3 | `src/go/build/build.go:1995-2003` | `goodOSArchFile` 注释 + 行为同步 | 2 |
| 4 | `src/internal/platform/supported.go` | `distInfo{myos,amd64/arm64}` + `BuildModeSupported` 的 `myosmodule` | 12 |
| 5 | `src/cmd/dist/build.go:89` | `okgoos` 追加 | 1 |
| 6 | `src/cmd/dist/build.go:620,1767` | `mustLinkExternal=false`；`cgoEnabled` 不含 myos | 4 |
| 7 | `src/cmd/internal/objabi/head.go` | `Hmyos` + 字符串映射 | 4 |
| 8 | `src/cmd/link/internal/ld/config.go` | `BuildModeMyosModule` → 复用 `BuildModePlugin` 路径 | 12 |
| 9 | `src/cmd/link/internal/ld/data.go:229-233` | 已有 `IsPlugin()` 分支即可覆盖（**0 行**） | 0 |
| 10 | `src/cmd/go/internal/work/init.go:301-311` | `case "myosmodule"` | 10 |
| 11 | `src/cmd/go/internal/work/exec.go` + `misc/myos/` | exec hook 脚本 | 6 |
| 12 | **新增** `src/syscall/asm_myos_amd64.s` | `rawVforkSyscall`/`rawSyscallNoError`/`gettimeofday` → `pal_syscall6` | 50 |
| 13 | **新增** `src/syscall/asm_myos_arm64.s` | 同上（arm64） | 55 |
| 14 | **新增** `src/syscall/pal_myos.go` | `//go:linkname pal_syscall6 myos.dev/loader/pal.syscall6` 等 | 30 |
| 15 | `src/syscall/asm_linux_*.s` | 标签改 `linux && !myos` | 2 |
| 16 | **新增** `src/internal/poll/fd_poll_myos.go` | 9 个事件桥 + `pollDesc` | 150 |
| 17 | `src/internal/poll/fd_poll_runtime.go` | 标签改 `linux`→`linux && !myos`（仅 myos 排除） | 2 |
| 18 | **新增** `src/runtime/plugin_for_myos.go` | 稳定签名导出 `lastmoduleinit`/`doInit`/`modulesinit`/`moduledataverify` | 50 |
| 19 | `src/os/exec_*.go`、`src/net/*`、`src/syscall/*_linux*` | **不改**（靠 #2 的标签别名复用） | **0** |
| | **合计** | | **≈ 525** |

### 4.2 每版本 rebase 流程（4 步，全部可脚本化）

```bash
# S1 应用 patch（按文件分组的 8 个补丁，冲突面 <10 文件）
git checkout go1.26.7 && for p in patches/*.patch; do git apply "$p"; done

# S2 结构断言（失败即精确报出需要改的文件，不做全树 diff）
myos-port-check \
  --asm-syms   syscall/asm_linux_amd64.s   rawVforkSyscall rawSyscallNoError gettimeofday \
  --poll-bridge runtime/netpoll.go          poll_runtime_pollOpen ... (9 个) \
  --plugin-api  runtime/plugin.go           plugin_lastmoduleinit \
  --zsyscall-calls syscall/zsyscall_linux_amd64.go RawSyscall6

# S3 生成/校验（无需人工）
go generate ./src/syscall     # zsyscall 仍由上游 mksyscall 生成（我们不改）
myos-audit abi ./src/syscall  # 断言 pal_syscall6 的覆盖 = 模块可达 trap 集合

# S4 全量验证
GOOS=myos GOARCH=amd64 go-myos build -buildmode=myosmodule -o /tmp/t.myx ./testdata/smoke
myos-audit link /tmp/t.myx            # SYSCALL == 0
./hostloader --check /tmp/t.myx       # 符号全解析
```

**S1–S3 均在 CI 中 30 分钟内完成；S4 是常规门禁。**

### 4.3 与 v2 的维护成本对比（这是选择本方案的根本理由）

| 项 | v2（自研 runtime + 自研 stdlib） | v3.1（本文） |
|---|---|---|
| fork 行数 | ~2,500 手写 + 3 个汇编 + 23 处排除 | **~525** |
| 需重写的标准库 | 6,113 行 syscall + os/net 专有文件 | **0 行** |
| 需重写的运行时 | `os_myos.go` + `sys_myos_*.s` + 抢占 + 异常桥 | **0 行** |
| 每版本必做 | 重放上游 stdlib diff + runtime diff | **4 条断言 + 1 次 rebase** |
| 上游新增 syscall | 手工补 PAL 原语 | **自动跟上**（`zsyscall` 复用） |
| 上游改 `internal/poll` | 手工合并 | 仅 ~30 行声明（若桥变） |

---

## 5. 必须保留的"结构断言"清单（版本迁移的唯一风险面）

| # | 断言对象 | 位置（实测） | 断裂后果 | 缓解 |
|---|---|---|---|---|
| A1 | `syscall` 的 3 个 raw asm 符号名 | `syscall/asm_linux_amd64.s:15,38,49` | 模块的 syscall 层编译失败 | 立即可见；改名字 → 改 `asm_myos_*.s` |
| A2 | `zsyscall_*` 仍以 `RawSyscall6/Syscall6` 为唯一出口 | `zsyscall_linux_amd64.go`（35 处） | 若有新出口 → 需一并指向 PAL | `myos-port-check` 扫 `Syscall` 调用面 |
| A3 | `internal/poll` 的 9 个桥名/签名 | `runtime/netpoll.go:213-451` | 事件层失配 → 网络挂 | 断言 + 改 `fd_poll_myos.go` |
| A4 | `runtime.plugin_lastmoduleinit` 存在且语义不变 | `runtime/plugin.go:12` | 模块注册失败 | **fork #18 的稳定包装把它隔离**（推荐；见 §1.1 H1） |
| A5 | `BuildModePlugin` 路径仍触达 `DynlinkingGo`/`PrepareAddmoduledata` | `lib.go:285`、`ld.go:214` | 模块不是 `ET_DYN`/无 `addmoduledata` | 断言 + `myos-audit link` |
| A6 | `linux` 文件标签别名仍生效 | `go/build/build.go:1955-1966` | 标准库不再复用 → 大面积断裂 | 断言（编译 smoke） |

---

## 6. 里程碑（按最小实现重新排序）

| # | 交付 | 验收 | 规模 |
|---|---|---|---|
| **M0** | 525 行 patch + `GOOS=myos` 可编出空模块 | `GOOS=myos go build -buildmode=myosmodule` 成功；`myos-audit link` = 0 | 1 周量级 |
| **M1** | `myos.dev/loader` SDK 骨架 + 纯 Go 加载器（Linux 宿主） | 加载 `std.myx` 桩并跑 `NewModule` 打印 `hi` | |
| **M2** | 宿主 SDK 的 Linux PAL（`syscall6` 透传 + `ev` = epoll + 文件/网络全通） | 模块内 `os.ReadFile`/`net/http` 跑通；`go test -short os net`（子集） | Linux ≈700 行 |
| **M3** | 模块系统（Registry/Supervisor/Upgrader/admin + 代际封存） | v3 §7.4 十阶段 + 回滚演练 | |
| **M4** | aio（io_uring + 分区 + 标定） | v3 §8.4 四项 | |
| **M5** | **Windows PAL**：Linux syscall 仿真（~70 trap）+ `WSAPoll`/IOCP 事件 + IoRing/IOCP aio + UTF-16 路径 | **同一批 `.myx`** 过 M2–M4 | ≈2,200 行（一次性） |
| **M6** | 生态治理：`x/sys@myos`、5 个子命令、20 库分级回归、6 条断言脚本 | 全绿 | |
| **M7** | 第三宿主接入演练（mock PAL：仅 `syscall6` + `ev`） | smoke 子集通过 | 验证"加一个宿主 = 一份 SDK" |

**关键路径**：M0 → M1 → M2 →（M3 ‖ M4）→ M5 → M6。**M5 是唯一重量级里程碑，且不受 Go 版本影响。**

---

## 7. 决策点（v3.1 修订）

| # | 决策 | 默认 | 影响 |
|---|---|---|---|
| **K1** | hostloader 由 **go-myos** 以 `GOOS=宿主` 编译（非上游 Go） | **采用** | 否则 H1/H2 两处胶水无法获得 |
| **K2** | fork 目标 **525 行**；**不 fork 任何标准库实现**（用 `linux` 标签别名复用） | **采用** | 若改为自研 GOROOT 标准库 → 每版本重放上游 diff（最坏维护模型） |
| **K3** | PAL 收敛为 **15 个**原语，核心是 `pal_syscall6`（Linux 号 + Linux 语义） | **采用** | 若保留 47/78 个具名原语 → 重复实现、每版本补 |
| **K4** | **Windows 宿主必须实现 Linux syscall 仿真（~70 trap）** | **采用**（Level 2 由"可选"升级为"必需"） | 这是"零标准库改动"的代价；一次性、版本无关 |
| **K5** | 事件桥必须自研（9 个，~150 行），因为 fd 语义与宿主句柄冲突 | **采用** | 无法用 trap 表达（已证） |
| **K6** | `std.myx` 唯一标准库实例；跨模块类型必须来自共享模块 | **采用** | 否则 type identity 崩 |
| **K7** | `runtime/plugin_for_myos.go` 稳定导出包装（不依赖脆弱 linkname） | **采用** | 消除 A4 风险 |
| **K8** | `os/exec` v1 不支持（`ForkExec` 返回 ENOSYS，`os/exec` 自然报错，零代码改动） | **采用** | — |
| **K9** | aio 仅文件数据面、分区 CQ、启动期标定 | **采用** | — |

---

*本文与 v3 合并后为完整方案：v3 §0/§6/§7/§8/§9.1/§9.2/§9.4/§9.5/§13 有效；本文替代 v3 的 §2/§4.3/§5/§9.3/§14。*
