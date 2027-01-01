<p align="center"><img src="assets/vino-icon.png" width="136" alt="Vino icon"></p>

# Vino · MyOS 原生模块

> **0.0.1 预览版已发布，欢迎体验找 bug！**
> 发布包与说明：[Releases · v0.0.1](https://github.com/GodGavin/Vino/releases/tag/v0.0.1) —— 两个分支（`main` / `go1.26.0`）× 三个 OS（Windows / Linux / macOS，amd64）的**模块编译器**与**宿主**，以及 **silo**、**wecron** 两个真实应用实例（仅目前已有并验证的版本）。发现问题请开 [Issue](https://github.com/GodGavin/Vino/issues)，帮助我们完善项目。

> **Vino = Vino is not an OS!**（名称灵感来自 [Wine](https://www.winehq.org/) 项目）——本项目是一个**实验性研究项目**，处于**非常早期**阶段，可能存在未知 bug，**不能用于生产环境**。项目名 **Vino**（**V**ino **i**s **n**ot an **O**S!），`myos` 是临时工程代号（仍保留在代码、`.myx` 镜像格式、`myosmeta` 等工具名中）。
>
> **Vino = Vino is not an OS!** (name inspired by the [Wine](https://www.winehq.org/) project) — this is an **experimental research project** at a **very early stage**; it may contain unknown bugs and is **not ready for production use**. The project is **Vino** (**V**ino **i**s **n**ot an **O**S!), `myos` is only the temporary engineering codename (kept in code, the `.myx` image format and tool names such as `myosmeta`).

**名称与状态**：项目名 **Vino**（**V**ino **i**s **n**ot an **O**S!，灵感来自 [Wine](https://www.winehq.org/) 项目），`myos` 为临时工程代号（仅保留在代码、`.myx` 格式与 `myosmeta` 等工具名中）；这是一个**实验性研究项目**，处于非常早期阶段，**不能用于生产环境**。

Vino 让**普通 Go 程序**以原生机器码模块（`.myx`）的形式加载进同一个 Go 宿主进程：**没有解释器、不改变源码写法、普通 `go build`**（`GOOS=myos` 生成模块镜像）。
- **crossos 模块**：用跨 OS 标准库合同（`GOOS=myos`）编译，一份镜像可在 Windows / Linux / macOS 宿主加载；
- **平台模块**：`-myoshost=windows|linux|darwin` 编译，承载调用真实 OS API 的代码；
- **宿主**：类型签名 ABI 校验、模块管理（全屏 256 色 TUI 控制台 / `ctl` 脚本）、热更新与多代、模块依赖、卸载与资源回收（回调/驱动/堆可达性）。


## 界面预览

<p align="center"><img src="assets/tui-welcome.png" alt="Vino host 全屏控制台：无模块开屏"></p>

**全屏控制台：无模块开屏** —— 顶栏 `Vino` 品牌徽标 + 当前键盘焦点药丸（`keyboard ▸ console`）+ 实时统计（模块数 / 运行 / 已退出 / 失败）；右侧是 `VINO` ASCII 横幅与 `Vino is not an OS!` 欢迎卡（中英双语）、快速上手提示。

<p align="center"><img src="assets/tui-silo.png" alt="Vino host 运行 silo（github.com/minio/minio）"></p>

**在 MyOS 宿主里运行 silo（`github.com/minio/minio`）** —— 左侧是宿主管理控制台（依次加载平台模块 `myos/siloplat` 与应用模块、`start` 启动），右上为已正常退出的平台模块（`gen 1 • myos/siloplat • exited 0`），右下是运行中的 silo 输出（`Silo Object Storage Server`、API `http://127.0.0.1:19000`、WebUI `http://127.0.0.1:19001`、`mc alias` 提示）；顶栏显示 2 个模块、1 个运行中。默认进入全屏控制台时无需任何参数，镜像顺序为「平台模块在前、应用模块在后」。

## 发布包（v0.0.1 预览版）

| 资产 | 说明 |
|---|---|
| `vino-compiler-<branch>-<os>-amd64.tar.gz` | 模块编译器（打好 Vino 补丁的 Go 工具链）：`branch` = `main`（Go 1.27.5）或 `go1.26.0`（Go 1.26.0，需 `GOEXPERIMENT=jsonv2`）；`os` = `windows` / `linux` / `darwin`。解压出的 `go/` 即完整 GOROOT，已含跨 OS 标准库合同（`go/myos/src`）与导入签名表（`go/myos/import-sigs.txt`） |
| `vino-host-<branch>-<os>-amd64.zip` | 宿主 `myosmeta.exe` / `myosmetalinux` / `myosmetadarwin` + 同名 `.myosmanifest`（**必须与可执行文件同目录**，加载器按它做类型签名 ABI 校验） |
| `vino-example-silo-main-windows-amd64.zip` | 实例 **silo**（`pgsty/silo`：crossos 应用模块 `github.com/minio/minio` + Windows 平台模块 `myos/siloplat`）+ 运行说明 + `silo.ctl` |
| `vino-example-wecron-main-windows-amd64.zip` | 实例 **wecron**（WeCronGo：crossos 应用 `myos/wecron` + Windows 平台模块 `myos/wecronplat` + launcher + 旧单镜像）+ 运行说明 + `wecron.ctl` |
| `SHA256SUMS.txt` | 全部附件的 SHA-256 |

## 快速开始

1. 下载 `vino-host-main-windows-amd64.zip` 解压出 `myosmeta.exe` 与 `myosmeta.exe.myosmanifest`（保持同一目录）。
2. 下载 `vino-example-silo-main-windows-amd64.zip` 解压到同一目录，按其 `README.md` 设置环境变量后运行：
   `myosmeta.exe modsiloplat-win-meta.myx modsilo-meta.myx` → S3 API `http://127.0.0.1:19000`、Web Console `http://127.0.0.1:19001`（`minioadmin` / `minioadmin`）。
3. 编译自己的模块：解压 `vino-compiler-main-windows-amd64.tar.gz`，设置 `GOROOT=$PWD/go`、`PATH=$GOROOT/bin:$PATH`、`GOOS=myos GOARCH=amd64 CGO_ENABLED=0`，然后在普通 Go 模块目录里 `go build -o x.myx .`（`go1.26.0` 分支再加 `GOEXPERIMENT=jsonv2`；平台模块加 `-myoshost=windows`）。
4. 运行：`myosmeta.exe x.myx`（默认全屏控制台）或 `myosmeta.exe ctl script.ctl`（脚本模式：`load` / `deps` / `start` / `list` / `update` / `unload` / `quit`）。

从构建工具链、构建宿主、构建镜像到全屏控制台与 CLI 命令的完整演示，见唯一保留的使用文档：**[docs/MyOS模块管理Demo使用指南.md](docs/MyOS模块管理Demo使用指南.md)**。

## 仓库结构

| 路径 | 内容 |
|---|---|
| `docs/MyOS模块管理Demo使用指南.md` | 使用文档（从编译到全屏控制台 / CLI 的完整 Demo 指南） |
| `research/toolchain/` | Go 工具链 fork 覆盖层：`apply-fork.sh`（把覆盖文件应用到上游 Go 源码）与 `go/src/...` 被覆盖/新增的源文件（模块编译器、镜像拼接、宿主 loader 等） |
| `research/verify/` | 跨 OS 标准库合同（`crossos-stdlib/`、`crossos-stdlib-contract.json`、`crossos-import-sigs.txt`）、合同/签名生成器（`gen-crossos-stdlib.py`、`gen-crossos-sigs.py`）、镜像与宿主构建/测试脚本（`build-silo-module.sh`、`silo-s3-test.py`、`run-windows-native.ps1`、`run-linux-native.sh`、`run-darwin-native.sh`、`rebuild-crossos-images.py` 等），以及 `bin/`（三宿主二进制与 manifest） |
| `research/proto/` | 语料模块（`prog8`…`prog98`，都是普通 Go 程序）、真实应用源码（`progsilo`、`progsiloplat`、`progwecron`、`progwecronplat`、`progwecronx`）与 `build/`（模块镜像 `.myx`） |
| `.github/workflows/` | 三端 CI（`windows-native.yml`、`linux-native.yml`、`darwin-native.yml`）：构建工具链与宿主、重建语料镜像并校验 hash、原生 `.myx` 端到端测试、依赖/汇编/不透明类型门禁、Go 自带测试 |

## 分支

| 分支 | Go 版本 | 说明 |
|---|---|---|
| `main` | Go 1.27.5 | 主线：模块编译器、宿主、跨 OS 合同、语料、silo / wecron 实例 |
| `go1.26.0` | Go 1.26.0（`GOEXPERIMENT=jsonv2`） | 维护线：与 main 功能对等（模块编译器、宿主、合同、语料、CI）。silo 的源码树与构建/测试脚本仅在 main（它依赖的通用修复与合同已同步到本分支） |

两个分支的三端 CI 各自执行完整验证（合同安装、66+4 语料镜像重建与 hash 复现、原生 `.myx` 端到端、依赖机制、汇编、不透明按值门禁、Go 自带测试）。

## 从源码构建（可选）

- **模块编译器**：取上游 Go 1.27.5（或 1.26.0）源码 → `research/toolchain/apply-fork.sh <go-src> <goos>` → `research/verify/prepare-crossos-toolchain.sh`（安装合同）→ `make.bat` / `make.bash`。三端 CI 里有完整步骤。
- **宿主**：`GOOS=<os> go build -trimpath -ldflags="-myoskeepall -myosmanifest=<exe>.myosmanifest" -o <exe> cmd/myosmeta`（Linux / macOS 用 `cmd/myosmetalinux`、`cmd/myosmetadarwin`）。
- **模块镜像**：语料 `python research/verify/rebuild-crossos-images.py`；silo `bash research/verify/build-silo-module.sh --test`；wecron `bash research/verify/build-wecron-crossos-demo.sh` + `python research/verify/wecron-crossos-test.py`。

## 文档

- 唯一使用文档：[docs/MyOS模块管理Demo使用指南.md](docs/MyOS模块管理Demo使用指南.md)
- 旧的设计稿、验收记录、原型验证报告、宿主移植日志等过程文档已从仓库移除；当前能力与成果以本仓库代码和 [Releases](https://github.com/GodGavin/Vino/releases) 为准。
- 0.0.1 预览版仍在完善中：欢迎体验、找 bug、提建议 → [Issues](https://github.com/GodGavin/Vino/issues)

## English (brief)

**Name and status**: the project is **Vino** (**V**ino **i**s **n**ot an **O**S!, name inspired by the [Wine](https://www.winehq.org/) project); `myos` is the temporary engineering codename, kept in code, the `.myx` image format and tool names (`myosmeta`, ...). This is an **experimental research project** at a **very early stage**; it may contain unknown bugs and is **not for production use**.

Vino runs **ordinary Go programs** as native machine-code modules (`.myx`) inside one Go host process — no interpreter, no source changes, plain `go build` with `GOOS=myos`. Cross-OS modules build against a portable standard-library contract; platform modules (`-myoshost=windows|linux|darwin`) call the real OS. The host provides type-signature ABI checking, a full-screen 256-color management console (and `ctl` scripts), hot updates, module dependencies and safe unload.

**v0.0.1 preview is out — try it and report bugs** in [Issues](https://github.com/GodGavin/Vino/issues). Release assets: `vino-compiler-<branch>-<os>-amd64.tar.gz` (module compiler for `main`=Go 1.27.5 and `go1.26.0`=Go 1.26.0+`GOEXPERIMENT=jsonv2`, on windows/linux/darwin; the extracted `go/` is a complete GOROOT with the cross-OS contract preinstalled), `vino-host-<branch>-<os>-amd64.zip` (host + same-name `.myosmanifest`), `vino-example-silo-main-windows-amd64.zip` and `vino-example-wecron-main-windows-amd64.zip` (the two real applications, currently Windows-only builds), and `SHA256SUMS.txt`.

Screenshots: the welcome screen and the host running silo are shown at the top of this README. The only kept guide is [docs/MyOS模块管理Demo使用指南.md](docs/MyOS模块管理Demo使用指南.md) (from building toolchain/host/images to the full-screen console and CLI). Older design, verification and porting-log documents were removed to avoid confusion; current capabilities are what this repository and the Releases show. Repository layout: `research/toolchain` (Go fork overlay), `research/verify` (stdlib contract, generators, build/test scripts, `bin/`), `research/proto` (corpus + silo/wecron sources + `build/` images), `.github/workflows` (three-OS CI).
