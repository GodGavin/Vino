// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

// This file holds the Chinese half of the built-in help. `help` prints the
// English overview followed by the Chinese overview; `help <command|topic>`
// prints the Chinese page followed by the English page. Keeping the two halves
// in parallel maps (helpPages / helpPagesZH) leaves the English pages (and the
// tests/CI assertions that match them) untouched.

// helpOverviewZH is the Chinese text printed after the English overview.
const helpOverviewZH = `▸ Vino / MyOS 模块控制台 - 快速指南（中文）
  模块按自己的代码运行：持续运行的模块会一直运行，返回的模块就结束了。宿主不会改变模块
  行为；它只负责映射镜像、启动模块、隔离故障，并给每个模块一个自己的虚拟终端。

▸ 屏幕（终端上的全屏控制台）
  0 console   管理命令及其结果（左列；窄终端时占满整行）
  1 mod95     每个模块一个面板：自己的 stdout/stderr、自己的 stdin、自己的滚动位置
  标签页：点击标签即可把键盘焦点切到该面板；当前聚焦的标签高亮。
  徽标：◉ 运行中   ✔ 已退出 N   ✖ 出错   ◦ 空闲   ◌ 已卸载   ▸ 正在输入，▴ N = 已上滚 N 行。
  终端较窄时会自动把控制台和模块面板上下堆叠。
  底部提示栏始终显示按键会进入哪个面板（顶栏也有：keyboard ▸ ...）。

▸ 鼠标
  单击面板或标签     聚焦该面板（之后按键就进入这里）
  在面板内拖动       选择文本（高亮）；松手即把选中内容复制到剪贴板
  拖动分隔线         调整面板大小：console|modules 竖直分隔线，或两个模块面板之间
  双击面板           放大占满整个主体；再次双击（或 Esc / 点其它面板）还原
  在面板上滚轮       上下滚动该面板的历史输出（上滚时标题显示 ▴ N）

▸ 复制 / 粘贴
  拖选               在控制台或任意模块面板里拖选文本，松手即自动复制
  Ctrl+Insert        复制选区（没有选区时复制当前聚焦面板的可见文本）
  Ctrl+Shift+C       同 Ctrl+Insert（终端支持时可用；Ctrl+Insert 总是可用）
  Ctrl+V / Shift+Insert  粘贴到控制台输入行，或粘贴到当前聚焦模块的 stdin
  粘贴到控制台时换行会变成空格；粘贴到模块面板时文本（含换行）原样送入该模块 stdin。
  Linux/macOS 上复制用 OSC 52、粘贴由终端的 bracketed paste 送入；不支持的终端会忽略该转义。

▸ 键盘
  Tab（控制台正在输入时）  补全光标处的词：命令名、镜像/文件路径（load/update）、
                           help 命令/专题名、focus 目标。多个候选时补公共前缀并在控制台日志里列出候选。
  Tab（控制台空行 / 模块面板）  切到下一个面板；Shift+Tab 反向切换；
                           Ctrl+] 在任何位置都能切换。也可以用鼠标点击。
  Esc                 清除文本选区，或在面板放大时还原分栏布局
  控制台聚焦：  输入命令后 Enter 执行；↑/↓ 历史；←/→/Home/End 移动光标；
                Backspace/Delete 编辑；Ctrl+C 清空当前行；Ctrl+L 清屏；
                空行时 Ctrl+D 仅在没有加载模块时退出宿主（有模块加载时会提示如何给模块发 EOF；退出宿主请用 quit）；PageUp/PageDown 滚动日志。
  模块面板聚焦：按键只会送入该模块的 stdin（方向键和 Ctrl+C 也原样送入）；
                Enter 发送换行；Ctrl+D 关闭其 stdin（模块读到 EOF）；
                PageUp/PageDown 滚动该模块的输出。
  行模式（管道输入或 'ctl <脚本>'）：管理输出为纯文本，模块输出前缀为 '[gen N]'；
  用 'input <id> <文本...>' 给模块喂输入，用 'eof <id>' 关闭它的 stdin。

▸ 命令（输入 'help <命令>' 查看详细说明）
  load <image>             把一个模块镜像映射为新的 generation（Ready，尚未运行）
  update <image>           映射新 generation 并设为默认路由
  activate <id> / switch   把某个 generation 设为默认路由
  rollback                 把默认路由切回上一个 generation
  start [id]               在它自己的 goroutine 里运行入口并立即返回
  run [id]                 start + wait：运行到结束并打印结果（全屏控制台里不阻塞命令行）
  wait [id]                等待已启动（或最近一次）运行结束
  input <id> <text...>     给该模块 stdin 发送一行文本
  eof <id>                 关闭该模块 stdin（它读到 EOF）
  list                     generation 列表：id、entry、状态、refs、运行状态、标记
  status                   当前/上一个 generation、命名路由、被 hold 的 generation
  deps [id]                某个 generation 的模块依赖（声明/解析/已加载）
  acquire [id] / release   增加/减少调用者引用
  drain <id>               等待 Draining/Retired 的 generation 引用归零
  retire <id>              退役一个 generation（Ready/Draining/当前默认路由都可；需 refs=0、无路由引用）
  hold <id> / drop <id>    登记/移除宿主侧隐藏的 uintptr 引用
  unload <id>              物理卸载一个 generation（需要时自动先 retire）
  route <sub> ...          命名路由：list | set | switch | rollback | acquire | release | run
  call <id> <sym> [a] [b]  调用模块里任意函数符号（如 myos/mod85.Type）
  focus <gen|console>      移动键盘焦点（等同于点面板或标签）
  clear / cls              清空控制台日志（等同 Ctrl+L）
  echo <text>              向控制台日志打印文本
  sleep <ms>               暂停命令处理一会儿
  help [command|topic]     本指南，或某个命令/专题的详细说明（中英双语）
  quit / exit              离开控制台（宿主随之退出）

▸ 镜像路径：load/update 接受绝对路径、相对当前目录的路径、相对仓库根的路径，以及裸镜像名
  （如 'mod98' 或 'mod98-meta.myx'，在 research/proto/build 下查找）。Tab 可补全；'load ' 后按 Tab
  列出可用镜像。

▸ 专题：generations、keys、mouse、layout、io、modules、routes、refs、unload、copy、complete、faults、help
▸ 演示脚本（demo scripts）：
  research/verify/module-ctl-demo.txt（15 步管理演示）
  research/verify/module-ctl-output-demo.txt（I/O 隔离与故障隔离演示）
`

// helpPagesZH holds the Chinese page for every command and topic.
var helpPagesZH = map[string]string{
	"load": `▸ load - 加载模块镜像为一个新的 generation
  用法 / usage:   load <image>
  把 .myx 镜像映射到内存，校验 manifest/ABI/重定位，并注册一个状态为 Ready 的新 generation；
  此时不执行任何模块代码。<image> 可以是：
    • 裸镜像名：load mod98（或 mod98-meta.myx；在 research/proto/build 下查找）
    • 相对当前目录的路径：load images/mod98-meta.myx
    • 相对仓库根的路径：load research/proto/build/mod98-meta.myx
    • 绝对路径
  在 'load ' 后按 Tab 可列出并补全可用镜像；路径同样可补全。
  只有第一个 generation 会自动成为默认路由；切换用 'update' 或 'activate'，执行用 'start' / 'run'。
  镜像缺失或损坏只在控制台报错，绝不会让宿主崩溃。
  示例 / example: load mod98
           load mod98  ->  start 1  ->  点击 gen 1 面板并输入
           load research/proto/build/mod95-meta.myx
`,
	"update": `▸ update - 加载新的 generation 并设为默认路由
  用法 / usage:   update <image>
  与 load 相同（同样的路径规则和 Tab 补全），然后把默认路由切到新的 generation。
  已加载的 generation 保持加载（可以按 id 运行，之后再退役）。它不会自动运行新代，
  之后用 'run' / 'start' 执行。
  示例 / example: load mod79a  ->  run  ->  update mod79b  ->  run   （运行新的默认路由）
`,
	"activate": `▸ activate / switch - 把某个 generation 设为默认路由
  用法 / usage:   activate <id>        switch <id>
  把默认路由指向 generation <id>；'rollback' 会记住上一个目标。
  旧的默认代在没有其它引用时会变成 Draining。
  示例 / example: activate 2   ->  run    （运行 gen 2 的入口）
`,
	"rollback": `▸ rollback - 把默认路由切回上一个 generation
  用法 / usage:   rollback
  交换 current 与 previous；之后 'run' 会运行恢复的那一代。
  示例 / example: activate 2  ->  rollback  ->  list   （gen 1 又成为 current）
`,
	"start": `▸ start - 在它自己的 goroutine 里运行模块入口
  用法 / usage:   start [id]        （默认：当前 generation）
  在新的 goroutine 中调用该代的入口并立即返回。模块按自己的代码持续运行（等 stdin、循环等），
  宿主不会改变或终止它。它的 stdout/stderr 只出现在自己的面板（行模式加 [gen N] 前缀），
  它的 stdin 就是你聚焦的面板（或用 'input' 喂入）。
  入口返回 / panic / os.Exit() 时，控制台打印 "gen N (...) finished"，面板徽标变为 ✔/✖。
  故障不会让宿主退出。
  示例 / example: load mod98  ->  start 1  ->  点击 gen 1 面板并输入 hello
`,
	"run": `▸ run - 启动并等待一个 generation 结束
  用法 / usage:   run [id]        （默认：当前 generation）
  不带 id 时使用当前默认路由；如果当前没有默认路由（例如把所有 generation 都卸载了），
  会提示 "no current generation"——请显式给出 id，或先 'load' 一个镜像。
  行模式（ctl/脚本/管道输入）下 'run' 启动模块并等待它结束：读 stdin 的模块会被先关闭 stdin
  （EOF），避免脚本死锁。输出：run gen N: <entry>() = <result> 或错误行。
  全屏控制台里 'run' 不会阻塞命令行：它启动模块并打印 "run gen N: started ... (running in
  background)"，结果行 "run gen N: <entry>() = <result>" 在模块结束时自动打印。这样读 stdin 的
  模块（如 mod98）不会让控制台"没反应"：点它的面板输入、按 Ctrl+D（EOF），或执行 'eof N'；
  'wait N' 可查看它是否仍在运行。一次性模块的结果几乎立刻出现。
  示例 / example: load mod95  ->  run 1   （一次性：结果立刻打印）
           load mod98  ->  run 1  ->  点面板输入 hello，Ctrl+D  ->  结果 42
`,
	"wait": `▸ wait - 等待已启动的运行结束
  用法 / usage:   wait [id]        （默认：当前 generation）
  等待该代当前（或最近一次）运行结束并打印结果："wait gen N: <entry>() = <result>"；
  panic/退出请求会打印错误行。
  行模式里等待前会关闭仍打开的模块 stdin（EOF），因此读 stdin 的模块不会让脚本死锁。
  全屏控制台里 'wait' 不会阻塞命令行：模块仍在运行时只打印提示（聚焦它的面板按 Ctrl+D，
  或执行 'eof N'）；结束后 'wait N' 打印结果。
  示例 / example: start 1  ->  input 1 hello  ->  eof 1  ->  wait 1
`,
	"input": `▸ input - 给模块 stdin 发送一行文本
  用法 / usage:   input <generation-id> <text...>
  把 <text> 加换行追加到模块自己的 stdin 队列（模块从 os.Stdin 读到它，与键盘输入完全一样）。
  全屏控制台里你也可以直接点击该模块面板输入（或粘贴）；两者喂的是同一个 stdin。
  示例 / example: input 2 hello world
           -> 读取 stdin 的模块看到 "hello world\n"
`,
	"eof": `▸ eof - 关闭模块 stdin（发送 EOF）
  用法 / usage:   eof <generation-id>
  队列中的输入被读完后，模块从 os.Stdin 的读取会得到 EOF。
  读到 EOF 才返回的模块（如 mod98）会因此返回，其运行结束。
  全屏控制台里聚焦该模块面板并按 Ctrl+D 效果相同。
  示例 / example: input 2 bye  ->  eof 2  ->  wait 2
`,
	"list": `▸ list - 列出所有 generation
  用法 / usage:   list
  列：id、entry、状态（Ready/Active/Draining/Retired）、refs、运行状态
  （running / exited=N / error / -），以及标记（current、route:<name>、held、unmapped）。
  generation = 一次加载得到的模块实例；不同模块、同一模块的不同版本都是不同的 generation。
  'help generations' 解释 generation 与 route 的区别。
  已卸载的 generation 仍保留在列表里（标记 unmapped），但不再有面板或标签；标记列还显示
  "current" 与 "route:<name>"。没有当前 generation 时，标记列就没有 "current"。
  示例 / example: list
`,
	"deps": `▸ deps - 查看某个 generation 的模块依赖
  用法 / usage:   deps [id]            （默认当前 generation）
  列出镜像声明的依赖、要求的 host，以及是否已由已加载模块满足。依赖必须先
  加载；loader 会把模块的导入解析到依赖模块的导出符号；当另一个已加载模块
  仍依赖它时，拒绝卸载被依赖模块（dependency in use）。
  示例：load moddep -> load modapp -> deps 2
`,
	"status": `▸ status - 查看管理器的路由状态
  用法 / usage:   status
  打印 current 与 previous generation、全部命名路由，以及哪些 generation 被 hold
  （宿主侧隐藏的 uintptr 引用）。
`,
	"acquire": `▸ acquire / release - 调用者引用计数
  用法 / usage:   acquire [id]        release [id]     （默认：当前 generation）
  带引用的 generation 不能被退役（"error: generation busy"）。release 减少一个引用。
  'route acquire <name>' / 'route release <name>' 通过命名路由取得/释放引用。
  示例 / example: acquire 1  ->  retire 1   （error: generation busy）  ->  release 1  ->  retire 1
`,
	"drain": `▸ drain - 等待引用排空
  用法 / usage:   drain <generation-id>
  等待一个 Draining（或 Retired）的 generation 引用归零，然后打印 "drained gen N: refs=0"。
  在最后一个调用者释放引用、但可能还有其它调用者在运行时使用。
  如果该代是 Ready 或 Active（当前默认路由），且 refs=0，就没有什么可等的：直接 'retire N' 或
  'unload N'（retire 和 unload 都接受 Ready / Draining / 当前默认路由）。'drain' 只用于
  Draining 代仍有引用在途的情况。
`,
	"retire": `▸ retire - 退役一个 generation
  用法 / usage:   retire <generation-id>
  把该代标记为 Retired，之后可以物理卸载。要求：refs=0、没有命名路由指向它、且尚未 Retired。
  Ready（已加载但从未成为 current）、Draining（已切走）以及当前默认路由都可以直接退役：
  退役当前 generation 会清空默认路由（"default route cleared: no current generation"）；
  之后直到你 'activate <id>' 或 'load <image>' 才会有 current。不需要先准备另一个 generation。
  错误："generation busy"（还有调用者引用 -> 'release N' / 'route release <name>'）、
  "named route %q still points at it"（-> 'route set <name> <other-id>'）、
  "already retired"（-> 'unload N'）。
  'unload <id>' 在需要时会自动先 retire，所以 'retire' 是可选的；想在卸载前观察 Retired 状态
  （或在脚本中）时单独用很方便。
  示例 / example: switch 2  ->  retire 1  ->  unload 1
           retire 1  ->  unload 1     （gen 1 是唯一的/当前的 generation）
`,
	"hold": `▸ hold / drop - 宿主侧隐藏的 uintptr 引用（用于演示）
  用法 / usage:   hold <generation-id>      drop <generation-id>
  登记/移除一个指进该 generation 映射的宿主侧裸 uintptr。被 hold 时，即使已经退役，
  'unload' 也必须拒绝（"module still has references"）：运行时无法证明该引用已消失。
  'drop' 之后才允许物理卸载。这演示了物理卸载的保守安全规则。
`,
	"unload": `▸ unload - 物理卸载一个 generation
  用法 / usage:   unload <generation-id>
  物理卸载该 generation：映射被释放，它的面板和标签立即消失，'list' 保留一条 unmapped 记录
  （它不能再被运行/聚焦；要再用请 'load' 该镜像得到新的 generation）。
  打印 "unload gen N: ok (mapping released)"。
  不需要单独的 'retire' 步骤，也不需要另一个 generation 来接管默认路由：如果该代是 Ready、
  Draining 或当前默认路由，'unload' 会自动先 retire（退役当前代即清空默认路由；之后不带 id 的
  'run'/'start' 会提示 "no current generation"）。只有一个 generation 也能直接卸载：
    load mod98  ->  unload 1        （gen 1 被卸载；控制台回到欢迎卡）
  你可以把每个 generation 逐个卸载；没有任何规则要求必须保留默认 generation。
  被拒绝时（映射恢复，错误行会给出下一步）：
    * 模块 goroutine 仍在运行 -> 先让它结束（'eof N' / 面板里 Ctrl+D / 'wait N'）；
    * 还有调用者引用（refs>0）-> 'release N' 或 'route release <name>'；
    * 命名路由仍指向它 -> 'route set <name> <other-id>'；
    * 有宿主引用（'hold N'）-> 'drop N'；
    * 同一模块更新的 generation（热更新家族，如 mod79a -> mod79b）共享由它持有的
      canonical Go 类型/itab -> 先卸载更新的代（从新到旧）。无关模块互不引用，因此永远不会
      互相阻塞（加载 mod95 与 mod98，卸载 gen 1 而 gen 2 继续加载）。
  示例 / example: load mod98  ->  run 1  ->  unload 1
           load mod95  ->  load mod98  ->  switch 2  ->  unload 1   （gen 2 继续加载）
           load mod98  ->  unload 1  ->  load mod95  ->  unload 2    （全部卸载）
`,
	"route": `▸ route - 命名路由
  用法 / usage:   route list
           route set <name> <generation-id>      （别名：route switch）
           route rollback <name>
           route acquire <name> / route release <name>
           route run <name>
  命名路由让多个 generation 同时承担不同角色（如 api/admin）。'route run <name>' 启动并等待
  该路由指向的 generation 的入口结束。
  示例 / example: route set api 3  ->  route set admin 4  ->  route list  ->  route run api
`,
	"call": `▸ call - 调用模块里的任意函数符号
  用法 / usage:   call <generation-id> <symbol> [a] [b]
  解析 <symbol>（例如 myos/mod85.Type），用两个整数参数调用它并打印整数结果。用于检查模块类型/
  itab，以及演示被拒绝卸载后仍保留的映射依然可用。
  示例 / example: call 5 myos/mod85.Type(0,0)
`,
	"focus": `▸ focus - 移动键盘焦点
  用法 / usage:   focus <generation-id>      focus console
  等同于点那个面板或它的标签：之后的按键进入控制台命令行或该模块的 stdin。
  行模式没有焦点，命令会说明这一点。
  示例 / example: focus 2  ->  输入 hello 回车   （进入 gen 2 的 stdin）
`,
	"clear": `▸ clear / cls - 清空控制台日志
  用法 / usage:   clear        cls
  清空管理控制台面板（回滚内容清掉，命令历史仍可用 ↑/↓ 调出）。控制台聚焦时 Ctrl+L 等效。
  模块面板保留各自的输出；'clear' 只影响控制台。行模式下日志就是进程输出，不会被擦除。
`,
	"echo": `▸ echo - 向控制台日志打印文本
  用法 / usage:   echo <text...>
  作为管理控制台的一行打印出来（脚本中分隔演示段落很方便）。绝不会进入任何模块。
`,
	"sleep": `▸ sleep - 暂停命令处理
  用法 / usage:   sleep <milliseconds>
  在处理下一条命令前等待一会儿（脚本/演示中观察运行中的模块时很有用）。
`,
	"quit": `▸ quit / exit - 离开控制台
  用法 / usage:   quit        exit
  结束管理会话；宿主是因为自己的决定而退出（不是模块结束）。全屏控制台里空命令行上按
  Ctrl+D 效果相同。仍在运行的模块随进程一起结束。
  行模式在脚本结束 / stdin EOF 时也会退出。
`,
	"help": `▸ help - 完整指南与逐命令说明（中英双语）
  用法 / usage:   help              总览（屏幕、鼠标、剪贴板、键盘、命令索引）
           help <command>    单个命令的详细页（如 help input）
           help <topic>      专题：keys、mouse、layout、io、modules、routes、refs、unload、copy、
                             complete、faults、generations
`,
	"keys": `▸ topic: 键盘参考
  全局        在模块面板（或空的控制台）里 Tab 切换面板；Shift+Tab / Ctrl+] 在任何位置切换
               Esc 清除选区，或还原放大的面板
  控制台      输入时 Tab 补全命令 / 镜像路径 / help 主题 / focus 目标
               Enter 执行 • ↑/↓ 历史 • ←/→/Home/End 光标 • Backspace/Delete 编辑
               Ctrl+C 清行 • Ctrl+L 清屏 • Ctrl+D（空行）退出
               Ctrl+V / Shift+Insert 粘贴 • Ctrl+Insert / Ctrl+Shift+C 复制选区（或面板文本）
               PageUp/PageDown 滚动控制台日志
  模块面板    可打印字符 + 方向键 + Ctrl+C 都送入该模块 stdin
               Enter 发送换行 • Ctrl+D 关闭其 stdin（EOF）• Tab 切换面板
               Ctrl+V / Shift+Insert 粘贴到该模块 stdin • PageUp/PageDown 滚动其输出
  行模式      没有按键交互；用 input/eof/start/wait 和脚本命令
`,
	"mouse": `▸ topic: 鼠标参考
  单击面板或标签      聚焦它；聚焦面板有高亮边框 + ▸ typing
  单击标签            等同于点面板（缩放的界面也能用标签切换）
  在面板内拖动        选择两个单元格之间的文本（反色蓝高亮）；松手即把选中内容复制到剪贴板，
                      底部显示 "copied N chars"
  双击面板/标签       把该面板放大占满主体；再次双击还原
  拖动分隔线          console 与 modules 之间：调整控制台宽度（堆叠布局下是高度）；
                      两个模块面板之间：调整各自高度
  在面板上滚轮        上下滚动该面板的历史输出；标题里的 ▴ N 显示已上滚的行数
  脚本/管道（行模式）没有鼠标事件；用 input/eof 和 start/wait。
`,
	"copy": `▸ topic: 复制与粘贴
  用鼠标选择：在控制台日志或某个模块面板里按下并拖动；被选中的单元格高亮。松开按键即把选中文本
  复制到系统剪贴板（Windows 剪贴板；Linux/macOS 通过 OSC 52），底部显示 "copied N chars"。
  Esc 或任意按键/点击都会清除高亮。
  键盘：
    Ctrl+Insert  或 Ctrl+Shift+C    复制选区；没有选区时复制当前聚焦面板的可见文本
                                    （控制台日志或模块输出）
    Ctrl+V       或 Shift+Insert    粘贴：聚焦控制台时粘贴到命令行（换行变成空格）；
                                    聚焦模块面板时粘贴到该模块 stdin（保留换行）
  Windows 上按键走控制台原始按键事件，所以无需 QuickEdit 也能复制/粘贴。Linux/macOS 上复制用
  OSC 52 终端转义，粘贴由终端的 bracketed paste（模式 2004）送入。不支持 OSC 52 的终端会忽略复制。
`,
	"complete": `▸ topic: Tab 补全
  在控制台（输入行非空时）按 Tab 补全光标处的词：
    • 第一个词        命令名：lo<Tab> -> load；un<Tab> -> unload
    • load/update     镜像与文件路径：mod<Tab> 列出 mod95-meta.myx 等镜像；
                      research/proto/b<Tab> -> research/proto/build/；load <Tab> 列出全部镜像
                      （裸名、相对当前目录或仓库根的路径、目录名都可补全）
    • help            命令与专题名：help un<Tab> -> help unload
    • focus           'console' 与 generation id
  唯一候选会完整补全（文件/命令后自动加空格）。多个候选时补最长公共前缀，并在控制台日志里以
  "• ..." 提示行列出；继续输入可缩小范围，或再按 Tab。空控制台行（或模块面板里）按 Tab 是切换
  面板；Shift+Tab / Ctrl+] 始终切换。
`,
	"generations": `▸ topic: generation 与 route（gen N 是什么、route 是什么）
  generation（gen N）= 一次加载的模块实例。每次 'load <image>' 映射镜像并创建一个新的 generation，
  有它自己的 id、入口、状态、引用、虚拟终端和运行记录。不同模块、以及同一模块的不同版本都是
  不同的 generation：
    load mod98   -> gen 1（mod98）
    load mod95   -> gen 2（mod95）          （另一个模块）
    load mod98   -> gen 3（mod98 再次加载）  （同一模块，新的 generation）
  route = 指向某个 generation 的名字：
    默认路由 = "current" generation。不带 id 的 'run'/'start' 使用它；'activate'/'switch <id>'
               切换它，'rollback' 回退，'update <image>' 加载新代并设为 current。
    命名路由 = 'route set api 3'、'route set admin 4' 等；可同时服务多个角色/版本；
               'route run api' 运行该名字指向的 generation。
  状态：Ready（已加载，尚未成为 current）-> Active（current 或被路由）-> Draining（已切走）->
  Retired（可被卸载）。'unload <id>' 物理卸载一个 generation（映射释放，面板/标签消失，
  'list' 保留 unmapped）。'unload' 会在需要时先自动 retire，因此你不需要先用另一个 generation
  接管默认路由：'load mod98' -> 'unload 1' 在 gen 1 是当前（也是唯一）generation 时同样可行——
  退役当前 generation 只是清空默认路由（之后没有 current，直到你 'activate' 一个或再次 'load'；
  不带 id 的 'run'/'start' 会提示 "no current generation"）。你可以把每个 generation 都卸载：
  控制台会回到欢迎卡。
  'retire <id>' 接受 Ready、Draining 和当前默认路由；只有仍在引用（先用 'release'/'route
  release'）或命名路由仍指向它（先 'route set <name> <other-id>'）时才会被拒。
  无关模块互不阻塞；同一个热更新家族（同一模块，如 mod79a -> mod79b）共享 canonical 类型，
  因此要从新到旧卸载。
  另见：'help list'、'help status'、'help route'、'help unload'、'help retire'。
`,
	"layout": `▸ topic: 布局
  宽终端（>= 88 列）：控制台在左，模块面板在右侧纵向堆叠。
  窄终端：控制台在上，模块面板在下。控制台为空时显示欢迎卡。
  徽标：◉ 运行中 • ✔ 已退出 N • ✖ 出错 • ◦ 空闲 • ◌ 已卸载；聚焦面板显示 ▸ typing。
  模块多到放不下时，多出的面板隐藏在 "+N more" 行后面；可通过标签或放大来聚焦它们。
`,
	"io": `▸ topic: 模块 I/O 隔离
  每个 generation 有自己的虚拟终端：自己的 stdin 队列和自己的输出日志。
  * 模块写 os.Stdout/os.Stderr 只出现在它自己的面板（行模式加 [gen N] 前缀）。
  * 管理控制台的输出只出现在控制台面板。
  * 按键只进入聚焦面板：控制台 -> 命令行；模块面板 -> 该模块 stdin。
  * 多个模块可并发运行、各自等待自己的输入，互不影响。
  模块创建的 goroutine 继承它的虚拟终端。
  模块自己打开的文件（os.Open、net 等）是普通 OS 文件，不经过路由。
`,
	"modules": `▸ topic: 模块运行语义
  start/run 在模块自己的 goroutine 上调用入口；宿主从不改变模块做什么。循环或读 stdin 的模块
  会一直运行；返回的模块就结束了。模块里的 os.Exit(code) 会被拦截并报告：
  "module requested exit (code N): ignored"（宿主继续运行）。
  模块 panic 被隔离为 "module panic: ..."。
  运行中的模块不能被物理卸载（goroutine 仍引用映射）；先让它结束（如 'eof <id>' 或面板里
  Ctrl+D），再卸载。'unload <id>' 会在需要时自动先 retire；卸载当前（或唯一）generation 也没问题，
  只是清空默认路由。每个 generation 都能卸载——控制台回到欢迎卡，然后可以加载新的镜像。
`,
	"routes": `▸ topic: 命名路由
  路由把名字指向 generation，让多个版本同时服务不同角色：
  route set api 3 • route set admin 4 • route run api • route rollback api。
  'route acquire/release' 通过路由持有引用。'rollback'（不带参数）回滚默认路由。
`,
	"refs": `▸ topic: 引用、drain、retire
  acquire 增加调用者引用；'retire' 和 'unload' 要求 refs=0（否则 "error: generation busy" /
  "refs=N: release ... first"）。'drain' 等待 refs 归零。'release' 减少引用。引用在仍有人使用
  该 generation 时保护它不被退役。
  retire 接受 Ready、Draining 和当前默认路由（退役当前代即清空默认路由；之后直到你 activate/load
  一个才有 current）。其它阻止条件只有调用者引用和仍指向它的命名路由。
  'unload' 在需要时先自动 retire，所以不需要单独的 switch/retire 步骤。你可以卸载每个 generation；
  没有任何规则强制保留默认 generation。
`,
	"faults": `▸ topic: 故障隔离
  * 模块调用 os.Exit：被拦截，只对该 generation 报一个错误。
  * 模块 panic：由宿主恢复，报告为 "module panic: ..."。
  * 模块永久阻塞：只有该模块在等待；控制台和其它模块照常工作。
  * 镜像路径错误 / 镜像损坏：在控制台报错；宿主继续运行。
  * 运行 'ctl research/verify/module-ctl-output-demo.txt' 可看到 mod95/mod98/mod96/mod97 的实际效果。
`,
}
