# MyOS 最终交付方案 v5.3 — 兼容性验证（如何证明与原生 Go 完全兼容）

**核心方法论：原生 Go 就是唯一 oracle（判据）。凡是"我们的代码替换了上游代码"的地方，都用差分执行比；凡是"我们复用上游代码"的地方，用上游测试套件直接跑；凡是"原生没有对应物"的地方（loader/VKL），用模型测试与不变量。**

> 基线 `go1.26.0`。本文是 v5.x 的验证章节，可直接作为测试计划交付。

---

## 0. 先定义"完全兼容"（否则无法判定）

把"兼容"拆成 6 个可独立判定的层级。**只有 L0–L5 全部达标才可称"完全兼容"**；任何一层不达标都必须显式登记为差异并给出影响面。

| 层级 | 含义 | 判定标准（硬指标） |
|---|---|---|
| **L0 语言/编译器** | Go 语言语义（类型、泛型、逃逸、内联、常量、并发原语） | Go 官方 `test/` 语言测试套件通过率 **100%**（除仅对特定 GOOS/GOARCH 有意义的用例） |
| **L1 运行时** | goroutine/GC/defer/panic-recover/interface/map/channel/抢占/栈扩张 | `runtime`、`sync`、`internal/...` 相关包测试通过率 **100%** |
| **L2 标准库语义** | `os`/`net`/`time`/`crypto`/`encoding`/`io`/`path` 等 | 上游 stdlib 测试通过率 ≥ **99%**，剩余全部进入差异登记表并有书面理由 |
| **L3 差分等价** | 同一程序在原生与 myos 下**可观察行为一致** | 差分用例集 **100%** 一致（输出/退出码/错误值/文件树） |
| **L4 生态** | 真实第三方库可用 | 语料库 `go build` **100%**、`go test` 通过率 ≥ **95%**（与原生对照） |
| **L5 性能** | 无异常退化 | `benchstat` 同机对照：计算类 ≥ 0.97×，I/O 类 ≥ 0.90×，VKL `auto` vs `off` 差异 ≤ 10% |

**"完全兼容"的准确表述**：L0–L5 达标，且差异登记表（`docs/platform-diff.md`）的每一条都有：现象、根因、影响面、是否可修、替代方案。

---

## 1. 可能偏离原生的四个来源（测试要对着它们设计）

| 来源 | 是否我们写的 | 偏离风险 | 对应手段 |
|---|---|---|---|
| 编译器 / 链接器（`go-myos`，patch ≈340 行） | 我们的 patch | 低（只加 GOOS 注册 + buildmode + 导入配置） | L0 语言套件；patch 自测 |
| **运行时** | **上游原样**（宿主原生） | **极低**（就是 Go 自己的 runtime，只多了导出包装） | L1 运行时套件 |
| **标准库（`std.myx`）** | **我们的移植**（wasip1 模板） | **高** ← 主要风险 | L2 上游 stdlib 套件 + L3 差分 |
| **loader / VKL** | 我们的实现 | **高**（原生无对应物） | 模型测试、不变量、fuzz、压力 |

**结论：80% 的验证精力应投在 L2/L3 与 loader/VKL 上**，L0/L1 只需跑通即可（它们几乎不可能坏）。

---

## 2. 手段 A：直接跑上游测试套件（最高性价比）

### 2.1 语言层（L0）

```bash
# Go 自带语言测试套件（test/ 目录），用 run.go 驱动
cd $(go-myos/bin/go env GOROOT)/src
GOOS=myos GOARCH=amd64 go run run.go -- ../../test            # 全量
GOOS=myos GOARCH=amd64 go run run.go -- -v ../../test/fixedbugs   # 定向
```
判定：与 `GOOS=linux` 跑的**同一份**结果集比对（逐行 diff），差异必须全在 `testdata/skip-L0.txt` 里。

### 2.2 标准库层（L2）—— 关键技巧：**testenv 的 host-OS 别名**

上游 stdlib 测试里大量形如 `if runtime.GOOS == "windows" { ... }` 的期望分支。模块的 `runtime.GOOS` 是 `"myos"`，这些分支会走 `default` 而误判。硬改测试文件是不可接受的（每版本要重放 diff）。

**方案：只 patch 一个测试辅助包**（不进产品，只进 `go-myos` 的测试构建）：

```go
// src/internal/testenv/testenv.go（patch 06，仅测试期生效）
func HostOS() string {           // 新增：模块的"宿主真实 OS"
    if v := os.Getenv("MYOS_HOST_OS"); v != "" { return v }
    return runtime.GOOS
}
// 并把 testenv 里所有 `runtime.GOOS` 的判断改为 `HostOS()`
```
宿主侧运行测试时注入 `MYOS_HOST_OS=linux`（或 `windows`）。于是**上游测试的期望分支按宿主真实 OS 走**——这正是我们要求的语义（"在每个宿主上与原生 Go 一致"）。

```bash
# 产品级：跑 stdlib 测试（经 exec hook 到宿主）
export MYOS_EXEC=$PWD/dist/linux-amd64/app
export MYOS_HOST_OS=linux
GOOS=myos GOARCH=amd64 go-myos/bin/go test -count=1 -short \
    os io ioutil bufio path filepath net time sync sync/atomic \
    crypto/rand encoding/json fmt strings strconv sort
```
判定：通过率 ≥99%；失败项必须落在 `testdata/skip-L2.txt`，且每条注明"未实现 / 语义差异 / 不适用（如 chmod）"，并由 `myos-audit diff-bless` 生成 golden 文件——**skip 列表只允许带理由增长，禁止无声跳过**。

### 2.3 不能跑的部分（诚实列出）

| 类别 | 原因 | 替代 |
|---|---|---|
| `os/exec`、`os/user`、`os/signal` 的完整语义 | 模块内为受限实现 | 单独写契约测试（§3.4） |
| `syscall` 的 linux 专有调用（`ioctl`/`netlink`/`epoll` 直调） | 模块不暴露宿主 syscall | 归 L-C，不测 |
| `-race` 构建的模块 | race detector 需要 cgo（`CGO_ENABLED=0` 禁用） | 见 §6.2 的替代 |
| cgo 相关测试 | 不支持 cgo | 跳过 |

---

## 3. 手段 B：差分执行（原生 = oracle）—— 针对 L2/L3

### 3.1 程序级差分（最通用）

```bash
myos-difftest run \
  --prog   testdata/fs_ops/main.go \
  --native 'GOOS=linux GOARCH=amd64 go run ./testdata/fs_ops' \
  --myos   'dist/linux-amd64/app --run modules/fs_ops.myx' \
  --workdir /tmp/case-$$  --normalize 'tmpdir,pid,time'
```
采集并比对的观测量（缺一不可）：

| 观测量 | 归一化 | 说明 |
|---|---|---|
| `stdout` / `stderr` | 临时目录路径、pid、时间戳 | 文本逐字节 |
| 退出码 | — | 含 panic 时的一致性 |
| **返回的 error 值**（`err.Error()` + `errors.Is/As` 判定结果） | — | 语义核心 |
| **文件系统终态**（目录树 + 文件内容 + 权限位） | 路径前缀 | `os.ReadDir` 递归 dump |
| **PAL 调用轨迹**（`MYOS_TRACE=pal`）vs `strace -f` | syscall 名归一到 PAL 抽象名 | 见下 |
| 资源计数（fd 数、线程数、goroutine 数） | — | 无泄漏 |

**syscall 轨迹归一化**：把 native 的 `openat/read/write/fsync/renameat…` 映射到 PAL 抽象名（`PathOpen/FdRead/FdWrite/FdSync/PathRename`），再与 `MYOS_TRACE=pal` 的轨迹对齐比对**序列**（允许非语义差异如 `mmap`/`brk` 被过滤）。这能抓到"语义等价但路径不同"的隐患（例如本该一次 `openat` 却变成 `stat+open`→ 会改变 `O_CREAT|O_EXCL` 的竞态行为）。

### 3.2 文件系统属性测试（FS 语义最强）

```bash
myos-difftest fuzzfs --ops 10000 --seed 42 --depth 4
```
随机生成操作序列（`create/write/append/seek/truncate/rename/unlink/mkdir/rmdir/symlink/readdir/stat/open-flag 组合`），**同一序列分别作用于 native 与 myos**，逐操作比对：
- 返回值（含 `errno` 类别）
- 返回后 `stat` 的字段（size/mode/mtime 归一化）
- 目录树终态

失败即证明"某操作语义不同"。这是发现 `rename` 跨卷、`O_EXCL`、`unlink` 打开文件、`truncate` 增长等边角差异的唯一可靠手段。

### 3.3 errno / 错误值映射表测试

```go
// testdata/errno/main.go —— 表驱动
cases := []struct{ name string; op func() error; want error }{
  {"noent",     func() error { _, err := os.Open("/no/such"); return err }, fs.ErrNotExist},
  {"isdir",     func() error { _, err := os.OpenFile(dir, os.O_WRONLY, 0); return err }, syscall.EISDIR},
  {"notdir",    func() error { _, err := os.Stat(file + "/x"); return err }, syscall.ENOTDIR},
  {"exist",     func() error { _, err := os.OpenFile(f, os.O_CREATE|os.O_EXCL, 0o644); return err }, fs.ErrExist},
  {"perm",      ... }, {"nospace", ...}, {"notempty", ...}, {"loop", ...}, {"toolong", ...},
}
```
判定：`errors.Is(err, want)` 在 native 与 myos 下**逐个一致**；`err.Error()` 文本允许不同（`*PathError` 的前缀可能不同），但 `errors.Is` 必须一致（这是我们对外承诺的判定方式）。

### 3.4 受限能力的契约测试（无 oracle 的部分）

`os/exec`、`os/signal`、`os/user` 在模块内是受限实现，无法用差分，改为**契约测试**（把我们的规格写成断言）：

| 能力 | 契约 | 断言 |
|---|---|---|
| `os/exec` | 可执行（宿主代执行），子进程是宿主进程；`DisableExec` 时返回 `ErrPermission` | 启动 `sh -c 'echo hi'` 拿到 `hi`；关闭后返回指定错误 |
| `os/signal` | 白名单 `SIGINT/SIGTERM/SIGHUP` 可订阅；`SIGURG/SIGPROF/故障信号` 返回 `ErrSignalReserved` | 见 v5.2 P5 |
| `os/user` | `Current()` 返回宿主真实用户（由 PAL 提供） | `u.Uid == os.Getuid()` 字符串一致 |

---

## 4. 手段 C：模型测试与不变量（loader / VKL，原生无 oracle）

### 4.1 VKL 的核心不变量：**异步必须与同步不可区分**

```bash
# 同一工作负载，两条路径，输出必须逐字节相同
MYOS_AIO=off  dist/linux-amd64/app --run modules/io_workload.myx > off.out
MYOS_AIO=on   dist/linux-amd64/app --run modules/io_workload.myx > on.out   # 强制异步（含小 I/O）
MYOS_AIO=auto dist/linux-amd64/app --run modules/io_workload.myx > auto.out
cmp off.out on.out && cmp off.out auto.out
```
覆盖：顺序读/随机 `pread`/交错写/`fsync` 时机/短读/零长读/`O_APPEND` 并发追加/`close` 与在飞请求。**这是 VKL 最强的测试**——它不依赖 oracle，只用"自己的同步实现"作为 oracle。

### 4.2 waiter 状态机模型检查

把 `Idle→Armed→Parked→Done` 的 CAS 协议抽成纯状态机（无 goroutine），用 `testing/quick` 或 Go 1.26 的 `testing/synctest`（虚拟时钟/确定性调度）穷举交错：
- 断言 1：任何交错的终态 ∈ {Done}（不会卡在 Armed/Parked）
- 断言 2：结果只被消费一次
- 断言 3：`Cancel` 与 `Ready` 并发时终态仍为 `Done`
> `testing/synctest`（Go 1.25+）天生适合这种"虚拟时间 + 确定性并发"，能把 10⁶ 次交错压到秒级。

### 4.3 loader 的 fuzz 与不变式

| 不变式 | 测试 |
|---|---|
| 任意畸形 ELF/PE 不得崩溃、不得部分加载后遗留 `moduledata` | `go test -fuzz=FuzzLoadModule`（喂截断/错位/超大节/错误重定位类型） |
| 未解析符号必须在 `addmoduledata` **之前**失败（可安全回滚） | 构造缺符号模块，断言无泄漏（`/modules` 无新增） |
| 重复 `pluginpath` 必须被拒 | 加载同一模块两次 → 第二次报 `plugin already loaded`（由 Go 运行时保证，`runtime/plugin.go`） |
| 类型身份 | 模块实现 `service.Service` → 宿主 `Lookup` 断言成功；两个模块共享 std.myx 的 `*http.Client` → `reflect.TypeOf` 相同 |
| 初始化顺序 | 依赖拓扑序；`init()` 内可见依赖已初始化 |

### 4.4 抢占（v5.2 的 P1–P8）

按 v5.2 §6 执行；额外加：**在 `GOMAXPROCS=1` 下跑完整 L2 套件**，确保抢占路径在极端配置下也正确。

---

## 5. 手段 D：生态语料（L4）

```bash
# 语料库：分层挑选（纯 Go 优先）
#   Tier-1 纯计算：gjson, gois, copystructure, decimal, uuid, errors, testify, yaml.v3, toml
#   Tier-2 系统相关（只用 os/net）：zap, logrus, viper, cobra, pgx(纯Go), go-redis, grpc(纯Go)
#   Tier-3 已知 L-C：x/sys, gopsutil, fsnotify, netlink, go-sqlite3(cgo)
myos-ecosystem --list corpus.txt --report ecosystem-report.md
# 对每个库：GOOS=myos go build ./... && GOOS=myos go test -short ./...
# 并与 GOOS=linux 的同一库结果对照，输出"通过率差"
```
判定：L4 硬指标（build 100%，test ≥95%）；Tier-3 的失败必须命中预先声明的 L-C 原因，否则视为缺陷。

**关键**：语料库的结果必须能**复现**（`corpus.txt` 固定版本号），且每次 Go 升级后重跑——这是"版本迁移不退化"的回归网。

---

## 6. 手段 E：并发与安全（我们最薄弱的一环）

### 6.1 压力与泄漏

| 测试 | 方法 |
|---|---|
| goroutine 泄漏 | 用 Go 1.26 的 **`GOEXPERIMENT=goroutineleakprofile`** + `/debug/pprof/goroutineleak`（宿主侧开启）——模块与 VKL 的泄漏会直接暴露 |
| fd 泄漏 | 跑 10 万次 open/close 后比对 `/proc/<pid>/fd` 数量 |
| reaper 泄漏 | `MYOS_AIO=on` 反复扩缩容后断言 goroutine 数回落 |
| 丢失唤醒 | v5.2 P2（10⁶ 次扰动） |
| 高压并发 | `-cpu=1,2,8` × `-count=50` 跑 L2 套件 |

### 6.2 `-race` 的限制与替代（必须诚实）

race detector 需要 cgo，模块 `CGO_ENABLED=0` → **模块代码无法被 race 检测**。替代方案：
1. **宿主侧 `-race`**：用 `-race` 编译宿主（CGO_ENABLED=1 仅用于测试构建），跑同一批模块——能覆盖 SDK/loader/VKL 的竞争，覆盖不到模块内部；
2. **TSan 交叉验证**：把模块的**被测逻辑**抽成纯 Go 单元测试包，在宿主侧以普通包（非模块）形式 `-race` 跑；
3. **确定性并发测试**：`testing/synctest` + 模型检查（§4.2）；
4. **压力 + 断言**：`GOMAXPROCS=8 -count=100` 下的结果一致性。

> 该限制写入 `docs/limitations.md`，并在 L6 的验收报告里说明"模块内部数据竞争的检测覆盖率"。

### 6.3 故障与混沌

| 场景 | 断言 |
|---|---|
| 模块 nil 解引用 | `recover()` 捕获到 `runtime.Error`；宿主不崩（或按配置崩） |
| 模块栈溢出 | 正确 panic，非 SIGSEGV 裸崩 |
| 模块 `init()` 死循环 | `InitTimeout` 隔离（v5.2 R3） |
| 热更中途宿主被杀 | 重启后 `release-state.json` 一致，无半加载模块 |
| 引擎运行中失效（`io_uring` 被 seccomp 拒） | 降级到 `threadpool`，行为不变 |
| 完成事件突发 10k | goready P99 <100µs（v5.1 验收） |

---

## 7. 手段 F：性能等价（L5）

```bash
# 同机、同核、同负载
benchstat native.txt myos.txt
# 关键项：字符串/JSON/GC 压力（计算类）、文件随机读（I/O 类）、
#         http 吞吐（网络类）、VKL auto vs off（策略类）
```
阈值：计算类 ≥0.97×，I/O 类 ≥0.90×，`auto` vs `off` ≤10% 差异；任何超标项必须有根因分析（例如"所有 stdlib 调用经 PLT 间接跳转"导致的小函数开销——这是 `std.myx` 动态链接的固有代价，需量化并接受或缓解）。

---

## 8. CI 分层（把上述手段落到流水线）

| 层 | 触发 | 内容 | 时长目标 |
|---|---|---|---|
| **T0** | 每次提交 | 编译矩阵（2 宿主 × 2 架构）、`myos-audit` 4 子命令、loader/VKL 单测、waiter 状态机模型检查、`-short` 的 L2 子集 | <10 min |
| **T1** | 每日 | 完整 L2 套件（两宿主）、差分用例集、`fuzzfs` 1 万操作、VKL 同步/异步一致性、抢占 P1–P8 | <2 h |
| **T2** | 每版本 / Go 升级 | L0 语言套件、L4 生态语料、L5 性能、混沌与长稳（24h）、差异登记表复核 | 1–2 天 |
| **T3** | 每 Go 大版本 | 重新生成 `std.myexport`、复核 5 条结构断言（v4.1）、刷新 skip 与差异 golden | — |

**门禁规则（不可绕过）**：
1. `skip-L0/L2.txt` 只能**带理由**增长，且必须由 `myos-audit diff-bless` 生成 golden diff；
2. 任一 L 层指标的退化超过 1% → 阻断发布；
3. 差异登记表新增条目需两人评审；
4. T2 未全绿不得打 tag。

---

## 9. "通过"的最终判定（一页纸）

| 层 | 指标 | 当前设计能否达成 | 主要风险 |
|---|---|---|---|
| L0 | Go `test/` 语言套件 100% | ✅ 几乎必然（编译器只加了 GOOS） | patch 引入的链接期问题 |
| L1 | `runtime`/`sync` 套件 100% | ✅ 运行时是上游原样 | 模块注册（`addmoduledata`/`modulesinit`）出错 |
| L2 | stdlib ≥99% | ⚠️ 需投入 | **wasip1 模板的语义简化**（chmod/symlink/owner/stat 字段） |
| L3 | 差分 100% | ⚠️ 需投入 | PAL 映射细节（`O_EXCL`、`rename` 跨卷、`unlink` 打开文件） |
| L4 | build 100% / test ≥95% | ✅ 自包含模块 + 纯 Go 语料 | 第三方库的 GOOS 分支 |
| L5 | 计算 0.97× / I/O 0.90× | ⚠️ 动态链接开销 | 小函数跨模块调用成本 |

**最诚实的一句话**：L0/L1 由架构保证（运行时是上游原样），L2/L3/L5 是我们真正要打的三场仗，且都有可量化的验收线。

---

## 10. 需你确认

| # | 决策 | 默认 |
|---|---|---|
| **K18** | 引入 **patch 06：`internal/testenv.HostOS()`**（仅测试期，把 `myos` 期望映射到宿主真实 OS，使上游 stdlib 测试可原样运行） | 采用 |
| **K19** | L2 通过率线定 **99%**；skip 列表只准带理由增长，golden 化 | 采用 |
| **K20** | 差分执行必需的观测集：stdout/退出码/error值/文件树/PAL 轨迹/资源计数（6 项缺一不可） | 采用 |
| **K21** | 以"**VKL 同步 vs 异步逐字节一致**"作为 VKL 的发布前置条件 | 采用 |
| **K22** | 用 Go 1.26 `goroutineleakprofile` 作为泄漏门禁 | 采用 |
| **K23** | 承认 `-race` 对模块代码不可用，改用 4 项替代（宿主 race / 抽包 race / synctest 模型 / 高压一致性） | 采用 |
| **K24** | 生态语料固定版本、T2 全量重跑；L-C 失败必须命中预声明原因 | 采用 |
