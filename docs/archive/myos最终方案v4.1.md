# MyOS 最终交付方案 v4.1（std.myx 复位 · 编译期完全独立）

**回答三问：① 模块与宿主是分时、独立编译的——互相不读对方产物；② 标准库仍需跨宿主一致性，但**行为**跟随宿主，因此 `std.myx` 只编一次；③ 标准库既**不编进宿主**、也**不编进每个模块**，而是独立的 `std.myx`——这正是我之前错误删掉的东西。**

> 基线 `go1.26.0`。本文替代 v4 的模块/标准库定位；v4 的 §2（入口 = `func main()`）、§3（wasip1 模板 PAL）、§5–§7 仍有效。

---

## 0. 先承认：我删掉 `std.myx` 是错的，而且错因是误读

| 时间线 | 我的判断 | 错在哪 |
|---|---|---|
| v3.1 | 有 `std.myx`，但有 PAL + Linux syscall 仿真 | 仿真不该做（你已否决） |
| v3.2 | **删掉 `std.myx`**，把标准库搬进宿主 | ① 这是把"标准库跟随宿主"错误理解成"标准库编进宿主"；② 模块因此**绑定宿主编译产物**（必须靠宿主生成的清单才知道有哪些包）——违反编译期独立 |
| v4 | 再改：模块自包含（标准库编进**每个模块**） | 走到另一个极端：N 份拷贝、跨模块类型不互操作、模块体积膨胀；这也不是你要的 |

**你的原话拆开是三件事，我之前只做对了一件：**

| 你的要求 | 正确落地 |
|---|---|
| 模块与宿主**分开、分时编译，编译时互相独立** | 模块编译只依赖 **`std.myexport`（std.myx 的构建产物，随 SDK 发布）**，**不依赖宿主的任何构建产物** |
| 标准库**不需要跨宿主**（不追求 Android 式统一语义） | `std.myx` 只编一次（`GOOS=myos`），**行为由 PAL 决定、跟随宿主**；不要求"同一行为" |
| `std.myx` 到底在与不在 | **在**。它是独立产物，与宿主一起部署，但与宿主分开编译 |

---

## 1. 三条编译线：严格分时、互不读对方产物

```
┌─ 线 A：工具链（平台方）───────────────────────────────────────────┐
│  go-myos = 上游 Go 1.26.0 + patches（≈300 行）                     │
│  产物：bin/go（支持 GOOS=myos 与 -buildmode=myosmodule）           │
└───────────────┬───────────────────────────────────────────────────┘
                │ 只依赖工具链（不依赖任何其它产物）
    ┌───────────┴────────────┐
    ▼                        ▼
┌─ 线 B：std.myx ────────┐  ┌─ 线 C：宿主 app ──────────┐  ┌─ 线 D：模块 ────────┐
│ GOOS=myos              │  │ GOOS=linux | windows      │  │ GOOS=myos           │
│ -buildmode=myosmodule  │  │ 普通 go build             │  │ -buildmode=myosmodule│
│ 产物：std.myx          │  │ 产物：app / app.exe       │  │ 产物：feat.myx      │
│       + std.myexport   │  │ （不含 std.myx、不含模块）│  │                     │
└────────────────────────┘  └───────────────────────────┘  └─────────────────────┘
        │                                                              ▲
        └──────── std.myexport（纯文本清单，SDK 版本化发布）───────────┘
```

**关键：依赖矩阵**

| 构建 | 需要的输入 | **不需要**的输入 |
|---|---|---|
| 线 B `std.myx` | 工具链 A | 宿主 app、任何模块 |
| 线 C 宿主 app | 工具链 A + SDK 源码 | std.myx、模块、`std.myexport` |
| 线 D 模块 | 工具链 A + `std.myexport`（+ `myos.dev/*` SDK 源码） | **宿主 app 的任何产物** |

线 C 与线 D **可以相隔数月、在不同机器、由不同团队完成**——这正是你说的"分时、独立编译"。

> 与 v3.2 的 `hostexport.txt` 的本质区别：那个清单是**宿主编译后生成的**（`go run .../hostexport` 读宿主）；`std.myexport` 是 **`std.myx` 编译后生成的**（由 `myos-audit export std.myx` 产出），**与宿主无关**。

---

## 2. 标准库到底放哪：三种方案对比（这次给完整论证）

| 方案 | 模块体积 | 跨模块类型互操作 | 编译期独立 | 标准库改动的维护面 | 结论 |
|---|---|---|---|---|---|
| **P1 编进宿主**（v3.2） | 小 | ✅（宿主唯一份） | ❌ 必须知道宿主编了什么包 | 宿主 stdlib 是 host-native，与模块 `GOOS=myos` 编译面**类型布局不一致**（实测 `internal/poll.FD`、`os.file`、`syscall.Stat_t` 均随 GOOS 变）→ 需布局门禁 | **否决** |
| **P2 编进每个模块**（v4） | ❌ 每模块 ~2–8MB 副本 | ❌ 各模块的 `*http.Client` 互不兼容 | ✅ | 无需门禁，但 N 份拷贝 + 每模块都要链接一遍 | **否决** |
| **P3 独立 `std.myx`**（本文） | ✅ 模块只有自己代码（几十 KB~几百 KB） | ✅ 所有模块共享 `std.myx` 的同一份类型 | ✅（依赖 `std.myexport`，非宿主产物） | 只有 **1 份** myos 标准库（wasip1 模板，≈1,800 行继承 + ≈200 行改造） | **采纳** |

**P3 为什么能同时满足"类型一致"与"编译期独立"**：
- 模块与 `std.myx` **都由 `GOOS=myos` 编译** → 两侧的类型定义来自同一套 GOROOT 声明 → **布局天然一致**（P1 的布局门禁问题消失）；
- 模块**链接时**不把标准库代码编进去（`-buildmode=myosmodule` 让它们成为未定义符号），只依赖 `std.myexport` 提供的"名字清单"；
- 运行期由加载器把模块的未定义符号绑定到 `std.myx` 的地址（装载期解析，v3 §6）。

---

## 3. `std.myx` 的完整规范

### 3.1 它是什么

```
std.myx = 用 GOOS=myos 编译的"标准库模块"
          内容：os / net / syscall / internal/poll / time / crypto/rand / encoding/* / fmt / …
                （= 上游标准库在 myos 目标下的编译结果，OS 交互层经 wasip1 模板改造为 PAL 调用）
          性质：
            · 与宿主分开编译（线 B）
            · 只编一次（每 GOARCH 一份），两宿主共用同一文件
            · 行为跟随宿主（PAL 由宿主实现：Linux 直通 / Windows Win32 直通，零仿真）
            · 不是"运行时"——runtime 仍由宿主提供
```

### 3.2 编译命令（线 B）

```bash
# 一次（每架构一次）
GOOS=myos GOARCH=amd64 go-myos/bin/go build -buildmode=myosmodule \
    -trimpath -ldflags="-X myos.dev/std.Version=$SDK_VERSION" \
    -o dist/std.myx ./cmd/std

# 导出清单（模块编译的唯一外部输入）
go-myos/bin/go run myos.dev/loader/cmd/export -o dist/std.myexport dist/std.myx
```

`std.myexport` 形如：

```
# myos export manifest v1
abi 1
go-version go1.26.0          # 决定 ABI 兼容性
arch amd64
sdk-version 0.9.0
[provided-packages]
os net syscall internal/poll time crypto/rand fmt strings bytes ... （逐行，std.myx 已包含的包）
[defined-symbols]
os.Open os.OpenFile os.ReadFile net.Listen ... （逐行，用于装载期校验与诊断）
```

### 3.3 三条符号命名空间（最终定稿）

| 命名空间 | 解析到 | 理由 |
|---|---|---|
| `runtime.`、`internal/runtime/` | **宿主** | 全进程唯一运行时，必须共享（`moduledata` 只增不删，v3 F8） |
| `myos.dev/` | **宿主** | SDK 契约类型（`loader`/`service`/`aio`）必须宿主与所有模块是同一份类型，否则接口断言失败 |
| 其他全部（`os.`、`net.`、`fmt.`、第三方…） | **`std.myx`**，若 `std.myexport` 未提供则该符号应在模块内已定义（自带第三方库） | 标准库共享一份；第三方库默认随模块 |

**装载期规则**：模块的未定义符号若既不在 `std.myx` 导出表、也不在宿主保留命名空间 → **拒绝加载**并打印 `module incomplete: <name>`（这是模块构建漏编的确定性信号，不会静默）。

### 3.4 部署形态

```
dist/linux-amd64/     app          std.myx   modules/*.myx
dist/windows-amd64/   app.exe      std.myx   modules/*.myx      ← std.myx 与 modules 逐字节相同
```
宿主启动时：`l.MustLoad("std.myx")` → 再加载业务模块（SDK 默认自动做，用户不必写）。

---

## 4. 模块编译命令（线 D，最终版）

```bash
# 显式 GOOS=myos；-pluginpath 由 buildmode 自动生成（用户不写）
GOOS=myos GOARCH=amd64 go-myos/bin/go build -buildmode=myosmodule -trimpath \
    -myshared=dist/std.myexport \
    -ldflags="-X main.buildVersion=1.3.0" \
    -o modules/feat_v1.myx ./cmd/feat
```

`-myshared` 只做一件事：**把 `std.myexport` 里 `[provided-packages]` 的包从链接输入中剔除**（使其成为未定义符号，装载期绑定 `std.myx`）。它**不读宿主任何产物**。

模块内容（`go tool nm` 可验证）：

```
✅ 已定义：main.main、github.com/acme/xxx.*（用户代码与自带第三方）
❌ 未定义：os.*、net.*、fmt.*（→ std.myx）、runtime.*（→ 宿主）、myos.dev/*（→ 宿主）
❌ 不含：SYSCALL 指令（OS 交互全在 std.myx 内，且 std.myx 经 PAL 无 syscall）
```

---

## 5. 宿主编译命令（线 C，最终版）

```bash
GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/linux-amd64/app       ./cmd/app
GOOS=windows GOARCH=amd64 go build -trimpath -o dist/windows-amd64/app.exe ./cmd/app
```

```go
// cmd/app/main.go —— 用户原生 Go
func main() {
    l := loader.New(loader.Options{ModuleDir: "modules", AdminAddr: "127.0.0.1:9600"})
    defer l.Close()
    l.MustLoad("std.myx")          // SDK 默认已做；显式写出来便于理解
    l.Run("modules/feat_v1.myx")   // 模块就是程序，入口是它的 func main()
    l.Watch("modules")
    select {}
}
```

宿主**不含**标准库模块、不含业务模块；它只提供：原生运行时 + SDK + PAL 实现 + 加载器。

---

## 6. 为什么 `std.myx` 不违反"编译期独立"（关键辨析）

| 常见误解 | 事实 |
|---|---|
| "模块要链接 std.myx，所以两者必须一起编译" | ❌ 模块只读 `std.myexport`（**纯文本符号清单**），不读 `std.myx` 的二进制、不读其地址、不读宿主产物。与"链接 libc 头文件"性质相同 |
| "std.myx 变了模块就得重编" | 仅当**导出符号面**变化才需要（与动态库 ABI 兼容规则一致）；`std.myexport` 的 `abi` + `go-version` 保证可判定 |
| "std.myx 是宿主的一部分" | ❌ 它由线 B 单独构建、单独发布，宿主编译时**不知道它的存在** |

---

## 7. 变更后的 patch 预算与里程碑

| 项 | 数值 |
|---|---|
| fork patch | ≈300 行（v4 不变） |
| myos 标准库 | ≈1,800 行 wasip1 适配代码继承 + ≈200 行改造 + ≈30 个 PAL 声明 |
| 宿主 PAL | Linux ≈600 行 / Windows ≈1,800 行（Win32 直通，零仿真） |
| 加载器 | ≈900 行纯 Go（ELF/重定位/三命名空间解析/模块管理） |

| # | 里程碑 | 验收 |
|---|---|---|
| M0 | patch + `std.myx` 能编出并导清单 | `std.myexport` 含 `os/net/...`；`std.myx` 内 `SYSCALL=0` |
| M1 | 加载器（Linux）+ 三命名空间解析 | 模块打印 `hi`（`fmt` 来自 std.myx、`runtime` 来自宿主） |
| M2 | 文件/时间/随机经 PAL 通 | 模块内 `os.ReadFile/WriteFile/Walk` |
| M3 | 网络：`net`/`http` 在模块内监听 | `curl` 200 |
| M4 | 服务模型 + 热更（程序粒度） | 零失败热更 + 回滚 |
| M5 | aio（SDK 显式 API） | 10k 并发读、线程不膨胀 |
| M6 | Windows 宿主 PAL（Win32 直通） | **同一份 `std.myx` + 同一批模块** 过 M1–M5 |

---

## 8. 需你确认（v4.1）

| # | 决策 | 默认 | 说明 |
|---|---|---|---|
| **K1** | 标准库放 **`std.myx`**（不编进宿主、不编进每模块） | 采用 | P3；解决 P1 的布局风险与 P2 的 N 份拷贝 |
| **K2** | 模块编译只依赖 **`std.myexport`**（std.myx 的产物），**不依赖宿主产物** | 采用 | 这就是"编译期独立"的落地 |
| **K3** | 三命名空间：`runtime.`→宿主、`myos.dev/`→宿主、其余→`std.myx` | 采用 | 保证运行时唯一 + SDK 类型唯一 + 标准库一份 |
| **K4** | `std.myx` **只编一次**（GOOS=myos），行为跟随宿主（PAL），不要求跨宿主语义统一 | 采用 | 直接对应你"标准库不需要跨宿主" |
| **K5** | 模块入口 = `func main()`；构建 `GOOS=myos -buildmode=myosmodule`；无 `-pluginpath`、无宿主清单 | 采用 | v4 已定 |
| **K6** | PAL = WASI 风格抽象 ABI（≈30 个），Windows 用 Win32 直通，零 Linux 仿真 | 采用 | v4 已定 |
| **K7** | aio 为 SDK 显式 API（`myos.dev/aio`） | 采用 | v4 已定 |

**若 K1 通过，v4.1 即为可开工基线**：线 B/C/D 三条构建互相独立，只有 `std.myexport` 这一份文本契约连接 B 与 D。
