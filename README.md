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
| `go1.26.0` | Go 1.26.0 | 1.26.0 维护分支：1.26 工具链/宿主/镜像/CI（含 macOS G8 宿主）；分支 CI 全绿 commit `54f21f09`（Linux [51929537322](https://github.com/GodGavin/Vino/actions/runs/51929537322)、Windows [51929537304](https://github.com/GodGavin/Vino/actions/runs/51929537304)、macOS [51929537294](https://github.com/GodGavin/Vino/actions/runs/51929537294)） |
| `main` | Go 1.27.5（G9） | 跟踪最新已验证 Go 版本；当前三端 CI 全绿（见下方“当前状态与限制”） |

约定：升级 Go 前先从 `main` 切出当前版本分支（例如未来的 `go1.27.5`），再在 `main` 上升级；每个版本分支只构建/验证自己的 Go 版本（fork 源码、宿主、镜像与 CI 下载的 Go 源码版本一一对应），1.26 与 1.27 的镜像/宿主 ABI 互不通用（`go1.26.0/amd64` vs `go1.27.5/amd64`）。旧版本分支保留其 README 与验证记录，不回填新版本内容。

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
- 最近一次三端全绿（含 Go 自带测试）：`main` commit `4c8ae945a45deefe9c7e050a426a44c2ddb277de`：Linux [52143197676](https://github.com/GodGavin/Vino/actions/runs/52143197676)、Windows [52143197671](https://github.com/GodGavin/Vino/actions/runs/52143197671)、macOS [52143197739](https://github.com/GodGavin/Vino/actions/runs/52143197739)；`go1.26.0` commit `e79013699d63ab599e275f2c4a2845c976174a13`：Linux [52143124304](https://github.com/GodGavin/Vino/actions/runs/52143124304)、Windows [52143124275](https://github.com/GodGavin/Vino/actions/runs/52143124275)、macOS [52143124323](https://github.com/GodGavin/Vino/actions/runs/52143124323)。全绿（含 Go 自带测试；`.myx` 自测含 `module-ctl-demo` 5 次重复 + 定向卸载 ×5、`module-output-and-faults`、`default-mode-console`、`host-stays-alive` 等；`cmd/myoscore` 16 项测试随 Go 自测在 Linux/Windows/macOS 运行；此前 `a5298c83`（与本次提交代码完全相同、仅文档不同的前置提交）的 main-darwin 首跑曾失败于上游计时敏感测试 `cmd/internal/testdir Test/maplinear.go`（iterdelete: too slow，与本项目改动无关），同一代码在 `4c8ae945` 三端一轮通过）。

### 当前状态与限制

- 60+ crossos `.myx` 镜像在 Linux/Windows 上同 SHA256 加载；清单与逐项验证点见 [MyOS模块语料清单.md](<MyOS模块语料清单.md>)。
- **【更正 2026-12-28】crossos 规范目标尚未实现**：规格/v11.0 要求的独立 `GOOS=myos` 目标与 `-myos-abi=canonical|native` **未实现**；上条“60+ crossos镜像”实际是 `GOOS=linux` 对象 + `-myostarget=portable` 的过渡实现（v11.0 明确禁止的 Linux 别名），`-myostarget` 仅用于加载允许校验，crossos 与 OS-targeted 共用同一套 loader/ABI 校验。跨 OS 加载验证证明的是“OS 无关源码 + 通用 loader/宿主导出绑定”，不等于 crossos 合同已实现。已新增构建期门禁 `research/verify/check-crossos-source.py`（审计 99 个 prog：95 个 OS 无关；OS 专用源码仅 prog23/29/82 与 progwecron，均为 OS-targeted）；真实 `GOOS=myos` 目标列入规格 §7.2 门禁，实现后需重建全部 crossos 镜像并三端重验。详见规格 §0/§7.2 与验证报告 1.181。（2026-12-28 需求更新：原 Portable 更名 **crossos**；`GOOS=myos` 未指定 host 默认 `host=crossos`；`GOOS=myos` 可 `host=windows|linux|darwin`，原生 `GOOS=windows/linux/darwin` 对应 `host=windows/linux/darwin`；新增模块依赖机制（crossos→crossos、crossos→`host=windows` 平台代码，WeCronGo 案例）与充分测试纪律（单测+集成+三端 E2E+真实应用，不接受未测半成品），设计/里程碑/测试矩阵见 [MyOS crossos 实现方案.md](<MyOS crossos 实现方案.md>)。） **【2026-12-29 更新】** 独立 `GOOS=myos` 目标、`-myos-abi=canonical|native`、镜像 `target/host/abi/goos` 字段与 loader fail-closed 校验、模块链接模式（不经 OS 标准库链接生成 pclntab/rodata）已实现；66 个 crossos 镜像与 4 个 native 目标镜像已由 `research/verify/rebuild-crossos-images.py` 用 `GOOS=myos` 对象 + 标准库合同桩（`research/verify/crossos-stdlib/`）重建，hash 清单为 `crossos-image-hashes.txt`，旧 `GOOS=linux` 别名镜像已替换。仍未完成：M5 三端 CI 重验、M6 模块依赖机制、M7 WeCronGo（crossos 主模块 + host=windows 平台模块）案例、M8 完整测试矩阵与 CI 收口、M9 完整标准库覆盖；crossos 最终交付以这些门禁完成为准。 **【M7】** WeCronGo 已作为“crossos 入口模块 `myos/wecronx` 依赖 `host=windows` 平台模块 `myos/wecron`（真实应用，SQLite 等 OS 依赖在平台模块中）”实测通过：HTTP 入口/静态/CSS/401 API/`/wxhook`/SQLite 落盘、`deps` 解析、unload 平台被拒、缺依赖报错（13/13）；非 Windows 宿主由 CI 断言 `requires host=windows` 拒绝；平台模块约 70MB 依赖外部源码，不入库。 实施计划与验收见 [MyOS crossos GOOS=myos 实现方案.md](<MyOS crossos GOOS=myos 实现方案.md>)。
- 已实现：完整 Go 类型签名 ABI 校验、链接器直出 `.myx`（`-myosout`）、普通文件 pending 取消（Linux io_uring 确定性自测；Windows 本地 NTFS 读不可由 `CancelIoEx` 取消，已记录平台边界）、跨代类型/itab 身份、模块管理控制台（行模式 + 全屏多路复用终端，管理 I/O 与各模块 I/O 分离）、**macOS（darwin/amd64）宿主**（G8，真实 macOS CI 验证）、G7 吞吐比（`native ns/op ÷ module ns/op`，7 轮中位数；目标计算 0.97 / I/O 0.90）。
- **G9 Go 版本升级已完成**：fork 升级到 **Go 1.27.5**（`research/toolchain/go`，`VERSION=go1.27.5`；三端 CI 下载 `go1.27.5.src.tar.gz` 并以新工具链构建宿主/镜像）。1.27 适配：`moduledata` 连续类型布局（`types/typedesclen/etypes`、`itaboffset/itabsize`）——镜像数据段按“8 字节 types 头 → typelinks（按类型字符串排序）→ itabs → 其余数据”布局并写入 record 11；loader 的 `ModuleData`/`BuildModuleData` 对齐 1.27；`moduleTypelinks`/`addModuleItabs` 替代 `typelinks`/`itablinks`，`typemap` 以 `*_type` 为键；`os/file_windows.go` 移植 `shouldUseOverlapped`；`fd_windows.go`/`fd_mutex.go` 用 1.27 原版（1.27 已含 `readWriteLock` 修复）；`deadcode.go` 1.27 版仅加 `-myoskeepall`；`encoding/json`（默认 jsonv2）加 v2 缓存清理钩子并在卸载时清理 `encoding/json/v2`、`encoding/json`、`reflect` 缓存；runtime 卸载时清理 `moduleToTypelinks[md]` 与 typehash 临时切片，避免残留模块类型指针；`apply-fork.sh` 精简为 1.27.5 fork。**宿主构建统一加 `-trimpath`**（或独立 `GOCACHE`）：Go 发布版按版本号做缓存键，上游 go1.27.5 bootstrap 会先把无 MyOS `Gotype` 签名的 `runtime`/`internal/runtime/maps` 等归档写入共享 `GOCACHE`，不带 `-trimpath` 的宿主构建会命中它们并丢失 manifest 签名（`host has no ABI signature for ...`）；详见指南 3.2 与实现日志 2.116。G8 新 OS 宿主由 macOS（darwin/amd64）验证：`research/verify/bin/myosmetadarwin` + manifest，`darwin-native` CI（`macos-15-intel`）真实 macOS 上跑通 60 crossos镜像（`meta-image-darwin-ok`）、dynamic-load、unload-refuse、typed-unload ×5、target mismatch、负向 manifest/ABI、hot-update + route table、cross-gen-type-itab、`module-ctl-demo`（5 次）、`module-output-and-faults`、`default-mode-console`。
- 物理卸载是**受限能力**：运行时证明无 goroutine PC、无 GC 可见指针槽引用（全局/堆/loader 持有引用）后才解除映射；堆中**指针对象**按 GC 指针位图精确扫描（只扫真实指针槽），**noscan 堆对象**（字符串/`[]byte` 等纯数据）不参与引用扫描（GC 本就不把其字当引用；若对其保守扫描，macOS 低地址映射会与文本字节模式偶然重合造成误报，见报告 1.174）；`hold`/`unloadTestSlice` 把引用放在指针槽中（`[]unsafe.Pointer`）。隐藏的原始 `uintptr` 存储在 noscan 内存时不在可证明范围内（见 `MyOS原始要求.md` §7）。**独立模块互不阻塞**：canonical 类型/itab 统一只发生在模块私有类型（`myos/...`）、宿主类型，以及**同一模块家族**（热更新，如 mod79a/mod79b、mod85a/mod85b）的匿名/标准库生成类型之间——无关模块不互相引用，可各自卸载；同一家族因共享 canonical 类型，物理卸载按从新到旧进行。**卸载不需要先 switch/retire，也没有“必须保留默认 generation”**：`unload <id>` 会自动先 retire（Ready/Draining/当前默认路由都可以），退役当前默认路由只是清空默认路由（`run`/`start` 不带 id 提示 `no current generation`）；**所有 generation 都能逐个卸载**，卸载后其面板/标签立即消失（`list` 保留 `unmapped` 记录），全卸完后控制台回到欢迎卡（0 modules），再 `load` 即得到新的 generation。仅由运行中的模块（先 `eof`/`Ctrl+D`/`wait`）、调用者引用（`release`）、命名路由（`route set`）、`hold` 或同族更新的代阻止卸载；`retire` 仍可单独使用。
- 已修复的健壮性问题：`unload gen 2` 误拒——两层原因均已修复：① 复用堆槽 padding 旧地址 → 指针对象只扫真实指针槽；② macOS 低地址映射与 noscan 数据缓冲（字符串/`[]byte`）字节字重合 → 堆扫描跳过 noscan 堆对象（`MYOS_UNLOAD_DEBUG` 诊断定位，见报告 1.174）；`module-ctl-demo` 本地 5/5、CI 每次 5 次重复通过；`typed-unload mod84` 死锁（`internal/poll.(*FD).readWriteLock` 在等待写锁期间 fd 被关闭时泄漏读锁/引用，导致 `Close` 永久等待 `csema`；已修复并循环 150 次通过）；`MyOSModuleInUse` 访问已回收 `moduledata` 崩溃（pin + 扫描期间保留 loader 引用 + 拒绝后恢复）。
- 已知平台边界：Windows 本地 NTFS 普通文件 pending 读不可由 `CancelIoEx` 取消（确定性取消自测在 Linux io_uring 上运行）；macOS 无 io_uring（`MyOSUringStats` 返回 false，文件 I/O 走 darwin 原生系统调用）；macOS 宿主为 darwin/amd64，OS-targeted 的 `windows/amd64`、`linux/amd64` 镜像在 macOS 上按设计被拒绝（`target mismatch`）；G9 已完成（fork 与三端 CI 均为 Go 1.27.5）。
- 三端 CI 现在包含 Go 自带测试（`go tool dist test`），两分支均执行，详见“Go 自带测试（上游测试套件）”；最近一次三端全绿（含 Go 自带测试）见该节。
- 此前（仅 `.myx` 语料测试、未含 Go 自带测试）最近一次三端全绿 CI（commit `ecab8aae`，G9 Go 1.27.5 升级 + 缓存陷阱修复；宿主 `-trimpath` 构建）：Linux [51915841230](https://github.com/GodGavin/Vino/actions/runs/51915841230)、Windows [51915841100](https://github.com/GodGavin/Vino/actions/runs/51915841100)、macOS [51915841101](https://github.com/GodGavin/Vino/actions/runs/51915841101)；此前 G8/macOS 全绿为 commit `d7f6a50b`/`e9651755`（Linux [51836112010](https://github.com/GodGavin/Vino/actions/runs/51836112010)、Windows [51836112000](https://github.com/GodGavin/Vino/actions/runs/51836112000)、macOS [51836111986](https://github.com/GodGavin/Vino/actions/runs/51836111986)）。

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
| `go1.26.0` | Go 1.26.0 | 1.26.0 maintenance line: 1.26 toolchain/hosts/images/CI (including the macOS G8 host); branch CI green at commit `54f21f09` (Linux [51929537322](https://github.com/GodGavin/Vino/actions/runs/51929537322), Windows [51929537304](https://github.com/GodGavin/Vino/actions/runs/51929537304), macOS [51929537294](https://github.com/GodGavin/Vino/actions/runs/51929537294)) |
| `main` | Go 1.27.5 (G9) | Tracks the latest verified Go version; all three CI workflows green (see "Current Status and Limits" below) |

Convention: before upgrading Go, cut a branch for the current version from `main` (for example `go1.27.5` in the future), then upgrade on `main`. Each version branch builds and verifies only its own Go version (fork source, hosts, images and the Go source downloaded by CI match that version); 1.26 and 1.27 hosts/images are not ABI-compatible (`go1.26.0/amd64` vs `go1.27.5/amd64`). Old version branches keep their own README and verification records and are not retrofitted with newer-version content.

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
- Latest all-green CI (including Go self-tests): `main` commit `93caba345f36e2165cae43d2b92ad0c4184fb122`: Linux [52081124768](https://github.com/GodGavin/Vino/actions/runs/52081124768), Windows [52081124703](https://github.com/GodGavin/Vino/actions/runs/52081124703), macOS [52081124827](https://github.com/GodGavin/Vino/actions/runs/52081124827); `go1.26.0` commit `a4b9e469b92d11e09e73102a6655242af894cab2`: Linux [52081144187](https://github.com/GodGavin/Vino/actions/runs/52081144187), Windows [52081144178](https://github.com/GodGavin/Vino/actions/runs/52081144178), macOS [52081144172](https://github.com/GodGavin/Vino/actions/runs/52081144172).

### Current Status and Limits

- 60+ crossos `.myx` images load with identical SHA256 on Linux/Windows; see [MyOS模块语料清单.md](<MyOS模块语料清单.md>) for the list, hashes and per-module verification points.
- **[Correction 2026-12-28] The crossos spec target is not implemented**: the independent `GOOS=myos` target and `-myos-abi=canonical|native` do **not** exist; the "60+ crossos images" above are actually built as `GOOS=linux` objects + `-myostarget=portable` — the Linux alias that v11.0 explicitly forbids. `-myostarget` is only an allow-load tag; crossos and OS-targeted share the same loader/ABI validation. The cross-OS results prove "OS-neutral source + common loader/host-export binding", not the crossos contract. A build-time gate now exists (`research/verify/check-crossos-source.py`; audit of 99 prog dirs: 95 OS-neutral, OS-specific source only in prog23/29/82 and progwecron, all OS-targeted). A real `GOOS=myos` target is listed as a gate in spec §7.2; once implemented, all crossos images must be rebuilt with it and re-verified on the three hosts. See spec §0/§7.2 and report 1.181. (2026-12-28 requirement update: crossos is renamed **crossos**; `GOOS=myos` defaults to `host=crossos`, and may target `host=windows|linux|darwin`; native `GOOS=windows/linux/darwin` map to `host=windows/linux/darwin`; module dependencies (crossos→crossos, crossos→`host=windows` platform code; WeCronGo case) and a thorough-testing discipline (unit + integration + three-host E2E + real app; no untested half-products) are specified in [MyOS crossos 实现方案.md](<MyOS crossos 实现方案.md>).) **[2026-12-29 update]** The independent `GOOS=myos` target, `-myos-abi=canonical|native`, the image target/host/abi/goos records with loader fail-closed validation, and linker module-link mode (no OS stdlib linked for pclntab/rodata) are implemented; 66 crossos images plus 4 native OS-targeted images were rebuilt by `research/verify/rebuild-crossos-images.py` from `GOOS=myos` objects + the API-only stdlib contract stubs (`research/verify/crossos-stdlib/`), with hash list `crossos-image-hashes.txt`; old GOOS=linux alias images are replaced. Still open: M5 three-host CI re-verification, M6 module dependency mechanism, M7 WeCronGo (crossos main module + host=windows platform module), M8 full test matrix/CI closeout, M9 full stdlib coverage; final crossos delivery is gated on those. **[M7]** WeCronGo was verified as a crossos entry module (`myos/wecronx`) depending on a host=windows platform module (`myos/wecron`, the real app with SQLite etc.): HTTP entry/CSS/401 APIs/`/wxhook`/SQLite file, `deps` resolution, unload of the platform module refused, missing-dependency error (13/13); non-Windows hosts reject it with `requires host=windows` in CI; the ~70MB platform image is built from external sources and not committed. See [MyOS crossos GOOS=myos 实现方案.md](<MyOS crossos GOOS=myos 实现方案.md>) for the plan and acceptance gates.
- Implemented: full Go type-signature ABI verification, linker-direct `.myx` output (`-myosout`), ordinary-file pending I/O cancellation (deterministic Linux io_uring self-test; Windows local NTFS reads are not cancellable via `CancelIoEx` — documented platform boundary), cross-generation type/itab identity, the module-management console (line mode + full-screen multiplexer with per-module virtual terminals), the **macOS (darwin/amd64) host** (G8, verified on a real macOS runner), G7 throughput ratios (`native ns/op ÷ module ns/op`, 7-trial median; targets 0.97 compute / 0.90 I/O).
- **G9 Go-version upgrade complete**: the fork and all three CI workflows are on **Go 1.27.5** (`research/toolchain/go`, `VERSION=go1.27.5`; CI downloads `go1.27.5.src.tar.gz` and builds the hosts/images with it). 1.27 adaptations: the contiguous `moduledata` types layout (`types/typedesclen/etypes`, `itaboffset/itabsize`) — image data is laid out as 8-byte types header, sorted typelinks, itabs, then remaining data, with record 11 carrying `typedesclen/itaboffset/itabsize`; loader `ModuleData`/`BuildModuleData` match 1.27; `moduleTypelinks`/`addModuleItabs` replace `typelinks`/`itablinks` and `typemap` is keyed by `*_type`; `shouldUseOverlapped` is ported into 1.27 `os/file_windows.go`; `fd_windows.go`/`fd_mutex.go` are 1.27 originals (1.27 already has the `readWriteLock` fix); `deadcode.go` is 1.27 plus only the `-myoskeepall` block; `encoding/json` has a json/v2 cache purge hook and unload purges `encoding/json/v2`, `encoding/json` and `reflect` caches; runtime unload drops `moduleToTypelinks[md]` and clears the typehash scratch slices so stale module type pointers do not remain on the host heap; `apply-fork.sh` is the 1.27.5 fork. **Host builds use `-trimpath`** (or a separate `GOCACHE`): Go release builds key the build cache by version string, so the upstream go1.27.5 bootstrap first writes `runtime`/`internal/runtime/maps` archives without MyOS `Gotype` signatures into the shared `GOCACHE`; a host build without `-trimpath` reuses them and loses manifest signatures (`host has no ABI signature for ...`). See guide section 3.2 and implementation log 2.116. G8 is demonstrated by the macOS (darwin/amd64) host: `research/verify/bin/myosmetadarwin` + manifest; the `darwin-native` CI (`macos-15-intel`) runs on real macOS and passes 60 crossos images (`meta-image-darwin-ok`), dynamic-load, unload-refuse, typed-unload x5, target mismatch, negative manifest/ABI tests, hot-update + route table, cross-gen-type-itab, `module-ctl-demo` (5x), `module-output-and-faults` and `default-mode-console`.
- Restricted physical unload: the runtime unmaps only after proving there are no goroutine PCs, no GC-visible pointer-slot references (globals/heap/loader holds) and no pending I/O; pointer-containing heap objects are scanned via their GC pointer bitmap (real pointer slots only), while **noscan heap objects** (pure data: string bytes / `[]byte` buffers) are skipped (the GC never treats their words as references, and conservatively scanning them gave false positives on macOS where low-address module mappings coincide with text bytes, see report 1.174); `hold`/`unloadTestSlice` keep references in pointer-typed slots (`[]unsafe.Pointer`). A raw `uintptr` hidden in noscan memory is outside the provable set (see `MyOS原始要求.md` §7). **Independent modules do not block each other**: canonical type/itab unification applies to module-private types (`myos/...`), host types, and anonymous/stdlib-generated types only within the **same module family** (hot-update siblings such as mod79a/mod79b or mod85a/mod85b) — unrelated modules hold no references into each other, so each can be unloaded on its own; within one family canonical types are shared, so physical unload proceeds newest-to-oldest. **Unloading needs no prior switch/retire and there is no mandatory default generation**: `unload <id>` retires the generation first when needed (Ready, Draining and the current default route all qualify); retiring the current default route simply clears it (`run`/`start` without an id then say "no current generation"); **every generation can be unloaded** — its pane/tab disappears immediately, `list` keeps an `unmapped` record, and after unloading everything the console shows the welcome card (0 modules) again, and a new `load` creates a fresh generation. Only a running module (`eof`/Ctrl+D/`wait` first), caller references (`release`), named routes (`route set`), `hold`, or a newer generation of the same family block an unload; `retire` remains available as a separate step.
- Fixed robustness issues: the occasional false refusal of `unload gen 2` — both causes fixed: (1) stale heap padding in reused slots -> pointer objects scan only real pointer slots; (2) on macOS a low-address module mapping coincided with bytes in a noscan data buffer (string/`[]byte`) -> heap scan now skips noscan heap objects (`MYOS_UNLOAD_DEBUG` diagnostics, report 1.174); `module-ctl-demo` passed 5/5 locally and CI repeats the demo 5 times; the `typed-unload mod84` deadlock (`internal/poll.(*FD).readWriteLock` leaked the read lock/ref when the fd was closed while waiting for the write lock, so `Close` waited forever on `csema`; fixed and passed 150/150 runs); the `MyOSModuleInUse` crash on a collected `moduledata` (pin + loader reference kept during the scan + restore after refusal).
- Known platform boundaries: Windows local NTFS ordinary-file pending reads cannot be cancelled via `CancelIoEx` (the deterministic cancel self-test runs on Linux io_uring); macOS has no io_uring (`MyOSUringStats` returns false; file I/O uses native darwin syscalls); the macOS host is darwin/amd64 and rejects OS-targeted `windows/amd64` / `linux/amd64` images by design (`target mismatch`); G9 is complete (fork and all three CI workflows use Go 1.27.5).
- All three CI workflows now also run Go's own tests (`go tool dist test`) on both branches; see "Go self-tests (upstream test suite)". Latest all-green CI including Go self-tests is listed there.
- Earlier all-green CI before Go self-tests (commit `ecab8aae`, G9 Go 1.27.5 upgrade + cache-collision fix; hosts built with `-trimpath`): Linux [51915841230](https://github.com/GodGavin/Vino/actions/runs/51915841230), Windows [51915841100](https://github.com/GodGavin/Vino/actions/runs/51915841100), macOS [51915841101](https://github.com/GodGavin/Vino/actions/runs/51915841101); the earlier G8/macOS green runs were commit `d7f6a50b`/`e9651755` (Linux [51836112010](https://github.com/GodGavin/Vino/actions/runs/51836112010), Windows [51836112000](https://github.com/GodGavin/Vino/actions/runs/51836112000), macOS [51836111986](https://github.com/GodGavin/Vino/actions/runs/51836111986)).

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

- 中文：60+ crossos镜像的清单、哈希校验、运行脚本与逐项验证点见 [MyOS模块语料清单.md](<MyOS模块语料清单.md>)。
- English: see [MyOS模块语料清单.md](<MyOS模块语料清单.md>) for the image list, hash list, run scripts and per-module verification points.
