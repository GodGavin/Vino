# MyOS 最终交付方案 v5.2 — 抢占式调度（完整设计）

**结论先行：抢占完全由宿主原生 Go 运行时提供，MyOS 不实现任何抢占机制。我们的义务是"不破坏它"+"让模块被正确注册"+"补上 VKL 的丢失唤醒协议"+"给出验收"。v2 的 `pal_thread_interrupt`/`decide` 回调/`palDepth` 整章作废。**

> 基线 `go1.26.0`。本文是 v5.1 的补充章节（架构不变），可独立阅读。

---

## 1. 为什么现在"不需要设计抢占"（与 v2 的对比）

| 版本 | 运行时归属 | 抢占怎么做 | 结论 |
|---|---|---|---|
| v2 | guest 自己带 runtime（`loader.myx`） | 必须自建 `pal_thread_interrupt`/`pal_thread_resume`、Linux 用信号 handler 模拟 SuspendThread、自建 `asyncPreempt` 注入、`palDepth` 保护 shim | 那一整套是"自造运行时"的必然代价 |
| **v5.x** | **宿主原生 Go 运行时** | **Go 自己的抢占原封不动生效** | 零实现 |

**唯一前提**：模块代码是普通 Go 代码，跑在宿主的同一个运行时上（v3 已确立）。抢占对"哪个模块的代码"完全无感。

---

## 2. 完整机制（两层，含源码依据）

### 2.1 第一层：sysmon retake（协作式 / 安全点）

| 要素 | 事实 | 出处 |
|---|---|---|
| 时间片 | `forcePreemptNS = 10 * 1000 * 1000`（10ms） | `runtime/proc.go:6628` |
| 触发 | `sysmon` 周期性调 `retake(now)` | `runtime/proc.go:6630`、`:6664` |
| 手段 | 给目标 g 打 `stackPreempt` 哨兵（不打断执行） | `proc.go` 的 `preemptone/preemptall` |
| 生效点 | 该 g 下一次执行**函数序言/栈扩张检查**（safepoint）时自行让出 | `morestack` 路径 |
| 失败情形 | g 长时间在**无 safepoint 的循环**里（纯计算、无函数调用）→ 第一层拦不住 | 需要第二层 |

### 2.2 第二层：信号驱动的异步抢占（兜底，真正"抢占式"）

```
sysmon (每 10ms 检查)
  └─ 发现 g 已跑 > 10ms 且第一层无效
      └─ preemptM(mp)                                  runtime/preempt.go
          └─ signalM(mp, sigPreempt)                    signal_unix.go:386
              │  Linux: sigPreempt = _SIGURG           signal_unix.go:74
              │  Windows: 不用信号，走 SuspendThread    os_windows.go:1148-1235
              ▼
          目标线程在任意指令点被信号打断 → sigtrampgo → sighandler
              └─ if sig == sigPreempt && preemptMSupported && debug.asyncpreemptoff == 0
                   doSigPreempt(gp, c)                  signal_unix.go:448
                     ├─ canPreemptM(mp)                 preempt.go:
                     │    mp.locks==0 && mp.mallocing==0 && mp.preemptoff=="" &&
                     │    mp.p.status==_Prunning && mp.curg!=nil && 状态!=_Gsyscall
                     ├─ isAsyncSafePoint(gp, pc, sp, lr)
                     │    · mp.curg==gp；mp.p!=0 且 canPreemptM
                     │    · sp 距栈底 ≥ asyncPreemptStack（够注入用）
                     │    · 不在 runtime·systemstack / 不在 secret 区
                     └─ pushCall(asyncPreempt, resumePC)  → 改 RIP/RSP
              ▼
          信号 handler 返回 → 内核按被改写的上下文恢复 → **直接跳进 asyncPreempt**
              ▼
          asyncPreempt（asm）：保存全部 GP/FP 寄存器到 g 栈     preempt_amd64.s
              └─ asyncPreempt2()                              preempt.go:317
                   ├─ 若 gc 需要：preemptPark（停在 GC 安全点）
                   └─ 否则 gopreempt_m(gp)                     proc.go:4361
                        └─ g 回 runq；P 交给别人；m 继续调度
              ▼
          该 g 再次被调度时，从 asyncPreempt 保存的寄存器恢复 → 回到 resumePC 继续执行
```

### 2.3 Windows 的等价路径

`runtime/os_windows.go:1148-1235` 的 `preemptM`：`DuplicateHandle` 拿线程句柄 → `lock(suspendLock)` → `SuspendThread`（**异步**）→ `GetThreadContext`（**阻塞直到真挂起**）→ 同样的 `canPreemptM`+`isAsyncSafePoint` → `c.PushCall(targetPC, resumePC)` → `SetThreadContext` → `ResumeThread`。`preemptMSupported = true`（同文件 `:1147`）。

> Linux 与 Windows 的差异只体现在"怎么暂停线程"，之后的判定与注入逻辑**完全相同**（同一份 `preempt.go`）。

---

## 3. 在我们的架构里为什么天然正确（逐条对齐，这是"完整性"的核心）

| 环节 | 依赖 | 我们的保证 | 依据 |
|---|---|---|---|
| 抢占由谁做 | 宿主进程里的 sysmon / 信号处理器 | 宿主是**原生 Go 程序**，这些机制真实存在且未被裁剪 | 架构决定 |
| `preemptM` 找到目标线程 | 线程是真实 OS 线程 | 宿主 runtime 自己创建 m，与我们无关 | — |
| `isAsyncSafePoint` 查 PC 属于哪个函数 | `findfunc(pc)` 遍历 **`firstmoduledata` 链表**（`runtime/symtab.go:866`） | 模块加载时 `addmoduledata` 把 moduledata 挂入链表、`lastmoduleinit` 调 `modulesinit()` 重建 `activeModules` | v3 §6.2 加载步骤 7/8；`runtime/plugin.go:12` |
| 栈遍历/回溯（`pcvalue`） | 模块自己的 `pclntab`/`ftab` | 随 moduledata 一起注册 | 同上 |
| 注入点改写 | 只需改 RIP/RSP，与模块无关 | `pushCall` 是宿主 runtime 的事 | `signal_linux_amd64.go` 的 `set_rip` |
| 被抢占的 g 之后能正确恢复 | 模块代码遵守 Go ABI | 模块是 Go 编译产物，ABI 一致 | — |
| GC 安全点 | 同上 | 同上 | — |

**结论：只要模块通过 `addmoduledata` + `lastmoduleinit` 正确注册，抢占对所有模块代码 100% 生效，且不需要我们写一行代码。**

### 3.1 一个必须澄清的点：为什么**不再需要 `palDepth`**

v2 里 `palDepth` 的作用是"防止抢占点落在 shim 持有的**宿主原生锁**里"——因为 v2 的 shim 是 C/汇编，被抢占后锁无法释放。

v5.x 的 shim/SDK **全是普通 Go 代码**（Go 的 mutex、Go 的结构体）。Go 的抢占对"持有 Go 锁的 goroutine"是**完全安全**的：被抢占的 g 只是被放回 runq，锁仍然被它持有，恢复后继续用；不存在"锁泄漏"。这与 Go 原生程序里任意 goroutine 持锁被抢占没有区别。

→ **`palDepth` 取消**（v2 §7.6 作废）。这也意味着 `pal_*` 调用期间可以被抢占，反而降低了延迟。

---

## 4. 新架构特有的 6 个真实风险与设计（这才是"设计完整性"所在）

### R1【高】VKL 的丢失唤醒（park 与被唤醒之间的竞态）

**场景**：goroutine 提交 I/O（请求已在飞）→ 准备 `rt.Park(w)`；与此同时 reaper 已收到 CQE 并调 `rt.Ready(w)`。若 `Ready` 先发生而 `Park` 后到，goroutine 会**永久挂起**。

**设计：waiter 状态机（CAS 协议）**

```
状态： Idle(0) → Armed(1) → Parked(2) → Done(3)
提交前： CAS(Idle→Armed)        失败=复用错误
提交成功：park：
    if CAS(Armed→Done)   // Ready 已抢先
        return 立即读取结果   // 不 park
    else CAS(Armed→Parked)
        gopark()              // 真正睡
reaper 的 Ready(w,n,errno)：
    store result
    if CAS(Armed→Done)  // Park 还没到 → 不唤醒，等 Park 自己看见
        (no-op)
    else if CAS(Parked→Done)
        goready(g)          // 正常唤醒
```
**关键点**：`Ready` 与 `Park` 都必须走 CAS，**任一方先到都不会丢事件**。注入抢占发生在"提交后、park 前"时，状态是 `Armed`，抢占只是把 g 放回 runq，恢复后继续走 park 逻辑 → 安全。

**验收**：`P2` 注入 10⁶ 次"提交后延迟 X ns 再 park"的扰动，无一次丢失唤醒。

### R2【高】信号命名空间冲突

宿主 runtime 占用了以下信号，**模块绝不能注册**（否则破坏抢占或故障处理）：

| 信号 | 宿主用途 | 出处 |
|---|---|---|
| `SIGURG` | 异步抢占 | `signal_unix.go:74` |
| `SIGPROF` | CPU profile / `SetCPUProfileRate` | `signal_unix.go` |
| `SIGSEGV/SIGBUS/SIGFPE/SIGILL` | 故障 → `sigpanic`（`recover` 依赖） | `signal_unix.go` |
| `SIGPIPE` | 忽略（`sigpipe`） | 同上 |
| `SIGQUIT` | 栈转储 | 同上 |

**设计**：`std.myx` 的 `os/signal` 不直接调用操作系统信号 API（wasip1 模板本来也没有完整信号支持），而是走 **`myos.dev/rt.SignalNotify(chan<- os.Signal, ...os.Signal)`**：
- 白名单：`SIGINT`、`SIGTERM`、`SIGHUP`（Windows：Ctrl-C/Ctrl-Break/关闭事件）；
- 黑名单：上表全部 → 返回 `ErrSignalReserved`；
- 宿主内部：一个信号 broker goroutine 负责 `signal.Notify` 并分发到各模块的 channel（引用计数，全部退出后 `signal.Stop`）。

**验收**：`P5` 模块注册 `SIGURG`/`SIGPROF` 被拒绝；注册 `SIGTERM` 可正常收到。

### R3【中】模块 `init()` 阻塞导致加载器卡死

`lastmoduleinit` 之后调 `doInit(inittasks)` 是**同步执行**模块的所有 `init()`。若某模块 `init()` 死循环，加载器线程永久卡住（且此时该 m 会被 sysmon 抢占，但 `doInit` 本身不会返回）。

**设计**：加载阶段引入**看门狗**：
```
loader.Options.InitTimeout（默认 15s）
  doInit 在独立 goroutine 跑，主 goroutine select{ done, timer }
  超时 → 标记该模块 failed、记录 pal_diagnostic("module_init_timeout", path)、
        继续加载其它模块（该模块的 main 不启动）
```
**验收**：`P4` 构造 `init(){ for{} }` 的模块 → 15s 后被隔离，其它模块正常。

### R4【中】`GODEBUG=asyncpreemptoff=1` 会静默关闭异步抢占

源码判定里明确有 `debug.asyncpreemptoff == 0`（`signal_unix.go:448/691/1397`）。若运维设置了它，就退化为纯协作式（长循环 goroutine 会饿死同 P 的其它 g）。

**设计**：宿主启动时**检查并拒绝**：读取 `GODEBUG` 环境变量，若含 `asyncpreemptoff=1` → 打印警告并要求显式 `--allow-asyncpreemptoff` 才能继续；同时在 `/health` 输出 `async_preempt: on/off`。
**原因**：这是我们唯一真正"裸奔"的调度降级点，必须显式可见而不是静默。

### R5【中】多模块下 `findfunc`/`activeModules` 的线性成本

`findfunc`（`symtab.go:923`）与多个遍历点（`:362/607/866`）都是 `for datap := &firstmoduledata; datap != nil; datap = datap.next` —— **O(模块数)**。抢占路径上每次判定都要 `findfunc(pc)`；模块数多时（比如 500 个），抢占与栈回溯会变慢。

**设计**：
- `--max-modules`（默认 64），超过则拒绝加载并提示合并；
- conformance 增加"64 模块 × `findfunc` 热路径"基准，若 P99 退化 >20% 则下调上限；
- 长期（v6）：在加载器侧维护"pc 区间 → 模块"的跳表，绕开线性扫描（不改 runtime）。

**验收**：`P6` 64 模块基准在阈值内。

### R6【中】模块内 `runtime.LockOSThread` + 长计算

被锁定的 g 无法迁移，若它长计算，会导致 m 被长期占用（抢占仍能打断，使其让出 P，但 m 仍绑在 g 上）。这是我们**允许但需告警**的用法。

**设计**：`myos-audit deps` 检测模块是否调用 `runtime.LockOSThread`；命中则标记 `L-C-警告`（允许，但写入差异登记表，并在 `/modules` 输出 `locked_threads: n`）。

---

## 5. 我们**不**需要做的事（防止返工，逐条列出）

| 项 | 为什么不需要 |
|---|---|
| `pal_thread_interrupt` / `pal_thread_resume` / `pal_thread_in_critical` | 宿主 runtime 自己用信号/SuspendThread |
| 自建 `asyncPreempt` 汇编 / `pushCall` | 宿主 runtime 自带（`preempt_amd64.s`、`signal_linux_amd64.go`） |
| `decide` 回调 + `isAsyncSafePoint` 移植 | 同上，无需 fork |
| `palDepth` 计数 | shim 是 Go 代码，持 Go 锁被抢占安全（§3.1） |
| stage0 的信号桥 | 无 stage0 |
| 修改 `forcePreemptNS` / sysmon 周期 | 用 Go 默认（10ms），除非实测不满足 SLA |
| 自己实现 `SIGQUIT` 栈转储 | 宿主 runtime 自带；模块栈会被正确回溯（因为 moduledata 已注册） |

**v2 §7（线程与抢占）整章、v2 §4 的 threading 组原语、v2 §5.4 的 TLS 抢占适配**全部作废。

---

## 6. 验收标准（可直接写成测试）

| # | 用例 | 期望 |
|---|---|---|
| P1 | `GOMAXPROCS=1`；一个 goroutine `for {}`（无函数调用）；另一 goroutine 计数 | 10ms 量级内计数递增（第一层 10ms 触发，第二层兜底；实测目标 <50ms） |
| P2 | VKL：在"提交成功"与 `Park` 之间注入 0–100µs 随机延迟，重复 10⁶ 次 | 无丢失唤醒、无永久挂起 |
| P3 | 抢占点分别落在 ①模块代码 ②std.myx 代码 ③SDK 代码 | 三种情形均能正常抢占与恢复（结果正确性用长算例校验） |
| P4 | 模块 `init(){for{}}` | 15s 后被隔离，其它模块正常，`/modules` 显示 `failed` |
| P5 | 模块 `signal.Notify(c, syscall.SIGURG)`；再 `Notify(c2, syscall.SIGTERM)` | 前者返回 `ErrSignalReserved`；后者正常收 |
| P6 | 64 模块 × `findfunc`/抢占 压测 | P99 退化 ≤20% |
| P7 | Windows：`SuspendThread` 路径（同一 P1–P3 用例集） | 与 Linux 同等通过 |
| P8 | `GODEBUG=asyncpreemptoff=1` 启动 | 拒绝启动（除非 `--allow-asyncpreemptoff`），`/health` 显示 `async_preempt:off` |

---

## 7. 与"全异步内核（VKL）"的关系（正交，必须讲清）

| 关注点 | 谁负责 | 解决的问题 |
|---|---|---|
| **CPU-bound 公平性** | 宿主 Go 抢占（本文） | 一个 `for{}` 的 goroutine 不能饿死同 P 的其他 goroutine |
| **I/O 不占线程** | VKL（v5.1） | 10k 并发文件读不产生 10k 线程；等待载体是挂起的 goroutine |
| 两者交汇点 | **丢失唤醒协议（R1）** | 抢占可能发生在"提交后、park 前"，必须靠 waiter 状态机保证不丢事件 |
| 记账方式 | 抢占：`_Grunning→_Gwaiting`（gopark）；同步 I/O：`_Gsyscall` | 见 v5.1 §3.4 |

一句话：**抢占保证"跑得公平"，VKL 保证"等得不占线程"，R1 的状态机保证两者叠加时不出错。**

---

## 8. 需你确认

| # | 决策 | 默认 |
|---|---|---|
| **K10** | 抢占**完全复用宿主 Go 运行时**，不实现任何抢占原语；v2 §7 作废 | 采用 |
| **K11** | 取消 `palDepth`（shim 是 Go 代码，无需保护） | 采用 |
| **K12** | VKL waiter 采用 `Idle→Armed→Parked→Done` CAS 状态机（R1），并作为发布前置测试 | 采用 |
| **K13** | `os/signal` 走 `rt.SignalNotify` 白名单；`SIGURG/SIGPROF/同步故障信号` 黑名单 | 采用 |
| **K14** | 加载看门狗 `InitTimeout`（默认 15s）隔离 init 阻塞模块 | 采用 |
| **K15** | `GODEBUG=asyncpreemptoff=1` 默认拒绝启动，需显式放行；`/health` 暴露状态 | 采用 |
| **K16** | `--max-modules` 默认 64（因 `findfunc` 线性扫描），超限拒绝加载 | 采用 |
| **K17** | 模块内 `LockOSThread` 允许但审计告警并计入 `/modules` | 采用 |
