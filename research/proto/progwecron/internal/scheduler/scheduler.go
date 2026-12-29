// Package scheduler 复刻 remind/models/scheduler.py 的 RemindScheduler：
// 周期性轮询到期提醒（notify_time 在 [now-宽限, now] 内且 done=False），
// 向创建者+订阅者发送微信模板消息（活跃用户先发文本），并处理 45015/43101
// 错误码；任一台后续 Save 触发 pre_save 重排，使重复提醒自动进入下一轮。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

const (
	// misfireGraceTime 对应 RemindScheduler.misfire_grace_time = 5*60 秒。
	misfireGraceTime = 5 * time.Minute
	// maxWaitTime 回归兼容 RemindScheduler.MAX_WAIT_TIME：无任务时的兜底睡眠。
	maxWaitTime = time.Hour
	// defaultTemplateID 对应 notify_user_by_id 里写死的 template_id。
	defaultTemplateID = "4Az0yqszw8TBJE9hLhjghZ4aA8HwYXM_VVr62wLnTUo"
	// defaultTimezone 与 WeCron settings.TIME_ZONE 一致。
	defaultTimezone = "Asia/Shanghai"
)

// Scheduler 提醒调度器。零值无效，用 New 构造；字段可改，改后调用 Start。
type Scheduler struct {
	Store      store.Store
	Client     *wechat.Client
	Host       string
	DefaultTZ  string
	TemplateID string

	// Now 注入“当前时刻”（默认 time.Now().UTC()，测试用）。
	Now func() time.Time
	// Logf 日志钩子（nil 则静默）。
	Logf func(format string, args ...interface{})
	// GraceTime 覆盖 misfire 宽限时长（默认 5 分钟）。
	GraceTime time.Duration

	// morningSent 早安消息“每个用户每个本地日期仅发一次”的去重表
	// （值=用户本地日期 YYYY-MM-DD）。仅 morning 协程访问，单消费者无需加锁。
	morningSent map[string]string

	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup
}

// New 构造调度器，绑定 store 与微信客户端。host 为公网根地址（拼提醒详情链接）。
func New(s store.Store, c *wechat.Client, host string) *Scheduler {
	return &Scheduler{
		Store:      s,
		Client:     c,
		Host:       host,
		DefaultTZ:  defaultTimezone,
		TemplateID: defaultTemplateID,
	}
}

// Start 在后台协程启动主循环，直到 ctx 取消。
func (s *Scheduler) Start(ctx context.Context) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.wake = make(chan struct{}, 1)
	s.wg.Add(1)
	go s.loop()
}

// Stop 取消并等待主循环退出。
func (s *Scheduler) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// Kick 立刻唤醒主循环重新轮询。对应 wsgi.py 里 post_save 连接
// scheduler.wakeup()：每次 Remind.save() 后都要调用一次。
func (s *Scheduler) Kick() {
	if s.wake != nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Scheduler) logf(format string, args ...interface{}) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *Scheduler) grace() time.Duration {
	if s.GraceTime > 0 {
		return s.GraceTime
	}
	return misfireGraceTime
}

// maxWait 无任务时的兜底睡眠上限（默认 1 小时；Go 版额外引入，
// 防止漏 Kick 后挂死，与 Python 的 MAX_WAIT_TIME 对齐）。
func (s *Scheduler) maxWait() time.Duration { return maxWaitTime }

// loop 主循环：处理到期提醒 → 计算下次唤醒 → 睡眠（可被 Kick/Stop 打断）。
func (s *Scheduler) loop() {
	defer s.wg.Done()
	for {
		wait := s.processOnce()
		if wait < 0 {
			// 没有下一个任务：等待 Kick，超过 maxWait 兜底再查一次
			s.logf("scheduler: no more jobs, waiting until a job is added")
			wait = s.maxWait()
		} else if wait > s.maxWait() {
			wait = s.maxWait()
		}
		timer := time.NewTimer(wait)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// processOnce 对应 RemindScheduler._process_jobs。返回下次唤醒前的等待时长；
// 负数表示当前没有待办任务（应进入无任务休眠，等 Kick）。
func (s *Scheduler) processOnce() time.Duration {
	nowValue := s.now()
	from := nowValue.Add(-s.grace())

	due, err := s.Store.SearchReminds(from, nowValue)
	if err != nil {
		s.logf("scheduler: search due reminds failed: %v", err)
		return s.maxWait()
	}
	for _, r := range due {
		s.notifyUsers(r, nowValue)
		// Python 在 try/finally 里置 done 并 save；save 的 pre_save 信号
		// 会把重复项重新 scheduling（done 又置回 false）。
		r.Done = true
		if err := s.Store.SaveRemind(r); err != nil {
			s.logf("scheduler: save remind %s failed: %v", r.ID, err)
		}
	}

	next, err := s.Store.NextRemindAfter(from)
	if err != nil {
		if err == store.ErrNotFound {
			return -1
		}
		s.logf("scheduler: query next remind failed: %v", err)
		return s.maxWait()
	}
	if next.NotifyTime == nil {
		return -1
	}
	d := next.NotifyTime.Sub(s.now())
	if d < 0 {
		d = 0
	}
	return d
}

// notifyUsers 复刻 Remind.notify_users()：用 frozenset 对 创建者+订阅者 去重后逐一通知。
func (s *Scheduler) notifyUsers(r *model.Remind, now time.Time) {
	seen := make(map[string]struct{})
	for _, uid := range append([]string{r.Owner}, r.Participants...) {
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		s.notifyUserByID(r, uid, now)
	}
}

// notifyUserByID 复刻 Remind.notify_user_by_id() + send_template_message_async()：
// 活跃用户（48h 内有登录）先发文本，成功即结束；否则发模板消息。
// 处理微信错误码：45015（48h 内回复过但仍无法收到客服消息）→ 把 last_login
// 推到 49 小时前，之后不再走文本；43101（未关注）→ unsubscribe。
func (s *Scheduler) notifyUserByID(r *model.Remind, uid string, now time.Time) {
	ctx := context.Background()
	user, err := s.Store.GetUser(uid)
	if err != nil {
		if err == store.ErrNotFound {
			s.logf("scheduler: User %s is not found, skip sending notification", uid)
		} else {
			s.logf("scheduler: get user %s failed: %v", uid, err)
		}
		return
	}
	name := user.FullName()
	if !user.Subscribe {
		s.logf("scheduler: User %s has unsubscribed, skip sending notification", name)
		return
	}

	params := s.messageParams(r, user, now)
	if params.RawText != "" {
		err = s.Client.SendText(ctx, wechat.TextMessageParams{ToUser: uid, Content: params.RawText})
		if err == nil {
			s.logf("scheduler: Successfully send notification(%s) to user %s in text mode", r.Desc, name)
			return
		}
		var apiErr *wechat.ErrAPI
		if errors.As(err, &apiErr) && apiErr.Code == 45015 {
			t := now.Add(-49 * time.Hour)
			user.LastLogin = &t
			if serr := s.Store.SaveUser(user); serr != nil {
				s.logf("scheduler: failed to save last_login for %s: %v", name, serr)
			}
		} else {
			s.logf("scheduler: Failed to send text notification(%s) to user %s: %v", r.Desc, name, err)
		}
	}

	err = s.Client.SendTemplate(ctx, wechat.TemplateMessageParams{
		ToUser:     uid,
		TemplateID: s.TemplateID,
		URL:        r.AbsoluteURL(s.Host, true),
		TopColor:   "#459ae9",
		Data:       params.Data,
	})
	if err != nil {
		s.logf("scheduler: Failed to send template notification(%s) to user %s: %v", r.Desc, name, err)
		var apiErr *wechat.ErrAPI
		if errors.As(err, &apiErr) && apiErr.Code == 43101 {
			if uerr := s.unsubscribe(user); uerr != nil {
				s.logf("scheduler: unsubscribe user %s failed: %v", name, uerr)
			}
		}
		return
	}
	s.logf("scheduler: Successfully send notification(%s) to user %s in template mode", r.Desc, name)
}

// messageParams 组装模板消息参数（data 与可选的 raw_text）。
// last_login 距今不足 48 小时视为活跃，优先用文本通知。
func (s *Scheduler) messageParams(r *model.Remind, user *model.WechatUser, now time.Time) *SendParams {
	loc := s.loadLocation(user.TimezoneName(s.DefaultTZ))
	title := "\U0001F552 " + r.Title()
	timeStr := r.LocalTimeString(loc, now, "Y/n/d(D) G:i")
	repeatCycle := ""
	if r.HasRepeat() {
		repeatCycle = "\n重复周期：" + r.GetRepeatText()
	}
	data := map[string]map[string]string{
		"first":    {"value": title, "color": "#459ae9"},
		"keyword1": {"value": r.Desc},
		"keyword2": {"value": timeStr},
		"remark":   {"value": "提醒时间：" + r.NatureTimeDefer() + repeatCycle + "\n\n点击详情可编辑本提醒"},
	}
	p := &SendParams{Data: data}
	if user.LastLogin != nil && now.Sub(*user.LastLogin) < 48*time.Hour {
		repeatLine := ""
		if r.HasRepeat() {
			repeatLine = "重复：" + r.GetRepeatText() + "\n"
		}
		p.RawText = fmt.Sprintf(
			"\U0001F552 %s\n\n备注：%s\n时间：%s\n提醒：%s\n%s\n<a href=\"%s\">详情</a>",
			r.Title(), r.Desc, timeStr, r.NatureTimeDefer(), repeatLine, r.AbsoluteURL(s.Host, true))
	}
	return p
}

// SendParams 模板消息参数（data 必填；raw_text 非空时先走客服文本）。
type SendParams struct {
	Data    map[string]map[string]string
	RawText string
}

// unsubscribe 复刻 WechatUser.unsubscribe()：先把订阅置 false；创建的提醒数
// <=100 则连同提醒一起删除用户，否则保存退订状态。
func (s *Scheduler) unsubscribe(user *model.WechatUser) error {
	user.Subscribe = false
	cnt, err := s.Store.CountCreatedReminds(user.OpenID)
	if err != nil {
		return err
	}
	if cnt <= 100 {
		if err := s.Store.DeleteRemindsOfUser(user.OpenID); err != nil {
			return err
		}
		return s.Store.DeleteUser(user.OpenID)
	}
	return s.Store.SaveUser(user)
}

// loadLocation 解析时区名，失败回退 UTC。
func (s *Scheduler) loadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		loc = time.UTC
	}
	return loc
}
