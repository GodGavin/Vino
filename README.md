# Vino（工程代号 MyOS）· 原生模块原型 / Vino (codename MyOS) — Native Module Prototype

[中文](#中文) | [English](#english)

> **Vino = Vino is not an OS!**（名称灵感来自 [Wine](https://www.winehq.org/) 项目）——本项目是一个**实验性研究项目**，处于**非常早期**的阶段，可能存在未知 bug，**不能用于生产环境**。`myos` 是临时工程代号，仍保留在代码、`.myx` 镜像格式、工具名（`myosmeta` 等）与历史文档中。
>
> **Vino = Vino is not an OS!** (name inspired by the [Wine](https://www.winehq.org/) project) — this is an **experimental research project** at a **very early stage**; it may contain unknown bugs and is **not ready for production use**. `myos` is the temporary engineering codename and remains in code, the `.myx` image format, tool names (`myosmeta`, ...) and historical documents.

---

## 中文

### 项目简介

- **名称与状态**：项目名 **Vino**（**V**ino **i**s **n**ot an **O**S!，灵感来自 [Wine](https://www.winehq.org/) 项目）；`myos` 为临时工程代号。这是一个**实验性研究项目**，处于**非常早期**阶段，可能存在未知 bug，**不可用于生产环境**。

- 一个纯 Go 业务模块**只构建一次**，得到自包含的 `.myx` 镜像；同一份字节在 Linux/amd64 与 Windows/amd64 宿主上加载运行，模块执行原生 amd64 机器码。
- 宿主拥有唯一的 Go Runtime、调度器、GC、堆、netpoll、标准库与 OS 平台；模块不创建每模块进程/线程/独立 Runtime。
- 宿主与 loader 按 OS 构建；模块 import 是「符号名 + ABI + Go 类型签名」，加载时绑定到宿主导出表，缺失或不匹配即拒绝加载。
- 宿主提供单进程模块管理控制台（脚本/管道行模式，或终端上的全屏多路复用控制台）：加载、热更新、切换、回滚、命名路由、引用计数、排空、退役、受限物理卸载；每个模块还有各自独立的虚拟终端（stdin/stdout/stderr），管理输出与模块自身 I/O 分离显示。

### 分支与 Go 版本

MyOS 按 Go 版本维护独立分支，便于跟踪 Go 升级并保留旧版本可复现环境：

| 分支 | Go 版本 | 说明 |
|---|---|---|
| `go1.26.0` | Go 1.26.0 | 1.26.0 维护分支：与 main 功能对等（普通 Go 构建、完整合同+泛型、66+4 镜像、WeCronGo、三端 CI）；三端 CI 全绿 commit `3cf25dab`（Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)） |
| `main` | Go 1.27.5（G9） | 跟踪最新已验证 Go 版本；三端 CI 全绿 commit `8d3deb52`（Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)） |

约定：升级 Go 前先从 `main` 切出当前版本分支（例如未来的 `go1.27.5`），再在 `main` 上升级；每个版本分支只构建/验证自己的 Go 版本（fork 源码、宿主、镜像与 CI 下载的 Go 源码版本一一对应），1.26 与 1.27 的镜像/宿主 ABI 互不通用（`go1.26.0-X:jsonv2/amd64` vs `go1.27.5/amd64`）。两条分支的功能要求保持一致并已对齐：普通 Go 程序构建、完整标准库合同 + 泛型、依赖机制（无 sha 钉扎）、汇编支持、WeCronGo、三端 CI 与 Go 自带测试。

### 开始使用

**完整 demo 使用说明（从编译到 CLI 命令）：[MyOS模块管理Demo使用指南.md](<MyOS模块管理Demo使用指南.md>)**

5 分钟快速体验（仓库已自带宿主、镜像与 demo 脚本，在仓库根目录执行）：

```bat
rem Windows：一次性跑完 15 步模块管理命令 demo（脚本/管道模式，输出带 [gen N] 前缀）
research\verify\bin\myosmeta.exe ctl research\verify\module-ctl-demo.txt
rem Windows：运行模块并打开全屏管理控制台（交互终端；模块各自拥有独立终端 I/O）
research\verify\bin\myosmeta.exe research\proto\build\mod98-meta.myx
```

```bash
# Linux：一次性跑完 15 步模块管理命令 demo（脚本/管道模式）
research/verify/bin/myosmetalinux ctl research/verify/module-ctl-demo.txt
# Linux：运行模块并打开全屏管理控制台（交互终端）
research/verify/bin/myosmetalinux research/proto/build/mod98-meta.myx
```

```bash
# macOS（darwin/amd64 宿主；Apple Silicon 可用 Rosetta 2 运行）
research/verify/bin/myosmetadarwin ctl research/verify/module-ctl-demo.txt
research/verify/bin/myosmetadarwin research/proto/build/mod98-meta.myx
```

- **没有“模块运行模式”**：模块被启动后按自身代码运行——需要一直运行的模块（如 `mod98` 读 stdin 回显）就一直运行；`return` 的模块就结束；宿主不会篡改模块行为。模块调用 `os.Exit`（含 `log.Fatal`）被 `os.MyOSExitHook` 拦截并报 `module requested exit (code N): ignored, host keeps running`，模块 panic 被隔离为 `module panic: ...`，宿主继续运行。
- **宿主只在自身决定时退出**：管理控制台 `quit`/`exit`、全屏控制台 Ctrl+D（空命令行）、stdin EOF、或 Ctrl+C；模块结束不会让宿主退出（不设 `MYOS_TEST` 等测试变量时）。`MYOS_TEST=1` 等测试模式只用于既有 `.myx` 语料与 Go 自带测试（跑完即退）。
- **真实大型应用也能整体模块化（报告 1.180）**：微定时 WeCronGo（`net/http` Web 服务 + 调度器 + 微信回调 + EOS RAM 价格检查 + `embed` 前端资源 + modernc SQLite + `x/image` 海报渲染，77 文件/47 个非标准库包）被整体编译为一个 **70 MB 原生模块镜像**（`-myosmoduleobjs` 传全部包归档；Windows 目标镜像），在宿主中 `load`/`start` 后真实提供 HTTP 服务：`/` 200（微定时首页，内嵌 `embed.FS` 前端资源）、`/static/*` 200、`/reminds/api/` `/eosram/api/` 401 JSON、`/wxhook` 200，SQLite 真实落盘、出站 HTTPS 微信 API 正常；为它加固了加载器（汇编桩大小、动态 trampoline/类型槽区、`R_KEEP` 等标记重定位、按链接器方案生成 findfunc 桶表）。构建脚本 [build-wecron-module.sh](<research/verify/build-wecron-module.sh>)/[prep-wecron-module.py](<research/verify/prep-wecron-module.py>)；约束：模块镜像不含第三方汇编（vendor 纯 Go 回退）、含平台系统调用的第三方包需 OS 定向镜像、镜像与宿主 ABI 绑定。
- **管理控制台与模块 I/O 分离、同屏并行显示（全屏控制台，终端）**：witr/lazygit 风格 256 色 TUI——顶栏 `Vino` 品牌 + **键盘焦点药丸**（`keyboard ▸ console` / 绿色 `keyboard ▸ gen N name`）+ 实时统计 + 时钟；**可点击标签栏**（`0 console ❯`、`1 mod95 ✔`、`2 mod98 ◉`）；圆角彩色面板（管理面板 + 每模块一个面板，各自独立滚动）；**长行自动换行**（显示宽度感知，CJK/emoji 按 2 列）；底部上下文提示栏。**鼠标**：单击面板/标签切焦点；**拖选文本自动复制**（选区高亮、`✔ copied N chars`）；**拖拽分隔线调整区域**；**双击面板放大**（`Esc`/再双击还原）；**滚轮**滚动光标所在面板。**复制/粘贴**：`Ctrl+Insert`/`Ctrl+Shift+C` 复制选区或聚焦面板可见文本，`Ctrl+V`/`Shift+Insert` 粘贴到命令行（换行→空格）或模块 stdin（保留换行）；Windows 用系统剪贴板，Linux/macOS 用 OSC 52 + bracketed paste，剪贴板不可用（锁屏/无桌面会话）时自动回退控制台内剪贴板。**Tab 补全**：命令名、`load/update` 镜像与文件路径（裸名 `mod98`、仓库根相对路径、目录）、`help` 命令/主题、`focus` 目标；多候选补公共前缀并列出 `• ...` 候选。**路径解析**：`load mod98` / `load research/proto/build/mod98-meta.myx` 从任意目录都可用；坏镜像只报 `error: cannot load ...`（带 `help load` 提示），不崩溃。**`clear`/`cls` 与 `Ctrl+L`** 清屏。 **`run`/`wait` 在全屏控制台里不阻塞命令行**：`run` 启动模块后立即返回、结果行在模块结束时打印（读 stdin 的模块如 mod98 可点其面板输入或按 `Ctrl+D` 结束，`wait` 给出运行状态/结果）；行模式里 `run` 同步等待并在需要时关闭模块 stdin。**`help` 与欢迎卡中英双语**：`help` 总览为英文指南 + 中文指南（快速指南/屏幕/鼠标/复制粘贴/键盘/命令/镜像路径/专题/演示脚本），`help <command>`/`help <topic>` 为中文页 + 英文页（24 个命令 + 12 个专题）；欢迎卡含 `Vino 不是操作系统！`/`原生模块宿主`/`QUICK START • 快速上手` 与 7 条中英提示。**滚轮**上下往返可靠（Windows 按 MSDN 从 `dwButtonState` 高 16 位读取带符号增量；修复了误读 `dwControlKeyState` 导致真实鼠标到顶后卡住的问题，并有 `term_windows_test.go` 回归与真实控制台 E2E 覆盖）。键盘等价：`Tab`（空行/模块面板）与 `Shift+Tab`（`Ctrl+]`）切焦点、`Esc` 清选区/还原放大、控制台 `Enter` 执行/`Backspace`/`←→`/`Home End`/`↑↓` 历史/`Ctrl+C` 清行/`Ctrl+D` 空行退出、`PageUp/PageDown` 滚动；模块面板按键只进该模块 stdin；`focus <gen|console>` 仍可用。管理输出、各模块输出、各模块键盘输入互不串扰；未加载模块时显示 `VINO` 欢迎卡。预览图：[总览](<research/verify/img/fullscreen-console.png>)、[模块输入](<research/verify/img/fullscreen-console-chat.png>)、[help 指南](<research/verify/img/fullscreen-console-help.png>)、[拖拽调整](<research/verify/img/fullscreen-console-drag.png>)、[双击放大](<research/verify/img/fullscreen-console-zoom.png>)、[拖选复制](<research/verify/img/fullscreen-console-copy.png>)、[Tab 补全](<research/verify/img/fullscreen-console-complete.png>)、[独立模块卸载](<research/verify/img/fullscreen-console-unload.png>)、[欢迎卡](<research/verify/img/fullscreen-console-welcome.png>)
- **行模式（`ctl <script>`、`ctl` 管道或非终端输入）**：管理输出原样打印；模块输出逐行加 `[gen N] ` 前缀（`[gen N] <line>`）；用 `input <gen> <text...>` 给某模块 stdin 喂一行、`eof <gen>` 关闭其 stdin；`start` 异步启动（立即返回）、`run` = 启动并等待、`wait` 等待已启动的模块。
- **执行模型**：`start`/`run` 在该模块**自己的 goroutine** 中调用入口——运行时给 goroutine 打上模块标记（模块新建的 goroutine 继承该标记），宿主 `os` 钩子据此把模块的 `os.Stdin/os.Stdout/os.Stderr` 读写路由到该模块自己的虚拟终端。多个模块可同时在跑、各自等自己的输入，互不影响；`list` 显示每代 `running`/`exited=N`/`error`；运行中的模块不会被物理卸载（`unload` 拒绝 `module still has references`）。
- 示例脚本：`research/verify/module-ctl-demo.txt`（15 步管理命令：load/update/activate/rollback/route/acquire/drain/retire/hold/unload/call 等）；`research/verify/module-ctl-output-demo.txt`（模块输出 + 键盘输入隔离 + `os.Exit`/panic 隔离：`mod95` 打印 stdout/stderr/log、`mod98` 读 stdin 回显、`mod96` 调 `os.Exit(7)`、`mod97` panic）。
- 自动化验证：`run-windows-native.ps1` / `run-linux-native.sh` / `run-darwin-native.sh` 运行 `module-ctl-demo`（5 次，`module-ctl-demo-ok`）、`module-output-and-faults`（`module-output-and-faults-ok`）、`default-mode-console`（`default-mode-console-ok`）；`cmd/myoscore` 的单元测试（随 Go 自带测试 `go test cmd/myoscore` 运行）用假终端验证全屏控制台的面板分离、焦点切换与按键路由（行模式 `TestConsoleLineModeIOIsolation`/`TestConsoleFaultIsolation` + 全屏 22 项：`TestFullScreenConsoleMultiplexer`、`...ScrollAndResize`、`...Welcome`、`...QuitCommand`、`...SoftWrap`、`...DragResize`、`...Zoom`、`...CommandsAndEcho`、`...KeyboardAndEOF`、`...LayoutSweep`、`...HiddenModules`、`...CJKAndBorders`、`...NoColor`、`...SelectionCopyPaste`、`...Completion`、`TestConsoleHelp`、`TestConsoleLoadPathsAndErrors`、`TestConsoleClearCommand`、`TestConsoleUnloadPolicyAndHints`、`TestConsoleUnloadAllGenerations`、`TestConsoleGenerationsHelpAndHints`、`TestConsoleRunNonBlocking`）+ Windows 滚轮解析 2 项（`TestWindowsWheelDeltaUsesButtonStateHighWord`、`TestWindowsButtonBitsIgnoreWheelHighWord`）。
- 从源码构建（fork 工具链 → 宿主 loader → 镜像）见[使用指南第 3 节](<MyOS模块管理Demo使用指南.md>)；命令全集与错误语义见第 5 节。

### 模块管理 Demo

15 步 demo（`module-ctl-demo.txt`，行模式输出）依次演示：

1. `load` / `activate` / `run` 加载并运行 gen1（`mod79a`，`Run()=1`）；
2. `update` 热更新到 gen2（`mod79b`，`Run()=2`）、`rollback`、`switch`；
3. `acquire` 后 `retire` 返回 `generation busy`；`release`/`drain`/`retire` 成功；
4. `hold` 注册宿主侧隐藏 `uintptr` 引用后 `unload` 被拒（安全退役，映射保留，仍可 `run`）；`drop` 后对干净代 gen2 物理卸载成功；
5. 命名路由 `route set/switch/rollback/run/acquire/release`；
6. 跨代 `myos/mod85.Type` / `Itab` 指针两代相等；
7. 最终 `list` / `status`。

命令全集（详见使用指南 5.2）：`load`、`update`、`activate`、`switch`、`rollback`、`start`、`run`、`wait`、`input`、`eof`、`acquire`、`release`、`drain`、`retire`、`hold`、`drop`、`unload`、`list`、`status`、`route list|set|switch|rollback|acquire|release|run`、`call`、`focus`、`echo`、`sleep`、`help`、`quit`/`exit`。

I/O 与故障隔离 demo 模块：`mod95`（stdout/stderr/log 输出）、`mod96`（调 `os.Exit`）、`mod97`（panic）、`mod98`（读 stdin 回显），镜像在 `research/proto/build/`，源码在 `research/proto/prog95`–`prog98`。

### Go 自带测试（上游测试套件）

除自研模块语料外，三端 CI 还运行 **Go 自带测试套件**（`go tool dist test`：标准库、runtime、cmd 工具链与特殊测试）；`main` 与 `go1.26.0` 两分支都执行：

```bash
bash research/verify/run-go-tests.sh                    # 默认：全部测试，仅排除两项上游 API 冻结检查
bash research/verify/run-go-tests.sh -run '^runtime$'   # 只跑指定测试
```

- 脚本自动定位 fork 工具链（`GOROOT` / `$RUNNER_TEMP/go` / `/tmp/go`），在 module 模式（`GO111MODULE=on`）、`CGO_ENABLED=0`、临时目录位于仓库外（`$RUNNER_TEMP`）下运行；三端 workflow 在 `.myx` 测试之后执行，`timeout-minutes: 240`。
- 唯一排除项：`cmd/api:check` 与 `cmd/relnote:check`（`cmd/api -check` / `cmd/relnote -check` 上游 API 冻结检查）。fork 有意在 `runtime`、`os`、`reflect`、`sync/atomic`、`encoding/json`（及 `/v2`）增加导出的 `MyOS*` 钩子（宿主 loader 需要），上游 API 冻结检查会把这些当作新增 API；`cmd/api`、`cmd/relnote` 的常规包测试仍作为 std 测试运行。其余测试全部真实运行。
- 为通过 Go 自带测试修复的 fork 问题：新增 fork 文件补 BSD 版权头、`gen-stdlib-imports.sh` 生成文件带版权头；`go/build` 依赖策略（`internal/poll/uring_linux.go` 用 `internal/strconv`、`os/file_windows.go` 不导入 `strings`）；Windows `debug.SetCrashOutput` 在重叠句柄上同步 `WriteFile` 失败（`runtime/debug/stack_windows.go` 对普通文件按路径同步重开）；**`MyOSAsyncFiles` 开关**——io_uring / `FILE_FLAG_OVERLAPPED` 只在宿主 loader 启动时启用（`poll.MyOSAsyncFiles = true`），Go 自带工具与测试保持上游同步文件语义（否则 Windows `os` 测试的 `TestOpenFileFlags`/`TestNonpollableDeadline`/`TestReaddirOfFile` 失败，Linux 上 `go` 构建 `cmd/dist` 后立即 exec 会触发 `ETXTBSY`）；`encoding/json` 缓存清理按 `goexperiment.jsonv2` 拆分构建标签。
- 稳定性处理（均为窄范围重试，不放宽判据）：`run-go-tests.sh` 仅在唯一失败为 `crypto/internal/fips140test` 的 `TestEntropySamples`（SP 800-90B CPU 抖动熵健康测试，上游注释即说明健康测试有不可忽略失败概率）时重试该测试最多 3 次；另对上游已知 flake `net/http`（`nethttpomithttp2` 变体）`TestOptions/h1`（golang/go#79548、#69002，偶发 `http: CloseIdleConnections called`）同样仅在唯一失败时重试该包（`go test -count=1 -short -tags=nethttpomithttp2 net/http`，最多 3 次）；CI 的 G7 基准（mod86/mod88）与 `mod77` 异步抢占计时检查在首次未达标记时各重试 1 次（共享 runner 噪声/计时敏感），`typed-unload`（mod8/mod53/mod60/mod84/mod90）在首次被拒时最多重试 3 次（模块 goroutine 在 `wg.Done()` 与 `goexit` 之间仍短暂持有模块 PC，参考扫描可能瞬时判定仍被引用），`run-go-tests.sh` 的临时目录清理为 best-effort（FIPS 模块缓存测试会留下只读文件）。
- **上游 Go 问题修复（golang/go#81238，两分支回移 CL 828724）**：GitHub `windows-latest` 池含 AMX 主机（Xeon 8573C / 6973P-C）。Windows 在出错 goroutine 栈上派发异常时，内核/ntdll 把 `CONTEXT`（含扩展 CPU 状态：普通 ~1.6KB、AVX-512 ~3.2KB、AMX ~11.3KB）写到 SP 以下；`stackSystem` 只预留 4KB，异常帧越过 `stack.lo` 写坏相邻 goroutine 栈/堆，表现为随机的 `found pointer to free object`、`exception dispatched below goroutine stack bottom`、`unexpected signal during runtime execution`、测试二进制 `0xc0000005`。该问题 Go 1.26/1.27 上游均存在，修复 CL 828724 尚未合入 release 分支（backport 目标 Go 1.26.13 / Go 1.27.6）。本 fork 两分支均回移 CL 828724（PS4）：`runtime/os_windows.go` 在 `osinit` 用 `InitializeContext(CONTEXT_ALL|CONTEXT_XSTATE)` 实测 `CONTEXT` 大小并加 2KB 派发开销（Server 2016 及更早 2688B）设置 `stackSystem`；`stackSystem`/`stackGuard`/`fixedStack` 改为变量（汇编启动代码用 `stackGuardStatic`）；`shrinkstack` 保证栈缩小后 SP 下仍留 `stackNosplit+stackSystem`；`apply-fork.sh` 复制 25 个补丁文件；新增 `runtime` 测试 `TestExceptionStackReserve`/`TestExceptionAfterStackGrowShrink`/`TestExceptionReserveSurvivesShrink`。
  CI 验证：main commit `f508d38d` 的 Windows job 落在 **Intel Xeon 6973P-C（AMX 主机，上游 issue 点名的型号）** 上，三端全部一次通过（含 Go 自带测试），不再出现 #81238 崩溃。
- 注意：Go 自带测试必须以 **module 模式** 运行（`GO111MODULE=on`）；GOPATH 模式会把 GODEBUG 默认值强制成 go1.20，导致 `crypto/rsa`、`crypto/tls` 失败（非 fork 问题）。
- 已知边界：模块代码把宿主进程中自身打开的 `*os.File` 直接作为 `os/exec` 子进程 stdio 或对 `Fd()` 做裸 `syscall.Write` 时，子进程/裸系统调用看到的是重叠句柄（宿主自身与 Go 自带测试路径不受影响）。
- 最近一次三端全绿（含 Go 自带测试）：`main` commit `8d3deb52`：Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)；`go1.26.0` commit `3cf25dab`：Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)。

### 当前状态与限制

- **交付现状（2026-12-30 最终核对）**：`main`（Go 1.27.5）与 `go1.26.0`（Go 1.26.0）两条分支功能对等、各自三端 CI 全绿：`main` commit `8d3deb52`——Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)；`go1.26.0` commit `3cf25dab`——Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)。三端 CI 每次均运行：合同安装、66+4 镜像重建 + 门禁 + hash 复现、`.myx` 原生 E2E（含 `module-ctl-demo` 5 次、`module-output-and-faults`、`default-mode-console`、typed-unload ×5、hot-update、跨代类型/itab、target 校验、负向 manifest/ABI）、依赖机制、汇编（含从源码重建）、不透明按值门禁（15/15）与 Go 自带测试（`go tool dist test`）；WeCronGo 真实应用（14/14）由本机 Windows 全量验证——平台镜像约 70 MB 由外部 WeCronGo 源码构建、不入库，因此 CI 的依赖用例覆盖 crossos→host=windows 的通用部分（Windows 的 `plat1-win`/`appwin`）与非 Windows 宿主对 `wecronx` 缺依赖的拒绝，完整 14 项用 `wecron-crossos-test.py` 在本机运行。
- **构建方式：普通 Go 程序 + 普通 `go build`（无解释器、无 `myos build`、不改用户源码写法）**：
  - 每个模块就是一个普通 Go module（`package main` + `func main()`）；镜像入口为 `main.main`，模块的导出符号同时进入镜像导出表供其他模块/宿主使用（如 `myos/wecron.Run`）。
  - **crossos 镜像**：`GOOS=myos GOARCH=amd64 go build -o name.myx ./...` —— 默认 `host=crossos`：OS 无关源码、canonical ABI、跨 OS 合同，可在 Linux/Windows/macOS 任一宿主加载（同字节、同 hash）。
  - **OS 专用镜像**：`GOOS=myos GOARCH=amd64 go build -myoshost=windows -o name.myx ./...` —— 按该 OS 的标准库/构建标签/syscall 编译，`host=windows`、`abi=native`，仅该 OS 宿主可加载；`-myoshost=linux|darwin` 同理。**`-myoshost` 是 `go build` 参数（不是环境变量）**，只在 `GOOS=myos` 下有效。
  - `GOOS=windows|linux|darwin` 的 `go build` 仍是普通原生 Go 可执行文件；除 `-o` 与可选 `-myoshost` 外不需要任何 `-ldflags`/`-myos*`/`-gcflags` 参数。
  - 镜像元数据：模块名 = Go module path；依赖 = 当前 Go module 之外的非 vendored import（构建时自动推导并写入 `.myx`，vendored 包编译进模块）；版本/构建信息嵌入；默认无配置文件（至多一个可选配置）。
- **标准库合同（“与原生 Go 一样、无例外”）**：
  - `main`：**354 包**、1840 个导出项；`go1.26.0`：**345 包**、1519 个导出项（`go list std` 三端交集 365 包，减去 `syscall`/`unsafe`/`plugin`/`runtime`/`cgo`/`vendor` 等宿主绑定包）。
  - **泛型完整实现**：泛型函数/方法不排除——`stdgen/generics.go` 把参考 Go 源码（linux）中的**真实函数体**搬进合同桩（实例化在模块侧完成，不是仅声明签名）；两分支各 **162 个泛型体**（`slices`/`maps`/`cmp`/`errors.AsType`/`unique`/`weak`/`runtime.AddCleanup`/`sync/atomic.Pointer`/`hash`/`maphash`/`iter`/`math/rand/v2`/`database/sql.Null`/`encoding/json/v2`/`crypto/hkdf`/`crypto/pbkdf2` 等）。
  - 仅 **8 条内部加密泛型**按原因排除：`crypto/internal/fips140/ecdsa` ×7、`crypto/internal/fips140cache` ×1（内部实现依赖、模块用户不可见）；其余省略/不透明项逐条带原因记录在 `crossos-stdlib-contract.json`（`main`: omitted 110 / opaque 17；`go1.26.0`: omitted 109 / opaque 14）：OS 专用或三端不一致的导出项按条目省略并写明原因，无法跨 OS 按值边界的类型标为 **opaque**；`crypto/internal/fips140test` 等 7 个无导出包给空桩。
  - **不透明按值门禁**：`research/verify/crossosopaque`（AST）拒绝在模块源码中按值使用 opaque 类型（变量/参数/结果/字段/切片/map/`new(T)`/`T{}`/转换/断言/dot-import）；三端 CI 运行 15/15 项门禁测试；`rebuild-crossos-images.py` 对全部语料审计通过（106/106 干净）。
  - **跨模块导入 ABI**：`crossos-import-sigs.txt` 记录三端宿主 manifest 交集的 `name|Go 类型签名|ABI`（`main` 33,778 条；`go1.26.0` 33,836 条），模块对标准库/其他模块的导入在加载时按类型签名绑定宿主实现，缺失或不匹配即 fail-closed。
  - 生成器：`research/verify/gen-crossos-stdlib.py`（重跑一致；`-skipgeneric`/`-emptypkgs` 等选项；`stdgen/go.mod`、`crossosopaque/go.mod`）；1.26 合同由同一流程在 1.26 工具链 + `GOEXPERIMENT=jsonv2` 下生成。
- **依赖机制（保留并验证；sha256 钉扎已取消）**：
  - 依赖解析与加载顺序、跨模块导出（函数/数据/类型/接口/断言）、卸载与热更新的引用计数、host 不匹配与缺依赖的显式报错、`deps` 命令与文档均保留。
  - 依赖 = 当前 Go module 之外的非 vendored 模块；vendored 包（如 WeCronGo 的 modernc SQLite 等）编译进模块本身；自动声明的依赖以 `host=crossos` 记录；加载器接受已加载的 `host=crossos` 依赖或与当前宿主同 OS 的依赖。
  - 按用户 2026-12-29 更正：**sha256 钉扎取消**（不再要求或校验 `-myosdeps` 的 sha 钉扎；旧 `app1pin`/`app1badpin` 镜像与用例不再使用）。
  - 验证：crossos→crossos 与 crossos→`host=windows` 依赖绑定、缺依赖报错、宿主不匹配拒绝、依赖热更新（dep1 v1/v2 + app1 两代）、卸载保护；三端 CI 的 `run-crossos-deps-test.sh` 5 个用例通过。
  - **WeCronGo 真实案例**：平台模块 `myos/wecron`（入口 `cmd/wecron`，导出 `myos/wecron.Run`；含 `net/http`、调度器、微信回调、`embed` 前端、modernc SQLite、`x/image` 等）用 `GOOS=myos go build -myoshost=windows -o build/modwecron-win-meta.myx ./cmd/wecron` 构建（`main` 70,326,538 字节；`go1.26.0` 76,142,340 字节；host=windows、abi=native；第三方汇编 `x/sys/cpu`、`x/image/vector/acc_amd64.s` 已恢复）；crossos 入口 `myos/wecronx`（require + replace 指向平台模块）用普通 `go build`（约 39–52 KB）构建，`wecron-crossos-test.py` **14/14** 通过（本机 Windows 运行：HTTP 入口/静态/CSS/401 API/`/wxhook`/SQLite 落盘、`deps` 解析、平台模块卸载被拒、缺依赖报错）；约 70 MB 平台镜像由脚本从外部 WeCronGo 源码（含 vendor）构建、不入库，故完整 14 项在本机运行；CI 的依赖用例覆盖同一机制的通用部分（Windows 的 crossos→`host=windows` 用例 `plat1-win`/`appwin`；非 Windows 加载 `wecronx` 断言 `missing dependency: myos/wecron (host=crossos); load it first`，平台模块本身在非 Windows 宿主按 `host mismatch` 被拒）。
- **汇编支持（保留并验证）**：镜像构建器收集包归档全部成员（Go 对象 + `.s` 汇编对象）、ABI 感知重定位；`GOOS=myos` 汇编 TLS 占位槽由加载器按宿主改写（Linux `%fs:-8`、Darwin `%gs:0x30`、Windows `runtime.tls_g`+GS 间接）；`progasm` 演示 Go↔asm 与 asm 读 Go 数据（`result=42096`）；跨 OS 汇编限 amd64；门禁允许 `.s` 并拒绝 OS 标签/后缀/syscall 类汇编；三端 CI 运行汇编测试（含从源码重建）。1.26 差异：1.26 汇编器把 `MOVQ $0, r` 编成 7 字节，fork 的 TLS 占位改用 `MOVL $0` 以保持 14/15 字节槽（`cmd/internal/obj/x86/obj6.go`）。
- **语料与镜像**：66 个 crossos 模块（`research/proto/prog8`、`prog30`…`prog98`；普通 Go 程序 `module myos/<pkg>`、根 `package main`）与 4 个 OS 目标镜像（`mod14-win`、`mod14-linux-target`、`mod82-win-target`、`mod82-linux-target`），全部由 `research/verify/rebuild-crossos-images.py` 用 `GOOS=myos go build`（OS 目标加 `-myoshost`）重建；hash 清单 `crossos-image-hashes.txt`（66 个 crossos 镜像）可在三端复现（`check-image-hashes.sh`）；`asm`、`dep1`/`dep1v2`/`app1`、`plat1-win`/`appwin`、`wecronx` 演示镜像同法构建。`mod79a`/`mod79b`（模块 `myos/mod79`）与 `mod85a`/`mod85b`（模块 `myos/mod85`，类型/接口位于子包 `myos/mod85/mod85` 以保证跨代 canonical 类型/itab 身份）成对；I/O 与故障隔离模块 `mod95`–`mod98`。逐项验证点见 [MyOS模块语料清单.md](<MyOS模块语料清单.md>)，规则见 [MyOS crossos 实现方案.md](<MyOS crossos 实现方案.md>)。
- **go1.26.0 维护线（与 main 功能对等）**：fork 覆盖层（127 个文件）移植到 Go 1.26.0 并适配 1.26 差异——`runtime/myos_register.go`（1.26 moduledata 为 `typelinks []int32` + `itablinks` + `typeOff` 键 `typemap`；新增 `moduleTypelinks`/`addModuleItabs`）；`cmd/myoscore/layout.go`/`moduledata.go` 按 1.26 布局；`cmd/internal/obj/x86/obj6.go` 的 TLS 占位 `MOVL $0`；`internal/buildcfg` 烘焙 `defaultGOEXPERIMENT=jsonv2`（工具链版本串 `go1.26.0-X:jsonv2`，`make.bash`/`make.bat` 以 `GOEXPERIMENT=jsonv2` 构建）；`cmd/go` 1.26 适配（`setToolFlags` 注入 `-l` 等）；`internal/runtime/syscall/windows/defs_windows.go` 补常量。合同 345 包 / 162 泛型体 / 33,836 条导入签名；66+4 镜像与 hash 用 1.26 工具链重建；WeCronGo 14/14；三端 workflows 使用 `go1.26.0.src.tar.gz` 与 `GOEXPERIMENT=jsonv2`；`apply-fork.sh` 的 CR 归一化不内嵌原始 CR 字节（以 `printf '\r'` 构造），避免文本模式复制把 `tr -d` 变成删除换行。
- **宿主/加载器核心（沿用并保留）**：完整 Go 类型签名 ABI 校验与 fail-closed 加载；模块链接模式（不经 OS 标准库链接生成 pclntab/rodata）；受限物理卸载（无 goroutine PC、无 GC 可见指针槽引用、无 pending I/O 才解除映射；堆扫描只扫指针对象真实指针槽、跳过 noscan 堆对象；`hold`/`unloadTestSlice` 用指针槽）；独立模块互不阻塞，仅同一模块家族（热更新兄弟代）共享 canonical 类型且按从新到旧卸载；`unload` 无需先 switch/retire，每代都可卸载（`list` 保留 `unmapped`，全卸后回到欢迎卡）；跨代类型/itab 身份；模块管理控制台（行模式 + 全屏多路复用，管理 I/O 与各模块虚拟终端分离、可点击/拖选/复制/补全/滚轮）；**macOS（darwin/amd64）宿主**（G8，真实 macOS runner 验证）；G7 吞吐比（`native ns/op ÷ module ns/op`，7 轮中位数；目标计算 0.97 / I/O 0.90）；普通文件 pending I/O 取消（Linux io_uring 确定性自测；Windows 本地 NTFS 读不可由 `CancelIoEx` 取消，已记录平台边界）。
- **已知边界**：Windows 本地 NTFS 普通文件 pending 读不可取消；macOS 无 io_uring；macOS 宿主为 darwin/amd64，OS-targeted 的 `windows/amd64`/`linux/amd64` 镜像在 macOS 上按设计被拒绝（`target mismatch`）；1.26 与 1.27 的宿主/镜像 ABI 互不通用（`go1.26.0-X:jsonv2/amd64` vs `go1.27.5/amd64`），镜像/宿主必须同版本分支构建；模块代码把自身打开的 `*os.File` 交给 `os/exec` 子进程 stdio 或对 `Fd()` 做裸 `syscall.Write` 时，子进程/裸系统调用看到重叠句柄（宿主自身与 Go 自带测试不受影响）。
- 历史修复与细节（#81238 回移、`MyOSAsyncFiles`、卸载误拒两层原因、`readWriteLock` 死锁、`mmapNear` 窗口、CI 重试策略等）保留在验证报告与实现日志中；Go 自带测试见上一节。

### 文档

- [MyOS模块管理Demo使用指南.md](<MyOS模块管理Demo使用指南.md>)（从编译到 CLI 命令的完整 demo 流程）
- [MyOS模块语料清单.md](<MyOS模块语料清单.md>)（镜像清单、哈希与逐项验证点）
- [MyOS原始要求.md](<MyOS原始要求.md>)（唯一验收基线）
- [MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>)
- [MyOS原生模块原型验证报告.md](<MyOS原生模块原型验证报告.md>)
- [MyOS宿主加载与运行时复用专项技术方案.md](<MyOS宿主加载与运行时复用专项技术方案.md>)
- [MyOS宿主加载实现日志与跨OS移植指南.md](<MyOS宿主加载实现日志与跨OS移植指南.md>)

---

## English

### What this is

- **Name and status**: the project is **Vino** (**V**ino **i**s **n**ot an **O**S!, name inspired by the [Wine](https://www.winehq.org/) project); `myos` is the temporary engineering codename. This is an **experimental research project** at a **very early stage**; it may contain unknown bugs and is **not for production use**.

- A pure-Go business module is built **once** into a self-contained `.myx` image; the same bytes load and run on Linux/amd64 and Windows/amd64 hosts, and the module executes native amd64 machine code.
- The host owns the single Go runtime, scheduler, GC, heap, netpoll, standard library and OS platform; there is no per-module process/thread/runtime.
- Hosts and loaders are built per OS; module imports are `symbol name + ABI + Go type signature` and are bound to the host export table at load time; missing or mismatched entries are rejected.
- The host exposes a single-process module-management console (`ctl <script>` for line mode, or the full-screen console on a terminal): load, hot update, switch, rollback, named routes, caller refs, drain, retire, restricted physical unload, plus per-module virtual terminals (stdin/stdout/stderr) that keep management output and each module's own I/O separated.

### Branches and Go versions

MyOS keeps one branch per Go version so upgrades can be tracked while older versions stay reproducible:

| Branch | Go version | Notes |
|---|---|---|
| `go1.26.0` | Go 1.26.0 | 1.26.0 maintenance line: functional parity with main (plain Go build, full contract+generics, 66+4 images, WeCronGo, three-host CI); all three CI workflows green at commit `3cf25dab` (Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731), Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608), macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)) |
| `main` | Go 1.27.5 (G9) | Tracks the latest verified Go version; all three CI workflows green at commit `8d3deb52` (Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060), Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340), macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)) |

Convention: before upgrading Go, cut a branch for the current version from `main` (for example `go1.27.5` in the future), then upgrade on `main`. Each version branch builds and verifies only its own Go version (fork source, hosts, images and the Go source downloaded by CI match that version); 1.26 and 1.27 hosts/images are not ABI-compatible (`go1.26.0-X:jsonv2/amd64` vs `go1.27.5/amd64`). Both branches carry the same functional requirements and are aligned: ordinary Go program builds, full standard-library contract + generics, dependency mechanism (no sha pinning), assembly support, WeCronGo, three-host CI and Go's own tests.

### Getting Started

**Full demo guide (build → CLI commands): [MyOS模块管理Demo使用指南.md](<MyOS模块管理Demo使用指南.md>)** (Chinese; commands and outputs are language-neutral).

Five-minute quick start (host, images and demo script are already in the repository; run from the repository root):

```bat
rem Windows: one-shot 15-step management-command demo (script/pipe mode, module output prefixed [gen N])
research\verify\bin\myosmeta.exe ctl research\verify\module-ctl-demo.txt
rem Windows: run a module and open the full-screen management console (interactive terminal; each module has its own terminal I/O)
research\verify\bin\myosmeta.exe research\proto\build\mod98-meta.myx
```

```bash
# Linux: one-shot 15-step management-command demo (script/pipe mode)
research/verify/bin/myosmetalinux ctl research/verify/module-ctl-demo.txt
# Linux: run a module and open the full-screen management console (interactive terminal)
research/verify/bin/myosmetalinux research/proto/build/mod98-meta.myx
```

```bash
# macOS (darwin/amd64 host; Apple Silicon can run it under Rosetta 2)
research/verify/bin/myosmetadarwin ctl research/verify/module-ctl-demo.txt
research/verify/bin/myosmetadarwin research/proto/build/mod98-meta.myx
```

- **There are no "module run modes"**: once started, a module runs by its own code — a module that keeps running (e.g. `mod98` reading stdin and echoing) keeps running; a module that returns is finished; the host does not alter module behaviour. A module calling `os.Exit` (including `log.Fatal`) is intercepted by `os.MyOSExitHook` and reported as `module requested exit (code N): ignored, host keeps running`; a module panic is contained as `module panic: ...`; the host keeps running.
- **The host exits only when it decides to**: management console `quit`/`exit`, Ctrl+D on an empty command line in the full-screen console, stdin EOF, or Ctrl+C; a module finishing never exits the host (when no `MYOS_TEST`-style test variables are set). `MYOS_TEST=1` and friends are only for the `.myx` corpus and Go self-tests (they run the scripted checks and return).
- **Real-world applications can be modularized whole (report 1.180)**: WeCronGo (a `net/http` web service + scheduler + WeChat hook + EOS RAM price checker + `embed` frontend assets + modernc SQLite + `x/image` poster rendering; 77 Go files, 47 non-stdlib packages) was built as ONE 70 MB native module image (every package archive passed via `-myosmoduleobjs`, Windows-targeted) and served real HTTP traffic inside the host: `/` 200 (WeCron home page from `embed.FS`), `/static/*` 200, `/reminds/api/` & `/eosram/api/` 401 JSON, `/wxhook` 200; SQLite wrote a real database file and outbound HTTPS to the WeChat API worked. The loader was hardened for it (assembly-stub symbol sizes, dynamic trampoline/type-slot scratch area, `R_KEEP`/`R_USEFIELD`/`R_USETYPE` marker relocations, a linker-style findfunc bucket table for megabytes of text). Build scripts: [build-wecron-module.sh](<research/verify/build-wecron-module.sh>) / [prep-wecron-module.py](<research/verify/prep-wecron-module.py>); limits: module images carry no third-party assembly (vendored pure-Go fallback), packages with OS-specific syscalls need an OS-targeted image, and an image is bound to its host ABI.
- **Management console and module I/O are separated and shown side by side in one terminal (full-screen console)**: a witr/lazygit-style 256-color TUI — brand header with a **keyboard focus pill** (`keyboard ▸ console` / green `keyboard ▸ gen N name`), live stats and a clock; a **clickable tab bar** (`0 console ❯`, `1 mod95 ✔`, `2 mod98 ◉`); rounded colored panes (management console + one independent pane per module, each with its own scroll); **soft-wrapped long lines** (display-width aware, CJK/emoji = 2 cells); a contextual hint bar. **Mouse**: click a pane/tab to focus; **drag to select text** (highlighted; releasing copies it, `✔ copied N chars`); **drag a divider to resize**; **double-click a pane to zoom** (`Esc`/double-click restores); **wheel** scrolls the pane under the pointer. **Copy/paste**: `Ctrl+Insert`/`Ctrl+Shift+C` copies the selection or the focused pane's visible text; `Ctrl+V`/`Shift+Insert` pastes into the console line (newlines become spaces) or into a module's stdin (newlines kept); Windows uses the system clipboard, Linux/macOS use OSC 52 + bracketed paste, and when the system clipboard is unavailable (locked/headless session) an in-console clipboard is used automatically. **Tab completion**: commands, `load/update` images and file paths (bare `mod98`, repo-root-relative paths, directories), `help` commands/topics, `focus` targets; ambiguous matches fill the common prefix and list `• ...` candidates. **Path resolution**: `load mod98` / `load research/proto/build/mod98-meta.myx` work from any directory; a bad image is just an `error: cannot load ...` line (with a `help load` hint), never a crash. **`clear`/`cls` and `Ctrl+L`** clear the console log. **`run`/`wait` never block the command line in the full-screen console**: `run` starts the module and returns immediately, printing the result line when it finishes (for stdin-reading modules like mod98, click its pane and type or press `Ctrl+D`; `wait` reports running state/result); in line mode `run` waits synchronously and closes the module stdin when needed. **Bilingual `help` and welcome card (English + Chinese)**: the `help` overview prints the English guide followed by the Chinese guide (quick guide, screen, mouse, copy/paste, keyboard, commands, image paths, topics, demo scripts); `help <command>`/`help <topic>` prints the Chinese page followed by the English page (24 commands + 12 topics); the welcome card shows `Vino is not an OS!` + `Vino 不是操作系统！`, both subtitles, `QUICK START • 快速上手` and seven bilingual hints. **Wheel scrolling** works reliably in both directions (Windows reads the signed delta from the high word of `dwButtonState` per MSDN; reading `dwControlKeyState` made real mice scroll only up and stick at the top; covered by `term_windows_test.go` and the real-console E2E). Keyboard equivalents: `Tab` (empty line/module pane) and `Shift+Tab` (`Ctrl+]`) cycle focus, `Esc` drops the selection or restores zoom, console `Enter` runs / `Backspace` / `←→` / `Home End` / `↑↓` history / `Ctrl+C` clears / `Ctrl+D` on an empty line exits, `PageUp`/`PageDown` scroll; module-pane keys go only to that module's stdin; `focus <gen|console>` still works. Management output, every module's output and every module's keyboard input never interfere; with no modules loaded a `VINO` welcome card is shown. Previews: [overview](<research/verify/img/fullscreen-console.png>), [module typing](<research/verify/img/fullscreen-console-chat.png>), [help guide](<research/verify/img/fullscreen-console-help.png>), [drag resize](<research/verify/img/fullscreen-console-drag.png>), [zoom](<research/verify/img/fullscreen-console-zoom.png>), [copy](<research/verify/img/fullscreen-console-copy.png>), [completion](<research/verify/img/fullscreen-console-complete.png>), [independent unload](<research/verify/img/fullscreen-console-unload.png>), [welcome](<research/verify/img/fullscreen-console-welcome.png>)
- **Line mode (`ctl <script>`, `ctl` on a pipe, or non-terminal stdin)**: management output is printed as is; module output lines are prefixed with `[gen N] ` (`[gen N] <line>`); `input <gen> <text...>` feeds one line to that module's stdin, `eof <gen>` closes it; `start` runs the entry asynchronously (returns immediately), `run` = start + wait, `wait` waits for a started module.
- **Execution model**: `start`/`run` call the entry on the module's **own goroutine** — the runtime tags that goroutine with the module id (goroutines the module creates inherit the tag), and the host's `os` hook routes that goroutine's `os.Stdin`/`os.Stdout`/`os.Stderr` reads and writes to that module's own virtual terminal. Several modules can run at once, each waiting on its own input, without affecting each other; `list` shows `running`/`exited=N`/`error` per generation; a running module cannot be physically unloaded (`unload` refuses with `module still has references`).
- Demo scripts: `research/verify/module-ctl-demo.txt` (15 management steps: load/update/activate/rollback/route/acquire/drain/retire/hold/unload/call, ...); `research/verify/module-ctl-output-demo.txt` (module output + keyboard-input isolation + `os.Exit`/panic containment: `mod95` prints stdout/stderr/log, `mod98` reads stdin and echoes, `mod96` calls `os.Exit(7)`, `mod97` panics).
- Automated checks: `run-windows-native.ps1` / `run-linux-native.sh` / `run-darwin-native.sh` run `module-ctl-demo` (5 times, `module-ctl-demo-ok`), `module-output-and-faults` (`module-output-and-faults-ok`) and `default-mode-console` (`default-mode-console-ok`); the `cmd/myoscore` unit tests (run by Go self-tests as `go test cmd/myoscore`) use a fake terminal to verify pane separation, focus switching and key routing of the full-screen console (line mode: `TestConsoleLineModeIOIsolation`, `TestConsoleFaultIsolation`; full-screen 22: `TestFullScreenConsoleMultiplexer`, `...ScrollAndResize`, `...Welcome`, `...QuitCommand`, `...SoftWrap`, `...DragResize`, `...Zoom`, `...CommandsAndEcho`, `...KeyboardAndEOF`, `...LayoutSweep`, `...HiddenModules`, `...CJKAndBorders`, `...NoColor`, `...SelectionCopyPaste`, `...Completion`, `TestConsoleHelp`, `TestConsoleLoadPathsAndErrors`, `TestConsoleClearCommand`, `TestConsoleUnloadPolicyAndHints`, `TestConsoleUnloadAllGenerations`, `TestConsoleGenerationsHelpAndHints`, `TestConsoleRunNonBlocking`) + 2 Windows wheel-parsing tests (`TestWindowsWheelDeltaUsesButtonStateHighWord`, `TestWindowsButtonBitsIgnoreWheelHighWord`).
- Building from source (fork toolchain → host loader → images) is covered in section 3 of the guide; the complete command reference and error semantics are in section 5.

### Module Management Demo

The 15-step demo (`module-ctl-demo.txt`, line-mode output) walks through:

1. `load` / `activate` / `run` load and run gen1 (`mod79a`, `Run()=1`);
2. `update` hot-updates to gen2 (`mod79b`, `Run()=2`), `rollback`, `switch`;
3. `acquire` then `retire` returns `generation busy`; `release`/`drain`/`retire` succeed;
4. `hold` registers a hidden host `uintptr` reference so `unload` is refused (safe retire, mapping kept, still runnable); after `drop`, gen2 is physically unloaded;
5. named routes `route set/switch/rollback/run/acquire/release`;
6. cross-generation `myos/mod85.Type` / `Itab` pointers are equal across two generations;
7. final `list` / `status`.

Complete command set (see guide section 5.2): `load`, `update`, `activate`, `switch`, `rollback`, `start`, `run`, `wait`, `input`, `eof`, `acquire`, `release`, `drain`, `retire`, `hold`, `drop`, `unload`, `list`, `status`, `route list|set|switch|rollback|acquire|release|run`, `call`, `focus`, `echo`, `sleep`, `help`, `quit`/`exit`.

I/O and fault-isolation demo modules: `mod95` (stdout/stderr/log output), `mod96` (`os.Exit`), `mod97` (panic), `mod98` (reads stdin and echoes); images in `research/proto/build/`, sources in `research/proto/prog95`–`prog98`.

### Go self-tests (upstream test suite)

Besides the MyOS module corpus, all three CI workflows also run **Go's own test suite** (`go tool dist test`: standard library, runtime, cmd toolchain and special tests); both `main` and `go1.26.0` run it:

```bash
bash research/verify/run-go-tests.sh                    # default: everything except the two upstream API-freeze checks
bash research/verify/run-go-tests.sh -run '^runtime$'   # run selected tests only
```

- The script auto-detects the fork toolchain (`GOROOT` / `$RUNNER_TEMP/go` / `/tmp/go`) and runs in module mode (`GO111MODULE=on`), `CGO_ENABLED=0`, with temp trees outside the repository (`$RUNNER_TEMP`); the workflows run it after the `.myx` tests with `timeout-minutes: 240`.
- The only exclusions are `cmd/api:check` and `cmd/relnote:check` (the upstream `-check` API-freeze tests). The fork intentionally adds exported `MyOS*` hooks to `runtime`, `os`, `reflect`, `sync/atomic`, `encoding/json` (and `/v2`) for the host loader, which those checks report as added API; the ordinary `cmd/api` / `cmd/relnote` package tests still run in the std pass. Everything else runs for real.
- Fork fixes needed for Go's own tests: BSD copyright headers on all new fork files and on `gen-stdlib-imports.sh` output; `go/build` dependency policy (`internal/poll/uring_linux.go` uses `internal/strconv`, `os/file_windows.go` does not import `strings`); Windows `debug.SetCrashOutput` fails to write to an overlapped handle with synchronous `WriteFile` (`runtime/debug/stack_windows.go` reopens regular files synchronously in append mode); the **`MyOSAsyncFiles` switch** — io_uring / `FILE_FLAG_OVERLAPPED` are enabled only by the host loader at startup (`poll.MyOSAsyncFiles = true`), while Go's tools and tests keep upstream synchronous file semantics (otherwise Windows `os` tests `TestOpenFileFlags`/`TestNonpollableDeadline`/`TestReaddirOfFile` fail and Linux `go` building then exec'ing `cmd/dist` hits `ETXTBSY`); `encoding/json` cache purge build tags split by `goexperiment.jsonv2`.
- Stability handling (all narrow retries, no weakened criteria): `run-go-tests.sh` retries `TestEntropySamples` (SP 800-90B CPU-jitter health test, which upstream notes "have a non-negligible chance of failing") up to 3 more times only when it is the sole failure; likewise the upstream-flaky `net/http` `TestOptions/h1` in the `nethttpomithttp2` variant (golang/go#79548, #69002; "http: CloseIdleConnections called") is retried alone (up to 3 times, `go test -count=1 -short -tags=nethttpomithttp2 net/http`) only when it is the sole failure; the G7 benchmark (mod86/mod88) and the `mod77` async-preemption timing check each retry once in CI when the marker is missed (shared-runner noise / timing sensitivity); `typed-unload` (mod8/mod53/mod60/mod84/mod90) retries up to 3 times when the first attempt is refused (a module goroutine can still be exiting between `wg.Done()` and `goexit` and transiently holds module PCs), and `run-go-tests.sh` temp cleanup is best-effort (the FIPS module-cache tests leave read-only files).
- **Upstream Go bug fix (golang/go#81238, CL 828724 backported to both branches)**: the GitHub `windows-latest` pool includes AMX hosts (Xeon 8573C / 6973P-C). When Windows dispatches an exception on the faulting goroutine's stack, the kernel/ntdll writes an `EXCEPTION_RECORD` + `CONTEXT` below SP, and the `CONTEXT` holds the OS-enabled extended CPU state (~1.6KB typical, ~3.2KB with AVX-512, ~11.3KB with AMX). `stackSystem` reserved only 4KB, so on AMX hosts the exception frame crossed `stack.lo` and corrupted the neighbouring goroutine stack/heap, showing up as random `found pointer to free object`, `exception dispatched below goroutine stack bottom`, `unexpected signal during runtime execution`, or test binaries exiting `0xc0000005`. Both Go 1.26 and 1.27 are affected upstream; the fix (CL 828724) is not merged into the release branches yet (backport targets Go 1.26.13 / Go 1.27.6). Both fork branches backport CL 828724 (PS4): `runtime/os_windows.go` measures the `CONTEXT` size at `osinit` with `InitializeContext(CONTEXT_ALL|CONTEXT_XSTATE)` and adds 2KB dispatch overhead (2688B before Server 2019) to set `stackSystem`; `stackSystem`/`stackGuard`/`fixedStack` become variables (assembly startup uses `stackGuardStatic`); `shrinkstack` keeps `stackNosplit+stackSystem` below SP; `apply-fork.sh` copies the 25 patched files; new `runtime` tests `TestExceptionStackReserve`/`TestExceptionAfterStackGrowShrink`/`TestExceptionReserveSurvivesShrink`.
  CI evidence: the Windows job of `main` commit `f508d38d` landed on an **Intel Xeon 6973P-C (an AMX host named in the upstream issue)** and all three platforms passed on the first attempt (including Go self-tests), with no #81238 crash.
- Note: Go's own tests must run in **module mode** (`GO111MODULE=on`); GOPATH mode forces GODEBUG defaults to go1.20 and breaks `crypto/rsa` and `crypto/tls` (not a fork problem).
- Known boundary: when module code in the host process passes an `*os.File` it opened to `os/exec` child stdio or calls raw `syscall.Write` on `Fd()`, the child/raw syscall sees an overlapped handle (host paths and Go's own tests are unaffected).
- Latest all-green CI (including Go self-tests): `main` commit `8d3deb52`: Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060), Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340), macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164); `go1.26.0` commit `3cf25dab`: Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731), Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608), macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656).

### Current Status and Limits

- **Delivery status (final check 2026-12-30)**: `main` (Go 1.27.5) and `go1.26.0` (Go 1.26.0) are functionally equivalent, each with all three CI workflows green: `main` commit `8d3deb52` — Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060), Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340), macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164); `go1.26.0` commit `3cf25dab` — Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731), Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608), macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656). Each workflow runs: contract install, rebuild of the 66+4 images + gates + hash reproduction, native `.myx` E2E (including `module-ctl-demo` 5x, `module-output-and-faults`, `default-mode-console`, typed-unload x5, hot-update, cross-generation type/itab, target checks, negative manifest/ABI), the dependency mechanism, assembly (including rebuild from source), the opaque-by-value gate (15/15) and Go's own tests (`go tool dist test`); the WeCronGo real application (14/14) is fully verified locally on Windows — its ~70 MB platform image is built from the external WeCronGo sources and not committed, so CI's dependency cases cover the generic mechanism (crossos→host=windows via `plat1-win`/`appwin` on Windows; on non-Windows `wecronx` is rejected for its missing dependency), while the complete 14-check run uses `wecron-crossos-test.py` locally.
- **Building: ordinary Go programs + ordinary `go build` (no interpreter, no `myos build`, no changes to how users write Go)**:
  - Every module is a normal Go module (`package main` + `func main()`); the image entry is `main.main`, and the module's exported symbols also enter the image export table for other modules/the host (e.g. `myos/wecron.Run`).
  - **crossos image**: `GOOS=myos GOARCH=amd64 go build -o name.myx ./...` — default `host=crossos`: OS-neutral source, canonical ABI, cross-OS contract; the same bytes/hash load on the Linux, Windows and macOS hosts.
  - **OS-specific image**: `GOOS=myos GOARCH=amd64 go build -myoshost=windows -o name.myx ./...` — compiled against that OS's standard library/build tags/syscalls, `host=windows`, `abi=native`, loadable only on that OS; `-myoshost=linux|darwin` likewise. **`-myoshost` is a `go build` argument (not an environment variable)** and is valid only with `GOOS=myos`.
  - `GOOS=windows|linux|darwin` `go build` still produces ordinary native Go executables; apart from `-o` and the optional `-myoshost` no `-ldflags`/`-myos*`/`-gcflags` are needed.
  - Image metadata: module name = Go module path; dependencies = non-vendored imports outside the current Go module (derived at build time and recorded in `.myx`; vendored packages are compiled into the module); version/build info embedded; no config file by default (at most one optional).
- **Standard-library contract ("same as native Go, no exceptions")**:
  - `main`: **354 packages**, 1,840 exported items; `go1.26.0`: **345 packages**, 1,519 exported items (three-OS intersection of `go list std` is 365, minus host-bound packages such as `syscall`/`unsafe`/`plugin`/`runtime`/`cgo`/`vendor`).
  - **Generics fully implemented**: generic functions/methods are not excluded — `stdgen/generics.go` copies the **real function bodies** from the reference (linux) Go source into the contract stubs (instantiation happens in the module; this is not signature-only); both branches have **162 generic bodies** (`slices`/`maps`/`cmp`/`errors.AsType`/`unique`/`weak`/`runtime.AddCleanup`/`sync/atomic.Pointer`/`hash`/`maphash`/`iter`/`math/rand/v2`/`database/sql.Null`/`encoding/json/v2`/`crypto/hkdf`/`crypto/pbkdf2`, ...).
  - Only **8 internal-crypto generics** are excluded with reasons: `crypto/internal/fips140/ecdsa` x7 and `crypto/internal/fips140cache` x1 (internal implementation dependencies invisible to module users); every other omission/opaque entry carries a per-item reason in `crossos-stdlib-contract.json` (`main`: omitted 110 / opaque 17; `go1.26.0`: omitted 109 / opaque 14): exports that are OS-specific or inconsistent across the three OSes are omitted per item with reasons, and types that cannot cross the OS boundary by value are marked **opaque**; 7 no-export packages (e.g. `crypto/internal/fips140test`) get empty stubs.
  - **Opaque-by-value gate**: `research/verify/crossosopaque` (AST) rejects by-value use of opaque types in module source (variables/parameters/results/fields/slices/maps/`new(T)`/`T{}`/conversions/assertions/dot-imports); CI runs the 15/15 gate tests on all three hosts; `rebuild-crossos-images.py` audits the whole corpus (106/106 clean).
  - **Cross-module import ABI**: `crossos-import-sigs.txt` records `name|Go type signature|ABI` entries from the intersection of the three host manifests (`main`: 33,778; `go1.26.0`: 33,836); imports of the standard library/other modules bind to host implementations by type signature at load time and fail closed on missing or mismatched entries.
  - Generators: `research/verify/gen-crossos-stdlib.py` (reproducible; `-skipgeneric`/`-emptypkgs` etc.; `stdgen/go.mod`, `crossosopaque/go.mod`); the 1.26 contract is generated by the same flow with the 1.26 toolchain + `GOEXPERIMENT=jsonv2`.
- **Dependency mechanism (kept and verified; sha256 pinning cancelled)**:
  - Dependency resolution and load order, cross-module exports (functions/data/types/interfaces/assertions), refcounts for unload and hot update, explicit host-mismatch and missing-dependency errors, and the `deps` command/docs are all kept.
  - A dependency is a non-vendored Go module outside the current module; vendored packages (e.g. WeCronGo's modernc SQLite) are compiled into the module itself; automatically declared dependencies are recorded as `host=crossos`; the loader accepts a loaded `host=crossos` dependency or one for the running host OS.
  - Per the user's 2026-12-29 correction: **sha256 pinning is cancelled** (no sha pinning is required or checked via `-myosdeps`; the old `app1pin`/`app1badpin` images and cases are no longer used).
  - Verified: crossos→crossos and crossos→`host=windows` dependency binding, missing-dependency errors, host-mismatch rejection, dependency hot update (dep1 v1/v2 + two app1 generations), unload protection; CI's `run-crossos-deps-test.sh` passes 5/5.
  - **WeCronGo real-world case**: the platform module `myos/wecron` (entry `cmd/wecron`, exporting `myos/wecron.Run`; `net/http`, scheduler, WeChat hook, `embed` frontend, modernc SQLite, `x/image`, ...) is built with `GOOS=myos go build -myoshost=windows -o build/modwecron-win-meta.myx ./cmd/wecron` (`main`: 70,326,538 bytes; `go1.26.0`: 76,142,340 bytes; host=windows, abi=native; third-party assembly `x/sys/cpu`, `x/image/vector/acc_amd64.s` restored); the crossos entry `myos/wecronx` (require + replace pointing at the platform module) is built with a plain `go build` (~39–52 KB); `wecron-crossos-test.py` passes **14/14** (run locally on Windows: HTTP entry/static/CSS/401 APIs/`/wxhook`/SQLite file, `deps` resolution, unload of the platform module refused, missing-dependency error); the ~70 MB platform image is built by script from the external WeCronGo sources (incl. vendor) and not committed, so the full 14-check run is local; CI's dependency cases cover the generic mechanism (crossos→`host=windows` via `plat1-win`/`appwin` on Windows; on non-Windows, loading `wecronx` fails with `missing dependency: myos/wecron (host=crossos); load it first` and the platform image itself is rejected with `host mismatch`).
- **Assembly support (kept and verified)**: the image builder takes every member of a package archive (Go objects + `.s` assembly objects) and resolves relocations ABI-aware; the `GOOS=myos` assembly TLS placeholder slot is rewritten by the loader per host (Linux `%fs:-8`, Darwin `%gs:0x30`, Windows `runtime.tls_g` + GS indirection); `progasm` demonstrates Go<->asm and asm reading Go data (`result=42096`); cross-OS assembly is amd64-only; the gate allows `.s` and rejects OS tags/suffixes/syscall-like assembly; all three CI workflows run the assembly test (including rebuild from source). 1.26 difference: the 1.26 assembler encodes `MOVQ $0, r` as 7 bytes, so the fork's TLS placeholder uses `MOVL $0` to keep the 14/15-byte slot (`cmd/internal/obj/x86/obj6.go`).
- **Corpus and images**: 66 crossos modules (`research/proto/prog8`, `prog30`…`prog98`; ordinary Go programs, `module myos/<pkg>`, root `package main`) and 4 OS-targeted images (`mod14-win`, `mod14-linux-target`, `mod82-win-target`, `mod82-linux-target`), all rebuilt by `research/verify/rebuild-crossos-images.py` with `GOOS=myos go build` (plus `-myoshost` for OS targets); the hash list `crossos-image-hashes.txt` (66 crossos images) is reproducible on all three hosts (`check-image-hashes.sh`); `asm`, `dep1`/`dep1v2`/`app1`, `plat1-win`/`appwin` and `wecronx` demo images are built the same way. `mod79a`/`mod79b` (module `myos/mod79`) and `mod85a`/`mod85b` (module `myos/mod85`; types/interfaces live in subpackage `myos/mod85/mod85` for cross-generation canonical type/itab identity) are pairs; I/O and fault-isolation modules are `mod95`–`mod98`. Per-module verification points: [MyOS模块语料清单.md](<MyOS模块语料清单.md>); rules: [MyOS crossos 实现方案.md](<MyOS crossos 实现方案.md>).
- **The `go1.26.0` maintenance line (functional parity with `main`)**: the fork overlay (127 files) is ported to Go 1.26.0 with 1.26 adaptations — `runtime/myos_register.go` (1.26 moduledata has `typelinks []int32` + `itablinks` + a `typeOff`-keyed `typemap`; `moduleTypelinks`/`addModuleItabs` added); `cmd/myoscore/layout.go`/`moduledata.go` in the 1.26 layout; the `MOVL $0` TLS placeholder in `cmd/internal/obj/x86/obj6.go`; `internal/buildcfg` bakes `defaultGOEXPERIMENT=jsonv2` (toolchain version string `go1.26.0-X:jsonv2`; `make.bash`/`make.bat` run with `GOEXPERIMENT=jsonv2`); `cmd/go` 1.26 adaptations (`-l` injected in `setToolFlags` etc.); constants added to `internal/runtime/syscall/windows/defs_windows.go`. Contract: 345 packages / 162 generic bodies / 33,836 import signatures; the 66+4 images and hashes are rebuilt with the 1.26 toolchain; WeCronGo 14/14; the three workflows use `go1.26.0.src.tar.gz` and `GOEXPERIMENT=jsonv2`; `apply-fork.sh`'s CR normalisation embeds no raw CR byte (the pattern is built with `printf '\r'`), so a text-mode copy cannot turn `tr -d` into a newline deleter.
- **Host/loader core (kept)**: full Go type-signature ABI verification and fail-closed loading; module link mode (no OS stdlib linked for pclntab/rodata); restricted physical unload (unmap only after proving no goroutine PCs, no GC-visible pointer-slot references and no pending I/O; heap scan covers real pointer slots of pointer objects and skips noscan heap objects; `hold`/`unloadTestSlice` use pointer slots); unrelated modules never block each other, only hot-update siblings of one module family share canonical types and unload newest-to-oldest; `unload` needs no prior switch/retire and every generation can be unloaded (`list` keeps an `unmapped` record; unloading everything returns to the welcome card); cross-generation type/itab identity; the module-management console (line mode + full-screen multiplexer with management I/O and per-module virtual terminals separated: clickable tabs, drag-select/copy, completion, wheel); the **macOS (darwin/amd64) host** (G8, verified on a real macOS runner); G7 throughput ratios (`native ns/op ÷ module ns/op`, 7-trial median; targets 0.97 compute / 0.90 I/O); ordinary-file pending I/O cancellation (deterministic Linux io_uring self-test; Windows local NTFS reads cannot be cancelled via `CancelIoEx` — documented platform boundary).
- **Known boundaries**: Windows local NTFS ordinary-file pending reads cannot be cancelled; macOS has no io_uring; the macOS host is darwin/amd64 and rejects OS-targeted `windows/amd64`/`linux/amd64` images by design (`target mismatch`); 1.26 and 1.27 hosts/images are ABI-incompatible (`go1.26.0-X:jsonv2/amd64` vs `go1.27.5/amd64`), so images and hosts must come from the same version branch; when module code hands an `*os.File` it opened to `os/exec` child stdio or calls raw `syscall.Write` on `Fd()`, the child/raw syscall sees an overlapped handle (host paths and Go's own tests are unaffected).
- Historical fixes and details (the #81238 backport, `MyOSAsyncFiles`, the two causes of false unload refusals, the `readWriteLock` deadlock, the `mmapNear` window, CI retry policy, ...) remain in the verification report and implementation log; Go's own tests are described in the previous section.

### Documents

- [MyOS模块管理Demo使用指南.md](<MyOS模块管理Demo使用指南.md>) — full build-to-CLI demo guide
- [MyOS模块语料清单.md](<MyOS模块语料清单.md>) — image list, hashes and per-module verification points
- [MyOS原始要求.md](<MyOS原始要求.md>) — sole acceptance baseline
- [MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>) — technical specification
- [MyOS原生模块原型验证报告.md](<MyOS原生模块原型验证报告.md>) — verification report
- [MyOS宿主加载与运行时复用专项技术方案.md](<MyOS宿主加载与运行时复用专项技术方案.md>) — host loading / runtime reuse design
- [MyOS宿主加载实现日志与跨OS移植指南.md](<MyOS宿主加载实现日志与跨OS移植指南.md>) — implementation log and cross-OS porting guide

---

## 模块语料 / Module Corpus

- 中文：66 个 crossos 镜像与 4 个 OS 目标镜像的清单、哈希校验（`research/verify/crossos-image-hashes.txt`）、运行脚本与逐项验证点见 [MyOS模块语料清单.md](<MyOS模块语料清单.md>)；镜像由普通 `GOOS=myos go build` 从 `research/proto/prog*` 重建。
- English: see [MyOS模块语料清单.md](<MyOS模块语料清单.md>) for the 66 crossos + 4 OS-targeted image list, hash list (`research/verify/crossos-image-hashes.txt`), run scripts and per-module verification points; images are rebuilt from `research/proto/prog*` with a plain `GOOS=myos go build`.
