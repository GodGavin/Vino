# 【已由新模型取代】MyOS 统一原生模块技术规格书

> 用户已澄清：OS 专用代码表示用户只想在对应 OS 运行。当前规格书见 [MyOS原生模块技术规格书.md](<MyOS原生模块技术规格书.md>)。本文件中的“共享区域 + OS 特化区域”模型已被撤回，仅保留历史记录。

**版本：v1.0**
**适用范围：Linux/amd64、Windows/amd64，Go 1.26.0 fork**
**需求基线：[MyOS原始要求.md](<MyOS原始要求.md>)（冻结）**
**概览：[MyOS统一原生模块技术方案.md](<MyOS统一原生模块技术方案.md>)**

> 本文是实现规格，不是方向说明。二进制字段、构建步骤、Runtime API、HostLoader 算法、状态机和测试门禁均给出具体定义。标注“P0/P1 验证”的项目是尚未运行验证的工程风险，不是留给需求方的选择题；实现方按本文设计推进原型，并用测试结果修正实现细节，但不改变冻结要求。
>
> **要求核对结论**：逐条核对见 [MyOS统一原生模块要求核对与验证报告.md](<MyOS统一原生模块要求核对与验证报告.md>)。冻结要求中“业务代码只编译一次、不得拆成通用核心 + OS 特定片段”与“完整原生纯 Go（含编译期 OS 语义）”存在不能由实现消除的硬冲突；本规格采用“一次构建、一次链接、一个统一镜像，OS 特定源码在镜像内生成原生区域”的工程解释，不能宣称严格满足该字面条款。详见报告第 5 节。

---

## 0. 术语和固定决定

| 术语 | 定义 |
|---|---|
| 模块（module） | 业务方一次构建得到的 `.myx` 文件及其逻辑程序 |
| 统一镜像（image） | `.myx` 内的一个原生镜像，包含共享区域和 OS 特化区域 |
| 共享区域（shared region） | 所有目标 OS 共用一份机器码的包集合 |
| OS 特化区域（OS region） | 源码依赖编译期 OS 语义的包，按 OS 生成原生代码的区域 |
| 模块部分（part） | Runtime 注册时的一个代码/数据范围；共享区域和每个 OS 特化区域都是 part |
| 区域 ID（region ID） | 0 表示共享区域；1..N 表示具体 OS 特化区域 |
| 宿主（host） | 某个 OS 上的 Go 进程，包含 Runtime、标准库、HostLoader 和业务模块 |
| HostLoader | 宿主内的模块解析、映射、重定位、Runtime 注册和生命周期组件 |
| 规范 ABI（canonical ABI） | 共享区域在两 OS 上共同使用的 Go amd64 ABI 和规范 Runtime 服务接口 |
| 原生 ABI（native ABI） | 某个 OS 上 Go 编译器/Runtime 的原生 ABI |
| 宿主 ABI（host ABI） | 宿主导出的 Runtime/标准库符号、thunk 和地址表 |
| 便携标准库 ABI（portable stdlib ABI） | 共享区域可使用的标准库公开子集及其布局/符号合同 |

**固定决定：**

1. 目标架构首期固定 `amd64`、`GOAMD64=v1`、`CGO_ENABLED=0`。
2. 模块文件固定使用统一镜像格式；不允许把每 OS 一份完整业务程序作为替代格式。
3. 共享区域使用规范 ABI；OS 特化区域使用本 OS 原生 ABI；二者在同一个镜像内。
4. 宿主进程只有一个 Go Runtime；模块 `main` 在普通 goroutine 中运行。
5. 业务包中的 cgo 和手写汇编拒绝进入纯 Go 模块；宿主标准库可以使用汇编。
6. 物理卸载默认不执行；`UnloadModule` 只有通过证明才成功，否则返回 `Busy`。

---

## 1. 产物与仓库结构

### 1.1 交付物

```text
myos                      命令行工具（构建、打包、验签、检查）
business.myx              业务模块统一镜像
linux-host                 Linux 宿主可执行文件
windows-host.exe           Windows 宿主可执行文件
sdk/                       SDK：便携标准库 ABI、各 OS 导出数据、镜像 schema
```

### 1.2 Go fork 内新增/修改位置

| 路径 | 职责 |
|---|---|
| `src/cmd/myos/` | CLI、构建驱动、打包、验签、检查 |
| `src/internal/myos/format/` | `.myx` 容器/镜像读写、校验、错误码 |
| `src/internal/myos/build/` | 包图分析、共享/特化分类、构建调度 |
| `src/internal/myos/loader/` | HostLoader 通用实现（解析、映射、重定位、导入解析） |
| `src/internal/myos/loader/linux/` | Linux `mmap/mprotect`、信号相关适配 |
| `src/internal/myos/loader/windows/` | Windows `VirtualAlloc/VirtualProtect`、SEH 注册 |
| `src/cmd/compile/` | 规范 ABI 模式、Runtime 导入重写、类型身份字段、便携 ABI 检查 |
| `src/cmd/link/` | 统一镜像链接模式、重定位/符号/元数据输出、宿主导出表 |
| `src/runtime/` | 动态模块注册、多 part moduledata、类型身份、GC/抢占/Windows 异常、退役/卸载 |
| `src/internal/abi/` | 类型描述符新增模块/类型身份字段；规范 ABI 常量 |
| `src/internal/poll/`、`src/os/`、`src/net/` | 异步文件 I/O、透明监听器代理 |
| `src/myos/`（新） | 宿主 SDK：加载器 API、服务注册、生命周期、健康检查 |
| `sdk/` | 便携标准库 ABI 清单、每 OS 导出数据、thunk 清单、镜像 schema |

### 1.3 宿主 SDK 公共接口（v1 草案）

```go
package myos

type LoaderOptions struct {
    TrustedKeys      map[string]ed25519.PublicKey
    RequireSignature bool
    MaxFileSize      int64
    MaxImageSize     int64
    MaxRelocations   int64
    AllowOSRegion    []string // 例如 ["linux/amd64"]
}

type Loader struct { /* ... */ }

func NewLoader(opts LoaderOptions) (*Loader, error)
func (l *Loader) Load(path string) (*Module, error)

type Module struct { /* ... */ }
func (m *Module) Init() error
func (m *Module) Start(cfg ProgramConfig) (*Program, error)
func (m *Module) Retire() error
func (m *Module) Unload() error

type ProgramConfig struct {
    ProgramID string
    Args      []string
    Env       []string
    Ready     func() error // 可选，默认由 SDK Ready 或健康探测提供
}

type Program struct { /* ... */ }
func (p *Program) Generation() uint64
func (p *Program) Ready() error
func (p *Program) SwitchTo(next *Program) error
func (p *Program) Rollback() error
func (p *Program) Drain() error
```

具体接口可在实现中调整，但以下语义必须保留：加载不执行模块代码；`Init` 执行模块初始化；`Start` 在普通 goroutine 中启动入口；`SwitchTo` 做路由切换；`Drain` 等待在途调用和登记资源；`Unload` 只有证明安全时成功。

---

## 2. 构建驱动与包分类

### 2.1 命令

```text
myos build -targets=linux/amd64,windows/amd64 -o business.myx ./...
myos pack -image=work/image.bin -manifest=work/manifest.bin -key=key.pem -o business.myx
myos verify business.myx
myos inspect --sections --symbols --relocs business.myx
```

`myos build` 启动一次多目标编译/链接任务：

1. 解析业务模块和依赖图；
2. 对每个目标 OS 计算选中文件集合和包图；
3. 运行包分类；
4. 编译器在一次构建任务中为共享包生成一份规范代码，为 OS 特化源码生成对应 OS 的原生代码；
5. 链接器一次链接生成一个统一镜像；
6. 生成清单、签名、大小/时间报告。

这里“一次构建”指业务方只启动一次构建、只得到一个镜像、链接器只执行一次；编译器内部可以按包和目标生成不同变体，但所有代码都在同一次任务、同一个镜像内完成，不产生按 OS 分别交付的业务构建产物。OS 特化源码是业务源码本身依赖编译期 OS 语义的部分；其对应原生代码是统一镜像的内部区域，不是独立业务文件。

### 2.2 目标与编译参数

固定：

```text
GOARCH=amd64
GOAMD64=v1
CGO_ENABLED=0
GOTOOLCHAIN=local
GOEXPERIMENT=<fork 固定值>
```

共享包编译使用规范目标：

```text
GOOS=myos
-myos-abi=canonical
-myos-module-id=<buildID>
```

特化包编译使用原生目标：

```text
GOOS=linux|windows
-myos-abi=native
-myos-region-id=<regionID>
-myos-module-id=<buildID>
```

共享包和特化包使用同一个 Go fork、同一个编译器构建 ID、同一组 GOEXPERIMENT/GOAMD64。任何差异导致模块拒绝加载。

### 2.3 包分类算法

构建器为每个包计算 `PackageVariant`：

```go
type PackageVariant struct {
    Path          string
    Target        string // "shared" 或 "linux/amd64" 等
    Files         []string
    ImportPaths   []string
    ExportABI     ABIDigest
    IsShared      bool
    IsHostPackage bool
    Reason        string
}
```

分类规则（按顺序，命中即特化）：

1. 包源文件包含 cgo 文件或手写汇编文件：拒绝业务包，错误 `MYOS_E_UNSUPPORTED_SOURCE`。
2. 目标 OS 间选中的源文件集合不同：特化。
3. 源文件（含生成文件）引用 `runtime.GOOS`、`runtime.GOARCH`、`runtime.GOAMD64` 等编译期常量：特化。
4. 包直接或间接导入 OS 专属包（`syscall`、`golang.org/x/sys/unix`、`golang.org/x/sys/windows`、`internal/syscall/...` 等）：特化。
5. 包导入 `unsafe` 并用于 OS 特定布局/大小/偏移，或使用 `go:linkname` 指向 OS 特定符号：特化。v1 为安全起见，业务包导入 `unsafe` 可先一律标为特化，后续按 ABI 分析放宽。
6. 包导入一个特化包，且该特化包的导出 ABI 不能映射到便携标准库 ABI/便携类型规则：特化。
7. 包的导出类型/函数 ABI 在目标 OS 间不一致：特化。
8. 否则：共享。

构建器必须输出分类报告：

```json
{
  "targets": ["linux/amd64", "windows/amd64"],
  "packages": [
    {"path":"example/logic","kind":"shared","reason":"os-independent"},
    {"path":"example/osinfo","kind":"os-region","regions":["linux/amd64","windows/amd64"],"reason":"runtime.GOOS reference"}
  ],
  "sizes": {"shared":12345,"linux/amd64":6789,"windows/amd64":6543},
  "compile_times_ms": {"shared":...,"linux/amd64":...,"windows/amd64":...}
}
```

分类算法可以保守（多标特化），但不能把依赖 OS 特定 ABI 的包标为共享。最终共享代码必须通过便携标准库 ABI 检查。

### 2.4 一次构建、一次链接、一个镜像

`myos build` 只启动一个多目标构建任务：

- 共享包在该任务中只生成一份规范代码；
- OS 特化包由该任务为对应 OS 生成原生代码，作为同一镜像的内部区域；
- 链接器只执行一次，输出一个统一镜像；
- 不生成每 OS 一份完整程序，也不生成按 OS 分别交付的业务文件；
- 镜像内共享代码只有一份，特化代码只覆盖 OS 特定源码。

实现上编译器内部可能对包执行多次代码生成，但这是单次业务构建任务的内部阶段；交付物始终是一个 `.myx` 和一个统一原生镜像。

### 2.5 构建独立性

- 宿主构建只读 SDK、工具链、宿主源码和平台代码；
- 业务构建只读 SDK、工具链、业务源码、第三方依赖和嵌入资源；
- 业务构建不读宿主二进制、宿主地址或宿主运行状态；
- 宿主不读业务源码、不调用业务编译器。

### 2.6 新增 OS/架构

新增一个目标 OS/架构不需要改变共享区域格式或单进程模型：

1. 为该 OS/架构构建宿主、Runtime、标准库和 HostLoader；
2. 生成该目标的原生标准库导出数据和便携标准库 ABI 校验结果；
3. 在 SDK 目标列表中加入该 OS/架构；
4. 业务构建为该目标生成 OS 特化区域（仅覆盖需要特化的包）；
5. 在清单/区域表中加入该目标的区域描述、入口和摘要；
6. 签名并发布新的 `.myx`。

共享区域不需要按新 OS 重新复制；只新增该 OS 特化代码。若该 OS 没有需要特化的业务包，则只需增加宿主/标准库支持，不增加业务代码区域。

---

## 3. `.myx` 文件格式

所有整数小端；所有偏移为文件或镜像内绝对偏移；所有区间必须通过 `offset <= size && length <= size-offset` 校验。对齐要求：文件内 8 字节，段内按 `align`。

### 3.1 容器头（80 字节）

| 偏移 | 大小 | 字段 | 说明 |
|---:|---:|---|---|
| 0 | 4 | Magic | `"MYX1"` |
| 4 | 2 | Major | 1 |
| 6 | 2 | Minor | 0 |
| 8 | 4 | HeaderSize | 80 |
| 12 | 4 | Flags | bit0=已签名；其余保留 0 |
| 16 | 8 | FileSize | 文件总字节数 |
| 24 | 8 | ManifestOff | 清单偏移 |
| 32 | 8 | ManifestSize | 清单长度 |
| 40 | 8 | ImageOff | 统一镜像偏移 |
| 48 | 8 | ImageSize | 统一镜像长度 |
| 56 | 8 | SignatureOff | 签名记录偏移 |
| 64 | 8 | SignatureSize | 签名记录长度 |
| 72 | 8 | Reserved | 0 |

### 3.2 签名

`Signature` 区域是一个记录：

```text
alg      u16   // 1 = Ed25519
flags    u16
keyIDLen u16
sigLen   u32
keyID    [keyIDLen]byte
sig      [sigLen]byte
```

签名原文：

```text
"MYSIG1\0" || SHA256(
    header with SignatureOff=0 and SignatureSize=0
    || manifest bytes
    || image bytes
)
```

宿主先用信任公钥验签，再解析清单和镜像。生产默认 `RequireSignature=true`。

### 3.3 清单 TLV

清单是一组记录：

```text
tag     u16
flags   u16
length  u32
payload [length]byte
```

字符串编码统一为 `u32 length || UTF-8 bytes`。标签：

| Tag | 名称 | 负载 |
|---:|---|---|
| 1 | ModuleName | `str` |
| 2 | ModuleVersion | `str` |
| 3 | BuildID | 32 字节 SHA-256 |
| 4 | Toolchain | `str goVersion`、`str forkCommit`、`str compilerBuildID`、`str goexperiment`、`str goamd64` |
| 5 | ABI | `u32 containerMajor`、`u32 hostABIVersion`、`u32 runtimeMetadataVersion`、`32-byte portableStdlibDigest` |
| 6 | TargetList | 重复：`str os`、`str arch`、`u32 regionID`、`str entrySymbol` |
| 7 | RegionDescriptor | 重复：`u32 regionID`、`str os`、`str arch`、`u64 imageOffset`、`u64 imageSize`、`32-byte imageDigest`、`32-byte nativeStdlibDigest`、`str entrySymbol` |
| 8 | Capabilities | 重复 `str capability` |
| 9 | Services | 重复：`str name`、`u32 regionID`、`str symbol` |
| 10 | SignatureInfo | `u16 alg`、`str keyID` |
| 11 | BuildInfo | `str buildFlags`、`str targetList` |

清单必须按 tag 升序排列，重复记录按负载字典序排列，以保证可复现构建。

### 3.4 统一镜像头（144 字节）

| 偏移 | 大小 | 字段 |
|---:|---:|---|
| 0 | 4 | Magic `"MYI1"` |
| 4 | 4 | Version=1 |
| 8 | 4 | HeaderSize=144 |
| 12 | 4 | Flags |
| 16 | 8 | SectionCount |
| 24 | 8 | SectionTableOff |
| 32 | 8 | SectionTableSize |
| 40 | 8 | SymbolTableOff |
| 48 | 8 | SymbolTableSize |
| 56 | 8 | ImportTableOff |
| 64 | 8 | ImportTableSize |
| 72 | 8 | ExportTableOff |
| 80 | 8 | ExportTableSize |
| 88 | 8 | RelocTableOff |
| 96 | 8 | RelocTableSize |
| 104 | 8 | RegionTableOff |
| 112 | 8 | RegionTableSize |
| 120 | 8 | MetadataOff |
| 128 | 8 | MetadataSize |
| 136 | 8 | Reserved |

所有表偏移相对于统一镜像起始。

### 3.5 段表项（56 字节）

```text
name        [16]byte   // NUL 填充，如 ".s.text"、".r1.text"
type        u32        // 1=TEXT, 2=RODATA, 3=DATA, 4=BSS, 5=PCLNTAB,
                       // 6=TYPELINK, 7=ITABLINK, 8=GCFUNC, 9=GCBSS,
                       // 10=INITARRAY, 11=UNWIND, 12=SYMTAB, 13=IMPORT,
                       // 14=EXPORT, 15=RELOC, 16=METADATA, 17=STRTAB
flags       u32        // bit0=R, bit1=W, bit2=X
fileOff     u64
fileSize    u64
memSize     u64        // BSS 的 fileSize=0，memSize>0
align       u32
regionID    u32        // 0=共享；1..N=特化区域
```

### 3.6 符号表项（48 字节）

```text
nameOff     u32        // 相对 STRTAB 段
nameLen     u32
section     u32
kind        u32        // 1=func, 2=var, 3=type, 4=init, 5=thunk
value       u64        // 相对 section 起始的偏移
size        u64
regionID    u32
abi         u32        // 1=ABIInternal, 2=ABI0, 3=canonical thunk, 4=native
flags       u32
reserved    u32
```

### 3.7 导入表项（72 字节）

```text
nameOff       u32
nameLen       u32
pkgOff        u32
pkgLen        u32
kind          u32      // 1=规范 Runtime, 2=便携 stdlib, 3=原生 stdlib,
                       // 4=模块共享符号, 5=OS 特化符号, 6=宿主服务
abi           u32
flags         u32
reserved      u32
signatureHash [32]byte
sourceRegion  u32
reserved2     u32
```

### 3.8 导出表项（64 字节）

```text
nameOff       u32
nameLen       u32
symbolIndex   u32
kind          u32
regionID      u32
abi           u32
signatureHash [32]byte
flags         u32
reserved      u32
```

### 3.9 重定位表项（48 字节）

```text
section       u32
type          u32
flags         u32
regionID      u32      // 0xFFFFFFFF=当前区域/共享解析
symbolIndex   u32      // 0xFFFFFFFF=使用 importIndex
importIndex   u32      // 0xFFFFFFFF=使用 symbolIndex
reserved      u32
offset        u64      // 相对 section 起始
addend        i64
```

v1 支持的 `type`：

| 值 | 名称 | 含义 |
|---:|---|---|
| 1 | `R_MYOS_64` | 写入 64 位绝对地址 |
| 2 | `R_MYOS_PC32` | 写入 PC 相对 32 位偏移 |
| 3 | `R_MYOS_PLT32` | 写入 PC 相对调用/跳转偏移 |
| 4 | `R_MYOS_GOTPCREL` | 写入到 GOT 槽的 PC 相对偏移 |
| 5 | `R_MYOS_REGION_SYM` | 按当前 OS 区域解析符号地址 |
| 6 | `R_MYOS_IMPORT` | 解析宿主导入并写入地址 |
| 7 | `R_MYOS_UNWIND_RVA` | Windows 展开信息 RVA 修正 |
| 8 | `R_MYOS_ADDR32` | 写入 32 位绝对地址（仅允许范围已验证） |

未知类型、目标段不可写/不可执行、越界或未解析导入：加载前失败。

### 3.10 区域表项（56 字节）

```text
regionID       u32
os             u32      // 1=linux, 2=windows
arch           u32      // 1=amd64
flags          u32
entrySymbol    u32      // 导出符号索引
stdlibDigest   [32]byte
reserved       u32
```

共享区域不在区域表中；其 ID 固定为 0，入口在清单中描述。

### 3.11 模块元数据

元数据段包含一个版本化结构：

```go
type ImageMetadata struct {
    Version            uint32
    ModuleBuildID      [32]byte
    PartCount          uint32
    SharedEntrySymbol  uint32
    RegionCount        uint32
    PartsOffset        uint64 // 相对元数据段
    RegionsOffset      uint64
    TypelinksOffset    uint64
    ItablinksOffset    uint64
    InitTasksOffset    uint64
    TypeDescsOffset    uint64
    Reserved           uint64
}

type ImagePart struct {
    PartID          uint32 // 0=shared, 1..N=region
    Flags           uint32
    TextSection     uint32
    TextSize        uint64
    RodataSection   uint32
    RodataSize      uint64
    DataSection     uint32
    DataSize        uint64
    BSSSection      uint32
    BSSSize         uint64
    PCLNTABSection  uint32
    TypelinkSection uint32
    ItablinkSection uint32
    InitSection     uint32
    GCDataSection   uint32
    GCBSSSection    uint32
    UnwindSection   uint32
    TypeDescSection uint32
}
```

加载器从这些 section 索引构造 `runtime.ModuleDesc`；Runtime 不解析镜像文件。

### 3.12 限制和错误码

`LoaderOptions` 至少限制：

```text
MaxFileSize       默认 1 GiB
MaxImageSize      默认 512 MiB
MaxSections       默认 1024
MaxSymbols        默认 2,000,000
MaxRelocations    默认 5,000,000
MaxRegionCount    默认 32
MaxImportCount    默认 1,000,000
```

错误码：

```text
MYX_E_FORMAT         文件格式/长度/对齐错误
MYX_E_SIGNATURE      签名或密钥错误
MYX_E_ABI            工具链/ABI/运行时版本不匹配
MYX_E_STDLIB         标准库摘要不匹配
MYX_E_OS_REGION      当前 OS/架构没有匹配区域
MYX_E_IMPORT         导入未解析
MYX_E_RELOC          重定位类型/目标错误
MYX_E_SYMBOL         符号/导出错误
MYX_E_DUPLICATE      模块构建 ID 重复
MYX_E_LIMIT          超过资源限制
MYX_E_RUNTIME        Runtime 注册失败
MYX_E_BUSY           资源无法证明排空/卸载
```

---

## 4. 构建、编译和链接实现

### 4.1 编译器模式

`cmd/compile` 增加：

```text
-myos-abi=canonical|native
-myos-module-id=<hex>
-myos-region-id=<id>
-myos-portable-abi=<path>
```

**canonical 模式：**

- 使用规范 Runtime 导入表，把 Runtime 调用重写为规范符号；
- 禁止生成 OS 特定 TLS/ABI0 直接访问；G 使用 R14，栈保护使用规范布局；
- 对引用 `runtime.GOOS`/`runtime.GOARCH` 的包返回分类错误（构建器应已标为特化）；
- 对不可移植标准库符号/类型返回 `MYOS_E_STDLIB`；
- 对 cgo/汇编返回 `MYOS_E_UNSUPPORTED_SOURCE`；
- 为类型描述符写入模块身份占位符，由链接器填入 `ModuleID`/`TypeID`。

**native 模式：**

- 使用对应 OS 原生编译行为；
- 保留 OS 特定类型布局、`syscall`、`unsafe`、异常展开信息；
- 类型描述符同样写入模块身份，由链接器填入。

**类型身份字段：**

在 `internal/abi.Type`（[当前定义](<research/go/src/internal/abi/type.go#L20-L45>)）末尾增加：

```go
ModuleID uint64
TypeID   uint64
```

- 宿主类型：`ModuleID=0`、`TypeID=0`。
- 模块共享/特化类型：`ModuleID = 模块构建 ID 派生的非零 64 位值`，`TypeID` 在模块内唯一；链接器生成并填入。
- 模块类型描述符引用宿主类型时，使用重定位指向宿主类型描述符，不复制宿主类型。
- 编译器/链接器必须保证 `ModuleID` 非零时 `TypeID` 非零，并在加载时检查冲突。

### 4.2 链接器模式

`cmd/link` 增加 `BuildModeMyOSModule`，输入为共享包和特化包的 Go 对象及区域清单，输出一个统一镜像。实现要点：

1. 复用现有 `loader` 读取 Go 对象、符号和重定位；
2. 按 `regionID` 把包分到共享区域或 OS 特化区域；
3. 不解析宿主导入；把它们写入导入表；
4. 把模块内部重定位转换为 `R_MYOS_*` 记录；
5. 生成段表、符号表、导入/导出表、区域表、重定位表和元数据；
6. 生成每个 part 的 pclntab、ftab、typelinks、itablinks、inittasks、GC 数据；
7. Windows 特化区域生成 `.pdata/.xdata`；共享区域生成规范展开记录（由 Windows 加载器转换/注册）；
8. 输出单一镜像，不输出最终可执行文件；
9. 对不支持的重定位/符号/段直接失败，不能生成“待运行时报错”的镜像。

建议新增文件：

```text
src/cmd/link/internal/ld/myosmodule.go
src/cmd/link/internal/ld/myosimage.go
src/cmd/link/internal/ld/myosreloc.go
src/internal/myos/format/*.go
```

### 4.3 宿主导出表

宿主构建使用 `-buildmode=myoshost` 或等价的链接模式，生成：

```go
type HostABI struct {
    Magic             [4]byte // "MYHA"
    Version           uint32
    GoVersion         string
    ForkCommit        string
    CompilerBuildID   string
    GOOS              string
    GOARCH            string
    GOAMD64           string
    StdlibDigest      [32]byte
    PortableABIDigest [32]byte
    Symbols           []HostSymbol
}

type HostSymbol struct {
    Name            string
    Package         string
    Kind            uint32
    ABI             uint32
    SignatureHash   [32]byte
    ImageOffset     uint64 // 相对宿主映像基址
    ThunkKind       uint32 // 0=普通符号, 1=规范 Runtime thunk
}
```

宿主构建必须：

- 保留所有模块可能导入的 Runtime/标准库符号；
- 为规范 Runtime 服务生成 thunk；
- 生成按名称排序的符号表，嵌入只读段；
- 计算 `StdlibDigest` 和 `PortableABIDigest`；
- 把导出表基址通过一个已知全局变量或链接器符号暴露给 HostLoader。

宿主链接器不能只保留宿主自身使用的符号；使用 SDK 的允许列表 + 全量标准库保留模式。宿主体积增大是明确接受的代价。

### 4.4 SDK 生成

`sdk/` 至少包含：

```text
sdk/schema/myx-v1.json
sdk/portable/<goos>/<goarch>/stdlib.abi
sdk/native/<goos>/<goarch>/stdlib.abi
sdk/runtime/abi-v1.json
sdk/thunks/<goos>/<goarch>.json
sdk/keys/trusted.pub
```

便携标准库 ABI 条目：

```json
{
  "package": "fmt",
  "symbol": "Fprintln",
  "kind": "func",
  "abi": "ABIInternal",
  "signature": "...",
  "type": "func(io.Writer, ...any) (int, error)"
}
```

类型条目：

```json
{
  "package": "os",
  "type": "File",
  "opaque": true,
  "size": 0,
  "align": 8,
  "allowed": "pointer-or-interface",
  "methods": ["Close() error", "Read([]byte) (int, error)", "..."]
}
```

可移植类型规则：

- `opaque=true`：共享代码只能通过指针/接口使用，不能按值嵌入、取 `unsafe.Sizeof` 或访问私有字段；
- `opaque=false`：共享代码可按值使用，size/align/字段布局在目标 OS 必须一致；
- 不在便携清单中的类型/符号：共享代码不能引用，包自动标为特化。

### 4.5 可复现构建

- 清单按 tag 排序，记录按负载排序；
- 镜像段按固定顺序生成；
- 编译器/链接器构建 ID、目标列表、标志写入清单；
- 输出 `build-report.json`，包含包分类、共享/特化代码大小、编译时间、镜像 SHA-256；
- 同一工具链、SDK、源码、参数应产生相同镜像（调试路径等非确定项需规范化）。

---

## 5. 规范 ABI 与 Host thunk

### 5.1 寄存器和栈

- 共享区域使用 Go amd64 ABIInternal；`g` 在 R14，栈保护在 `g.stackguard0`（当前 amd64 代码可见 `CMPQ SP, 0x10(R14)` 形式）。
- 宿主 Runtime 在所有 M 上维护 R14 指向当前 g；共享代码不得用 FS/GS 直接读取宿主 TLS。
- 共享代码的栈增长、抢占和栈回溯由宿主 Runtime 通过规范 thunk 处理。
- 共享代码不得调用 ABI0 入口；需要 ABI0 的 Runtime 服务由规范 thunk 适配。

### 5.2 规范 Runtime 服务清单

由 Go fork 的编译器/链接器在构建时生成 `sdk/runtime/abi-v1.json`，至少包含以下类别：

| 类别 | 规范服务示例 |
|---|---|
| 分配/GC | `alloc`, `allocNoScan`, `writeBarrier`, `gcWriteBarrier` |
| 栈 | `morestack`, `newstack`, `stackGuard` |
| goroutine | `newproc`, `gopark`, `goready`, `goexit` |
| panic/defer | `gopanic`, `deferreturn`, `recover` |
| 接口/类型 | `convT`, `assertI2T`, `assertE2I`, `typeAssert` |
| 容器 | `mapaccess`, `mapassign`, `mapdelete`, `chansend`, `chanrecv`, `select` |
| 运行时查询 | `gomaxprocs`, `numcpu`, `moduleContext` |
| 模块注册 | `registerModule`, `typeIdentity`, `itabAdd` |

每个清单条目包含：规范符号名、ABI 类别、签名、参数/返回值寄存器布局摘要、原生宿主实现符号、thunk 生成方式。清单由编译器实际引用的 Runtime 符号集合生成，不能手工维护不完整列表。

### 5.3 Host thunk

宿主构建为每个规范 Runtime 服务生成 thunk：

- thunk 位于宿主代码段，使用规范 Go ABI；
- thunk 将参数按本 OS Runtime ABI 转给原生实现；
- thunk 保留栈图/PC 元数据，能被宿主 Runtime 的 GC、抢占和回溯识别；
- 对需要特殊寄存器（R14、栈指针、写屏障）的服务，thunk 用 Go 汇编实现，不能用普通 Go 包装函数替代；
- thunk 地址写入宿主导出表；
- HostLoader 将共享区域的规范导入解析到 thunk。

### 5.4 类型、GC、栈图和异常

- 共享区域生成规范 Go 类型描述、pclntab、函数表、栈图和 GC 根；宿主 Runtime 注册并解释。
- 共享区域的 `findfunc` 查找依赖宿主 Runtime 的 `moduledata` 链；共享区域必须作为 part 注册到 `firstmoduledata` 链中（[查找实现](<research/go/src/runtime/symtab.go#L859-L872>)）。
- 共享区域需要规范展开信息；Windows 加载器将规范展开记录转换为/注册为 Windows SEH 函数表；Linux 使用 pclntab/信号路径。
- 共享区域函数必须满足宿主 Runtime 的 `isAsyncSafePoint` 检查（[源码](<research/go/src/runtime/preempt.go#L390-L431>)）。

**共享区域展开记录（v1）**：编译器/链接器为每个有栈帧的共享函数生成：

```go
type UnwindRecord struct {
    FuncStart  uint32 // 相对共享 text 段
    FuncSize   uint32
    PrologSize uint8
    Flags      uint8  // Windows UNWIND_INFO.Flags（EHANDLER/UHANDLER 等）
    Count      uint8  // unwind code 数量
    FrameReg   uint8
    FrameOff   uint8
    Codes      []UnwindCode // {CodeOffset uint8, UnwindOp uint8, OpInfo uint8}
    Handler    uint32 // 可选，相对共享 text 或 0
}
```

Windows 加载器按函数表项构造：

```text
RUNTIME_FUNCTION { BeginAddress=RVA(funcStart), EndAddress=RVA(funcStart+size), UnwindInfoAddress=RVA(unwindInfo) }
UNWIND_INFO { Version=1, Flags, SizeOfProlog, CountOfCodes, FrameRegister, FrameOffset, UnwindCode[], handler }
```

要求：

- 共享函数的序言必须满足 Windows x64 展开规则；编译器在 canonical 模式检查/生成对应记录；
- Linux 宿主只使用 pclntab/信号/栈回溯，不要求注册 Windows 表；
- Windows 宿主为共享区域和 Windows 特化区域都注册函数表；
- 异常展开、panic 回溯、GC 栈扫描、异步抢占分别测试，不能只检查表存在。

### 5.5 跨区域调用

- 共享区域调用特化区域：导入表指向当前区域符号；加载器按当前 OS 解析；
- 特化区域调用共享区域：规范 ABI；
- 跨边界参数/返回值只能是可移植值类型、宿主不透明类型或宿主共享类型；
- 链接器对跨边界符号生成签名摘要；加载器校验；
- 无法证明布局兼容时，构建器把调用方也划为特化包。

---

## 6. Runtime 实现规格

### 6.1 新增数据结构

```go
package runtime

type ModulePart struct {
    ID        uint32
    Text      uintptr
    EText     uintptr
    Rodata    uintptr
    ERodata   uintptr
    Data      uintptr
    EData     uintptr
    BSS       uintptr
    EBSS      uintptr
    PCLNTAB   uintptr
    FTAB      uintptr
    Typelinks uintptr
    Itablinks uintptr
    InitTasks uintptr
    GCData    uintptr
    GCBSS     uintptr
    Unwind    uintptr
}

type ModuleDesc struct {
    Version    uint32
    BuildID    [32]byte
    ModuleID   uint64
    Parts      []ModulePart
    Entry      func() // 有效 funcval 的值，加载器校验后传入
    EntryPC    uintptr
}

type ModuleHandle struct {
    // 内部字段：模块 ID、part、状态、引用计数、路由状态
}
```

`ModuleHandle` 不暴露给模块代码；宿主 SDK 通过包装接口使用。

### 6.2 模块状态

```text
LOADED -> INITIALIZED -> RUNNING -> READY -> ACTIVE -> DRAINING -> RETIRED -> UNLOADED
              │             │         │          │
              └─────────────┴─────────┴──────────┴-> FAILED/BUSY
```

- `LOADED`：镜像映射和重定位完成，Runtime 尚未发布；
- `INITIALIZED`：`doInit` 完成；
- `RUNNING`：入口 goroutine 已创建；
- `READY`：SDK/健康探测通过；
- `ACTIVE`：路由可指向该代；
- `DRAINING`：不再接收新调用，等待在途资源；
- `RETIRED`：从可调用表移除，默认保留映射；
- `UNLOADED`：仅在证明安全后解除映射。

### 6.3 RegisterModule 算法

```text
RegisterModule(desc):
  1. 校验 Version、BuildID、ModuleID、Parts 非空、范围不重叠、对齐/权限合法
  2. 获取模块注册锁（全局串行）
  3. stopTheWorld("myos register module")
  4. 检查 BuildID/ModuleID 未与活动模块冲突
  5. 为每个 Part 构造 runtime.moduledata：
       - 设置 text/data/bss/rodata 范围
       - 设置 pclntab/ftab/typelinks/itablinks/inittasks/gcdata/gcbss
       - 设置 moduleID（新增字段）
       - hasmain = 0（模块 main 不是宿主程序 main）
       - 链接到 firstmoduledata 链
  6. 调用 modulesinit() 重建 activeModules，构建 GC 根
  7. 调用 typelinksinit()，按模块/类型身份去重类型
  8. 对每个 part 的 itablinks 执行 itabAdd（持 itabLock）
  9. 发布 ModuleHandle 状态 LOADED
 10. startTheWorld()
 11. 返回 handle
```

注意：

- `modulesinit` 会扫描整个 moduledata 链并构建活动模块快照（[源码](<research/go/src/runtime/symtab.go#L526-L578>)）；动态注册必须在 STW 下调用。
- `typelinksinit` 当前按结构相等去重（[源码](<research/go/src/runtime/type.go#L435-L507>)）；必须改为先检查 `ModuleID/TypeID`。
- `findfunc` 通过 `findmoduledatap` 遍历 `firstmoduledata` 链；每个 part 都要在链上。
- Windows 异常路径当前只检查 `firstmoduledata.text..etext`（[源码](<research/go/src/runtime/signal_windows.go#L75-L81>)）；改为 `findmoduledatap(r.PC()) != nil` 或等价多模块判断。
- `activeModules` 用原子快照发布（[源码](<research/go/src/runtime/symtab.go#L508-L524>)）；GC/栈回溯读者必须看到完整 part 集合。

### 6.4 类型身份改动

1. `internal/abi.Type` 增加 `ModuleID uint64`、`TypeID uint64`。
2. `runtime._type` 镜像字段同步。
3. `typesEqual` 先比较 `ModuleID/TypeID`：非零身份必须相等；宿主类型（ModuleID=0）保持原结构比较/指针去重。
4. `typelinksinit` 对非零身份的模块类型只在身份相等时合并；不能把不同模块/区域的同形私有类型合并。
5. `reflect.Type.PkgPath` 继续读取类型名中的原始包路径，不返回内部 ModuleID。
6. `itab` 的接口/具体类型比较使用类型身份；跨模块共享类型必须来自宿主共享包或同一模块身份。
7. 加载时校验 `ModuleID` 非零且 `TypeID` 非零；若两个活动模块 `ModuleID` 冲突，拒绝加载。

### 6.5 RunModuleInit

```text
RunModuleInit(handle):
  1. 校验 handle 状态为 LOADED
  2. 取出该模块所有 part 的 inittasks
  3. 在宿主 goroutine 中调用 doInit(tasks)
  4. 成功 -> INITIALIZED；panic -> 宿主按策略处理
```

`doInit` 当前顺序执行 init task（[源码](<research/go/src/runtime/proc.go#L8068-L8125>)）；模块私有包的初始化任务由链接器生成。宿主标准库/共享包已经初始化，不重复执行。

### 6.6 StartModuleMain

```text
StartModuleMain(handle):
  1. 校验 handle 状态为 INITIALIZED
  2. 校验 entry funcval 位于模块 data，code pointer 位于模块 text
  3. 创建/准备模块上下文（moduleID、regionID、代际 ID）
  4. 在普通 goroutine 中调用 entry
  5. 状态 -> RUNNING
```

不使用专属线程、不调用 `LockOSThread`。模块内 `go` 语句使用宿主 `newproc`（[源码](<research/go/src/runtime/proc.go#L5295-L5308>)）；新 goroutine 继承当前模块上下文。宿主回调进入模块时显式切换模块上下文。

### 6.7 模块上下文

在 `runtime.g` 增加（或使用 side table）：

```go
moduleID uint64
regionID uint32
generation uint64
```

- 宿主在启动模块入口前设置；
- `newproc1` 从父 g 继承；
- 宿主标准库通过 `runtime.CurrentModuleContext()` 查询；
- 模块代码不直接依赖该字段；
- 跨模块回调由宿主显式保存/恢复上下文。

### 6.8 抢占和异常

- 共享区域和特化区域都必须注册到 `findmoduledatap` 可查范围；
- Linux 异步抢占信号路径使用 `findfunc`/`isAsyncSafePoint`；
- Windows 线程抢占路径和 VEH/SEH 必须覆盖所有 part；
- Windows 异常展开信息由链接器生成并由 HostLoader 注册；
- 测试必须包含 `GOMAXPROCS=1` 的模块内无调用循环。

### 6.9 RetireModule / UnloadModule

**Retire：**

1. 原子关闭新入口；
2. 等待宿主服务表中的在途引用归零；
3. 撤销模块拥有的 timer/netpoll/异步请求/回调/服务注册；
4. 状态 `RETIRED`，保留映射和 Runtime 元数据；
5. 不调用 `munmap`。

**Unload（默认返回 Busy）：**

1. 要求 `Retired`、无在途引用、无模块 goroutine、无 timer/异步请求/回调/finalizer；
2. STW；
3. 从 `firstmoduledata` 链、`modulesSlice`、typelinks/typemap、itab 表、GC 根、PC 缓存、trace 缓存移除 part；
4. 等待 signal/async preempt/stackwalk/GC/trace 读者退出；
5. 注销 Windows 展开信息；
6. 解除映射；
7. 记录 tombstone 防止地址复用误认；
8. 任何条件不满足返回 `Busy`，保持映射。

任意 Go 代码的 `uintptr` 隐藏引用无法由普通 GC 证明；`Unload` 不得尝试“先解除映射再看是否崩溃”。

---

## 7. HostLoader 实现规格

### 7.1 加载算法

```text
Load(path):
  1. stat/read 文件，检查 FileSize、签名、清单
  2. 解析清单，选择当前 OS/架构区域；若没有匹配区域，返回 MYX_E_OS_REGION
  3. 校验镜像头、段表、符号/导入/导出/重定位/区域/元数据表范围
  4. 校验 BuildID/ABI/运行时版本/便携标准库摘要/原生标准库摘要
  5. 校验模块 BuildID 未加载
  6. 预留地址空间：
       Linux: mmap(PROT_NONE, MAP_PRIVATE|MAP_ANONYMOUS)
       Windows: VirtualAlloc(MEM_RESERVE, PAGE_NOACCESS)
  7. 映射共享段和选中 OS 区域段；未选中区域不映射
  8. 解析导入表：
       - 规范 Runtime -> 宿主 thunk
       - 便携 stdlib -> 宿主导出表
       - 原生 stdlib -> 宿主导出表
       - 共享/特化符号 -> 本镜像符号
  9. 应用重定位；校验目标段可写/可执行规则；记录已应用位置
 10. 设置最终页权限（代码 RX、只读 R、数据 RW；禁止 W+X）
 11. 构造 runtime.ModuleDesc（parts、entry、moduleID、metadata 指针）
 12. runtime.RegisterModule(desc)
 13. 返回 Module（状态 LOADED）
```

`Init` 调用 `runtime.RunModuleInit`；`Start` 调用 `runtime.StartModuleMain`。

### 7.2 导入解析

```go
type SymbolKey struct {
    Name        string
    Package     string
    Kind        uint32
    ABI         uint32
    Signature   [32]byte
}

func (l *Loader) resolveImport(imp Import, regionID uint32) (uintptr, error)
```

解析顺序：

1. 规范 Runtime 导入 -> 宿主 thunk 表；
2. 便携/原生 stdlib 导入 -> 宿主导出表；
3. 共享区域导入 -> 本镜像共享符号；
4. OS 区域导入 -> 当前 OS 区域符号；
5. 服务导入 -> 宿主服务表。

找不到、ABI/签名不匹配、区域不匹配：`MYX_E_IMPORT`，在 Runtime 注册前失败。

### 7.3 重定位

```go
func applyRelocations(image *MappedImage, syms SymbolResolver) error
```

规则：

- `R_MYOS_64`：写入 `target`；
- `R_MYOS_PC32`/`PLT32`：写入 `target - (site + 4) + addend`，检查 32 位范围；
- `R_MYOS_GOTPCREL`：解析 GOT 槽并写 PC 相对；
- `R_MYOS_REGION_SYM`：按当前 OS 区域解析；
- `R_MYOS_IMPORT`：解析宿主导入；
- `R_MYOS_UNWIND_RVA`：按 Windows 映像 RVA 写入；
- 目标地址必须在已映射段内；写入前代码/数据页可写，写完后恢复权限；
- 任何重定位失败，不进入 Runtime 注册。

### 7.4 Linux 适配

- `mmap` 预留、`mmap` 映射段、`mprotect` 设置权限；
- 代码页最终 `PROT_READ|PROT_EXEC`，数据页 `PROT_READ|PROT_WRITE`，只读页 `PROT_READ`；
- 不注册 SEH；但共享区域和 Linux 区域必须注册到 Runtime 的 moduledata 链；
- 验证异步抢占信号、栈回溯、GC、panic 回溯。

### 7.5 Windows 适配

- `VirtualAlloc(MEM_RESERVE)` 预留，`VirtualAlloc(MEM_COMMIT)` 提交；
- `VirtualProtect` 设置权限；
- `FlushInstructionCache` 在代码写入/重定位后调用；
- 对共享区域和 Windows 区域的展开记录调用 `RtlAddFunctionTable`（或等价 API）；
- Runtime 的 VEH/SEH 必须识别所有模块 part；
- 卸载时 `RtlDeleteFunctionTable`。

### 7.6 失败处理

- 映射/重定位/导入/注册前失败：释放所有映射和临时资源，返回错误；
- `RegisterModule` 成功后失败：标记模块失败，保留映射和元数据；不得盲目 `munmap`；
- `Init` panic：宿主可选择原生终止或受管恢复；受管模式记录失败并保留资源；
- `Start` 后入口返回：只标记入口结束，不自动卸载。

---

## 8. 标准库和异步 I/O 实现规格

### 8.1 宿主标准库

- 宿主按 OS 编译原生标准库；
- 共享区域使用便携标准库 ABI 清单；
- 特化区域使用本 OS 原生标准库 ABI；
- 宿主构建时校验自身标准库导出数据与 SDK 便携清单一致；不一致则宿主构建失败；
- 共享区域若引用不在便携清单的符号/类型，构建器将该包划为特化包。

### 8.2 异步引擎接口（宿主内部）

```go
package poll

type AsyncOp uint8
const (
    AsyncRead AsyncOp = iota
    AsyncWrite
    AsyncReadAt
    AsyncWriteAt
    AsyncSync
)

type AsyncRequest struct {
    ID        uint64
    FD        *FD
    HandleGen uint64
    Op        AsyncOp
    Buf       []byte
    Offset    int64
    done      chan struct{} // 只关闭一次
    result    AsyncResult
    state     atomic.Uint32
    canceled  atomic.Bool
}

type AsyncResult struct {
    N   int
    Err error
}

type AsyncEngine interface {
    Submit(*AsyncRequest) error
    Cancel(*AsyncRequest) error
    Close() error
}
```

状态：

```text
Created -> Queued -> Submitted -> Completed -> Published -> Released
                    │
                    └-> CancelRequested -> (仍等原操作 Completed)
```

规则：

- 提交前分配请求 ID 和句柄引用；
- 唯一终结者写 `result`，然后 `close(done)`；
- 等待者只读已完成结果；
- 取消只表达意图，不释放缓冲区；
- `Close` 阻止新引用，等待/取消存量操作；
- 句柄代际防止 fd 数字复用；
- 完成后才能释放缓冲区或归还池。

### 8.3 Linux io_uring

- 每宿主创建固定 shard 数，不按模块创建；
- 检测内核版本/操作码/文件系统/打开标志；
- 普通文件使用 `IORING_OP_READ/WRITE/READV/WRITEV` 等；
- 注册/固定缓冲区可选，未固定时使用后端持有缓冲区或安全固定；
- `IOSQE_IO_LINK` 用于组合操作；
- 取消使用 `IORING_OP_ASYNC_CANCEL`，仍等待原完成；
- CQE 按请求 ID 找到请求，校验句柄代际；
- 不支持时返回能力错误，`auto` 模式记录降级，`required` 模式拒绝。

### 8.4 Windows IOCP

- 宿主使用一个/少量 IOCP，不按模块创建；
- **上游默认路径不是自动异步**：`os.Open`/`os.Create` 默认不设置 `FILE_FLAG_OVERLAPPED`，`internal/poll.FD.Init` 将此类句柄视为 blocking；只有以重叠模式打开的句柄才走 IOCP/重叠 I/O。宿主 fork 必须在透明异步路径中为适用的普通文件使用重叠打开，并保持 `os.File` 的可见语义；不能假设默认 `os.Open` 已经异步。
- 文件句柄以重叠模式打开并关联完成端口；
- 使用 `ReadFile`/`WriteFile` + `OVERLAPPED`；
- `ERROR_IO_PENDING` 进入等待；同步完成也按实际完成路径处理；
- `CancelIoEx` 取消；
- `GetQueuedCompletionStatusEx` 批量收割；
- `Fd()` 外借前排空/序列化，必要时解除 IOCP 关联并重新判断能力；
- 关闭时等待内核不再访问缓冲区；
- 测试注意：同一个 `*os.File` 的 `ReadAt` 受 `readWriteLock` 串行化，不能用它证明并发 IOCP；并发测试应使用独立句柄或可控慢 I/O。

### 8.5 网络和监听器

- 网络继续使用宿主 netpoll，不建立第二套轮询器；
- 共享标准库 `net`/`http` 提供受管监听器代理；
- 宿主保存监听地址、连接路由和当前代际；
- 业务 `net.Listen` 调用经模块上下文识别代际；
- 新连接按路由分配给当前代；旧连接在旧代排空；
- 直接使用原始 syscall 套接字的程序不保证透明代理。

---

## 9. 热更新实现规格

### 9.1 服务注册 API

```go
package myos

type ServiceHandler interface{}

type Service struct {
    Name    string
    Handler ServiceHandler
}

func RegisterService(name string, h ServiceHandler) error
func Ready() error
func Shutdown(ctx context.Context) error
```

宿主维护：

```go
type ProgramTable struct {
    Programs map[string]*ProgramRecord
}

type ProgramRecord struct {
    ID         string
    Generation uint64
    Current    *Module
    Previous   *Module
    RouteVer   uint64
    Inflight   map[uint64]int
}
```

### 9.2 切换算法

```text
Switch(programID, next):
  1. 加锁读取当前记录和 routeVersion
  2. 校验 next 状态 READY、ABI/依赖兼容
  3. 若 next 未就绪，返回错误
  4. 生成新路由快照：current=next，previous=old
  5. 原子发布 routeVersion+1
  6. 旧代标记 DRAINING，停止新调用
  7. 释放锁
```

请求路径：

```text
beginCall(programID):
  读原子路由快照
  对目标代增加 in-flight 引用
  校验路由版本/代状态
  返回目标函数/服务句柄

endCall:
  defer 减少 in-flight；通知排空条件
```

### 9.3 回滚

- 保留旧代处于可服务状态；
- 新代健康检查失败/panic（受管模式）/初始化失败时，原子切回旧代并递增路由版本；
- 旧代已被提交退役后不能直接切回，需重新加载并检查状态兼容；
- 外部事务、消息和文件副作用不自动回滚。

### 9.4 排空

- 停止新调用；
- 等待 in-flight 调用归零；
- 调用模块 `Shutdown`（如注册）；
- 关闭宿主代理监听器/连接；
- 等待 timer/netpoll/异步请求/回调/finalizer；
- 超时返回 `Busy` 或按部署策略有损终止；
- 只有确认资源排空才 `Retired`/`Unloaded`。

### 9.5 受管模式

```go
type SupervisionMode uint8
const (
    SupervisionNative SupervisionMode = iota // 默认原生进程语义
    SupervisionProgram                       // 捕获模块 goroutine panic，标记代际失败
)
```

受管模式不改变模块内 `recover` 语义，不创建每模块进程/线程。默认原生模式下，未恢复 panic/`os.Exit` 终止宿主进程。

---

## 10. 测试与验收

### 10.1 单元测试

- `.myx` 解析：边界、重叠、溢出、截断、错误签名、未知 tag、重复区域；
- 重定位：每种 `R_MYOS_*`、范围溢出、不可写段、未解析导入；
- 包分类：构建标签、`runtime.GOOS`、`syscall`、`unsafe`、导入传播；
- 镜像链接：共享/特化段、符号/导入/导出/元数据；
- Runtime 类型身份：同形不同类型、不同模块、不同区域、宿主类型；
- HostLoader 导入解析/失败注入；
- 异步请求状态机：完成先到、取消、关闭、fd 复用；
- 热更新路由：并发切换、回滚、排空。

### 10.2 P0–P7 门禁

| 门禁 | 测试内容 | 通过条件 |
|---|---|---|
| P0 | 共享区域规范 ABI：goroutine、channel、GC、panic/recover、interface、泛型、reflect、栈增长；同一机器码在 Linux/Windows 运行 | 与同版本原生 Go 对照通过；G/栈/Runtime thunk/GC/抢占正确 |
| P1 | 一次构建/一次链接/一个镜像；共享+特化区域；两宿主选择；大小/时间报告 | 一个 `.myx`、一个镜像、无整份程序复制；共享代码只有一份 |
| P2 | Runtime 注册：多 part moduledata、GC、类型/itab、初始化、抢占、Windows SEH；双版本共存 | 与原生 Go 对照通过；无 GC/栈/抢占/异常错误 |
| P3 | 便携 stdlib ABI、原生 stdlib、宿主导出表、类型布局/错误链 | 两 OS 标准库对照通过；无缺失/错配符号 |
| P4 | 完整纯 Go 语料、OS 专属代码、同一镜像跨 OS | 零源码修改；OS 专属代码原生行为正确；共享代码只有一份 |
| P5 | 热更新：切换、回滚、排空、退役、Busy、双版本类型隔离 | 持续服务测试通过；资源可解释；不创建每模块进程/线程 |
| P6 | 异步文件 I/O：io_uring/IOCP、取消/关闭/短读写/并发、线程/内存 | 语义与同步一致；线程/内存满足约定 |
| P7 | 性能：计算/I/O benchstat、启动/调用/内存、升级回归 | 达到约定比例；P0–P6 回归通过 |

### 10.3 测试程序

```text
testdata/hello           最小 main + init
testdata/goroutine       goroutine/channel/select/map/interface
testdata/generics        泛型/反射/type assertion
testdata/gc              finalizer/大量分配/GC 压力
testdata/panic           defer/panic/recover/子 goroutine
testdata/preempt         GOMAXPROCS=1 无调用循环 + 定时器/GC
testdata/osinfo          runtime.GOOS + build tags + syscall/unsafe
testdata/http            net/http 服务 + 热更新
testdata/file            os.File 异步读写/取消/关闭
testdata/twogen          同模块两代同时加载 + 类型隔离
```

### 10.4 失败注入

- 损坏/截断/重叠/超大镜像；
- 未知重定位、越界、不可写段；
- 缺失/错误 ABI/标准库符号；
- 重复模块 ID/构建 ID；
- init panic/死循环/超时；
- 模块 main panic/`os.Exit`；
- 异步完成先到、取消后迟到、关闭与完成竞态、fd 复用；
- 热更新并发切换、旧代仍被引用、排空超时。

---

## 11. 实施顺序和工作分解

| 阶段 | 文件/任务 | 退出条件 |
|---|---|---|
| 0 | `format` 包、schema、manifest TLV、镜像读写；`myos inspect/verify`；SDK 生成骨架 | 格式解析/校验单元测试通过 |
| 1 | `cmd/compile` canonical/native 模式、Runtime 导入重写、类型身份字段；`cmd/link` 统一镜像模式；最小 HostLoader；P0 原型 | P0/P1 通过 |
| 2 | Runtime `RegisterModule`/多 part moduledata/GC/类型/itab/init/抢占/Windows 异常；P2 | P2 通过 |
| 3 | 便携 stdlib ABI 清单、宿主导出表/thunk、标准库构建校验；P3 | P3 通过 |
| 4 | 完整纯 Go 语料、OS 特化区域、跨 OS 同一镜像；P4 | P4 通过 |
| 5 | `myos` 服务 API、路由/切换/回滚/排空/退役/卸载；P5 | P5 通过 |
| 6 | Linux io_uring、Windows IOCP、异步完成协议；P6 | P6 通过 |
| 7 | 性能、fuzz、安全、升级回归、发布；P7 | P7 通过 |

每个阶段必须提交：代码、单元测试、集成测试、失败注入、文档和门禁报告。核心门禁未通过前，不进入下一阶段。

---

## 12. 关键文件/函数改动清单

| 位置 | 改动 |
|---|---|
| `src/internal/abi/type.go` | `Type` 增加 `ModuleID`/`TypeID`；相关生成/解析代码更新 |
| `src/runtime/symtab.go` | `moduledata` 增加 module ID；`modulesinit` 支持动态 part；`findfunc`/`findmoduledatap` 覆盖全部 part |
| `src/runtime/type.go` | `typesEqual`/`typelinksinit` 使用类型身份；防止跨模块/区域错误去重 |
| `src/runtime/iface.go` | `itabAdd`/itab 查找使用类型身份；动态注册的 itab 安全发布 |
| `src/runtime/proc.go` | `doInit` 可由宿主调用；模块入口 goroutine；模块上下文继承 |
| `src/runtime/signal_windows.go` | 异常路径覆盖所有模块 part，不只看 `firstmoduledata` |
| `src/runtime/myosmodule.go`（新） | 模块注册/初始化/启动/退役/卸载 API |
| `src/cmd/compile/` | `-myos-abi`、Runtime 导入重写、类型身份、便携 ABI 检查 |
| `src/cmd/link/` | `BuildModeMyOSModule`、统一镜像/段/符号/重定位/元数据/宿主导出表 |
| `src/cmd/myos/` | 构建、打包、验签、检查 |
| `src/internal/myos/format/` | 容器/镜像格式实现 |
| `src/internal/myos/build/` | 包分类、构建调度、报告 |
| `src/internal/myos/loader/` | 映射、重定位、导入解析、Runtime 注册 |
| `src/internal/poll/`、`src/os/`、`src/net/` | 异步 I/O、监听器代理 |
| `src/myos/` | 宿主 SDK、服务注册、生命周期 |

---

## 13. 交付判断

本规格书把实现边界定在：

- 一个 `.myx`、一个统一原生镜像；
- 共享业务代码一份机器码；
- 仅 OS 特定源码在镜像内生成 OS 特化代码；
- 宿主按 OS 构建，标准库按 OS 提供；
- 单进程、单 Go Runtime、共享调度/GC/堆；
- 原生机器码，无解释器/VM/指令翻译；
- 热更新、回滚、资源回收和透明异步 I/O 的完整接口与状态机。

实现顺序从 P0/P1 开始：先证明共享区域规范 ABI 和统一镜像加载链，再扩展 Runtime、标准库、热更新和异步 I/O。P0–P3 通过前不冻结 ABI、不宣称完整实现。
