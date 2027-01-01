# MyOS 最终交付方案 v5.1（对齐原方案的异步内核整合版）

**回溯结论：原方案（Q18–Q22、Q32–Q33）已有一套完整的异步内核设计，v5.0 不仅没有继承，还退化了三处。本文按"原方案为基线 + v5 的架构更正"整合，并逐条裁决差异。**

> 基线 `go1.26.0`。本文替代 v5.0 的 §3（VKL），其余（启动时序 §1、行为一致性 §2）保留。
> v4.1 的 `std.myx`/三命名空间/编译期独立、v4 的入口模型与 wasip1 模板均沿用。

---

## 0. 我漏读的原方案内容（逐条，带原文要点）

| # | 原方案位置 | 已给出的设计 | v5.0 的处理 | 判定 |
|---|---|---|---|---|
| 1 | Q18 | `pal_aio_req{c opcode, fd, buf, len, offset, user_data, flags}`；`pal_aio_cqe{user_data, result, flags}`；三原语 `submit(reqs,n)` / `wait(out,max,timeout)` / `cancel(fd,user_data)` | 退化：去掉了 `user_data` 的"等待载体"语义，改成宿主 `rt.SubmitAndWait` | **丢失，须恢复** |
| 2 | Q18 | **"ABI 不为文件特化，保持通用"**：opcode 覆盖 read/write/fsync/open/accept/connect/recv/send | 退化：v1 直接把 ABI 限定为文件 | **丢失，须恢复（ABI 通用、实现分批）** |
| 3 | Q18 | **批量提交** `submit(reqs, n)`，对应 io_uring SQ 批量入队 | 退化：只做单条 | **丢失，须恢复** |
| 4 | Q18 | `flags: PAL_AIO_LINK`（同 fd 链式顺序）、`cqe.flags: MORE`（multi-shot） | 部分保留（LINK 保留，MORE 丢失） | **部分丢失** |
| 5 | Q19 | **三级开关**：编译期默认 / 启动期 `MYOS_AIO=off\|on\|auto` / 运行期 `atomic` 热切换；另有宿主侧 `--aio-engine` | 退化：只剩策略函数 + 标定 | **丢失，须恢复** |
| 6 | Q19 | `pal_query_caps → {has_async_io, aio_engine: "io_uring"\|"ioring"\|"iocp"\|"threadpool"}`，且**aio 永远可用（线程池兜底保证语义完整）** | 退化：`engine=none` 直接全同步 | **退化，须恢复 threadpool 兜底** |
| 7 | Q21 | auto 判定：全局开关 → caps → fd 类型 → `canPark`（`g.m.p==0` / `lockedm` / `systemstack`）→ 尺寸阈值 | 保留尺寸与 canPark，但**丢了捕获原因的完整判定** | 部分保留 |
| 8 | Q21 | 阈值自适应：sysmon 每 10s 按 sync/aio 实测耗时 EMA 双向调节，带迟滞、区间 [1KB,1MB] | 我改成"启动期一次标定"并否决 EMA | **裁决见 §7** |
| 9 | Q22 | 尺寸为主、并发为辅：`aioInFlight>32`、`blockedM>2`、`fd.pending>0` | 保留 inFlight 因子，丢了 blockedM / fd.pending | 部分保留 |
| 10 | Q33 | **reaper 弹性池**：min 1、max `min(GOMAXPROCS,8)`、按 `reapBacklog/reaperIdle/aioInFlight` 伸缩；缩容用 `PAL_AIO_WAKEUP`（io_uring `IORING_OP_NOP` / IOCP `PostQueuedCompletionStatus`） | 退化：固定 shards，无伸缩、无 WAKEUP | **丢失，须恢复** |
| 11 | Q33 | reaper 用普通 m、睡在 `pal_aio_wait` 上时 P 已交出；`entersyscall` 语义不变 | 未写清（v5 改成宿主 reaper，但没交代记账） | **须补（见 §3.4）** |
| 12 | Q32 | **futex 自举悖论**：gopark 的底层等待不能再由 gopark 实现 → futex 永久保留同步形态 | v5 未写 | **丢失，须恢复为设计边界** |
| 13 | Q32 | `entersyscall` 角色收缩：从"每个业务 IO 都走"→"只剩 reaper 等系统线程" | v5 未写 | **须补** |
| 14 | Q33 | 进阶形态：**每 P 一个 ring**（submit 走本 P SQ、reaper 与 P 绑定收割） | v5 未写 | **须补为 roadmap** |
| 15 | Q18 | 无异步能力宿主：**线程池模拟同一 ABI**，"异步是 ABI 语义，不是对硬件的要求" | v5 改成全同步降级 | **须恢复该表述** |

**一句话自我核账**：原方案的异步内核设计在"ABI 通用性、批量、flags、三级开关、threadpool 兜底、reaper 弹性池、WAKEUP、futex 悖论、per-P ring"九个点上比我的 v5 完整；v5 唯一新增的有效内容是"guest 半/宿主半切分"与"park/ready 归宿主"（因为运行时已归宿主）。**两者应合并，而不是替换。**

---

## 1. VKL ABI v1（回归"通用"，实现分批）

### 1.1 请求/完成结构（与原方案一致，仅补 ABI 演进字段）

```c
/* pal_abi.h：异步任务组（caps bit: PAL_CAP_HAS_AIO 恒为 1，见 §1.4） */
typedef struct {
    uint32_t opcode;      /* 见 §1.2，**不为文件特化** */
    uint32_t flags;       /* PAL_AIO_LINK | PAL_AIO_APPEND | PAL_AIO_NOWAIT */
    int64_t  fd;          /* 虚拟 fd（int64，见 v4.1 修正） */
    void*    buf;
    uint64_t len;
    int64_t  offset;      /* <0 = 用 fd 当前位置（socket 语义） */
    uint64_t user_data;   /* **等待载体令牌**（不一定是 g 指针，见 §2.2） */
    int32_t  accept_fd;   /* OpAccept 的出参槽位（见 §1.5） */
    int32_t  reserved;
} pal_aio_req;

typedef struct {
    uint64_t user_data;
    int32_t  opcode;      /* 回显，便于 multi-shot 判别 */
    int32_t  result;      /* >=0 字节数/新 fd；<0 = -PAL_E* */
    uint32_t flags;       /* PAL_AIO_CQE_MORE（multi-shot 续期）
                             PAL_AIO_CQE_CANCELLED
                             PAL_AIO_CQE_WAKEUP（reaper 缩容信号） */
    uint32_t reserved;
} pal_aio_cqe;

int32_t pal_aio_create(int32_t shards);
int32_t pal_aio_submit(int64_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t pal_aio_wait (int64_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                      int64_t timeout_ns, int32_t* woke);
int32_t pal_aio_cancel(int64_t ctx, int32_t shard, int64_t fd, uint64_t user_data);
int32_t pal_aio_wakeup(int64_t ctx, int32_t shard);   /* 投递 WAKEUP CQE，用于缩容 */
```

### 1.2 opcode 全集（**通用**，与是否已实现分离）

| 分组 | opcode | v1 实现 | 说明 |
|---|---|---|---|
| 文件 | `READ=1 WRITE=2 PREAD=3 PWRITE=4 FSYNC=5 OPEN=6 CLOSE=7` | ✅ | 首发落地 |
| 目录 | `READDIR=8 STAT=9 FSTAT=10` | ❌（返回 `EOPNOTSUPP`） | v3 |
| 网络 | `ACCEPT=16 CONNECT=17 RECV=18 SEND=19` | ❌ | v4（与 netpoller 统一） |
| 进程 | `EXEC=24` | ❌ | v5 |
| 控制 | `NOP=0`、`WAKEUP=63`（仅宿主内部投递） | ✅ | 缩容 |

**规则（关键，避免返工）**：guest 遇到未实现 opcode 必须**降级到同步路径**；宿主遇到未知 opcode 返回 `EOPNOTSUPP`。→ **ABI 今天就是完整的，实现可以一年年加**。

### 1.3 批量提交与 LINK/MORE

- `pal_aio_submit(ctx, reqs, n, &accepted)`：一次提交 n 个（对应 io_uring 一次 `io_uring_enter` / IOCP 批量投递）；`accepted < n` 时 guest 对剩余项降级同步。
- `PAL_AIO_LINK`：同 fd 链式（顺序执行），用于"追加写"等需保序场景。
- `flags.MORE`（cqe）：multi-shot 续期（`accept` 持续就绪、`readdir` 连续目录），v3 启用。
- `PAL_AIO_APPEND`：追加写语义，引擎不支持原子追加时 → **该请求降级同步**（正确性优先）。

### 1.4 能力协商（恢复"aio 永远可用"）

```c
#define PAL_CAP_HAS_AIO  (1u<<0)   /* 恒为 1（§1.5 的兜底保证） */
typedef struct { uint8_t engine;    /* 0=none 1=threadpool 2=iocp 3=ioring 4=io_uring */
                 uint8_t shards; int32_t max_reqs;
                 uint8_t supports_link, supports_cancel, supports_multishot; } pal_aio_caps;
```
`engine=none` 只在"连线程池都被禁用"的极端情形出现（`--aio=off`）；此时 `caps` 仍报 `HAS_AIO=1` 但 `engine=none`，guest 全同步——与原方案"永远可用、语义完整"一致。

### 1.5 threadpool 兜底（恢复 Q18 的表述）

"**异步是 ABI 语义，不是对硬件的要求**"：无内核异步能力的宿主用**固定线程池**执行同步 PAL 调用并投递 CQE。它不能让"每个 IO 不占线程"，但保证：
- ABI 语义完整（guest 代码路径不变）；
- 并发数由池大小限流（不再无界膨胀）；
- 引擎可后续热替换为 io_uring/IOCP 而**不改 guest**。

---

## 2. VKL guest 半（`myos.dev/vk`，编进 `std.myx`）

### 2.1 两条提交形态（恢复"提交—等待解耦"）

```go
// myos.dev/rt（宿主提供）：等待载体的创建与使用
type Waiter uintptr                       // 不透明令牌，绑定到当前 goroutine
func NewWaiter() Waiter
func Park(w Waiter)                       // 内部 runtime.gopark
func Ready(w Waiter, n int, errno int32)  // 由 reaper 调用 → runtime.goready（内部）
func Cancel(fd int32) int32
func AioCaps() pal.AioCaps

// myos.dev/vk（std.myx 提供）：
func Read(fd int32, p []byte) (int, error)          // 提交 + Park
func Pread(fd int32, p []byte, off int64) (int, error)
func Write(fd int32, p []byte) (int, error)
func Pwrite(fd int32, p []byte, off int64) (int, error)
func Fsync(fd int32) error
func SubmitBatch(reqs []pal.AioReq, waiters []rt.Waiter) (int, error)   // 批量，恢复 n>1
```

**`user_data` 的语义**：`user_data = uint64(waiter)`。shim **不认识 goroutine**，只搬运令牌——这正是原方案"解耦"的表述，在 v5.1 中保留（令牌由宿主 `rt.NewWaiter` 分配，park/ready 仍归宿主，因为只有宿主能碰 runtime）。

### 2.2 `canParkSafely`（恢复 Q21 的完整判定）

```go
//go:nosplit
func canPark() bool {
    gp := rt.Getg()
    if gp == nil { return false }
    mp := gp.M
    if mp == nil || mp.P == 0 { return false }     // 无 P（系统栈/调度器内部）
    if mp.LockedInt != 0 { return false }          // runtime.LockOSThread 的 g 不可挂起
    if mp.PalDepth != 0 { return false }           // 正处在 PAL 调用内
    if inSystemStack() { return false }            // systemstack(mcall)
    return true
}
```
> 四个判据全部来自原方案 Q21；`PalDepth` 沿用原方案 Q27/Q30 的"shim 深度"。

### 2.3 策略（恢复三级开关 + 恢复 Q22 的三因子）

```go
// 三级开关（原方案 Q19）
// ① 编译期默认：const defaultAioMode = aioAuto
// ② 启动期：MYOS_AIO=off|on|auto ；loader.Options.AioMode ；MYOS_AIO_ENGINE=io_uring|ioring|iocp|threadpool
// ③ 运行期：vk.SetMode(atomic) + admin POST /aio/mode （热切换）

func useAIO(kind fdKind, n int64) bool {
    mode := vk.mode.Load()
    if mode == aioOff { return false }
    if vk.caps.Engine == engineNone { return false }
    if kind != fdRegular { return false }              // ABI 通用，但 v1 仅文件启用
    if !canPark() { return false }
    if mode == aioOn { return true }
    // auto：原方案 Q22 的三因子
    if n >= vk.threshold.Load() { return true }        // ① 尺寸摊销
    if vk.inflight.Load() >= int32(vk.shards)*32 { return true }  // ② 高并发省线程
    if vk.fdPending(fd) > 0 { return true }            // ③ 同 fd 已有在飞 → LINK 边际成本≈0
    if vk.blockedM.Load() > 2 { return true }          // ④ 已有线程被同步 IO 拖住
    return false
}
```

### 2.4 阈值来源（差异裁决见 §7.1）

- **主路径：启动期一次标定**（4K/16K/64K/256K/1M 各 200 次，取首个异步更快者；结果入 `release-state.json`，可 `--no-calib` 跳过）。
- **可选：慢速自适应**（v3 引入，默认关，`MYOS_AIO_ADAPT=1` 打开）：每 10s 比较两路 P50，比值越界才调阈值（×2 / ÷2），区间 [4KB, 4MB]，带迟滞。**放在 v3 而不是 v1**，理由见 §7.1。

---

## 3. VKL 宿主半（SDK）

### 3.1 引擎矩阵（逐级降级）

| 优先级 | engine | 探测方式 | 覆盖 opcode |
|---|---|---|---|
| 1 | `io_uring` | `io_uring_setup` + 支持所需 op（读 `/proc/sys/kernel/io_uring_disabled`） | 文件全组 |
| 2 | `ioring` | `GetProcAddress(kernelbase,"CreateIoRing")` + `CreateIoRing` 成功（Win11 22000+） | 文件全组 |
| 3 | `iocp` | `CreateIoCompletionPort` | 文件（`OVERLAPPED`）、后续 socket |
| 4 | `threadpool` | 恒可用 | 全部（同步调用包装） |
| — | `none` | `--aio=off` | 无 |

### 3.2 reaper 弹性池（恢复 Q33）

```
结构：
  submit：任意 goroutine → vk.Submit → pal_aio_submit（hash(waiter)%shards）
  reap  ：reaper pool（1..min(GOMAXPROCS,8)）→ pal_aio_wait（**绑定 shard**）
          → rt.Ready(waiter, n, errno)
指标（atomic，无锁）：aioInFlight / reapBacklog / reaperIdle / reaperBusy
伸缩（由 SDK 的 10ms ticker goroutine 驱动，**不是 sysmon**——sysmon 在 runtime 内部不可挂接）：
  扩容：reapBacklog > reaperBusy*64  或 (reaperIdle==0 && aioInFlight 增长)
  缩容：reaperIdle > 1 && aioInFlight < 阈值持续 1s → pal_aio_wakeup(shard)
下限 1（否则完成事件无人收割）；上限 min(GOMAXPROCS,8)
```
> **与原方案的唯一差异**：原方案把伸缩挂在 `sysmon` 上；新架构里 sysmon 属于宿主 runtime 且不可挂接，故改为 SDK 的一个 10ms ticker goroutine（成本可忽略，语义等价）。此项记入 §7 裁决表。

### 3.3 CQ 分区（保留 v5 的改进，并吸收 Q33 的"每 P 一 ring"演进）

- v1：`shards = min(GOMAXPROCS,8)`，`shard = hash(waiter) % shards`，**每个 shard 一个 reaper**，天然无竞争、无惊群。
- 原方案 Q33 关于"io_uring 不惊群 / IOCP 只唤醒一个"的说法：对 `GetQueuedCompletionStatus`（单条）成立，但对 **`GetQueuedCompletionStatusEx`（批量）不成立**（多线程可同时收割同一端口）→ 分区是更稳的答案。
- roadmap v4：**每 P 一个 ring**（submit 走本 P SQ，reaper 与 P 绑定），分区是其过渡形态。

### 3.4 记账（恢复 Q32 的 entersyscall 讨论）

| 线程 | 记账方式 | 说明 |
|---|---|---|
| 业务 goroutine | **不进入 `_Gsyscall`**，而是 `gopark`（`_Gwaiting`） | 这是"异步省线程"的调度器层表达：g 挂起、m 自由 |
| reaper | **自动进入 `_Gsyscall`** | reaper 调 `pal_aio_wait`，SDK 用 `syscall.Syscall6` 实现 → `syscall` 包内部自动 `entersyscall`（`syscall/syscall_linux.go:73`），**无需手写** |
| 同步路径 | `_Gsyscall`（m 陪着睡） | 与原方案一致 |

`entersyscall` 的角色因此收缩为：**只剩 reaper 与真正的同步阻塞调用**（恢复 Q32 结论）。

### 3.5 futex 自举悖论（恢复 Q32，作为硬边界）

`gopark` 的底层等待依赖 futex/sema；因此 **futex 永远不能走 VKL**。同理 v1 的 socket 继续走 netpoller（v4 才统一）。这不是偷懒，是等待机制不能用自己的上层抽象实现自己。

---

## 4. 语义与正确性（沿用 v5 §3.5，补原方案两条）

| 契约 | 规格 |
|---|---|
| short read/write | 返回实际字节数；调用方循环 |
| offset | `OpRead/Write` 用 fd 位置（fd 表维护）；`OpPread/Pwrite` 显式、不改位置；`offset<0` 表示"用当前位置"（原方案 Q18 语义） |
| `O_APPEND`/`PAL_AIO_APPEND` | 引擎不支持原子追加 → 该请求降级同步 |
| EINTR | 宿主内部重试 |
| deadline | 常规文件不支持（与 Windows 原生一致）；socket 走 netpoller |
| close 与在飞 | 先 `pal_aio_cancel(fd,0)` 并**等待该 fd 全部 CQE 收割完**再返回（比原生 Linux 严格，入差异登记表） |
| buf 生命周期 | `runtime.KeepAlive(buf)` 到返回；栈 buf 自动降级同步 |
| 顺序 | 同 fd 默认保序（`PAL_AIO_LINK`）；跨 fd 无保证 |
| 取消 | 尽力而为；**CQE 仍可能返回成功**，以 CQE 为准（原方案 Q18 语义） |
| **multi-shot** | 收到 `CQE_MORE` 表示该请求仍有效；guest 不得重复提交同 waiter |

---

## 5. 路线图（对齐原方案：ABI 通用、实现分批）

| 阶段 | 内容 | 验收 |
|---|---|---|
| **V0** | ABI 冻结（全部 opcode 定义）+ `engine=none/threadpool` + guest 骨架 + 三档开关 + 标定框架 | 行为与无 VKL 完全一致（A/B 对照） |
| **V1** | 文件 opcode + io_uring + 分区 + 弹性 reaper + 批量提交 + 取消 | 10k 并发 1MB 读线程数 ≤ `GOMAXPROCS+8`；4K 场景不退化 >10%；突发 10k CQE 的 goready P99 < 100µs |
| **V2** | Windows：IoRing → IOCP；同一批用例 | 同一 `std.myx` + 同一批模块过 V1 |
| **V3** | 目录 opcode（READDIR/STAT/FSTAT）+ multi-shot + 慢速自适应阈值 | 目录密集场景线程下降；阈值自适应可开关 |
| **V4** | 网络 opcode + 与 netpoller 统一 + 每 P 一 ring | socket 并发模型统一 |
| **V5** | `EXEC` | 视需求 |

---

## 6. 与整体架构的契合核对

| 既有设计 | 契合方式 | 需改动 |
|---|---|---|
| `std.myx` bootstrap 先行 | VKL guest 在 std.myx 内，S5 阶段调 `myos_vk_init` | 否 |
| 三命名空间 | `myos.dev/vk`→std.myx（登记进 `std.myexport`）；`myos.dev/rt`→宿主 | 是（登记一项） |
| 编译期独立 | VKL 全在 std.myx 内，模块无感 | 否 |
| 入口 `func main()` | 无关 | 否 |
| 热更（程序粒度） | 模块退出时其在飞 I/O 随 goroutine 结束被 cancel；VKL 状态在 bootstrap，不热更 | 否 |
| PAL 非 syscall 仿真 | opcode 是 WASI 风格抽象（read/write/pread/fsync/open/accept…），不含 Linux syscall 号 | 否 |
| 运行时归宿主 | park/ready 经 `myos.dev/rt`（patch 04 导出 `gopark/goready` 稳定包装） | patch 04 增加 3 个导出 |

---

## 7. 差异裁决（原方案 vs 我的 v5，逐条给结论）

### 7.1 阈值自适应：EMA（原）vs 启动期标定（我）

| 维度 | sysmon EMA（原方案 Q21） | 启动期标定（我的 v5） |
|---|---|---|
| 稳态确定性 | 差（10s 才反馈，冷启动不可预测） | 好（一次定死） |
| 可测试性 | 差（依赖 sysmon 周期，难以单测） | 好（标定函数可单测） |
| 适配漂移（宿主 IO 栈变化） | 好 | 差（重启才更新） |

**裁决**：**v1 用启动期标定**（确定性优先，且可写入 `release-state.json` 复用）；**v3 增加可选慢速自适应**（默认关，带迟滞与上下界）。理由：v1 阶段最大的风险是"不可预测的性能抖动"，EMA 会放大它。

### 7.2 reaper 伸缩驱动：sysmon（原）vs SDK ticker（本文）

**裁决**：SDK ticker。sysmon 在 runtime 内部无挂接点（`runtime/proc.go` 未导出钩子），强行 fork 它会把 patch 面积扩大且每版本易碎；SDK 的 10ms ticker 成本可忽略、语义等价。

### 7.3 惊群：原方案"不会惊群" vs 我的"会"

**裁决**：原方案对 `GetQueuedCompletionStatus`（单条）正确；对 `Ex`（批量）不成立。**用 CQ 分区从根上消除该问题**，并把"每 P 一 ring"作为 v4 演进。

### 7.4 单轨（全异步）vs 双轨（文件异步 + socket 走 netpoller）

**裁决**：维持双轨到 v4。futex 自举悖论（原方案 Q32 自己指出）说明"全异步"存在理论下界；socket 已有成熟 netpoller，提前替换收益小、风险大。

### 7.5 threadpool 兜底 vs 全同步降级

**裁决**：**采用原方案的 threadpool 兜底**（ABI 语义完整、路径唯一、可后续换引擎），同时保留 `--aio=off` 的全同步逃生开关。

---

## 8. 成本与里程碑变化

| 项 | v5.0 | v5.1 |
|---|---|---|
| `std.myx`（含 VKL guest） | ≈2,450 | **≈2,650**（批量 + waiter 令牌 + 三档开关 + 四因子策略） |
| 宿主 PAL/SDK | Linux ≈900 / Win ≈2,600 | Linux ≈1,000 / Win ≈2,800（弹性池 + 批量 + WAKEUP + 引擎探测） |
| fork patch | ≈340 | ≈340（不变） |

| 里程碑 | 内容 |
|---|---|
| M0–M4 | 同 v5（M2 含 V0） |
| **M5** | VKL V1（文件 + io_uring + 分区 + 弹性 reaper + 批量 + 取消） |
| M6 | Windows 宿主 + VKL V2（IoRing/IOCP） |
| M7 | 治理与 conformance |

---

## 9. 需你确认（v5.1）

| # | 决策 | 默认 |
|---|---|---|
| **K1** | ABI **通用**（opcode 全集今天定死，含网络/目录/进程），**实现分批** | 采用（恢复原方案原则） |
| **K2** | 保留 `user_data = 等待载体令牌` + 批量提交 + LINK/MORE/APPEND flags | 采用 |
| **K3** | **aio 永远可用**：threadpool 兜底，`engine=none` 仅在 `--aio=off` | 采用 |
| **K4** | 三级开关：编译期默认 / `MYOS_AIO` + `MYOS_AIO_ENGINE` / 运行期 atomic + admin | 采用 |
| **K5** | reaper 弹性池（1..min(GOMAXPROCS,8)），`pal_aio_wakeup` 缩容；驱动改用 SDK ticker | 采用 |
| **K6** | CQ 分区为 v1 默认；每 P 一 ring 为 v4 演进 | 采用 |
| **K7** | 阈值：v1 启动期标定；v3 可选慢速自适应 | 采用 |
| **K8** | futex 永不走 VKL；socket 到 v4 才并入 | 采用 |
| **K9** | `myos.dev/vk` 由 std.myx 提供并登记进 `std.myexport`；`myos.dev/rt` 由宿主提供 | 采用 |
