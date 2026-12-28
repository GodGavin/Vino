# MyOS Portable（独立 `GOOS=myos` 目标）实现方案

**状态：进行中（2026-12-28 启动；M1 已落地，M2–M6 未完成——Portable 仍未实现）** — 本文是纠正“Portable 用 `GOOS=linux` 别名”违规后的实施计划与验收标准。
相关：规格 [MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>) §0/§1.2/§7.2、[MyOS原始要求.md](<MyOS原始要求.md>) §3.1/§4.1、[MyOS终版方案v11.0.md](<MyOS终版方案v11.0.md>) §2、“实现状态与纠正”与报告 1.181。

## 0. 目标合同（不可再打折扣）

| 项 | 要求 |
|---|---|
| 构建目标 | 独立 `GOOS=myos GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0` + `-myos-abi=canonical`；**禁止**用 `GOOS=linux` 别名产出 Portable 镜像 |
| 源码范围 | Portable 只能含 OS 无关纯 Go 源码；构建期门禁拒绝 OS 专用源码（返回非 0，提示改 OS-targeted） |
| 标准库 | Portable 标准库/ABI 合同：业务可见的包路径、导出符号、常量、类型身份、字段偏移、指针位图、调用约定跨 OS 一致；OS 能力经宿主导出表/能力接口，由各 OS 宿主用本机标准库/平台后端实现 |
| 模块链接 | 模块 text/data/relocs 来自 `GOOS=myos` 编译的模块对象；pclntab/rodata/ftab 等元数据由模块链接模式从模块对象生成，**不**把 OS 标准库链接进镜像、不依赖 OS 可执行文件（不再用 linux metadata exe 替身） |
| 镜像/加载 | 镜像记录 `target=portable` 与 `abi=canonical`；loader 校验 ABI/target；同一份 `.myx`（同 SHA256）在 Linux/Windows/macOS amd64 宿主加载运行 |
| OS 专用 | OS-targeted 继续用 `GOOS=<os>` + `-myos-abi=native` + `-myostarget=<os>/amd64`；只在对应宿主加载；含 `syscall`/`x/sys`/构建标签/`runtime.GOOS`/OS 布局的源码走 OS-targeted |

在 M3/M4 完成前，Portable 一律标注“未实现”，不再以 Linux 别名产物宣称 Portable。

## 1. 现状（2026-12-28 核查）

- fork 工具链无 `myos` GOOS：`internal/syslist`/`internal/goos`/`internal/platform`/`cmd/dist` 未登记；`GOOS=myos go list std` 全部 `not in std`。
- linker 只有 `-myosout/-myosmoduleobjs/-myosentry/-myostarget`，无 `-myos-abi`；`-myostarget` 仅写镜像 + 加载允许校验（`imageparse.go:161`）。
- 仓库 60+ “Portable” 镜像全部由 `GOOS=linux` 对象 + linux metadata exe 构建（= v11.0 禁止的 Linux 别名）；Portable 与 OS-targeted 共用同一套 hostExports/manifest ABI 校验与 `Relocate`。
- 已加源码门禁 `research/verify/check-portable-source.py`（接入 `rebuild-portable-images.py`、`build-demo-modules.sh`）：99 个 prog 中 95 个 OS 无关；OS 专用源码仅 prog23/prog29/prog82（既有 OS-targeted）与 progwecron（真实应用 → OS-targeted）。
- 已重新界定跨 OS 结果：仅证明“OS 无关源码 + 通用 loader/宿主符号绑定”，不等于 Portable 合同。

## 2. 关键技术路线

### 2.1 工具链识别独立 `GOOS=myos`

- `internal/syslist`：`KnownOS += "myos"`（**不**进 `UnixOS`）；`go/build` 文件名后缀/构建标签因此把 `myos` 当独立 GOOS（`myos` tag 生效，`unix`/`linux`/`windows` 不生效）。
- `internal/goos/zgoos_myos.go`：`const GOOS = "myos"` + `Is*`（`IsMyos=1`，其余 0；`nonunix.go` 生效）。
- `internal/platform`：`List`/`distInfo` 加 `myos/amd64`（`FirstClass: true`，CgoSupported false），`BuildModeSupported(default/archive)` 通过；`cmd/dist/build.go` 的 `cgoEnabled`/`firstClass`/`okgoos` 同步（`zosarch.go` 由 `go test internal/platform -fix` 再生成或等价更新）。
- `apply-fork.sh`：把上述改动（新增 `zgoos_myos.go` 与对 `syslist.go`/`zosarch.go`/`build.go` 的补丁）纳入 fork 应用步骤，保证 CI 从上游源码重建出的工具链带 `myos` 目标。
- 验收：`GOOS=myos go env GOOS`=`myos`、`go tool dist list` 含 `myos/amd64`、OS 无关模块包可在 `GOOS=myos` 下编译出对象。

### 2.2 Portable 标准库合同 = API-only 规范桩 + 宿主绑定

`GOOS=myos` 不编译 OS 标准库实现；模块只对着“Portable 标准库合同”的**声明**做类型检查/代码生成，所有对标准库/runtime 的调用都成为镜像 import，由宿主 `hostExports` 绑定到各 OS 本机实现。

- **函数/方法**：bodyless 声明（`func F(...) ...`，包内放一个空 `.s` 让编译器接受无体函数）→ 调用方对象里是 `R_CALL` 对 `pkg.F` 的引用，镜像构建器自然把它记成 import。已做机制原型验证（见 §4）。
- **类型**：
  - Portable 值类型：与 linux/windows/darwin 三端真实布局一致（字段名/类型/偏移/指针位图相同）的导出类型，按参考 export data 完整生成（含未导出字段，保证尺寸/GC 位图一致；`time.Time`、`net.IP`、`http.Client` 等）。
  - 宿主不透明类型：布局跨 OS 不一致或依赖 OS 私有类型者，生成不透明占位（仅允许 `*T`/接口使用）；门禁在 M6 前先以“跨 OS 形状比较”标记，M6 加类型检查拒绝按值使用。
  - 未导出但出现在导出字段/签名中的类型递归生成；`unsafe`、`runtime` 内建按编译器内建处理。
- **常量**：只生成 linux/windows/darwin 三端取值一致的导出常量；不一致者（如 `os.PathSeparator`）属 OS 专用，不进 Portable 合同（门禁已拒其源码用法）。生成期做三端常量比对并产出差异清单。
- **变量**：`var X T`（类型按上面规则），模块侧只引用符号地址 → 绑定宿主导出。
- **泛型**：保留类型参数（`func Map[T any](...)` 等按签名生成）。
- **生成器**：读参考工具链的 export data（`go/importer` + `gcexportdata`；linux/windows/darwin 三份），生成 `myosstd/<pkg>/*.go` 桩树 + 每包 `stub.s` + 合同清单（`portable-stdlib.json`：包/符号/常量值一致性/类型布局一致性/不透明类型表）。首期覆盖 60 个 Portable 镜像实际用到的包与 API（清单由 `go list -deps` 汇总），随后扩到完整标准库（规格“完整标准库覆盖仍是目标”）。
- **构建**：`GOOS=myos` 构建从 portable 桩树解析标准库（独立 GOROOT/overlay），不触碰宿主真实标准库源码。

### 2.3 模块链接模式（不再用 OS metadata exe）

现状 `-myosout` 的 pclntab/rodata/gofunc 取自“链接真实 OS 标准库的 metadata exe”。Portable 需要去掉这一步：

- 方案：fork 链接器新增模块链接模式（`-myosmodulelink`/在 `-myosout` 时启用）：只装载 `-myosmoduleobjs` 的模块对象，标准库/runtime 外引全部保留为 import（不链接实现、不做死代码删除）；由链接器现有 pclntab/functab/rodata 生成机制从模块对象生成 `text/data/rodata/pclntab/ftab/findfunc`；输出 reloc 时把外部符号记成 import（名称、ABI、签名来自 `SymGoType`/SDK 合同）而不是要求已解析地址。
- 过渡（仅内部验证用、不发布）：先用“同一份 OS 无关源码在 linux 下编译仅取 pclntab/rodata”对照，验证 `GOOS=myos` 对象与链接器产物的一致性；M3 完成前不得以过渡产物作为 Portable 交付。
- 验收：Portable 镜像内不含任何 OS 标准库机器码/rodata；导入表只含 Portable 合同符号；`readelf`/PE 等 OS 格式与镜像无关。

### 2.4 镜像、ABI 与 loader 合同

- 镜像新增/落实字段：`abi`（`canonical`/`native`）、`target`（`portable` 或 `<os>/<arch>`）、SDK/合同摘要（Portable 标准库合同版本）；linker 标志 `-myos-abi=canonical|native`（默认按 target 推断：portable→canonical，其余→native）。
- loader：`canonical` 需宿主 manifest 声明支持（宿主由同一 fork + Portable 合同构建）；`native` 走现有 OS-targeted 路径；不匹配 fail-closed。
- OS-targeted 保持现状（`GOOS=linux|windows|darwin`、native ABI），WeCronGo 等真实应用不受影响。

## 3. 里程碑与验收

| 里程碑 | 内容 | 验收 |
|---|---|---|
| **M1**（已完成，2026-12-28） | 工具链识别 `GOOS=myos`（syslist/goos/platform/cmd/dist/objabi Hmyos；apply-fork 应用）；门禁接入构建入口；可行性探针 | ✅ `GOOS=myos go env`=`myos amd64`；`go tool dist list` 含 `myos/amd64`；`GOOS=myos go build` 编译 `probe/foo`（bodyless 桩+asm）与 `probe/app`（3926B/3092B）；`go test internal/platform go/build cmd/dist` 通过 |
| **M2** | Portable 标准库桩生成器 + 合同清单（三端 export data 比对：符号/常量/布局/不透明表）；首期覆盖 60 Portable 镜像所需包 | 生成桩树；`GOOS=myos` 下模块包（含标准库调用）编译通过；调用为标准库 import；门禁拒绝 OS 专用源码 |
| **M3** | 模块链接模式（pclntab/rodata/ftab 由模块对象生成，无 OS stdlib 链接）；`-myos-abi=canonical`；镜像/loader 校验 | Portable 镜像不含 OS stdlib 代码；loader 校验 provenance/ABI；现有单测/探针通过 |
| **M4** | 用 `GOOS=myos` 重建全部 60+ Portable 镜像；更新 `portable-image-hashes.txt`；构建脚本去掉 portable 的 linux 别名；文档/指南同步 | 全部镜像由 `GOOS=myos` 构建且 hash 清单更新；`check-portable-source.py` 全过 |
| **M5** | 三端重验：Windows 本地 + Linux native CI + macOS CI 加载同一份 myos 构建镜像；CI 增加 myos 目标/合同校验；回归 OS-targeted/WeCronGo/控制台 E2E/单测 | 三端 CI 全绿；同一 SHA256 在 3 宿主 `meta-image-*-ok`；Portable 合同宣称恢复且与实现一致 |
| **M6**（后续） | 完整标准库 Portable 覆盖；不透明类型按值使用门禁；`myos build`/`verify` 统一 CLI；1.26 分支同步评估 | 按规格 §3.4/§7.2 重新核对门禁 |

## 4. 已做机制探针（2026-12-28）

- `probe/foo`：bodyless `func Bar(x int) int` + `var V int` + 空 `*.s`（`TEXT ·unused`）→ 编译成功（归档 3.9KB）。
- `probe/app` 调用 `foo.Bar(41)+foo.V`（`-gcflags=all=-l`）→ 对象重定位：`off=20 type=7 target="probe/foo.Bar"`；`probe/foo.V` 作为外部符号引用出现。即 **API-only 桩包在调用方对象里天然产生“对标准库符号的 import 重定位”**，镜像构建器现有“外部符号→import”路径可直接复用（无需为每个标准库函数手写 thunk）。
- `GOOS=myos` 识别探针（先在工具链副本，再落库并重建仓库 fork 的 `go`/`compile`/`asm`）：`internal/syslist`（KnownOS+myos，不进 UnixOS）、`internal/goos/zgoos_myos.go`（`GOOS="myos"`）、`internal/platform/zosarch.go`（`myos/amd64`，`go test internal/platform -fix` 生成）、`cmd/dist/build.go`（okgoos/cgoEnabled/firstClass）、`cmd/internal/objabi/head.go`（独立 `Hmyos`，不映射 Linux）；`apply-fork.sh` 增加这 5 个文件。实测 `GOOS=myos go env`=`myos amd64`、`go tool dist list` 含 `myos/amd64`、`GOOS=myos go build` 编出 `probe/foo`/`probe/app` 对象，`go test internal/platform go/build cmd/dist` 通过。
- **下一步（M2）**：从 linux/windows/darwin 三端 export data 生成 Portable 标准库 API 桩树与合同清单（符号/常量/类型布局/不透明类型），先覆盖 60 镜像所需包；之后 M3 模块链接模式。

## 5. 风险与边界

- **Portable 标准库覆盖**：完整 stdlib 的类型/方法/泛型/常量/布局合同是大工程；先覆盖 60 镜像所需 API 并明确“合同子集”，完整覆盖作为 M6 门禁，不得再以“可移植标准库已覆盖”表述。
- **类型布局跨 OS 判定**：需三端 export data 对比；不透明类型按值使用须门禁拦截（先人工复核，后自动）。
- **模块链接模式**：cmd/link 改动面大（pclntab/rodata/reloc 外部化、无死代码删除、无 runtime 链接）；需与 1.27 链接器内部结构对齐并回归现有 OS-targeted 路径。
- **CI 时间/资源**：三端重建工具链 + 镜像；先小步提交，每里程碑独立可回退；保持 OS-targeted 与现有功能绿。
- **1.26 分支**：其加载器/核心文件独立（`bench.go` 等）；Portable 合同实现先在 main 落地，再评估同步；同步前沿用“未实现”标注。

## 6. 纪律

1. 不再用 `GOOS=linux` 构建 Portable，不以别名产物宣称 Portable；M3/M4 前 Portable 标注“未实现”。
2. 每轮交付必须有可复核证据（命令/日志/CI/hash）；没有证据不写“已完成”。
3. 先做门禁与真实实现，再更新文档；文档与实现不一致时以“未实现”记录门禁，不允许再出现自相矛盾。
