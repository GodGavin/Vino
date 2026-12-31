# MyOS 最终交付方案 v5.0（运行机制 · 虚拟内核层 VKL）

**补齐两项一等公民：① 宿主启动与运行的完整时序（含 `std.myx` 的加载顺序与失败语义）；② 虚拟内核层（VKL）——用户"全异步用户内核"思想的正式架构层，可扩展、不返工。**

> 基线 `go1.26.0`。本文建立在 v4.1（`std.myx` + 三命名空间 + 编译期独立）之上，替代 v4.1 §3 的"标准库行为"表述并新增 §4 VKL。
> v4 的入口模型（`func main()`）、wasip1 模板、PAL 形状、里程碑沿用。

---

## 1. 宿主启动与运行机制（完整时序）

### 1.1 部署件与角色

```
dist/<host>-<arch>/
  app / app.exe     宿主程序（GOOS=宿主）：原生 Go 运行时 + SDK + PAL + 模块加载器 + 用户编排
  std.myx           标准库模块（GOOS=myos，两宿主逐字节相同）：os/net/syscall/… + VKL(guest 半)
  modules/*.myx     业务模块（GOOS=myos）：只有用户代码 + 自带第三方
  release.toml      声明式加载清单（版本、模块、策略）
```

### 1.2 启动时序（S0–S8，每步都有失败语义）

| 步 | 动作 | 失败语义 |
|---|---|---|
| **S0** | 宿主进程启动：Go 运行时初始化 → `main.main` → `loader.New(opts)` | — |
| **S1** | **SDK 自举**：读取自身可执行文件的 `.symtab` 建立 `hostSyms`（`os.Executable()` + `debug/elf`/`debug/pe`）；校验构建约束（无 `-s/-w`、`CGO_ENABLED=0`）；解析 options；初始化日志 | 缺符号表 → 退出码 78（EX_CONFIG），提示"请勿使用 `-ldflags=-s`" |
| **S2** | **PAL 初始化**：探测引擎（`io_uring_setup` / `CreateIoRing` / IOCP）、建 vkernel 上下文（分区数）、设置路径根（`rooted/native/allowlist`）、建立 fd 表（0/1/2 → 标准流） | 引擎不可用 → 降级（`caps.aio=0`），不阻塞启动 |
| **S3** | **加载 `std.myx`（bootstrap，必须最先）**：映射→重定位→解析（`runtime.*`→宿主、`myos.dev/*`→宿主、其余→尚未有 std，故**只允许** std.myx 自身定义）→`addmoduledata`→`lastmoduleinit`→`doInit` | 版本不匹配（`abi`/`go-version`/`sdk-version`）→ 退出码 78；文件缺失 → 78 |
| **S4** | **注册 std.myx 的导出表**：从 `std.myexport`（随部署分发）加载 `[defined-symbols]` → 建立 `stdSyms`；此后模块才能解析标准库符号 | 清单与二进制不一致（`build-id` 校验）→ 拒绝启动 |
| **S5** | **vkernel 启动**：调 std.myx 导出的 `myos_vk_init`（符号名固定）→ 传入宿主 `rt` 句柄与引擎 caps → 完成阈值标定（`--no-calib` 可跳过） | 标定失败 → 用默认阈值，告警 |
| **S6** | **加载业务模块**：读 `release.toml` → 拓扑排序（按 `deps`）→ 逐个 `load`（同 S3 流程，但标准库符号解析到 `stdSyms`） | 单个模块失败 → 不影响已加载模块；`release.toml` 的 `required=true` 时整体退出 |
| **S7** | **运行**：对各模块调 `myos_main`（在新 goroutine 内，即模块自己的 `func main()`）；启动 reaper goroutine；启动 admin 端口；进入 watch 循环 | 模块 `main` panic → `recover` → 按 Supervisor 策略 |
| **S8** | **热更循环**：`POST /apply` 或目录变化 → Upgrader 状态机（v3 §7.4 十阶段） | 回滚语义见 v3 §7.4 |

**关键结论（回答你的问题 1）**：
- **必须先加载 `std.myx`，再加载用户模块**。原因不是"约定"，而是**符号解析的必然**：模块的标准库符号（`os.Open` 等）只能在 `stdSyms` 建立后解析（S4）。加载器在 S6 前若发现 `stdSyms` 为空，直接拒绝。
- `std.myx` 是 **bootstrap 模块**：不可热更（热更它等于换掉所有模块的标准库，`moduledata` 又不可卸载 → 必须进程级蓝绿）；它的版本在 `release.toml` 的 `[bootstrap]` 段固定，与 SD 一起原子发布。

### 1.3 进程内运行视图

```
app 进程
├── 宿主世界：Go 运行时（GMP/GC/netpoller/抢占）+ SDK
│     ├── loader：hostSyms / stdSyms / 模块表 / Registry / Supervisor / Upgrader
│     ├── PAL：文件/socket 直通 + vkernel 后端（io_uring/IoRing/IOCP/线程池）
│     └── rt：Park/Ready/Cancel（gopark/goready 的稳定包装，patch 04 导出）
│
├── std.myx（bootstrap）：myos 标准库 + VKL(guest 半)
│     └── 提供 os/net/syscall/… 的全部实现
│
└── 业务模块 × N：只有用户代码；标准库符号 → std.myx；运行时/rt → 宿主
     每个模块的 func main() 跑在自己的 goroutine 里（程序模型）
```

---

## 2. `std.myx` 的行为与 Go 原生的一致性（回答你的问题 2 的前半）

### 2.1 结论：**目标一致，但必须用契约与测试保证，不能靠假设**

`std.myx` 是**一个二进制**，两宿主共用；它的"行为"由 PAL 实现决定。因此：

| 层次 | 是否一致 | 说明 |
|---|---|---|
| **语言/运行时语义**（goroutine、GC、defer、panic、interface、map…） | ✅ 完全一致 | 运行时是宿主的原生 Go 运行时 |
| **标准库 API 语义**（`os.ReadFile`、`net.Listen`、`io.Copy`…） | ✅ 一致（构造上） | std.myx 用上游标准库代码（wasip1 模板改造），不是重写 |
| **OS 相关行为**（errno、权限、符号链接、`/proc`、大小写敏感、路径分隔符） | ⚠️ **由 PAL 映射保真度决定** | 这是必须用测试锁定的部分 |

### 2.2 保真度的工程保证：三层机制

**机制 1：PAL 语义映射表（强制规格）** —— 每个 PAL 原语都要写清"Linux 实现 / Windows 实现 / 与两侧原生 Go 的差异"：

| PAL 抽象 | Linux 映射 | Windows 映射 | 已知差异（须写进文档） |
|---|---|---|---|
| `PathOpen` | `openat` | `CreateFileW` | Windows 无 `O_NOFOLLOW`；`O_DIRECTORY` 需显式检查 |
| `PathStat` | `statx`/`fstatat` | `GetFileInformationByHandleEx` | `Uid/Gid/Dev` 在 Windows 无意义（填 0）；`Ino` 用 `FileIndex` 近似 |
| `PathRename` | `renameat` | `MoveFileExW` | Windows 跨卷移动失败（`EXDEV`），与 Linux 同样返回 `EXDEV` |
| `FdSync` | `fsync`/`fdatasync` | `FlushFileBuffers` | 目录 fsync 在 Windows 无效（返回成功） |
| `RandomGet` | `getrandom` | `BCryptGenRandom` | 无差异 |
| `ClockTimeGet(MONOTONIC)` | `clock_gettime` | `QueryPerformanceCounter` | 精度差异（100ns） |
| `PollOneoff` | `epoll_wait` | `WSAPoll` + IOCP | 三者语义已按 one-shot/ET 规范化（v2 §E7/D-9） |

**机制 2：一致性测试（conformance suite）** —— 同一份测试代码跑三种执行方式，逐项比对：

```
方式 A：上游原生 Go（linux/amd64）
方式 B：上游原生 Go（windows/amd64）
方式 C：myos std.myx（在 linux 宿主）
方式 D：myos std.myx（在 windows 宿主）
判定：C ≈ A（同宿主族），D ≈ B（同宿主族）；A 与 B 的差异 = 已知平台差异，不要求一致
```
覆盖：`os`（文件/目录/权限/符号链接/错误码）、`net`（socket 选项/地址/超时/错误）、`time`、`crypto/rand`、`os/exec`（若启用）、`path/filepath`。

**机制 3：差异登记表（不假装一致）** —— `docs/platform-diff.md` 由测试自动生成，列出"C 与 A 的差异"，每条说明原因与影响。任何新增差异必须在 CI 中显式批准（golden file），防止悄悄漂移。

### 2.3 因此对你的问题 2 的准确回答

> "std.myx 标准库模块的行为和 go 原生 go 在各个 os 平台保持一致对吧？"

**设计目标：是**（用上游代码 + 保真 PAL + conformance 测试保证）；**机制上：行为跟随宿主**（因为 PAL 在 Windows 上映射到 Win32，不模拟 Linux）；**工程上：用差异登记表显式管理不一致**。这正是"标准库不需要跨宿主"的正确含义——我们追求"在每个宿主上与原生 Go 一致"，而不是"两宿主之间彼此一致"。

---

## 3. 虚拟内核层（VKL）：定位与架构（回答你的问题 2 的后半）

### 3.1 先确认：**v4.1 里没有 VKL**，只有零散的 `pal_aio_*`

| v4.1 现状 | 问题 |
|---|---|
| `pal_aio_create/submit/wait/cancel/wakeup` 五个原语散落在 PAL 里 | ① 没有"策略层"，`useAIO` 无处安放；② 没有把"提交/完成/挂起/唤醒"这条链讲清；③ 没有扩展位，加新异步能力要改 PAL 合同 |
| std.myx 的 `os`/`internal/poll` 直接调 PAL 阻塞原语 | 文件 I/O 在 Linux 上是**同步阻塞**（实测 `internal/poll/fd_unix.go:176` 的 `Pread` 直接 `syscall.Pread`），goroutine 一阻塞就占一个 OS 线程 → 10k 并发读 = 大量线程 |

**结论：必须新建 VKL 层**，把"异步内核"从原语碎片升格为一等架构层。

### 3.2 VKL 的三段式（guest 半 / 宿主半 / 引擎）

```
┌─ std.myx（GOOS=myos，guest 半）────────────────────────────────────────┐
│  os.File.Read / internal/poll.FD.Read                                   │
│            │                                                            │
│            ▼                                                            │
│  ┌── VKL-guest：myos.dev/vk（编进 std.myx）──────────────────────────┐   │
│  │  ① fd 分类 + 策略（sync / async）                                  │   │
│  │  ② 请求构造（opcode/fd/buf/off/flags）                             │   │
│  │  ③ 调 rt.SubmitAndWait（宿主提供）→ 本 goroutine 被 gopark         │   │
│  │  ④ 语义保持：short read / offset / EINTR / O_APPEND / deadline      │   │
│  │  ⑤ 降级：引擎不支持 → 回退同步 PAL 调用                            │   │
│  └─────────────────────────────────────────────────────────────────────┘  │
└───────────────────────────────┬────────────────────────────────────────┘
              │ ③ 跨命名空间调用（myos.dev/rt → 宿主）
              ▼
┌─ 宿主（原生 Go + SDK）─────────────────────────────────────────────────┐
│  rt（patch 04 导出）：SubmitAndWait / SubmitAsync / Cancel / Caps        │
│      · 内部调用 runtime.gopark（等待）与 runtime.goready（唤醒）        │
│  PAL 的 vkernel 后端：                                                  │
│      · aio_create(shards) / aio_submit / aio_wait / aio_cancel          │
│      · 引擎：io_uring → IoRing → IOCP → 线程池（逐级降级）              │
│  reaper goroutine × shards：睡在 aio_wait 上，收割 CQE → rt.Ready()     │
└────────────────────────────────────────────────────────────────────────┘
```

**为什么这样切分（关键设计决策）**：
- **park/ready 必须在宿主**：`gopark`/`goready` 是 runtime 内部函数（`runtime/proc.go:445/481`），只有宿主（绑定原生运行时）能安全调用；guest 侧通过 `myos.dev/rt` 间接使用。**这就是"内核线程之外的等待载体"的真正实现**：等待载体 = 被 `gopark` 挂起的 goroutine；唤醒载体 = 宿主 reaper。
- **策略必须在 guest**：只有 guest 知道 `len(buf)`、当前 goroutine 能否挂起、fd 类型；放宿主会导致"白付一次提交再放弃"。
- **引擎必须在宿主**：io_uring/IOCP 是宿主 OS 能力，guest 二进制不能直接引用。

### 3.3 API 规范（v1，冻结）

```go
// myos.dev/rt —— 宿主实现（std.myx 与模块都可调用；属于"宿主命名空间"）
package rt

type Op uint8
const ( OpRead Op = iota; OpWrite; OpPread; OpPwrite; OpFsync; OpOpen; OpClose )

type Req struct {
    Op    Op
    FD    int32
    Buf   []byte
    Off   int64      // OpPread/OpPwrite 使用；其他忽略
    Path  string     // OpOpen 使用
    Flags int32      // OpOpen 使用（PAL 抽象 O_*）
    Mode  int32
}

// 提交并等待（v1 主入口）：内部完成 submit → gopark → 被 reaper goready
func SubmitAndWait(r *Req) (n int, errno int32)

// 能力查询（启动时一次）
type Caps struct {
    Engine      uint8   // 0=none 1=threadpool 2=iocp 3=ioring 4=io_uring
    Shards      int32
    MaxReqs     int32
    SupportsLink, SupportsCancel, SupportsMultishot bool
}
func QueryCaps() Caps

// 取消（v1：尽力而为；CQE 仍可能返回成功）
func Cancel(fd int32) int32
```

```c
/* PAL 侧（vkernel 后端，仍是 WASI 风格抽象，不是 syscall 仿真） */
int32_t pal_aio_create(int32_t shards);
int32_t pal_aio_submit(int64_t ctx, const pal_aio_req* reqs, int32_t n, int32_t* accepted);
int32_t pal_aio_wait(int64_t ctx, int32_t shard, pal_aio_cqe* out, int32_t max,
                     int64_t timeout_ns, int32_t* woke);
int32_t pal_aio_cancel(int64_t ctx, int32_t shard, int64_t fd);
int32_t pal_aio_wakeup(int64_t ctx, int32_t shard);
```

### 3.4 策略：`useAIO`（guest 侧，逐次判定）

```go
//go:nosplit
func useAIO(kind fdKind, n int) bool {
    if vk.engine == vkNone { return false }             // 引擎不可用
    if kind != fdRegular { return false }               // v1：仅常规文件
    if !canParkSafely() { return false }                // g0 / lockedm / 持有 runtime 锁
    if n >= vk.threshold { return true }                // 大 I/O：摊销提交成本
    if vk.inflight >= vk.shards*32 { return true }      // 高并发：省线程
    return false
}
```
- **阈值来自启动期标定**（S5）：对 4K/16K/64K/256K/1M 各 200 次比较"同步 PAL 调用"与"VKL 异步"的 P50，取首个异步更快的尺寸；结果写入 `release-state.json`，`--no-calib` 用默认 64KB。
- **不采用 sysmon EMA**（反馈延迟、两路互相追逐、不可测）。

### 3.5 语义保持规格（VKL 必须与 `internal/poll` 契约逐条对齐）

| 契约 | 规格 |
|---|---|
| `short read` | VKL 返回实际字节数，`n < len(buf)` 是合法的；调用方负责循环 |
| 偏移 | `OpRead/OpWrite` 使用 fd 当前位置（由 fd 表维护）；`OpPread/OpPwrite` 显式偏移、不改变位置 |
| `O_APPEND` | 引擎不支持原子追加时 → **该 fd 强制走同步路径**（正确性优先） |
| `EINTR` | 宿主侧内部重试（`ignoringEINTR` 等价）；guest 不感知 |
| `deadline` | 常规文件**不支持**（与 Windows 原生一致，返回 `ErrNoDeadline`）；socket 走 netpoller |
| `close` 与在飞请求 | **VKL 先 `Cancel` 并等待该 fd 的全部 CQE 收割完毕再返回**（比原生 Go Linux 更严格；写入差异登记表） |
| buf 生命周期 | 调用方 `runtime.KeepAlive(buf)` 到 `SubmitAndWait` 返回；GC 不移动堆对象，故堆 buf 安全；**栈 buf 必须先提升**（VKL 内部检测 `stack` 并回退同步） |
| 顺序性 | 同 fd 的请求默认**保序**（`PAL_AIO_LINK`）；跨 fd 无保证 |
| 错误映射 | 宿主 errno → PAL `E*`（与 Linux 编号对齐）→ std.myx 转成 `syscall.Errno` |

### 3.6 可扩展机制（这是你强调"不能返工"的关键）

**(a) opcode 只增不改 + 能力协商**

```c
enum pal_aio_opcode {
    PAL_AIO_NOP=0, READ=1, WRITE=2, PREAD=3, PWRITE=4, FSYNC=5, OPEN=6, CLOSE=7,
    /* v1.1 追加 */ READDIR=8, STAT=9,
    /* v2 追加 */ SOCK_ACCEPT=16, SOCK_CONNECT=17, EXEC=24, DNS=25,
    /* 上限 63，之后换 aio_abi_version=2 */
};
```
**规则**：guest 对未知 opcode **必须**返回 `EOPNOTSUPP` 并降级到同步路径；宿主对未知 opcode 返回 `EOPNOTSUPP`。→ 新增能力**永不破坏旧部署**。

**(b) 三段式扩展点（新增一种异步能力 = 加三项，不改既有代码）**

| 扩展点 | 位置 | 内容 |
|---|---|---|
| ① opcode + 语义条目 | `vk/opcode_table.go` | `{opcode, 同步实现, 构造 req, 结果解释, 所需 caps}` |
| ② 宿主后端实现 | SDK `pal/aio_<engine>.go` | 把 opcode 映射到引擎操作（io_uring `IORING_OP_*` / IOCP 请求） |
| ③ conformance 用例 | `testdata/conformance/` | 该能力的语义测试 |

**(c) 版本与降级矩阵**

| 场景 | 行为 |
|---|---|
| 宿主无引擎（老内核 / 沙箱禁 io_uring / 旧 Windows） | `engine=none` → 全同步；`caps.aio=0`；行为仍正确 |
| 宿主有引擎但缺某 opcode | 该 opcode 走同步；仅性能差异 |
| guest 版本新、宿主旧 | `QueryCaps()` 缺失字段视为 0；opcode 未知即降级 |
| 宿主新、guest 旧 | 宿主只实现旧 opcode 路径即可 |

### 3.7 路线图（一步步来，每步独立可验收）

| 阶段 | 内容 | 验收 |
|---|---|---|
| **V0（M2 的一部分）** | VKL 骨架 + `engine=none` 全同步路径 + rt API + 标定框架 | 行为与无 VKL 完全一致（A/B 对照测试） |
| **V1** | **异步文件 I/O**：`READ/WRITE/PREAD/PWRITE/FSYNC/OPEN/CLOSE`；Linux io_uring；分区 CQ；取消 | 10k 并发 1MB 读，`/sched/threads` ≤ `GOMAXPROCS+8`；4K 场景不比同步慢 >10% |
| **V2** | Windows 引擎：IoRing（文件，Win11 22000+）→ IOCP（兜底）；同一批测试 | 同一模块在两宿主通过 V1 全部用例 |
| **V3** | `READDIR/STAT` 异步 + multishot + `SubmitAsync`（回调式） | 目录遍历密集场景线程数下降 |
| **V4** | **socket 纳入 VKL**（把 netpoller 作为同一引擎的 poll 后端） | `net` 并发模型统一，无双重等待路径 |
| **V5** | `EXEC`/`DNS` 异步 | 视需求 |

> **为什么 V4 才动 socket**：socket 已有成熟 netpoller（Go 原生），提前替换收益小风险大；VKL 先把"文件 I/O"这块 Go 原生最弱的部分拿下来（原生 Linux 文件 I/O 是同步阻塞，`internal/poll/fd_unix.go:176` 实测直接 `syscall.Pread`）。

### 3.8 VKL 与既有设计的一致性核对（回答你"是否匹配契合"）

| 既有设计 | VKL 如何契合 | 是否需要改 |
|---|---|---|
| 模块编译期独立（只读 `std.myexport`） | VKL 在 std.myx 内实现，模块无感 | 否 |
| 三命名空间（`runtime.`→宿主、`myos.dev/`→宿主、其余→std.myx） | `myos.dev/vk` 在 std.myx 内（属"其余"）；`myos.dev/rt` 在宿主（属 `myos.dev/`） | **是：须把 `myos.dev/vk` 明确为 std.myx 提供的包**（唯一需要在 `std.myexport` 里登记的 myos 包） |
| 入口 = `func main()` | 无关，VKL 在 I/O 路径上 | 否 |
| 热更（程序粒度） | VKL 状态在 std.myx（bootstrap，不热更）；模块热更时其在飞 I/O 随 goroutine 退出而取消 | 否 |
| PAL「不是 syscall 仿真」 | VKL 的 opcode 是 WASI 风格抽象（read/write/pread/fsync/open），不是 Linux syscall 号 | 否 |
| `runtime` 归宿主 | park/ready 通过 `myos.dev/rt` 调宿主导出的 runtime 包装 | 否（patch 04 增加 3 个导出） |

---

## 4. `std.myx` 的对外暴露面（需要更新的一处）

`std.myexport` 的 `[provided-packages]` 追加两项：

```
[provided-packages]
os net syscall internal/poll time crypto/rand fmt ...        # 标准库
myos.dev/vk                                                   # VKL guest 半（**由 std.myx 提供**）
```
而 `myos.dev/rt`、`myos.dev/loader`、`myos.dev/service`、`myos.dev/aio` 始终由**宿主**提供。

> 这条修正很重要：否则模块若 import `myos.dev/vk` 会解析到宿主（不存在）→ 加载失败。

---

## 5. patch 预算变化

| 项 | v4.1 | v5.0 |
|---|---|---|
| fork patch | ≈300 行 | **≈340 行**（patch 04 增加 `rt` 的 3 个导出：`AioPark/AioReady/AioCancelHook`） |
| std.myx（含 VKL） | ≈1,800 + 200 | **≈1,800 + 200 + 450**（VKL guest：策略/请求/语义/降级） |
| 宿主 PAL | Linux ≈600 / Win ≈1,800 | Linux ≈900 / Win ≈2,600（含 vkernel 后端 + reaper + 引擎探测） |
| 加载器 | ≈900 | ≈900（不变） |

---

## 6. 里程碑（并入 VKL）

| # | 里程碑 | 验收 |
|---|---|---|
| M0 | patch + std.myx 骨架 + `std.myexport` | 模块加载成功；`SYSCALL=0` |
| M1 | 加载器 + 三命名空间 + 模块 `main` 运行 | `hi` 打印；`fmt` 来自 std.myx |
| M2 | 文件/时间/随机通（**V0：VKL 骨架 + engine=none**） | conformance A≈C 全绿；行为与无 VKL 一致 |
| M3 | 网络 + http | `curl` 200 |
| M4 | 服务模型 + 热更 | 零失败热更 + 回滚 |
| **M5** | **VKL V1（io_uring 异步文件 I/O）** | 10k 并发读线程数 ≤ `GOMAXPROCS+8`；小 I/O 不退化 |
| M6 | Windows 宿主 + **VKL V2（IoRing/IOCP）** | 同一 `std.myx` + 同一批模块过 M1–M5 |
| M7 | 治理：conformance 差异登记 + 审计 4 子命令 + 20 库回归 | 全绿 |

---

## 7. 需你确认（v5.0）

| # | 决策 | 默认 | 说明 |
|---|---|---|---|
| **K1** | 宿主启动**必须先加载 `std.myx`**（S3/S4 之后才能解析模块符号） | 采用 | 符号解析的必然，不是约定 |
| **K2** | `std.myx` 是 bootstrap：不可热更，版本与 SDK 原子发布 | 采用 | `moduledata` 不可卸载 |
| **K3** | 标准库行为 = **每个宿主上与原生 Go 一致**（靠 PAL 保真 + conformance + 差异登记），不是"两宿主彼此一致" | 采用 | 直接回答你的问题 |
| **K4** | 新增 **VKL 为独立架构层**：guest 半在 `std.myx`（`myos.dev/vk`）、宿主半在 SDK（`myos.dev/rt` + `pal_aio_*`） | 采用 | 你强调的可扩展性关键 |
| **K5** | VKL 的 park/ready 由宿主实现（`runtime.gopark/goready` 稳定包装） | 采用 | 等待载体 = 挂起 goroutine；唤醒 = reaper |
| **K6** | VKL 路线图 V0→V5（先文件、再 Windows、再目录、最后 socket） | 采用 | 每步独立验收，不返工 |
| **K7** | `myos.dev/vk` 由 `std.myx` 提供（需登记进 `std.myexport`） | 采用 | 否则模块解析失败 |
| **K8** | VKL 语义以 `internal/poll` 契约为准，`close` 时等待在飞 CQE（比原生更严格） | 采用 | 写入差异登记表 |
