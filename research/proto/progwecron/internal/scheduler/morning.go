package scheduler

import (
	"context"
	"errors"
	"strings"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// StartMorning 启动早安问候后台协程：复刻 morning_greeting.py 的常驻 cron，
// 每分钟检查一次；每个用户在“各自时区 / 各自 morning_greeting 时间”的当天
// 只发一次（比原版 cron 单点更完整：登录页个性化语义即每个用户一个提醒点）。
// 与 Start 共享同一 WaitGroup，Stop 会一并等待。
func (s *Scheduler) StartMorning(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runMorning(s.now())
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runMorning(s.now())
			}
		}
	}()
}

// runMorning 执行一轮早安检查，返回本轮发送条数（测试断言用）。
// 语义（复刻 morning_greeting.py）：
//  1. 列出所有用户，逐个解析 morning_greeting（"15:04:05" 与 "15:04" 双格式）；
//  2. 过滤：已订阅 && 48h 内有登录 && 配置了问候时间；
//  3. 本地时间（用户时区）恰好到问候时刻才处理；同一天只发一次；
//  4. 取用户“今天”的提醒（创建+参与，按 time 升序）；
//  5. for/else：仅当存在至少一条 r.Time 在 now+5min 之后才发送，全部已过则跳过；
//  6. 渲染 FormatRemindList 并发送客服文本；45015 → last_login 置 now-48h。
func (s *Scheduler) runMorning(now time.Time) int {
	if s.morningSent == nil {
		s.morningSent = make(map[string]string)
	}
	users, err := s.Store.ListUsers()
	if err != nil {
		s.logf("morning: list users failed: %v", err)
		return 0
	}
	sent := 0
	for _, u := range users {
		hh, mm, ok := parseMorningTime(u.MorningGreeting)
		if !ok {
			continue
		}
		if !u.Subscribe {
			continue
		}
		if u.LastLogin == nil || now.Sub(*u.LastLogin) >= 48*time.Hour {
			continue
		}
		loc := s.loadLocation(u.TimezoneName(s.DefaultTZ))
		local := now.In(loc)
		if local.Hour() != hh || local.Minute() != mm {
			continue
		}
		day := local.Format("2006-01-02")
		if s.morningSent[u.OpenID] == day {
			continue
		}
		if s.sendMorning(u, now, loc, day) {
			s.morningSent[u.OpenID] = day
			sent++
		}
	}
	return sent
}

// parseMorningTime 解析问候时刻（"15:04:05" 与 "15:04" 双格式）。
// Python TimeField 存储 HH:MM:SS；用户设置接口允许只写 HH:MM。
func parseMorningTime(greeting string) (hour, minute int, ok bool) {
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.Parse(layout, greeting); err == nil {
			return t.Hour(), t.Minute(), true
		}
	}
	return 0, 0, false
}

// sendMorning 渲染并发送一条落中用户（含“早报设置”链接）。返回是否发送成功。
func (s *Scheduler) sendMorning(u *model.WechatUser, now time.Time, loc *time.Location, day string) bool {
	ctx := context.Background()
	reminds, err := s.Store.TimeReminds(u.OpenID)
	if err != nil {
		s.logf("morning: time reminds for %s failed: %v", u.OpenID, err)
		return false
	}
	var today []*model.Remind
	for _, r := range reminds {
		if store.SameDay(r.Time, now, loc) {
			today = append(today, r)
		}
	}
	// for/else：全部提醒都已过期（无一条在 now+5min 之后）→ 不发。
	hasUpcoming := false
	for _, r := range today {
		if r.Time.After(now.Add(5 * time.Minute)) {
			hasUpcoming = true
			break
		}
	}
	if !hasUpcoming {
		return false
	}
	list := model.FormatRemindList(today, false, loc, now, s.Host)
	if len(list) == 0 {
		return false
	}
	content := "/:sun早上好" + u.FullName() + ", 你今天的提醒有:\n\n" +
		strings.Join(list, "\n") +
		"\n\n<a href=\"" + strings.TrimRight(s.Host, "/") + "/reminds/#/settings\">早报设置</a>"
	if err := s.Client.SendText(ctx, wechat.TextMessageParams{ToUser: u.OpenID, Content: content}); err != nil {
		var apiErr *wechat.ErrAPI
		if errors.As(err, &apiErr) && apiErr.Code == 45015 {
			// 与 morning_greeting.py 一致：推 48 小时 —— 下次不再满足“48h 内活跃”。
			t := now.Add(-48 * time.Hour)
			u.LastLogin = &t
			if serr := s.Store.SaveUser(u); serr != nil {
				s.logf("morning: save last_login for %s failed: %v", u.OpenID, serr)
			}
		} else {
			s.logf("morning: send greeting to %s failed: %v", u.OpenID, err)
		}
		return false
	}
	s.logf("morning: greeting sent to %s (%s)", u.OpenID, day)
	return true
}
