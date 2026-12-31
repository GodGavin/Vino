# MyOS 最终交付方案 v3.2（标准库跟随宿主 / 模块零约定入口）

**三条新决策：① 标准库由 hostloader 提供，不做跨宿主统一、不做 syscall 仿真；② 用户代码 = 原生 Go（含 `func main()`），模块无需自定义入口；③ 因此 PAL 与 `std.myx` 全部取消。**

> 本文替代 v3 与 v3.1 的产物模型、PAL 章节、std.myx 章节、入口约定。基线 `go1.26.0`。
> 仍然有效：v3 §0（更正）、§6（模块加载器，符号解析部分按本文 §3 修订）、§7（模块系统/热更状态机）、§9.1/§9.4/§9.5（兼容分级与审计）、§13（附录）。
> **已作废**：v3.1 的 `pal_syscall6` 与 Linux syscall 仿真（K4）、`std.myx`、PAL 15 原语、v3 的 `NewModule` 强制入口。

---

## 0. 决策带来的连锁变化（先把结论摆清）

| 原设计 | 新设计 | 连锁后果 |
|---|---|---|
| `std.myx` 提供跨宿主统一的标准库（因此需要 PAL 与 syscall 仿真） | **标准库 = 宿主的**（hostloader 自带原生 `os`/`net`/`syscall`） | 模块里**不含任何标准库代码**，也不含任何 syscall；`SYSCALL==0` 变成结构性成立，不再是门禁负担 |
| PAL 15 原语（`pal_syscall6` + `pal_ev_*` + `pal_aio_*`） | **PAL 取消**。模块与宿主之间只剩"符号解析" | Windows 宿主**零仿真**；宿主侧重量级工作从 2,200 行降到 ~0 |
| 模块必须导出 `NewModule` 作为入口 | **模块无入口约定**：Go 原生 `init()` 即入口 | 用户代码零改动 |
| 用户代码是"只能写模块" | **用户代码是普通 Go 程序，含 `func main()`**；它编译成 hostloader 本身 | "入口"问题消失（`main.main` 就是入口） |
| 需要"标准库类型布局一致" | **成为唯一新的核心风险面** → 改为可验证门禁（§4） | 必须在 CI 里做类型布局不变量检查 |

**一句话**：模块退化为**"只含用户自己的代码、其余全部从宿主解析"的瘦单元**。这是 Go `plugin` 模型（去掉 cgo/glibc）的最小化实现。

---

## 1. 各部分怎么编译（逐产物、可直接执行）

### 1.1 产物 A：`go-myos` 工具链（平台方，跟 Go 版本）

```bash
git clone https://go.googlesource.com/go go-myos
cd go-myos && git checkout go1.26.0        # 或 go1.26.x
for p in patches/0*.patch; do git apply "$p"; done    # 共 5 个 patch（见 §1.2）
cd src && ./make.bash                      # 产出 bin/go、pkg/tool/...
export PATH=/opt/go-myos/bin:$PATH
go env GOOS GOARCH                          # 宿主自身仍是 linux/windows（fork 不改变宿主编译）
GOOS=myos GOARCH=amd64 go tool dist list | grep myos     # 应输出 myos/amd64、myos/arm64
```

**patch 组成（总量 ≈ 380 行，比 v3.1 的 525 行更少——因为不再需要 PAL/syscall/事件桥）**

| patch | 文件 | 改动 | 行数 |
|---|---|---|---|
| `01-goos.patch` | `internal/goos/gengoos.go`、`internal/platform/supported.go`、`cmd/dist/build.go`（`okgoos`）、`cmd/internal/objabi/head.go` | 注册 `myos`：GOOS 常量、dist 白名单、headtype `Hmyos`、`myshared` 由 `myos` 支持 | ~18 |
| `02-buildmode.patch` | `cmd/link/internal/ld/config.go`、`cmd/go/internal/work/init.go`、`cmd/go/internal/work/exec.go`、`misc/myos/go_myos_amd64_exec` | 新增 `-buildmode=myosmodule`（复用 `BuildModePlugin` 语义）+ `-myosmain`（测试/主入口导出）+ exec hook | ~110 |
| `03-importcfg.patch` | `cmd/go/internal/load`、`cmd/go/internal/work/action.go` | `-myshared=<manifest>`：把清单里的包从链接输入中剔除（等价 `-linkshared` 的 cfg 效果），使其成为 `SDYNIMPORT` | ~90 |
| `04-runtime-export.patch` | **新增** `src/runtime/plugin_for_myos.go` | 稳定签名导出 `LastModuleInit`/`DoInit`/`ModulesInit`/`AddModuleData`（供 loader SDK 用，替代脆弱的 linkname） | ~50 |
| `05-surface-guard.patch` | `src/internal/platform/supported.go`、`src/go/build/build.go` | `matchTag` 加 `myos→linux`（让模块编译期能看见 linux 标准库的**类型与签名**） | ~8 |

> **注意机制**：模块**编译期**看到的是 `GOROOT` 里 linux 形态的标准库（用于类型检查与生成调用装配）；**链接期**这些包的代码被 `-myshared` 剔除，符号变未定义；**装载期**由宿主解析。**模块二进制里因此没有一行标准库代码**。

### 1.2 产物 B：hostloader / 应用（用户与平台方，**每宿主各编一次**）

```bash
# 平台方：SDK 本身（纯 Go，不含 cgo）
cd myos-sdk && GOOS=linux go build ./... && GOOS=windows go build ./...

# 用户：自己的应用（普通 Go 程序，含 func main()）
#   注意：用 go-myos 编译，但 GOOS 是宿主（linux / windows），不是 myos
GOOS=linux   GOARCH=amd64 go build -o dist/linux-amd64/app   ./cmd/app
GOOS=windows GOARCH=amd64 go build -o dist/windows-amd64/app.exe ./cmd/app

# 平台方的参考 hostloader（同一命令，只是 main 里编排是默认策略）
GOOS=linux GOARCH=amd64 go build -o dist/linux-amd64/hostloader ./cmd/hostloader
```

用户的 `cmd/app/main.go`（**这就是"用户定制 hostloader"的全部内容**，普通 Go）：

```go
package main

import (
    "fmt"
    "os"
    "myos.dev/loader"     // 平台 SDK（可选：不 import 也能跑，只是没有热更能力）
)

func main() {
    l := loader.New(loader.Options{ModuleDir: "modules", AdminAddr: "127.0.0.1:9600"})
    defer l.Close()

    if err := l.Load("feat_v1.myx"); err != nil {   // 加载模块（模块自带 init）
        fmt.Fprintln(os.Stderr, err); os.Exit(1)
    }

    svc := l.Lookup("example.com/acme/feat", "NewService")   // 可选：找模块导出的符号
    if f, ok := svc.(func() loader.Service); ok { l.Supervise("feat", f()) }

    l.Watch("modules")   // 热更
    select {}
}
```

**构建约束（必须写进文档与 CI）**

| 约束 | 原因 |
|---|---|
| 必须用 `go-myos` 编译（不是上游 Go） | 需要 `runtime/plugin_for_myos.go` 的稳定导出（patch 04）与 SDK 的内部能力 |
| `-ldflags` 不得含 `-s`/`-w` | 加载器需要读取自身 `.symtab` 来构建宿主符号表（v3 F1 实测：有 `.symtab`、无 `.dynsym`） |
| `CGO_ENABLED=0` | 加载器是纯 Go；cgo 会引入 `.dynsym` 干扰 |
| GOOS 必须是宿主（`linux`/`windows`），GOARCH 与模块一致 | 模块的指针宽度/调用约定必须匹配 |

### 1.3 产物 C：用户模块（**编译一次，跨宿主运行**）

```bash
# 一次编译（每架构一次）
go-myos/bin/go build -buildmode=myosmodule \
   -myshared=dist/hostexport.txt \
   -ldflags="-pluginpath=example.com/acme/feat@1.3.0" \
   -o modules/feat_v1.myx  ./feat

# 两种宿主加载同一个文件：
./dist/linux-amd64/app                      # 加载 modules/feat_v1.myx
dist\windows-amd64\app.exe                  # 加载同一个 modules/feat_v1.myx
```

`dist/hostexport.txt` 由 SDK 的生成器产出（列出宿主自带的全部包）：

```bash
# 在宿主侧执行一次（每个宿主、每个工具链版本各一次）
go-myos/bin/go run myos.dev/loader/cmd/hostexport -o dist/hostexport.txt
# 内容示例：
# abi 1
# go-version go1.26.0
# arch amd64
# packages: fmt os io net net/http strings bytes sort encoding/json ... (宿主自带)
# shared:   (可选) 共享模块清单 modules/libfoo@1.0.0
```

**模块自身的代码就是普通 Go 库**（无 main、无入口约定）：

```go
// feat/service.go —— 用户写的原始 Go，没有任何 MyOS 痕迹
package feat

import (
    "net/http"
    "myos.dev/service"          // 可选：需要生命周期时用
)

// 入口之一：Go 原生 init（加载模块时自动执行，零约定）
func init() { http.DefaultServeMux.HandleFunc("/feat", handle) }

// 入口之二（可选）：导出工厂，供宿主 Lookup + Supervise
func NewService() service.Service { return &svc{} }

type svc struct{ /* ... */ }
func (s *svc) Start(ctx service.Context) error { return nil }
func (s *svc) Stop(ctx service.Context) error  { return nil }
```

### 1.4 产物 D：共享库模块（可选，仅当两个业务模块需共享同一类型/全局状态时）

```bash
go-myos/bin/go build -buildmode=myosmodule \
   -ldflags="-pluginpath=example.com/acme/libfoo@1.0.0" \
   -o modules/libfoo_v1.myx ./libfoo
# 之后把它加入 hostexport.txt 的 shared 段，业务模块构建时 -myshared 会剔除它 → 解析到已加载的共享模块
```

### 1.5 测试怎么跑（`go test` 的 myos 路径）

```bash
# 一次性：注册 exec hook（或 export MYOS_EXEC）
export MYOS_EXEC=dist/linux-amd64/app
go-myos/bin/go test -buildmode=myosmodule -myshared=dist/hostexport.txt ./feat
```
`misc/myos/go_myos_amd64_exec` 的实现：把 `go test -c` 产出的模块交给宿主进程，宿主用
`loader.RunMain(mod)` 调用模块内被 `-myosmain` 导出的 `myos_main` 符号（补丁 02 提供）。
**因此测试二进制仍是普通 `package main`，用户零改动。**

### 1.6 打包与门禁

```bash
dist/
  linux-amd64/    app        + modules/*.myx + hostexport.txt + release.toml
  windows-amd64/  app.exe    + 同一份 modules/*.myx + 同一份 hostexport.txt + release.toml
# 门禁（CI）
myos-audit link       modules/feat_v1.myx     # SYSCALL/SVC == 0（结构性成立，做回归保护）
myos-audit resolve    modules/feat_v1.myx --hostexport dist/hostexport.txt
myos-audit typecheck  modules/feat_v1.myx --host linux|windows     # §4
app --check modules/feat_v1.myx               # 装载期只做解析，不执行
```

---

## 2. 模块的入口：为什么**不需要**约定（这是"更优雅简单"的答案）

### 2.1 关键在于"主入口在用户的应用里，不在模块里"

```
用户写的普通 Go 程序（cmd/app/main.go，含 func main()）
   = 编译成 hostloader / 应用本身（每宿主一次）
   = 进程本体、Go 运行时持有者、loader SDK 使用者

模块（.myx）
   = 只是"可被替换的代码单元"（Go 的库），没有 main，也不需要 main
```

因此**"入口"问题根本不存在**：`main.main` 就在用户自己的 `main.go` 里，和原生 Go 完全一致。

### 2.2 模块的两类"入口"都是 Go 原生机制

| 场景 | 机制 | 用户需要做什么 |
|---|---|---|
| 模块加载后要做注册/初始化 | **Go 原生 `func init()`**（装载器调用 `.init_array`，即 `runtime/plugin.go` 的 `doInit(inittasks)`） | 什么也不用做，写 `init()` 即可 |
| 需要被宿主"实例化/启停/热更" | 导出普通 Go 符号（如 `func NewService() service.Service`），宿主 `l.Lookup(pkgpath, "NewService")` | 仅当需要生命周期时写；纯 init 型模块完全不用 |
| 需要热更时迁移状态 | 实现 `service.Service` 的 `Migrate(oldState any) (any, error)` | 可选 |

**对比原设计的 `NewModule` 强制约定**：那是**不必要的人造契约**。Go 的 `plugin` 模型早已给出更简单的答案——"加载即跑 init，符号查找用 `Lookup`"。我们采纳这一点，删除强制工厂约定。

### 2.3 为什么 `-myosmain` 仍然存在（且不违反"用户零改动"）

`go test` 与用户自己的 `main.go` 都是 `package main`。当一个 **`package main` 被编译成模块**（只发生在 `go test -buildmode=myosmodule` 或用户显式把 main 编成模块时），补丁 02 会把 `main.main` 以一个稳定符号名 `myos_main` 导出，宿主 `RunMain` 直接调用它。

- 普通业务模块：`package feat`（库），不需要 `-myosmain`；
- 测试模块：自动带 `-myosmain`，用户无感知；
- 用户自己的应用：**不编成模块**，直接 `go build` 成宿主二进制，走正常 `main.main`。

---

## 3. 取代 PAL 的东西：宿主符号表 + 解析规则

### 3.1 关系图（PAL 已消失）

```
┌── user app / hostloader（宿主原生，go-myos 编译）──────────────┐
│  用户 main.go + Go 运行时 + 宿主原生标准库（os/net/syscall…）   │
│  + myos.dev/loader SDK                                          │
│       ├─ 纯 Go 模块加载器（ELF 映射/重定位/符号解析）           │
│       ├─ 宿主符号表 hostSyms（读自身 .symtab 得到 name→addr）   │
│       ├─ Registry / Supervisor / Upgrader / admin               │
│       └─ runtime 稳定导出（patch 04）                           │
└───────────────────────────┬─────────────────────────────────────┘
                            │ 加载期：按名字解析模块的未定义符号
┌───────────────────────────▼─────────────────────────────────────┐
│  模块 .myx（GOOS=myos，只含用户自己的代码）                      │
│    .text/.data/.types/.pclntab + moduledata                     │
│    未定义符号：os.Open、net.Listen、runtime.mallocgc、sync.Mutex… │
│    （不含标准库代码、不含任何 syscall、不含入口约定）            │
└─────────────────────────────────────────────────────────────────┘
```

### 3.2 解析规则（唯一一条规则 + 一个例外表）

| 顺序 | 规则 | 备注 |
|---|---|---|
| 1 | 模块**自身定义**的符号：由重定位直接解决 | 不走解析 |
| 2 | 其余全部 → **宿主 `hostSyms`**（宿主自身 `.symtab`，含运行时与宿主原生标准库） | 与 GOOS 无关的符号名（`os.Open`、`runtime.mallocgc` 等）天然可跨宿主对上 |
| 3 | 可选：`-myshared` 清单中的**共享模块**先于宿主 | 用于第三方的类型/状态共享（§1.4） |
| 4 | 例外表 `myos-symbols.txt`（少量替换钩子） | 允许 SDK 用同名覆盖某些符号，如把 `os` 的某函数换成包装（用于观测/策略），默认空 |

**没有任何 `pal_*`**。用户代码调用 `os.ReadFile` → 模块里的未定义符号 `os.ReadFile` → 宿主原生实现。**标准库跟随宿主，正如你要求。**

### 3.3 那"全异步用户内核 / aio"怎么办（诚实交代）

透明异步的前提是"模块调用的 `os.File.Read` 走我们的异步实现"。标准库改成宿主原生后，**这个拦截点不存在了**（宿主的 `internal/poll` 不在模块里，也不受 SDK 控制）。因此：

| 方案 | 可行性 | 结论 |
|---|---|---|
| 透明异步（用户 `f.Read()` 自动走 io_uring） | ✗ | 需要 emulation / 需要 fork 标准库 → 正是你否决的代价 |
| **SDK 显式异步 API**：`myos.dev/aio` 提供 `aio.ReadFile`/`aio.Reader`，宿主用 io_uring/IOCP 实现 | ✓ | **v1 采纳**：用户不改代码也能获得"宿主原生"的正常性能；要用真异步只需改用 `aio` 包（一行 import 的变化） |
| 混合：模块内 `os` 走宿主，另提供 `aio` | ✓ | 同上 |

**结论**：aio 从"全透明机制"降级为"SDK 能力"。这是"标准库跟随宿主"的必然对价，必须写进文档。若你坚持透明异步，则必须回到 v3.1（自研标准库 + syscall 仿真），二者不可兼得。

---

## 4. 唯一的新核心风险面：**类型布局不变量**（必须有可验证门禁）

### 4.1 问题（实测证据）

模块**编译期**用的是 `GOROOT` 中 linux 形态的标准库定义；**运行期**用的是宿主原生标准库。若某类型的**字段布局随 GOOS 变化**，则模块按 linux 布局生成的代码会在另一宿主上错位。

实测确认这类类型**真实存在且集中**：

| 类型 | Linux 布局 | Windows 布局 |
|---|---|---|
| `internal/poll.FD`（`fd_unix.go:19` vs `fd_windows.go:337`） | `Sysfd int` + `SysFile` + `csema` + `isBlocking` | `Sysfd syscall.Handle` + `offset int64` + `lastbits []byte` … |
| `os.file`（`file_unix.go:59` vs `file_windows.go:27`） | 不同 | 不同 |
| `syscall.Stat_t` 等 | 不同 | 不同 |

而 `os.File` 本身是 `struct{ *file }`（`os/types.go`），**指针嵌入 → 自身布局稳定**。这给出了分类规律：

- **稳定**：只含指针/字符串/数值字段的包装型（`os.File`、`net.TCPConn`、`bytes.Buffer`、`http.Request`…）——它们是 `struct{ *impl }` 或纯数据；
- **不稳定**：暴露 OS 结构的类型（`syscall.Stat_t`、`syscall.Timespec`、`syscall.Statfs_t`、`internal/poll.FD`…）与**按值使用**不稳定类型的地方。

### 4.2 门禁设计（构建期，不靠运行时祈祷）

```bash
# ① 生成两侧的类型布局真值
myos-audit layout --goos=myos   --goarch=amd64 -o layout-myos.json    # 用 GOROOT 的 myos/linux 定义
myos-audit layout --goos=windows --goarch=amd64 -o layout-win.json    # 用宿主真实定义
myos-audit layout --goos=linux  --goarch=amd64 -o layout-linux.json

# ② 计算"可安全暴露给模块"的类型集合 = 两侧布局全等
myos-audit surface --myos layout-myos.json --host layout-win.json layout-linux.json -o surface.txt

# ③ 模块构建时按 surface.txt 校验：模块**按值使用**了不稳定类型 → 构建失败（不是运行时崩溃）
myos-audit typecheck modules/feat_v1.myx --surface surface.txt
```

**检测口径（必须是"按值使用"而非"出现"）**：

| 判定 | 规则 |
|---|---|
| 安全 | 只取指针/引用/接口；调用其方法；通过 `T{}` 之外的方式获得实例 |
| 不安全 | 结构体字面量（`T{...}`）；`new(T)`；把 `T` 作为值类型用于字段/切片/数组/map value；`unsafe.Sizeof(T)` |
| 实现方式 | 对模块的 `.types` + 用户源码做 `go/types` 分析（`typecheck` 在源码级运行，早于编译） |

**默认策略**：`syscall` 包整体归入"不稳定"，模块**按值使用**即报错，但**通过 `os` 间接使用**不受影响（因为 `os.FileInfo` 是接口、`os.File.Stat()` 内部在宿主侧完成）。这严格限制了 L-C 面，而用户代码通常无感。

### 4.3 兜底：布局一致性的运行时自检（可选）

`app --self-check` 启动时用 `reflect.TypeOf` 抽样比对 SDK 内置的"layout-myos.json"与宿主真实布局，不一致即拒绝启动并打印差异。**成本低、能防"宿主工具链与模块工具链版本漂移"**。

---

## 5. patch 预算与版本迁移（比 v3.1 更小）

| 项 | v3.1 | v3.2（本文） |
|---|---|---|
| patch 行数 | 525 | **≈ 380** |
| 需自研标准库 | 0 行（但需 `linux` 别名 + 事件桥） | **0 行，且无事件桥** |
| 需自研 syscall 层 | 3 个 asm + linkname | **0**（模块不含 syscall） |
| PAL 原语 | 15 | **0** |
| Windows 宿主仿真 | ~70 trap / 2,200 行 | **0** |
| 核心新风险 | 符号解析 | 符号解析 + **类型布局**（§4） |
| 每版本迁移 | 6 条断言 | **5 条断言**（A1/A3 消失，新增布局门禁的自动重算） |

**每版本迁移流程（4 步）**

```bash
# S1 应用 5 个 patch
git checkout go1.26.7 && for p in patches/0*.patch; do git apply "$p"; done

# S2 结构断言（失败精确报文件）
myos-port-check \
  --buildmode   cmd/link/internal/ld/config.go   BuildModePlugin \
  --addmod      cmd/link/internal/ld/ld.go       PrepareAddmoduledata \
  --runtime-api runtime/plugin.go                plugin_lastmoduleinit \
  --tag-alias   go/build/build.go                matchTag

# S3 重新生成两侧布局真值（自动）
myos-audit layout --goos=myos --goarch=amd64 -o layout-myos.json
myos-audit layout --goos=windows --goarch=amd64 -o layout-win.json
myos-audit surface -o surface.txt              # 若 surface 收缩，说明上游新增了 GOOS-变体类型 → 需评审

# S4 全量验证（smoke 模块 + 两宿主）
```

---

## 6. 里程碑（按本版重排）

| # | 交付 | 验收 |
|---|---|---|
| **M0** | 5 个 patch + `-buildmode=myosmodule` + `-myshared`；能编出一个**只含用户代码**的 `.myx` | `myos-audit link` 为 0；`go tool nm` 里**无** `os.*`/`runtime.*` 定义（全是 `U`） |
| **M1** | SDK 的纯 Go 加载器（Linux 宿主）+ 宿主符号表 | 宿主加载模块并跑通其 `init()` 打印 `hi` |
| **M2** | 符号解析完备性：`net/http` 服务在模块内注册、宿主 `ListenAndServe` 回调到模块 handler | HTTP 200；跨模块/跨宿主回调正确 |
| **M3** | 类型布局门禁（§4） | `typecheck` 对 20 个库给出正确分级；故意按值使用 `syscall.Stat_t` 被拦下 |
| **M4** | 模块系统：Registry/Supervisor/Upgrader/admin/代际封存（v3 §7） | 热更零失败 + 回滚 |
| **M5** | aio SDK（`myos.dev/aio`，io_uring/IOCP，分区） | 10k 并发文件读，线程不膨胀 |
| **M6** | **Windows 宿主**：仅原生 Win32 的加载器适配（符号表读取、句柄/路径、UTF-16） | 同一批 `.myx` 过 M1–M5 |
| **M7** | 生态：`x/sys` 不再需要（模块不用 syscall）；20 库分级回归；5 条断言脚本 | 全绿 |

> **M6 的量级变化**：v3.1 的 M6 需要"Linux syscall 仿真 2,200 行"；本版 M6 只需"Windows 上读自身 `.symtab` + 路径/句柄适配"，约 **300–500 行**。

---

## 7. 需要你确认的决策点（v3.2）

| # | 决策 | 默认 | 否决影响 |
|---|---|---|---|
| **K1** | **标准库跟随宿主**；模块不含标准库、不含 syscall；**零仿真** | 采用 | 若要求跨宿主统一标准库 → 回到 v3.1（PAL+仿真 2,200 行，且每版本维护） |
| **K2** | **用户在 `main.go` 里写 `func main()`**，用 go-myos 以宿主 GOOS 编译；这是"可定制 hostloader"的唯一形态 | 采用 | 若坚持"用户只能写模块" → 需要入口约定，违背"用户代码即原生 Go" |
| **K3** | **模块无入口约定**：`init()` 即入口，导出符号可选 | 采用 | 若保留强制 `NewModule` → 无谓约定 |
| **K4** | 模块用 `-buildmode=myosmodule` + `-myshared=hostexport.txt`，**编译一次跨宿主** | 采用 | 去掉 `-myshared` 则模块自带标准库 → 跨宿主失效 |
| **K5** | **类型布局不变量门禁**（§4）为发布前置条件 | 采用 | 不做门禁 → 跨宿主可能静默错位 |
| **K6** | aio 改为 **SDK 显式 API**（`myos.dev/aio`），不做透明拦截 | 采用 | 若坚持透明 → 必须回到 v3.1 的自研标准库 |
| **K7** | 共享库模块机制（可选，按需） | 采用 | 不做则跨模块第三方类型不互操作（可按需规避） |
| **K8** | `os/exec` 在模块内为**宿主原生行为**（不再 ENOSYS！因为 stdlib 是宿主的，`exec` 天然可用） | 采用 | 这是新架构的**额外收益**：v2/v3 的 `exec` 缺失问题消失 |

> **K8 的注意事项**：`os/exec` 在模块里可用，但**子进程是宿主的进程**（fork/exec 由宿主实现），语义与原生一致；而"模块能不能创建进程"应作为策略项由 SDK 控制（默认允许，可用 `loader.Options.DisableExec` 关闭）。热更场景建议关闭，以避免模块逃逸监管。

---

*合并说明：本文与 v3 合并后为完整方案。v3 §0/§7/§9.1/§9.4/§9.5/§13 有效；v3 §5（PAL）、v3 §6.3 的 `pal_*` 解析、v3.1 全文（PAL/std.myx/仿真）均已作废。*
