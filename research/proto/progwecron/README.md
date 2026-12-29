# WeCronGo

把 Python 版 **WeCron**（Django 1.8 + DRF 3.6.4 微信提醒助手 + EOS RAM 价格提醒）
完整移植到 Go 的版本。单二进制即可运行：微信消息回调、网页 / REST API、提醒调度器、
EOS RAM 价格检查于一体。

权威 Python 源码位于 `WeCron/WeCron/`，Go 版逐函数复刻其行为（自然语言时间解析、
模板消息、OAuth 登录、eosram 阈值/百分比提醒等）。

## 功能总览

| 入口 | 说明 |
|---|---|
| `/wxhook` | 微信公众号消息回调（签名校验 → 文本/事件分发） |
| `/`、`/reminds/` | 营销首页、提醒 SPA 页面 |
| `/reminds/api/*` | 提醒的增删改查 / 参与二维码 / 分享海报 |
| `/profile/api/*` | 用户资料 |
| `/login/weixin/` | 微信 OAuth 静默登录（网页端） |
| `/eosram/`、`/eosram/api/*` | EOS RAM 价格提醒（阈值 / 百分比 + 充值额度） |
| scheduler | 后台协程：到期提醒轮询，提醒保存后立刻唤醒 |
| checker | 后台协程：每 10 分钟检查 EOS RAM 价格并触发/解除提醒 |
| 早安问候 | 后台协程：按每用户时区/时间每天一次推送今日提醒摘要（morning_greeting.py） |

### 运维子命令

对应 Python 版 WeCron 的 management commands，`wecrongo <子命令>` 直接运行（`serve` 为默认）：

| 子命令 | 对应原版 | 说明 |
|---|---|---|
| `serve`（默认） | wsgi 入口 | 启动 Web 服务；无参数等价 `wecrongo serve` |
| `menu` | `menu.py` | 提交公众号自定义菜单（固定 JSON，含“我的提醒/使用方法/亲友团”） |
| `materials` | `wx_material.py` | 拉取 image 类永久素材清单（自动分页） |
| `sync_history [昵称]` | `sync_history.py` | 把“老账号”的提醒迁移到新账号（昵称+资料全等匹配） |
| `sync_history --since-yesterday` | 同上 | 遍历近两日新关注用户逐个迁移 |
| `update_user` | `update_user.py` | 10 轮抽样向微信核对订阅状态、合并资料；清理取关用户的提醒与账号 |
| `reschedule [YYYY-mm-dd]` | `missing_reschedule.py` | 补调度 notify_time 在指定日期的过期重复提醒（默认今天） |

> 无真实公众号时这些子命令会正常执行到调用微信 API 的那一步并以
> `40013 invalid appid` 报错退出 —— 符合预期。

## 运行环境

- Go ≥ 1.26（模块 `wecrongo`）
- 依赖：`github.com/google/uuid`、`golang.org/x/image`（自动拉取，需网络或模块缓存）

## 快速开始

```bash
# 1. 构建
go build ./...
go build -o wecrongo.exe .

# 说明：构建时会把 WeCron/WeCron/ 下的前端模板 / 静态资源 / 海报素材
# 用 go:embed 内嵌进二进制（见 embed_assets.go），wecrongo.exe 是真正的
# 单文件：部署时只拷贝这一个 exe（配好环境变量）即可，无需再带任何目录。
# 首页 / SPA / 静态资源 / 海报在没有任何源码目录的机器上也能正常渲染。
# 资源解析顺序：启动目录旁存在 WeCron/WeCron（相对 cwd 向上探测）→ 读磁盘
#（开发期改模板即时生效）；探测不到 → 回退读内嵌副本。

# 2. 配置（Windows PowerShell 示例；必填的是 WX_APPID / WX_APPSECRET / WX_SIGN_TOKEN）
$env:WX_APPID     = "wx你的AppID"
$env:WX_APPSECRET = "你的AppSecret"
$env:WX_SIGN_TOKEN= "与公众平台后台一致的自定义Token"
$env:HTTP_HOST    = "https://your.domain.com"   # 公网根地址（拼绝对链接）
$env:WECRON_ADDR  = ":8000"                     # 可选，监听地址，默认 :8000

# 3. 启动
./wecrongo.exe
```

Linux / macOS：

```bash
export WX_APPID=... WX_APPSECRET=... WX_SIGN_TOKEN=... HTTP_HOST=https://your.domain.com
./wecrongo
```

## 环境变量配置表

| 变量 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `WX_APPID` | 是 | 空 | 公众号 AppID |
| `WX_APPSECRET` | 是 | 空 | 公众号 AppSecret |
| `WX_SIGN_TOKEN` | 是 | 空 | 与公众平台“服务器配置”里填写的 Token 一致（curl 校验用） |
| `HTTP_HOST` | 否 | `http://wecron.betacat.io` | 公网根地址，用于拼接“修改/分享/详情”等绝对链接 |
| `TZ` | 否 | `Asia/Shanghai` | 默认时区（提醒与 eosram 都按此解析/展示时间） |
| `DJ_SECRET_KEY` | 否 | 内置占位 | 会话签名密钥（Web 会话 cookie 用），生产请设置随机长串 |
| `DJ_DEBUG` | 否 | 关 | 置任意值（如 `DJ_DEBUG=1`）开启 debug |
| `WECRON_ADDR` | 否 | `:8000` | HTTP 监听地址（WX 回调只能访问 80/443，生产需反代或改此值） |
| `WECRON_DB_PATH` | 否 | `wecron.db` | SQLite 数据库文件路径（纯 Go `modernc.org/sqlite` 驱动，无需 CGO）。设为 `:memory:` 或空 → 内存存储（重启丢失） |
| `WX_TOKEN_CACHE` | 否 | `%TEMP%\wecron_storage`（Windows）/ `/tmp/wecron_storage`（Unix） | access_token 文件缓存路径：token 落盘为 JSON，重启/多进程复用，避免频繁调 `/cgi-bin/token`（对应原版 wechatpy Shove 文件存储） |

> 提示：`WX_APPID`/`WX_APPSECRET` 留空也能启动，但任何调用微信接口的功能（登录、
> 发消息、JS-SDK 签名）会报 `40013 invalid appid`。

## 微信公众号后台配置（上线前必做）

1. **账号**：需要一个**已认证的服务号**（模板消息仅认证服务号可用；本项目的
   提醒/价格提醒都依赖模板消息与 JS-SDK）。
2. **服务器配置**（设置与开发 → 基本配置 → 服务器配置）：
   - **URL**：`https://你的域名/wxhook`（微信只接受 80/443；同上建议反代）
   - **Token**：与 `WX_SIGN_TOKEN` 一致
   - **消息加解密方式**：**明文模式**（代码按 `sha1(token,timestamp,nonce)` 校验 + 明文 XML 解析）
   - **提交**：点击提交后微信会 GET 一次做一致校验（echostr 原样回显即成功）
3. **IP 白名单**：服务器配置页加入你服务器出口公网 IP，否则所有 API 调用报
   `client ip not in whitelist`。
4. **JS 接口安全域名**：加入你的域名（如 `your.domain.com`），`/eosram/` 页面的
   JS-SDK 签名（appId / signature）才有效。
5. **网页授权域名**：加入你的域名 —— `/login/weixin/` 使用 `snsapi_base` 静默授权拿
   openid，返回地址固定为 `当前host + /login/weixin/`。

### 模板消息（进阶）

- **普通提醒**模板：代码写死 `template_id = 4Az0yqszw8TBJE9hLhjghZ4aA8HwYXM_VVr62wLnTUo`，
  data 字段：`first`（标题）、`keyword1`（事件）、`keyword2`（时间）、`remark`（备注+详情）。
- **EOS RAM 提醒**模板：写死 `2piojX2y-fxOFiNeVaLahNItiKaeVaZENnRd1_cpwYQ`，
  data 字段：`first`、`keyword1`（时间）、`keyword2`（内容）、`remark`。

需要在公众号“模板库”选用字段结构一致的模板并取得**相同 ID**（若后台 ID 不同，改
`scheduler.go` 的 `defaultTemplateID` / `checker.go` 的 `eosramTemplateID`）。

## 使用说明（终端用户视角）

### 1. 定时提醒（公众号内直接发文字）

用户关注公众号后，直接用自然语言发消息，例如：

```
明早8点提醒我开会
两个星期后提醒我去复诊
周五晚上提醒我打电话给老妈
每月20号提醒我还信用卡
每天晚上7点半提醒我起床
明天09:30提醒我把报告交上去
下午三点提醒我还小李 200 块钱
```

支持：年月日 / 周几 / 今天明晚 / 几小时后 / 半小时后 / 每小时·每天·每周·每月·每两年周期重复 /
中文数字（“两百三十四”）。解析成功会回一条（时间 / 备注 / 重复 / 修改分享链接）确认。

对话式改造指令不在本项目范围；识别不了会回友好提示并附示例。
发送 `ram` 或 `eos ram` 会返回 EOS RAM 价格提醒入口链接。

### 2. EOS RAM 价格提醒

1. 用户电脑/手机访问 `https://你的域名/eosram/` → 微信静默授权自动登录；
2. 页面添加提醒：
   - **绝对价格**：价格涨过 / 跌破某阈值（单位 EOS/KB）；
   - **百分比波动**：N 小时内涨 / 跌超过 X%；
3. 触发时向用户推送模板消息（源数据来自 `https://eos.greymass.com` 的 v1 API，每 10 分钟
   检查一次，2 小时价格窗口计算基准价）；
4. 每人每类上限 100 条。

**额度机制**（复刻原版）：
- 首次进入自动送 **20 次**提醒额度；
- 邀请新用户（带 `?ref=memo` 的邀请链接）送 **10 次**；
- 充值：向 `bitcoinrocks`（代码常量 `checker.EOSAccount`）转账，**附言 memo 填**你
  `/eosram/` 页面上显示的 memo 号；`1 EOS = 500 次`（0.002 EOS/次），checker 每轮
  `update_recharge_history` 自动对账。

## 架构简图

```
                    ┌────────────────────────────── wecrongo.exe ──────────────────────────────┐
 微信服务器 ──/wxhook──► wxhook.WeChatHook ──handler──► parser / wechat API                     │
 (用户消息/事件)              (签名+XML)                                                       │
                                                                                              │
 浏览器 ──/──► api.Server.Handler()（/reminds /profile /login/weixin /eosram 等）            │
                                                                                              │
 wechat API ──► wechat.Client（token、模板/客服消息、OAuth、JS-SDK）  ▲                        │
 eos.greymass ─► checker.Loop（10min：拉价→触发提醒→对账充值）       │ OnRemindSaved=Kick     │
                                                                scheduler.Loop ←── 到期/Run   │
                                                      SQLiteStore（wecron.db，用户/提醒/eosram/历史） │
                    └─────────────────────────────────────────────────────────────────────────┘
```

## 开发与测试

```bash
go build ./... && go vet ./... && go test ./...
```

包内测试覆盖：`api`（REST/登录/eosram echo·排序·限流·邀请）、`checker`（价格拉取/对账/
触发/解除）、`model`、`parser`（59 条 golden 用例如“明早8点”“每月20号”等）、`scheduler`、
`wxhook`（签名/文本/事件分发）。

无真实公众号时的自检（起服务后）：

```bash
curl "http://127.0.0.1:8000/wxhook?signature=bad&timestamp=1&nonce=2"        # → Welcome to WeCron
curl -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8000/reminds/          # → 200（页面）
curl http://127.0.0.1:8000/eosram/api/                                        # → 401 JSON
```

## 当前限制（部署前务必知晓）

> **持久化已落地**：默认 `WECRON_DB_PATH=wecron.db` 使用 SQLite（`modernc.org/sqlite`，
> 纯 Go 无 CGO）持久化全部用户 / 提醒 / eosram 数据；`access_token` 缓存也已落盘
> （`WX_TOKEN_CACHE`）。只有显式设 `:memory:`/空路径才退化为内存存储。
> **迁移注意**：若此前用内存存储跑过、现在切到 SQLite，属全新空库 —— 用户需重新关注
> 才有资料；`sync_history` 子命令可用于把旧账号数据迁移到新库。

1. **EOS 收款账户写死**为 `bitcoinrocks`（`internal/checker/checker.go` 常量），需改请改源码。
2. **模板消息 ID 写死**（见上），依赖公众号后台能取到相同 ID 的模板。
3. **微信仅回调 80/443**：生产建议用 nginx/Caddy 反代（HTTPS 终止）转发到 `WECRON_ADDR`，
   并把 `HTTP_HOST` 配为 HTTPS 域名。
4. **不支持**：农历日期、连续时间段（如“周一到周五”“11:00-12:00”）、分钟级重复（频率下限受保护）。
5. **多实例**：token 文件缓存无跨进程文件锁（最后写者胜），多实例部署建议仍共享一份缓存路径。

## 目录结构

```
main.go                 # 入口：分派 serve（默认 Web）/ CLI 子命令，装配 config→store→wechat→各服务
embed_assets.go         # go:embed 内嵌 WeCron/WeCron 前端资源（部署单文件的保证）
embed_assets_test.go    # 内嵌资源完整性回归测试（防"另一台机器 / 404"复发）
internal/
  api/                  # REST API、OAuth、页面与静态资源、eosram API/页面
  checker/              # EOS RAM 价格检查 + 提醒触发/解除 + 充值对账
  cli/                  # 运维子命令：menu / materials / sync_history / update_user / reschedule
  config/               # 环境变量配置（DBPath / CachePath 等）
  model/                # 领域模型（Remind/WechatUser/EosramProfile/…）+ pyFloat/FormatDjango/FormatRemindList
  parser/               # 中文自然语言时间解析（LocalParser 移植）
  scheduler/            # 提醒调度器（到期轮询 / Kick 唤醒）+ 早安问候常驻任务（StartMorning）
  store/                # 存储接口 + MemoryStore + SQLiteStore（modernc driver）
  wechat/               # 微信客户端（token/模板/客服消息/JS-SDK）+ FileTokenStore 文件缓存
  wxhook/               # 微信消息入口（签名校验 + 反射式消息分发）
```
