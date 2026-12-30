# MyOS crossos（独立 `GOOS=myos` 目标）实现方案

**状态：两条线均已实现（2026-12-30）：main（Go 1.27.5）与 go1.26.0 维护线都完整实现 crossos——完整标准库合同+泛型（main 354 包/162 泛型体；1.26 345 包/162 泛型体）、正常 `go build` 构建形态（`GOOS=myos` / `-myoshost=<os>`）、语料普通 Go 程序化+镜像/hash、依赖机制（含 WeCronGo 真实案例）、汇编、门禁、三端 CI（main 三端全绿 2336143b/604eacc7；1.26 本机全量通过、待三端 CI）。详见报告 1.192–1.199**

相关：[MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>) §0/§1.2/§7.2、[MyOS原始要求.md](<MyOS原始要求.md>) §3.1/§4.1、[MyOS终版方案v11.0.md](<MyOS终版方案v11.0.md>) §2、报告 1.181/1.182、日志 2.130/2.131。

## 0.0 2026-12-29 用户更正（最新目标形态，覆盖下文旧约定）

- **构建 = 正常 Go 构建**：模块就是普通 Go 程序（`package main` + `func main()`，用户写原生 Go 代码的方式不变；不要求库包/入口符号/驱动 main）。
  - `GOOS=myos GOARCH=amd64 go build -o name.myx ./...` → crossos 模块（host=crossos，默认；OS 无关、canonical ABI、跨 OS 合同、全部宿主可加载）。
  - `GOOS=myos GOARCH=amd64 go build -myoshost=windows -o name.myx ./...` → **Windows 专用模块**（按 Windows 标准库/构建标签/syscall 编译，host=windows、abi=native，仅 Windows 可加载）；不是 crossos 模块。`-myoshost=linux|darwin` 同理。
  - `GOOS=windows/linux/darwin go build` = 原生 Go 行为（exe），不因模块改变。
  - 除 `-o` 与可选 `-myoshost` 外无任何 `-ldflags`/`-myos*` 参数；`-gcflags=all=-l`、`-buildid`、`-myosentry/-myosmoduleobjs/-myosimportsigs/-myosmodname/-myosdeps/-myosmodulelink/-myosabi/-myostarget` 全部由工具链内部自动决定。
- **元数据**：模块名=Go module path；依赖=当前 Go module 之外的 import（自动推导，记录进 .myx）；版本/构建信息（Go build info）嵌入 .myx；默认不需要任何配置文件（最多允许一个可选配置文件）。
- **依赖机制**保留：解析/加载顺序/跨模块导出/卸载与热更新引用计数/host 不匹配/缺失依赖报错/`deps` 命令；sha 钉扎取消；WeCronGo 平台模块用 `GOOS=myos -myoshost=windows` 构建。
- **完整标准库合同**：全部标准库包全部导出项 + 泛型函数/方法（与原生 Go 一样、无例外；泛型真实实现入桩、模块本地实例化）；OS 专属/三端不一致项按不透明或排除并逐条记录原因；`syscall` 等 OS 专属 API 只属于 `-myoshost=<os>` 模块（用真实 OS 标准库）。
- **go1.26.0 同样完整实现**（1.26.0 源码 fork 工具链、合同、loader/链接器/汇编 TLS/依赖/门禁、镜像、三端 CI）。
- **交付 = 完整测试**：单测+集成+三端 E2E+真实应用 WeCronGo+全部镜像，三端 CI 全绿，无未测项。
- 旧 §0.1 表（“GOOS=myos + 指定 host → crossos 合同、canonical”）作废，以本节为准。

## 0. 术语与合同（2026-12-28 需求更新）

> 用户决定：原 `portable` 改名为 **`crossos`**（“portable 太 low”）。`crossos` 模块 = OS 无关源码、用独立 `GOOS=myos GOARCH=amd64` 目标 + `-myos-abi=canonical` 编译、可加载到全部宿主；本文以下用 crossos 替代旧称。

### 0.1 host 属性（新增）

| 构建方式 | 源码/标准库 | `host` | `abi` | 可加载宿主 |
|---|---|---|---|---|
| `GOOS=myos`（**host 未指定时默认**） | crossos 标准库合同（API 桩+宿主导出绑定） | `crossos` | `canonical` | 全部受支持宿主（linux/windows/darwin amd64） |
| `GOOS=myos` + 指定 host | 同上 | `windows` / `linux` / `darwin`（`-myoshost=` 或等价 target） | `canonical` | 仅该 OS 宿主 |
| 原生 `GOOS=windows`（build tag windows） | 该 OS 标准库 | `windows` | `native` | 仅 Windows 宿主 |
| 原生 `GOOS=linux`（build tag linux） | 该 OS 标准库 | `linux` | `native` | 仅 Linux 宿主 |
| 原生 `GOOS=darwin` | 该 OS 标准库 | `darwin` | `native` | 仅 macOS 宿主 |

- **默认**：`GOOS=myos` 且未指定 host ⇒ `host=crossos`；原生 `GOOS=<os>` ⇒ `host=<os>`。不再有 `portable` 这个 target 值（旧值仅作迁移期内部兼容，新镜像一律写 crossos/host/abi）。
- **镜像字段**：`target`（`crossos` 或 `<os>/<arch>`）、`host`（`crossos` 或 `<os>`，可由 target 推出但显式记录）、`abi`（`canonical`/`native`）、`goos`（编译期 GOOS：`myos` 或原生 OS）。
- **loader 校验（fail-closed）**：`host=crossos` 任意受支持宿主可加载；`host=<os>` 仅 `runtime.GOOS==<os>` 可加载，否则报 `host mismatch: image host=windows, this host=linux/amd64`；`abi=canonical` 要求宿主 manifest 声明支持 canonical 合同；`abi=native` 必须 host 精确匹配。
- **镜像构建入口**：`-myostarget=crossos|windows/amd64|linux/amd64|darwin/amd64`、`-myosabi=canonical|native`（缺省由 GOOS/target 推断并写入镜像；loader 按字段校验，不猜）。

### 0.2 模块依赖机制（新增，整体设计）

目标：crossos 模块可依赖其它模块，既支持 **crossos→crossos**，也支持 **crossos→平台专用代码（如 host=windows）**；WeCronGo 是后者实测案例。

- **声明**：镜像记录 `deps` 列表；每个依赖项 `{ module: <模块名/族名>, host: crossos|windows|linux|darwin, abi, contract/sig digest, optional image sha256?, exports? }`。构建时用 `-myosdep=name:host[:sha256]`（可重复）或 deps 清单文件写入；模块名默认取模块族名（如 `myos/wecron`）。
- **解析规则**：
  1. 同名依赖按当前宿主选择：优先 `host==当前宿主` 的项；否则 `host=crossos`；都没有 ⇒ 加载失败并明确列出可用 host（fail-closed）。
  2. 依赖必须已加载且 `host/abi` 兼容、导出表/签名摘要匹配；缺失/不匹配 ⇒ `load` 报错并指出缺哪个依赖、需要什么 host。
  3. 加载顺序：`load` 支持自动加载依赖（按 dep 名在搜索路径/`-depdir`/`MYOS_DEP_PATH` 中找镜像，或显式 `load` 后自动关联）；已加载的同名依赖被复用（版本/代匹配规则见下）。
- **跨模块符号解析**：模块 A 的 import 先查宿主导出（hostExports），未命中再查 A 声明的依赖模块的**导出表**（模块默认导出：其入口包及被依赖包路径的导出符号；可用 manifest 显式列出）；按名称+ABI+Go 签名匹配，命中则绑定；仍未命中 ⇒ 加载失败（`unresolved import: pkg=sym (not host, not in deps)`）。类型：receiver/参数类型按 canonical 类型身份解析；依赖模块的类型族 `myos/<name>`，依赖方的同族引用解析到被依赖模块的 canonical 类型。
- **生命周期**：
  - 依赖引用计数：A 已加载 ⇒ 其依赖的 generation 不能被 `unload`/`retire`（报 `dep in use by gen N (modA)`）；`release`/`route release`/`hold` 语义不变。
  - 热更新：替换依赖 generation 时，依赖方要么仍绑定旧代（拒绝卸载旧代），要么按新代重新解析（依赖方热更新/`deps reload` 命令）；同一 family 新代自动退役旧代时若被依赖方引用，需明确提示/拒绝，不得悄悄破坏 A。
  - 全卸载：先卸依赖方再卸被依赖方；`unload all` 按依赖拓扑逆序或按安全顺序执行。
- **控制台/文档**：`deps <gen>`（显示依赖与状态）、`load` 的依赖提示、`list` 显示 host/dep、错误消息中文双语提示（与现有 help 风格一致）、help 主题 `deps`、指南章节。
- **"WeCronGo 案例"**：把 WeCronGo 拆为：`wecron`（crossos 模块：业务/HTTP/SQLite 等crossos部分 + 声明依赖平台模块）+ `wecron-plat`（`host=windows` 模块：Windows 专用依赖/平台接口，如 go-isatty、x/sys/windows、Windows 文件/控制台/进程等；用原生 GOOS=windows 或 GOOS=myos host=windows 编译，经依赖导出表提供能力）。crossos 侧只依赖平台模块导出的接口/函数。Windows 宿主：两者加载成功、完整 WeCronGo 功能实测；Linux 宿主：crossos 模块加载时给出“依赖 wecron-plat 需要 host=windows，当前宿主 linux/amd64”明确失败（若做 linux 平台模块，则可加载对应变体）。
- 依赖机制是新增能力，M6/M7 实现；在此之前 crossos 模块只允许依赖宿主（现状），不得宣称已支持依赖。

## 1. 已完成的止损与进度

> **最终状态（2026-12-30）**：本方案的全部里程碑（M1–M10）与用户 2026-12-29 更正后的要求均已实现并验证，`main`（Go 1.27.5）与 `go1.26.0`（Go 1.26.0）两条分支功能对等、三端 CI 全绿：main `8d3deb52`（Linux [52713642060](https://github.com/GodGavin/Vino/actions/runs/52713642060)、Windows [52713642340](https://github.com/GodGavin/Vino/actions/runs/52713642340)、macOS [52713642164](https://github.com/GodGavin/Vino/actions/runs/52713642164)）；`go1.26.0` `3cf25dab`（Linux [52713680731](https://github.com/GodGavin/Vino/actions/runs/52713680731)、Windows [52713680608](https://github.com/GodGavin/Vino/actions/runs/52713680608)、macOS [52713680656](https://github.com/GodGavin/Vino/actions/runs/52713680656)）。构建形态 = 普通 Go 程序 + `GOOS=myos go build`（默认 crossos；`-myoshost=<os>` 出 OS 专用模块）；完整标准库合同 + 泛型（main 354 包 / 126 345 包，各 162 个泛型体，8 条内部加密泛型带原因排除）；依赖机制（自动依赖、无 sha 钉扎）；汇编（含 WeCronGo 第三方汇编）；66+4 镜像由 `rebuild-crossos-images.py` 重建并可复现；WeCronGo 14/14；Go 自带测试三端通过。详见报告 1.192–1.200 与日志 2.140–2.147。


- **2026-12-28 纠正**（已推送 `20246a74`/`b3abe36e`）：撤回“crossos 已实现”表述；规格 §0/§7.2、README/指南、报告 1.181/日志 2.130/规格 191 记录缺口（`GOOS=myos` 与 `-myos-abi` 不存在；现有镜像全部 `GOOS=linux` 别名）。新增源码门禁 `research/verify/check-crossos-source.py`（将随 crossos 更名）并接入 `rebuild-crossos-images.py`、`build-demo-modules.sh`：99 个 prog 中 95 个 OS 无关，OS 专用源码仅 prog23/29/82（既有 OS-targeted）与 progwecron（真实应用）。
- **M1 完成**（`3b702118`）：fork 工具链识别独立 `GOOS=myos`：`internal/syslist`（KnownOS+myos，不进 UnixOS）、`internal/goos/zgoos_myos.go`（`GOOS="myos"`）、`internal/platform/zosarch.go`（`myos/amd64`，由 `go test internal/platform -fix` 生成）、`cmd/dist/build.go`（okgoos/cgoEnabled/firstClass）、`cmd/internal/objabi/head.go` 独立 `Hmyos`（不映射 Linux）、`apply-fork.sh` 应用这些文件。本地重建 go/compile/asm 后 `GOOS=myos go env`=`myos amd64`、`go tool dist list` 含 `myos/amd64`、`GOOS=myos go build` 可编对象；`go test internal/platform go/build cmd/dist` 通过。期间修正 Windows CI `internal/platform TestGenerated`（apply-fork 拷贝时去 CR，防 Windows checkout 的 CRLF 导致 `zosarch.go` 字节比较失败）。
- **M2 进行中**：
  - 机制探针：bodyless 声明 + 空 `.s` 桩可编译；调用方对象出现 `R_CALL`(type=7) 到 `probe/foo.Bar`、`probe/foo.V` 外部引用 ⇒ 标准库桩只需 API 声明，调用天然成为镜像 import（复用 hostExports）。
  - 生成器 `research/verify/stdgen/`：从 linux/windows/darwin 三份 export data 生成 crossos 标准库合同桩（函数/方法无体；类型：三端定义一致且可表达→完整定义，否则不透明占位；常量：三端取值一致才收；变量：类型一致才收；接口：逐方法输出；未导出字段/类型递归声明；跨 OS 差异/不可表达/泛型函数与泛型方法→排除并记入 `omit_reason`；`syscall`、`cgo`、`vendor` 等不在合同域，引用它们的 API 自动排除/不透明）。
  - 合同清单 `research/verify/crossos-stdlib-contract.json`（将更名 `crossos-stdlib-contract.json`）：每包 present/emitted/opaque/omitted/vars/consts/funcs + 原因。
  - 已实测：`GOOS=myos` + 桩 GOROOT 编译 `myos/mod98`（bufio/fmt/os/strings）成功（对象 6618B，含 `fmt.Println`、`bufio.Scanner`、`os.File`、`io.Reader`、`strings.TrimSpace` 等导入引用）；全部桩包与 66 个 crossos 模块目录的编译检查进行中（脚本 `.gotmp/m2_compile_all.py`，结果将记入报告）。
- **【历史记录，现已全部完成】未完成**：M2 收口（全桩包与语料 100% 编译、合同清单/测试）；M3 模块链接模式 + 镜像字段（target=crossos/host/abi/goos）+ loader 校验；M4 全量重建（target=crossos）与 hash；M5 三端重验；M6 依赖机制；M7 WeCronGo 案例；M8 测试/CI/文档术语全面更名与收口；M9 完整标准库覆盖/不透明按值门禁/CLI。

## 2. 关键技术路线

### 2.1 工具链：`GOOS=myos`（已完成 M1）

- `myos` 是独立 GOOS：`myos` 构建标签生效；`unix`/`linux`/`windows` 等标签不生效；`Hmyos` HeadType 不映射 Linux。
- 不存在“`GOOS=myos` ⇒ 用 Linux 标准库/对象”的路径；crossos 模块编译必须对 crossos 标准库合同桩。

### 2.2 crossos 标准库合同（M2）

- API-only 桩：`func`/方法无体（依赖空 `.s` 让编译器接受）；调用在模块对象中是对 `pkg.Sym` 的外部引用，镜像记为 import，加载时绑定宿主导出（宿主 manifest 仍导出本机 stdlib/runtime 符号 + ABI 签名校验）。
- 类型：
  - 三端定义一致且可表达 → 输出完整定义（含未导出字段，保证尺寸/对齐/指针位图；如 `time.Time`、`bytes.Buffer`、`sync.Mutex`、`reflect.Value` 等）；
  - 三端不一致或含不可表达成员（如 `syscall` 类型）→ 不透明占位（仅允许 `*T`/接口使用；M9 加按值使用门禁）；
  - 接口：方法集必须完整一致（含未导出方法），否则排除；`syscall` 等包不在合同域。
- 常量：仅收三端值/类型一致者（`os.PathSeparator`/`os.DevNull`/`runtime.GOOS`/`os.O_*` 等 OS 相关常量被排除 → 模块源码使用会编译失败，提示属于 OS-targeted/native 范围）；变量同理（类型一致）。
- 泛型：泛型类型允许（定义输出）；泛型函数/泛型方法首期排除（无体泛型函数不被编译器接受；后续按需引入实例化/桩策略）。
- 合同域：三端都存在的标准库包（排除 `syscall`、`cgo`、`plugin`、`vendor/...`、`unsafe` 用真实小包）；首期覆盖 60+ crossos 语料实际所需 25 个直接导入包 + 其传递依赖（131 个包，交集后约 100+）。
- 生成器确定性输出 + `crossos-stdlib-contract.json`（逐包 emitted/opaque/omitted/原因）作为可审计合同；CI 将校验生成器可重现与门禁。

### 2.3 模块链接模式（M3）

- 现状 `-myosout` 的 pclntab/rodata/gofunc 取自链接真实 OS 标准库的 metadata exe；crossos 要彻底去掉该依赖：
  - 新增模块链接模式（`-myosmodulelink` 或 `-myosout` 自动）：只装载模块对象，标准库/runtime 外引保留为 import（不链接实现、不做死代码删除），由链接器现有 pclntab/functab/rodata 生成机制从模块对象直接生成 `text/data/rodata/pclntab/ftab/findfunc`；reloc 输出把外部符号记为 import（名称/ABI/签名来自合同）。
  - 验证镜像内不含 OS 标准库机器码/rodata；与 OS-targeted 路径隔离，不回归。
  - 过渡验证允许用同一份 OS 无关源码的 linux 元数据对照，但 M3 完成前不得作为 crossos 交付。

### 2.4 镜像、ABI、host 与 loader（M3）

- 镜像：`target`（`crossos` 或 `<os>/<arch>`）、`host`（`crossos`/`<os>`）、`abi`（`canonical`/`native`）、`goos`（`myos`/原生）、deps（M6 后）、合同摘要。
- 链接器：`-myosabi=canonical|native`（缺省推断：`GOOS=myos`→canonical；原生→native；`-myoshost`/`-myostarget` 决定 host）；`-myosout` 写入字段。
- loader：按 §0.1 做 host/abi 校验；错误消息明确（镜像 host 与当前宿主）；`list`/诊断显示 host/abi。
- OS-targeted/native 保持现状兼容（`target=<os>/<arch>` + `abi=native`），WeCronGo 现有实测不受影响。

### 2.5 构建期门禁（已有，接入 crossos）

- 源码层：OS 文件名后缀/构建标签、`syscall`/`x/sys`/cgo、`runtime.GOOS/GOARCH`、`os.PathSeparator`/`filepath.Separator`/`os.DevNull`、`syscall.*`；`unsafe` 警告（M9 增强为按值不透明类型检查）。
- 接入：crossos 构建入口（`go build`/脚本/`myos build` 包装）必须过门禁；门禁失败提示改 native/OS-targeted 或 `host=<os>`。
- 门禁与合同互补：门禁挡源码层 OS 专用；桩合同挡“用了不在合同里的标准库项”（编译期 undefined/omitted）。

## 3. 里程碑与验收

| 里程碑 | 内容 | 验收 |
|---|---|---|
| **M1** ✅ | 独立 `GOOS=myos` 目标（syslist/goos/platform/cmd/dist/objabi Hmyos/apply-fork）+ 门禁 | `GOOS=myos` env/dist list/build 探针通过；`go test internal/platform go/build cmd/dist` 通过（见 §1） |
| **M2** ✅（2026-12-29；2026-12-29 扩展为完整合同） | 标准库合同生成器 + 桩树 + 合同 JSON + 全语料编译通过 | ✅ **完整合同（2026-12-29 扩展）**：354 包（三端 std 交集 380 − syscall/unsafe/plugin/runtime/cgo/vendor；7 个无 export 包空桩）+ 162 个泛型真实实现（仅 8 条内部加密泛型按原因排除）；354/354 桩包 `go build`（GOOS=myos）通过；103/106 语料模块目录在 `GOOS=myos`+桩下编译通过（3 个 OS-targeted/大小写）；`crossos-stdlib-contract.json` 逐包 emitted/opaque/omitted/原因可审计；生成器可重现（`stdgen`+`gen-crossos-stdlib.sh`） |
| **M3** ✅（2026-12-29，本地收口） | 模块链接模式（无 OS stdlib 链接）+ 镜像字段（target/host/abi/goos）+ loader 校验 + 签名表 + 门禁接入 | ✅ `-myosmodulelink`（66/66 镜像由 GOOS=myos 对象构建）；`crossos-import-sigs.txt`；记录 12/13/14；`ValidateHost` + 17 用例 + 三端 loader 调用；mod98 加载/启动/`input` 回显；host/abi 负向报错；旧镜像兼容；`rebuild-crossos-images.py` 已接入门禁 |
| **M4** ✅（2026-12-29，本地；CI 待 M5 复核） | 全部 crossos 镜像用 `GOOS=myos` 重建；hash/脚本/CI 更名；桩树提交 | ✅ 桩树 `research/verify/crossos-stdlib/`（121 包）+ `prepare-crossos-toolchain.sh`；`rebuild-crossos-images.py` 重建 66 crossos + 4 native（`done 70/70`）；`crossos-image-hashes.txt` 66 条 + `check-image-hashes.sh` 全 OK；删除 portable 别名脚本/清单；`build-demo-modules.sh`/`build-wecron-module.sh`/CI 文案更名；文档术语 crossos；本地 Windows harness 67/67 适用 + ctl 演示/故障隔离通过 |
| **M5** ✅（2026-12-29，三端 CI 全绿） | 三端重验：Windows 本地 + Linux native CI + macOS CI 同一 SHA 加载/运行全部 crossos 镜像；回归其它测试；CI 全绿 | ✅ `e767c7d8` linux/windows/darwin 全 success：`.myx` 原生测试、`Test module dependency mechanism`（linux 9/9、windows 9/9、darwin 8/8）、`Test assembly support`（Linux/Darwin/Windows 真机，`CROSSOS_REBUILD_ASM=1` 从源码重建）、Go 自测全部通过；`9d3d2ac6`（`.gitattributes` LF）三端绿；Linux/Darwin 映射窗口修复经 CI 验证（`a0303fea` 暴露→`9221259` 修复→`e767c7d8` 绿） |
| **M6** ✅（2026-12-29，含 M8 增强） | 模块依赖机制（§0.2：deps 声明/host 选择/跨模块导出解析/依赖引用计数/卸载/热更新/控制台/help/文档） | ✅ 记录 15/16 + `-myosmodname/-myosdeps`；`ResolveDeps` fail-closed；`DepExports` 绑定；`deps [id]` + 中英 help；`unload`/`retire` 依赖保护；crossos→crossos 与 crossos→host=windows 实测；**M8**：跨模块数据/类型/接口/断言（`app1`）、sha256 钉扎、依赖热更新（dep1 v1/v2 + app1 两代）；`crossos-deps-test.py` 9/9、`run-crossos-deps-test.sh` 9/9；`go test cmd/myoscore` 绿；CI 三端 `Test module dependency mechanism` |
| **M7** 🔄（核心实测完成；更细拆分待 M8） | WeCronGo 案例：crossos 主模块 + `host=windows` 平台模块；Windows 实测全功能；非 Windows 拒绝 | ✅ 平台模块 `myos/wecron`（真实 WeCronGo，原生 windows，70MB 不入库，需外部源码）+ crossos 入口 `myos/wecronx`（5.7KB 入库，`-myosdeps=myos/wecron|windows`，合同桩编译）；`wecron-crossos-test.py` 13/13（加载/deps/横幅/`/` 200 6306B/CSS 200 2929B/401/`/wxhook` 200/SQLite 4096B/unload 平台被拒/缺依赖报错）；`run-crossos-deps-test.sh` 非 Windows 分支加 `requires host=windows` 断言（CI 验证）。**边界**：crossos 侧仅启动/交接+合同桩，真实业务在平台模块；更细业务拆分、跨模块类型/接口身份、依赖热更新重绑、自动加载、sha 钉扎列 M8/M9 |
| **M8** ✅（2026-12-29，三端 CI 全绿） | 充分测试与全面更名收口：完整测试矩阵（见 §4）；CI 加 crossos/依赖/汇编/负向测试；术语更名 | ✅ 依赖增强测试（9/9 py + CI bash 9/9 linux/windows、8/8 darwin）；跨模块类型/接口/断言；sha 钉扎；热更新；汇编测试三端；不透明按值门禁 15/15；`go test cmd/myoscore` 含 `TestPatchTLS`；本地 Windows harness 67/67 适用；术语清理；CI 三端全绿 `e767c7d8`。**未含（列 M9 剩余）**：依赖自动加载、126 同步 |
| **M9** ✅（核心完成；其余列后续增强） | 完整标准库覆盖；不透明类型按值使用门禁（类型检查/AST）；泛型函数/方法按需合同；`myos build`/`verify` CLI；1.26 分支同步评估 | ✅ 合同 opaque 归类修正（net.Dialer/ListenConfig、os.ProcAttr/ProcessState、godebug.Setting 计入 opaque；opaque 包 4 个）；`research/verify/crossosopaque`（go/parser+go/ast）按值门禁 + `check-crossos-opaque.sh`（106/106 干净，接入 `rebuild-crossos-images.py`）+ `run-crossos-opaque-test.sh` 15/15 + CI 三端 `Test crossos opaque-type gate`（15/15）；术语清理（脚本/桩首行/规格/指南）；126 维护线标注未同步（`9063eda5`）。**2026-12-29 更正后**：全 stdlib 合同 354 包 + 泛型 162 体**已完成**（报告 1.192）；剩余：构建形态简化（正常 go build + `-myoshost`）、语料改普通 Go 程序、126 同步 |
| **M10** ✅（2026-12-29，三端 CI 全绿） | 汇编支持：镜像含汇编对象、ABI 感知解析、crossos TLS 槽按宿主改写、门禁 `.s` 规则、Go↔asm 测试、CI 三端 | ✅ `CanUse1InsnTLS(Hmyos)`/`asm6`/`progedit` TLS 槽；`myosImgExtractObjects` 多成员；`byNameABI`/`myosImgRefABI`；`patchTLS`（Linux/Darwin/Windows/native）；`progasm` + `build-crossos-asm-demo.sh` + `run-crossos-asm-test.sh` + `TestPatchTLS`；`e767c7d8` 三端 asm 实测 PASS（Linux `%fs:-8`/Darwin `%gs:0x30`/Windows `runtime.tls_g`）；WeCronGo 恢复真实第三方汇编（`x/sys/cpu` cpuid/xgetbv + `x/image/vector` SIMD；`wecron-crossos-test.py` 13/13）。边界：crossos 汇编限 amd64；非 amd64 汇编由 Go 构建约束忽略（未单独设门禁） |

## 4. 测试与验收纪律（用户要求：充分测试，不允许交付未测半成品）

**测试矩阵（每个里程碑都要跑，M5/M8 全量收口）：**

1. **单元测试**
   - 生成器/合同：三端导出数据一致性规则；常量/类型/接口/泛型排除原因；生成可重现（两次生成字节相同）；`go test` 覆盖生成器 helper（sigTail/ifaceBody/expressible/分类）。
   - 门禁：`check-crossos-source.py` 正/负样例（syscall/构建标签/GOOS 后缀/runtime.GOOS/PathSeparator/unsafe 警告；OS 无关源码通过）。
   - 镜像/loader：target/host/abi 解析与校验（crossos 任意宿主、host=windows 仅 windows、native 必须 host 精确、abi mismatch、未知 target）；既有 26+ 单测不回归。
   - 依赖机制：deps 声明解析、host 选择（host 特定优先、crossos 回退）、缺失/不匹配/循环、导出表符号解析、ABI/签名不匹配拒绝、依赖引用计数、卸载依赖被拒、热更新/退役、`unload all` 拓扑顺序、控制台命令、错误提示。
2. **集成/E2E**
   - 全部 crossos 镜像构建（`GOOS=myos`）→ 加载/运行/卸载；E2E 控制台脚本（含 host/abi/依赖提示的中文断言）。
   - 负向：host mismatch、缺依赖、dep host 不匹配、dep 被依赖时卸载拒绝、ABI/签名/合同摘要不匹配、未解析 import、门禁拒绝。
   - 既有 OS-targeted/WeCronGo/热更新/类型 itab/卸载回归。
3. **三端**
   - CI linux-native（ELF 宿主）、windows-native（PE 宿主）、darwin-native（Mach-O 宿主）用同一份 `GOOS=myos` 镜像集合（SHA 清单一致）加载运行；crossos 合同/门禁/依赖测试入 CI。
4. **真实应用**
   - WeCronGo：M7 后按 crossos 主模块 + host=windows 依赖方式在 Windows 实测（HTTP/静态/API/SQLite/微信 hook/重启/退出），Linux 验证明确拒绝与错误信息；若提供 linux 变体则 Linux 实测。
5. **完成定义（DoD）**：功能实现 + 上述测试全过 + 三端 CI 绿 + 文档/报告/日志/规格与实现一致（未实现项如实标未实现）+ 没有未经验证的宣称。**任何未过测试/未跑 CI 的改动不得称为完成；不得交付未经充分测试的半成品。**

## 5. 风险与边界

- 完整标准库合同（M9）：类型布局/不透明判定、泛型、接口未导出方法、常量取值；先保证语料 100% 覆盖，再扩展并公开剩余门禁。
- 模块链接模式（M3）：cmd/link 改动面大（pclntab/rodata/reloc 外部化、无死代码删除、无 runtime 链接）；需与 1.27 内部结构对齐并回归 native 路径。
- 依赖机制（M6）：跨模块导出表/类型身份/热更新/卸载语义复杂；需严格 fail-closed 与测试矩阵；先单依赖/同宿主验证再扩展。
- WeCronGo 拆分（M7）：需保持原应用行为；平台接口边界设计要覆盖 sqlite/控制台/文件/进程/静态资源等 Windows 特性。
- CI 时间/资源：三端重建工具链+镜像+测试；小步提交、每里程碑可回退；保持既有功能绿。
- 1.26 分支：先在 main（1.27.5）完成；126 的 crossos/依赖/更名随后同步评估，未同步前如实标注。

## 6. 纪律

1. 不谈“已完成”除非 §4 测试与 CI 证据齐全；`portable` 不再作为能力名（用 crossos/host/abi）。
2. 不再用 `GOOS=linux` 别名产出 crossos 镜像；M3/M4 前 crossos 标未实现。
3. 每轮交付给可复核证据（命令/日志/CI/hash/测试清单）；不允许把未测改动交付。
4. 文档与实现冲突时以“未实现”门禁记录，不允许再出现自相矛盾。
