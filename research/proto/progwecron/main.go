// WeCronGo 的统一入口（作为 MyOS 模块时由 myos/wecron.Run 调用）：默认启动 Web 服务（serve），
// 也可运行运维子命令，完整对应 Python 版 WeCron 的 management commands：
//
//	wecrongo                         # 等价 wecrongo serve
//	wecrongo serve                   # Web：/wxhook 回调 + /reminds /profile /eosram /login/weixin/
//	                                 #   + 提醒调度器 + 早安问候 + EOS RAM 价格检查
//	wecrongo menu                     # 配置公众号自定义菜单（menu.py）
//	wecrongo materials                # 拉取图片素材清单（wx_material.py）
//	wecrongo sync_history [昵称]      # 老账号提醒迁移（sync_history.py）
//	wecrongo sync_history --since-yesterday
//	wecrongo update_user              # 订阅状态抽样对账 + 清理（update_user.py）
//	wecrongo reschedule [YYYY-mm-dd]  # 补调度到期的重复提醒（missing_reschedule.py）
package wecron

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"myos/wecron/internal/api"
	"myos/wecron/internal/checker"
	"myos/wecron/internal/cli"
	"myos/wecron/internal/config"
	"myos/wecron/internal/model"
	"myos/wecron/internal/scheduler"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
	"myos/wecron/internal/wxhook"
)

// listenAddr 返回监听地址；环境变量 WECRON_ADDR 可覆盖，默认 :8000
//（对应 wecron/settings.py 里常见开发端口）。
func listenAddr() string {
	if v := os.Getenv("WECRON_ADDR"); v != "" {
		return v
	}
	return ":8000"
}

// Run 是模块入口：默认启动 Web 服务（serve）。运维子命令可用环境变量
// WECRON_ARGS（如 "menu"、"sync_history --since-yesterday"）指定；未设置时
// 忽略宿主传给模块的 os.Args（那是宿主自己的命令行）。
func Run() int {
	cfg := config.Default()
	var args []string
	if v := strings.TrimSpace(os.Getenv("WECRON_ARGS")); v != "" {
		args = strings.Fields(v)
	}
	// 无参数或 serve → Web 服务；其余交给运维子命令。
	if len(args) > 0 && args[0] != "serve" {
		return runCLI(cfg, args)
	}
	runServe(cfg)
	return 0
}

// newClient 构造带文件缓存 token 的微信客户端（access_token 落盘，复刻
// wechatpy Shove 文件存储，跨进程/重启复用）。
func newClient(cfg *config.Config) *wechat.Client {
	client := wechat.NewClient(cfg.AppID, cfg.AppSecret, http.DefaultClient)
	client.SetTokenStore(wechat.NewFileTokenStore(cfg.CachePath()))
	return client
}

// newStore 按 DBPath 打开 SQLite 持久化存储；:memory:/空/打开失败回退内存并警告。
func newStore(cfg *config.Config) store.Store {
	if cfg.DBPath == "" || cfg.DBPath == ":memory:" {
		log.Printf("注意：DBPath=%q 使用内存存储，重启后数据丢失", cfg.DBPath)
		return store.NewMemoryStore()
	}
	st, err := store.NewSQLiteStore(cfg.DBPath)
	if err != nil {
		log.Printf("警告：SQLite 打开 %q 失败（%v），回退内存存储", cfg.DBPath, err)
		return store.NewMemoryStore()
	}
	log.Printf("SQLite 持久化：%s", cfg.DBPath)
	return st
}

// usage 打印支持的命令清单。
func usage() {
	fmt.Fprintf(os.Stderr, `用法: wecrongo <子命令> [参数]

子命令:
  serve [默认]                启动 Web 服务（微信回调 / API / 前端 / 调度器）
  menu                        提交公众号自定义菜单
  materials                   拉取图片素材清单
  sync_history [昵称]         老账号提醒迁移（昵称，或 --since-yesterday）
  update_user                 抽样核对订阅状态并清理取关用户/提醒
  reschedule [YYYY-mm-dd]     补调度到期的重复提醒（默认今天）

环境变量: WX_APPID WX_APPSECRET WX_SIGN_TOKEN HTTP_HOST TZ WECRON_DB_PATH
          WX_TOKEN_CACHE WECRON_ADDR DJ_SECRET_KEY DJ_DEBUG
`)
}

// runCLI 分发运维子命令；返回进程退出码（未知命令或用法错误 → 2，失败 → 1）。
func runCLI(cfg *config.Config, args []string) int {
	name := args[0]
	rest := args[1:]
	c := &cli.CLI{
		Store:     newStore(cfg),
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		DefaultTZ: cfg.TimeZone,
	}
	ctx := context.Background()

	var err error
	switch name {
	case "menu":
		c.Client = newClient(cfg)
		err = c.Menu(ctx)
	case "materials":
		c.Client = newClient(cfg)
		err = c.Materials(ctx)
	case "sync_history":
		err = c.SyncHistory(ctx, rest)
	case "update_user":
		c.Client = newClient(cfg)
		err = c.UpdateUser(ctx)
	case "reschedule":
		err = c.Reschedule(ctx, rest)
	default:
		log.Printf("未知子命令: %s", name)
		usage()
		return 2
	}
	if err != nil {
		log.Printf("%s 失败: %v", name, err)
		return 1
	}
	return 0
}

// runServe 装配并运行主 Web 服务（对应 Python wsgi 入口 + checkPrice Command
// + remind/scheduler 的 post_save 信号：保存提醒后 Kick 唤醒调度器）。
func runServe(cfg *config.Config) {
	log.Printf("WeCronGo 启动: host=%s tz=%s debug=%t", cfg.HostName, cfg.TimeZone, cfg.Debug)

	st := newStore(cfg)
	client := newClient(cfg)

	// 提醒调度器：轮询到期提醒，Remind.save() 后由 Kick 唤醒重排。
	sched := scheduler.New(st, client, cfg.HostName)
	if cfg.TimeZone != "" {
		sched.DefaultTZ = cfg.TimeZone
	}
	sched.Logf = log.Printf

	// 内嵌前端资源兜底：磁盘上探测不到 WeCron/WeCron 时（例如只把 exe 拷贝到
	// 别的机器），页面 / 静态 / 海报素材从二进制内嵌的副本读取，避免 404。
	api.SetEmbeddedAssets(embeddedAssets())

	// 主 Web 服务：wecron/urls.py 中除 wxhook 外的全部路由。
	srv := api.New(st, client, cfg.HostName, cfg.TimeZone, cfg.SecretKey)
	srv.Logf = log.Printf
	srv.OnRemindSaved = func(*model.Remind) { sched.Kick() }

	// 微信消息回调入口：^wxhook$，绕签名校验（wxhook/views.py WeiXinHook）。
	hook := wxhook.NewWeChatHook(wxhook.NewHandler(st, client, cfg), cfg.SignToken)

	// EOS RAM 价格检查：复刻 eosram/management/commands/checkPrice.py。
	ramChecker := checker.New(st, client, cfg.HostName)
	ramChecker.Logf = log.Printf

	// 信号驱动的上下文：Ctrl+C / SIGTERM 触发优雅停机。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sched.Start(ctx)
	sched.StartMorning(ctx) // 早安问候常驻任务（morning_greeting.py 语义）
	go ramChecker.Loop(ctx)

	// 路由：/wxhook 精确匹配微信回调，其余全部交给 api.Server 的 mux。
	mux := http.NewServeMux()
	mux.Handle("/wxhook", hook)
	mux.Handle("/", srv.Handler())

	httpSrv := &http.Server{
		Addr:              listenAddr(),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("HTTP 监听 %s", httpSrv.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Printf("收到退出信号，正在关闭…")
	case err := <-errCh:
		log.Printf("HTTP 服务异常退出: %v", err)
	}

	// 优雅停机：调度器与 checker 随 ctx 退出，等待其主循环收尾。
	sched.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	stop()
	log.Printf("WeCronGo 已退出")
}
