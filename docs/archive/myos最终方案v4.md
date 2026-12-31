# MyOS 最终交付方案 v4.0（自包含模块 · 以 wasip1 为模板的 PAL）

**修正三处硬错误：① 模块必须自包含、绝不与宿主绑定；② 用户写原生 Go（含 `func main()`），入口就是 `main.main`；③ 构建命令必须显式 `GOOS=myos`，不再有 `-pluginpath`/`hostexport`。**

> 基线 `go1.26.0`。本文替代 v3.2 的产物模型与模块模型；v3 §7（热更状态机）、§9.1/§9.4（兼容与审计）仍有效。
> **作废**：v3.2 的 `hostexport.txt` 宿主绑定、`-myshared` 用户清单、`-ldflags=-pluginpath`、产物 D（共享库模块）、v3/v3.1 的强制 `NewModule` 入口。

---

## 0. 你指出的问题，逐条确认与更正

| # | 你的质疑 | 结论 | 更正 |
|---|---|---|---|
| 1 | 模块跨平台运行，**不会也不能和宿主绑定** | **完全正确**。v3.2 让模块从宿主解析标准库符号 = 把模块绑死在宿主的包集合上；宿主升级/裁剪包即导致模块加载失败 | 模块**自包含**：自带完整的 myos 标准库代码，只有 `runtime` 与 SDK 包由宿主提供（固定清单，与宿主内容无关） |
| 2 | 产物 C 命令**没写 `GOOS`，默认是什么，这对吗** | **不对，是我的错误**。`GOOS` 不写时默认 = 编译机所在系统（`go env GOOS`），会编出宿主二进制而不是 myos 模块 | 所有模块命令显式 `GOOS=myos GOARCH=<arch>`；并在 SDK 的 `go:generate`/Makefile 里固定，禁止裸 `go build` |
| 3 | 产物 D 是"什么鬼" | **应删除**。它是我为"跨模块共享第三方类型"硬造的概念，在自包含模型下既无必要也无意义 | 删除产物 D；跨模块交互改由 SDK 接口 + 序列化（§5） |
| 4 | `-ldflags="-pluginpath=..."` 是原生 plugin 写法吗？太丑 | **不是**。`-pluginpath` 是 `cmd/link` 的真实 flag（`cmd/link/internal/ld/main.go:70`），但 `go build -buildmode=plugin` 会**自动**从包路径推导并传入（并写入 `moduledata.pluginpath`，`symtab.go:722`）。让用户手写是错的 | 由 `-buildmode=myosmodule` 自动推导（`<module path>@<version>`）；用户命令里**不出现** `-pluginpath` |
| 5 | 让用户不能写 `main` 是不对的；不写 main 入口怎么定 | **完全正确**。用户的每个模块就是一个**完整的 Go 程序**，入口就是 `func main()`，零约定 | 恢复 `main.main` 作为唯一入口（§2） |

---

## 1. 编译命令全集（逐产物、可复制执行）

### 1.1 产物 A：`go-myos` 工具链（平台方，跟 Go 版本）

```bash
git clone https://go.googlesource.com/go go-myos && cd go-myos
git checkout go1.26.0
for p in patches/0*.patch; do git apply "$p"; done
cd src && ./make.bash
export PATH=/opt/go-myos/bin:$PATH
go version                                     # go version go1.26.0 ...
GOOS=myos GOARCH=amd64 go tool dist list | grep myos   # myos/amd64  myos/arm64
```

**patch 组成（≈ 300 行）**

| patch | 内容 | 行数 |
|---|---|---|
| `01-goos` | 注册 GOOS=`myos`（`internal/goos/gengoos.go`、`cmd/dist` 的 `okgoos`、`objabi` 的 `Hmyos`、`internal/platform` 的 `distInfo`） | ~18 |
| `02-buildmode` | `-buildmode=myosmodule`：语义 = `plugin`（`DynlinkingGo` + `SDYNIMPORT` + `addmoduledata` 的 `.init_array`），但**内部链接、无 cgo**；**自动**设置 `-pluginpath`；自动把 `main.main` 导出为 `myos_main` | ~120 |
| `03-reserved` | `myosmodule` 构建时固定保留包：`runtime`、`internal/runtime/*`、`myos.dev/*`（这三类**不进模块**，由宿主提供；**不使用**任何宿主清单） | ~60 |
| `04-runtime-export` | 新增 `src/runtime/plugin_for_myos.go`：稳定签名导出 `LastModuleInit`/`DoInit`/`ModulesInit`/`AddModuleData` | ~50 |
| `05-stdlib-myos` | 新增 myos 标准库的**宿主 import 层**（见 §3），其余标准库文件通过 `myos` 的 `unix`/`wasip1` 风格标签复用 | ~50（薄）+ 见 §3 |

### 1.2 产物 B：hostloader / 应用（用户，**每宿主各编一次**）

```bash
# 注意：GOOS 是**宿主**（不是 myos），GOARCH 与目标模块一致
GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/linux-amd64/app        ./cmd/app
GOOS=windows GOARCH=amd64 go build -trimpath -o dist/windows-amd64/app.exe  ./cmd/app
```

```go
// cmd/app/main.go —— 用户写的原生 Go（入口就是它）
package main

import (
    "fmt"
    "os"
    "myos.dev/loader"
)

//go:myos:program "feat=/opt/app/modules/feat_v1.myx"   // 可选：声明式登记（也可下面用代码加载）
func main() {
    l := loader.New(loader.Options{ModuleDir: "modules", AdminAddr: "127.0.0.1:9600"})
    defer l.Close()

    if err := l.Run("modules/feat_v1.myx"); err != nil {   // 启动模块这个"程序"
        fmt.Fprintln(os.Stderr, err); os.Exit(1)
    }
    l.Watch("modules")     // 热更
    select {}              // 主程序自己的生命周期
}
```

**构建约束**：`go-myos`（非上游 Go）、`CGO_ENABLED=0`、`-ldflags` 不含 `-s`/`-w`（加载器读自身 `.symtab`）。

### 1.3 产物 C：用户模块 = 一个完整的 Go 程序（**编译一次，跨宿主**）

```bash
# 显式 GOOS=myos（这是 v3.2 漏写的致命项）
GOOS=myos GOARCH=amd64 go-myos/bin/go build -buildmode=myosmodule \
    -trimpath -o modules/feat_v1.myx ./cmd/feat

# 版本号用惯用方式（原生 Go 写法），不需要任何 plugin 风格 flag
GOOS=myos GOARCH=amd64 go-myos/bin/go build -buildmode=myosmodule -trimpath \
    -ldflags="-X main.buildVersion=1.3.0" \
    -o modules/feat_v1.myx ./cmd/feat
```

```go
// cmd/feat/main.go —— 用户的模块，就是普通 Go 程序
package main

import (
    "net/http"
    "myos.dev/service"
)

var buildVersion = "dev"

func main() {
    http.HandleFunc("/feat", func(w http.ResponseWriter, r *http.Request) {
        w.Write([]byte("feat " + buildVersion))
    })
    service.Serve(":8080")       // 或用 service.Main()：由 SDK 接管优雅退出/热更接管
}
```

**关键性质（这正是"不与宿主绑定"）**：模块自带完整的 myos 标准库（`os`/`net`/`http`/`syscall`…），只把**三类**符号交给宿主：`runtime`、`internal/runtime/*`、`myos.dev/*`。这三类与宿主编译了什么包**无关**——宿主只要"是一个运行中的 Go 程序"即可。

### 1.4 测试

```bash
export MYOS_EXEC=dist/linux-amd64/app
GOOS=myos GOARCH=amd64 go-myos/bin/go test -buildmode=myosmodule ./... 
```
`-buildmode=myosmodule` 对 `package main`（测试二进制）自动导出 `myos_main`，宿主 `loader.Run` 调它；用户零改动。

### 1.5 打包

```
dist/
  linux-amd64/    app        + modules/*.myx
  windows-amd64/  app.exe    + **同一份** modules/*.myx
```
**没有任何 `hostexport.txt`/清单文件**——模块不依赖宿主的包集合（这是 v3.2 的错误来源）。

---

## 2. 入口模型：`func main()` 就是唯一入口（零约定）

### 2.1 三层都没有"人造入口"

| 层 | 入口 | 谁定义 | 用户是否感知 |
|---|---|---|---|
| 宿主进程 | 用户 `cmd/app/main.go` 的 `func main()` | 用户 | 就是原生 Go |
| 模块（= 一个程序） | 模块 `cmd/feat/main.go` 的 `func main()` | 用户 | 就是原生 Go |
| 模块内部可选的生命周期 | `myos.dev/service` 的接口（`Start/Stop/Migrate`） | 用户**可选**实现 | 不用就不写 |

**`main.main` 如何被调用**：`-buildmode=myosmodule` 会生成一个稳定符号 `myos_main`（指向 `main.main` 的 ABI0 包装），宿主 `loader.Run(mod)` 在**新 goroutine** 中调用它。这由工具链自动完成，用户代码不动一行。

### 2.2 `main.main` 返回/`os.Exit` 的语义（必须定义清楚）

| 情形 | 默认语义 | 可配 |
|---|---|---|
| 模块 `main()` 正常返回 | 该"程序"结束；宿主收到 `ProgramExit{code:0}`，模块资源保留（不可卸载，见 v3 §7.1） | — |
| 模块内 `os.Exit(n)` | 终止**整个进程**（与用户直觉一致） | `loader.Options.ExitTerminatesProcess=false` 时改为只结束该程序 |
| 模块内 `panic` 未恢复 | 由 `loader.Run` 的 `recover` 捕获 → 上报 + 按 Supervisor 策略重启该程序 | — |
| 宿主 `main()` 返回 | 进程退出（先对所有模块发 `Stop`） | — |

### 2.3 热更与"程序"模型

模块 = 程序，因此热更 = **启动新版本程序的 `main`，让旧版本 drain 后停用**（OTP 的"进程逐个迁移"在程序粒度上落地）。旧模块的代码永不卸载（v3 §7.1 的 `moduledata` 只增不删），但其 goroutine 全部退出后不再被调用。

`service` 包提供可选的粘合：

```go
// 模块侧（可选）
func main() {
    service.Run(service.Spec{            // 包一层：处理优雅退出、接管、状态交接
        Start:   func(ctx service.Context) error { /* ... */ return nil },
        Stop:    func(ctx service.Context) error { /* drain */ return nil },
        Migrate: func(old any) (any, error) { return old, nil },
    })
}
```
不写 `service.Run` 也能热更——只是没有"状态交接"，新版本从零开始（多数无状态服务足够）。

---

## 3. 模块自包含 + PAL：以 **`wasip1` 为模板**

### 3.1 为什么 wasip1 是正确模板（本次核验的结论）

`GOOS=wasip1` 是 Go 官方**唯一**"编译到一个虚拟 ABI、由宿主实现该 ABI"的成熟先例，且它**已经是自包含、与宿主编译内容无关**的：

| wasip1 的文件 | 行数 | 作用 |
|---|---|---|
| `syscall/syscall_wasip1.go` | 495 | 虚拟 ABI 的基础（`fd`/`clock`/`random`/`proc_exit`） |
| `syscall/fs_wasip1.go` | 949 | 文件系统全部操作 |
| `syscall/net_wasip1.go` | 86 | socket |
| `internal/poll/fd_wasip1.go` | 236 | netpoller 适配 |
| `os/*_wasip1.go`、`net/*_wasip1.go` | 小 | os/net 的薄适配 |
| 合计（不含 runtime） | **≈ 1,800** | **可直接改造为 myos 版** |

它的宿主接口就是一张**成熟的虚拟 ABI 契约**（实测 `//go:wasmimport` 清单）：`fd_read/fd_write/fd_pread/fd_pwrite/fd_seek/fd_close/fd_sync/fd_readdir/fd_filestat_get/fd_fdstat_get`、`path_open/path_create_directory/path_remove_directory/path_unlink_file/path_rename/path_link/path_symlink/path_readlink/path_filestat_get`、`random_get`、`clock_time_get`、`sock_accept/sock_shutdown`、`poll_oneoff`、`proc_exit`。

**结论**：`GOOS=myos` ≈ **`wasip1` 的 Go 侧代码 + 把 `//go:wasmimport` 换成 `myos.dev/pal` 的函数调用**。这是"尽可能复用原生代码"能达到的最好程度：**~1,800 行上游虚拟-ABI 适配代码直接继承**，我们自己只写 PAL 的调用绑定。

### 3.2 PAL 的形状（≈ 30 个，与 WASI 同构，**不是 Linux syscall 仿真**）

```go
// myos.dev/pal —— 模块侧只做声明（由 loader 提供实现）
package pal

// 文件
func FdRead(fd int32, iovs []byte, n *int32) int32
func FdPWrite(fd int32, buf []byte, off int64, n *int32) int32
func FdSeek(fd int32, off int64, whence int32, out *int64) int32
func FdClose(fd int32) int32
func FdSync(fd int32) int32
func FdStatGet(fd int32, st *Stat) int32
func FdReaddir(fd int32, buf []byte, cookie int64, n *int32) int32
func FdFdstatSetFlags(fd int32, flags int32) int32
func PathOpen(dirfd int32, path string, oflags int32, mode int32, fdflags int32, out *int32) int32
func PathStat(dirfd int32, path string, follow bool, st *Stat) int32
func PathCreateDir(dirfd int32, path string) int32
func PathUnlink(dirfd int32, path string) int32
func PathRemoveDir(dirfd int32, path string) int32
func PathRename(from, to string) int32
func PathLink(from, to string, follow bool) int32
func PathSymlink(target, link string) int32
func PathReadlink(path string, buf []byte, n *int32) int32
func PathSetTimes(dirfd int32, path string, atim, mtim int64, flags int32) int32
// 事件
func PollOneoff(subs []Subscription, out []Event, n *int32) int32
// 网络
func SockAccept(fd int32, flags int32, out *int32) int32
func SockShutdown(fd int32, how int32) int32
func SockSend(fd int32, buf []byte, flags int32, n *int32) int32
func SockRecv(fd int32, buf []byte, flags int32, n *int32) int32
// 时间与环境
func ClockTimeGet(id int32, precision int64, out *int64) int32
func RandomGet(buf []byte) int32
func ProcExit(code int32)
func ArgsSizesGet/ArgsGet/EnvironSizesGet/EnvironGet(...) int32
func SchedYield() int32
// 诊断（myos 扩展）
func LogWrite(level int32, msg string)
```

**为什么这不是"仿真"**：PAL 的语义是 WASI 那套**抽象 POSIX 子集**（fd + 路径 + 事件），不是"Linux 系统调用号 + Linux errno"。Windows 宿主用 `Win32`（`CreateFileW`/`ReadFile`/`WSAPoll`/`GetQueuedCompletionStatus`）**直接实现**这层抽象——**零 Linux 语义模拟**。

### 3.3 三方关系（最终形态）

```
┌── 宿主：app / hostloader（GOOS=linux|windows，go-myos 编译）────────────┐
│  用户 main.go + Go 运行时（GMP/GC/netpoller/抢占）+ 宿主原生标准库        │
│  + myos.dev/loader SDK                                                  │
│       ├─ PAL 实现（Linux：syscall 直通；Windows：Win32 直通，零仿真）    │
│       ├─ 纯 Go 模块加载器（ELF 映射/重定位/符号解析）                    │
│       ├─ Registry / Supervisor / Upgrader / admin                       │
│       └─ runtime 稳定导出（patch 04）                                   │
└───────────────────────────────┬────────────────────────────────────────┘
        │ 装载期解析「三类固定符号」            │ 运行期调 PAL（模块 → 宿主）
        ▼                                      ▼
┌── 模块 .myx（GOOS=myos，自包含的完整 Go 程序）──────────────────────────┐
│  用户 main.go + 自带 myos 标准库（wasip1 模板改造，≈1,800 行上游代码）   │
│  + 自带的第三方库                                                        │
│  未定义符号只有三类：runtime.* / internal/runtime/* / myos.dev/*        │
│  （**没有** runtime 代码，**没有** SYSCALL，**不依赖**宿主装了哪些包）  │
└─────────────────────────────────────────────────────────────────────────┘
```

**符号解析规则（只有一条）**：

```
模块内已定义 → 本地
否则 name 属于 { "runtime.", "internal/runtime/", "myos.dev/" } → 宿主 hostSyms
否则 → 加载失败（并打印"模块不完整：<name>"，说明模块构建时有包没被编进去）
```
**没有宿主包清单**，因此模块与宿主编译内容完全解耦：宿主新增/删减任何包都不影响模块。

### 3.4 跨模块类型与状态（替代被我删掉的"产物 D"）

自包含意味着**每个模块有自己的 `os`/`http` 等类型副本**，因此：

| 交互方式 | 是否支持 | 说明 |
|---|---|---|
| 模块之间传 `*http.Client`/`*os.File` 等标准库对象 | ❌ | 类型身份不同（各自的 `*_type`），加载器**拒绝**跨模块传递标准库类型（审计 + 文档） |
| 通过 `myos.dev/service` 接口交互 | ✅ | `myos.dev/*` 是**宿主提供**的（三类固定符号之一），因此所有模块共享同一份接口类型 → `itab` 一致 |
| 传数据（`[]byte`/`string`/基础结构体/`encoding/json` 编解码） | ✅ | 无类型身份问题 |
| 传业务自定义类型 | ⚠️ | 仅当双方共享同一份"业务公共包"，且该包被**放进宿主**（作为 SDK 扩展）或通过 `service` 的序列化通道 |

**关于"业务公共包放宿主"**：这不再是"绑定"，因为它是**用户自己的 SDK 扩展**（`loader.Options.ExtraHostPackages`），由用户在编译宿主时显式加入，而不是"宿主编译了什么就只能用什么"。若不想改宿主，就用序列化通道。

---

## 4. 为什么这个架构满足你的三条原则

| 原则 | 满足方式 |
|---|---|
| **用户写的代码就是原生 Go** | 模块 = 普通 Go 程序（`package main` + `func main()`），只有 `GOOS=myos` 与 `-buildmode=myosmodule` 两个构建参数；不 import 任何 myos 包也能跑（只是没有热更/服务治理） |
| **不能让用户改代码** | 入口、初始化、热更接管全部零约定；`service` 包是可选增强 |
| **用户引用库是可以的** | 任何第三方库随模块一起编译（自包含），**不要求宿主里存在** |
| **尽可能少自行实现** | 模块侧标准库 = `wasip1` 模板改造（≈1,800 行上游代码继承）；宿主侧 PAL = Win32/syscall 直通；fork ≈ 300 行 |
| **版本移植简单** | 断言面只剩 4 条：`BuildModePlugin` 路径、`PrepareAddmoduledata`、`plugin_lastmoduleinit`、`wasip1` 适配文件结构 |

---

## 5. patch 预算与版本迁移

| 项 | v3.2（错） | v4.0（本文） |
|---|---|---|
| 模块是否绑定宿主 | **是**（`hostexport.txt`） | **否**（只认三类固定符号） |
| 模块携带标准库 | 否（从宿主解析） | **是**（wasip1 模板，自包含） |
| Windows 仿 Linux syscall | 0 | **0**（PAL 是 WASI 风格抽象，Win32 直通） |
| fork 行数 | ≈380 | **≈300 + PAL 声明生成器** |
| 自研标准库行数 | 0（但绑定宿主，不可接受） | **≈1,800 继承 + ≈200 改造** |
| 宿主 PAL 实现 | 0 | Linux ≈600 / Windows ≈1,800 |

**每版本迁移 4 步**：

```bash
git checkout go1.26.7 && for p in patches/0*.patch; do git apply "$p"; done
myos-port-check --buildmode --addmod --plugin-api --wasip1-surface
GOOS=myos GOARCH=amd64 go build -buildmode=myosmodule ./testdata/smoke   # 编译期即暴露标准库面变化
app --check testdata/smoke.myx                                          # 装载期暴露符号面变化
```

---

## 6. 里程碑

| # | 交付 | 验收 |
|---|---|---|
| **M0** | patch（≈300 行）+ `GOOS=myos` 能编出含 `main` 的模块 | `myos-audit link` = 0；`go tool nm` 显示 `os.*` 为**已定义**（自包含）、`runtime.*` 为 `U` |
| **M1** | 加载器（Linux）+ 三类符号解析 + 运行模块 `main` | 模块 `fmt.Println("hi")` 跑通（`os.Stdout` 走模块自带 stdlib → PAL → 宿主） |
| **M2** | myos 标准库（wasip1 模板改造）：文件 + 时间 + 随机 | 模块内 `os.ReadFile/WriteFile/Stat/Walk` 通过 |
| **M3** | 网络：`net` + `http` 服务在模块内监听 | `curl` 200；跨模块回调正确 |
| **M4** | 服务模型：`service` 包 + Supervisor + 热更（程序粒度）+ admin | §2.3 的热更零失败 + 回滚 |
| **M5** | aio（SDK `myos.dev/aio` + io_uring/IOCP 宿主实现） | 10k 并发文件读，线程不膨胀 |
| **M6** | Windows 宿主 PAL（Win32 直通：文件/事件/socket/UTF-16） | **同一批 `.myx`** 过 M1–M5 |
| **M7** | 治理：审计 4 子命令 + 20 库回归 + 4 条断言 | 全绿 |

---

## 7. 需你确认（v4.0）

| # | 决策 | 默认 |
|---|---|---|
| **K1** | 模块**自包含**（自带 myos 标准库），只从宿主取 `runtime`/`internal/runtime`/`myos.dev` 三类符号 | 采用 |
| **K2** | 模块 = 完整 Go 程序，入口 = `func main()`，零约定 | 采用 |
| **K3** | 构建：`GOOS=myos GOARCH=<arch> go build -buildmode=myosmodule`；无 `-pluginpath`、无清单文件 | 采用 |
| **K4** | PAL 采用 **WASI 风格抽象 ABI（≈30 个）**，Windows 用 Win32 直通实现，**不仿真 Linux syscall** | 采用 |
| **K5** | myos 标准库以 **`wasip1` 适配层为模板**改造（继承 ≈1,800 行上游代码） | 采用 |
| **K6** | 跨模块交互只允许 `myos.dev/service` 接口 + 可序列化数据；标准库类型禁止跨模块 | 采用 |
| **K7** | aio 为 SDK 显式 API（`myos.dev/aio`），不做透明拦截 | 采用 |

**遗留的唯一取舍需要你点头**：K5 意味着我们要**改造约 1,800 行 wasip1 适配代码**（而非零）。这是"模块自包含 + 不绑定宿主"的必然对价——你用 v3.2 的质疑已经证明了"零改造"只能靠绑定宿主实现。如果你接受这个对价，M0 即可开工。
