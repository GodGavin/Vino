package scheduler

import (
	"strings"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// morningNow 固定时刻：2026-08-27 08:00 UTC（=上海 16:00）。
// 用这个时刻便于构造“上海本地 08:00 整”的场景：上海 = UTC+8 → UTC 00:00。
func morningNow() time.Time { return time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC) }

// seedMorningUser 预置“上海时区、已订阅、48h 活跃、问候时间 08:00”用户。
func (s *Scheduler) seedMorningUser(store store.Store, openid string, mutate func(*model.WechatUser)) {
	l := morningNow().Add(-time.Hour)
	u := &model.WechatUser{
		OpenID:          openid,
		Subscribe:       true,
		Nickname:        ptr("小王"),
		Timezone:        "Asia/Shanghai",
		MorningGreeting: "08:00",
		LastLogin:       &l,
	}
	if mutate != nil {
		mutate(u)
	}
	store.SaveUser(u)
}

// morningRemind 造一条“今天”（上海本地日期 2026-08-27）09:00 的提醒，notify 尚未到。
func morningRemind() *model.Remind {
	// 上海 09:00 = UTC 01:00。
	return &model.Remind{
		Time:  time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC),
		Owner: "o1",
		Event: "晨会",
		Desc:  "站点晨会",
	}
}

// morningRun 在固定“现在”跑一轮，注入 now。
func (s *Scheduler) morningRun(now time.Time) int {
	s.Now = func() time.Time { return now }
	return s.runMorning(now)
}

func TestMorningTriggersAtGreetingTime(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "o1", nil)
	r := morningRemind()
	s.SaveRemind(r)

	// 上海本地 08:00（UTC 00:00）整点——触发。
	if n := sch.morningRun(morningNow()); n != 1 {
		t.Fatalf("08:00 应发送 1 条，实际 %d", n)
	}
	if !fake.called(customSendPath) {
		t.Fatal("应调用客服文本发送")
	}
	body := ""
	for _, rr := range fake.reqs {
		if rr.path == customSendPath {
			body = rr.body
		}
	}
	for _, want := range []string{"早上好小王", "你今天的提醒有", "晨会", "早报设置", "wecron.betacat.io/reminds/#/"} {
		if !strings.Contains(body, want) {
			t.Errorf("早安文本应包含 %q，实际:\n%s", want, body)
		}
	}
}

func TestMorningNoSendOutsideWindow(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "o1", nil)
	s.SaveRemind(morningRemind())

	// 08:01（UTC 00:01）→ 不是整点，不应发。
	if n := sch.morningRun(morningNow().Add(time.Minute)); n != 0 {
		t.Errorf("08:01 不应发送，实际 %d", n)
	}
	if fake.called(customSendPath) {
		t.Error("非问候时刻不应发送")
	}
}

func TestMorningDedupeSameDay(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "o1", nil)
	s.SaveRemind(morningRemind())

	if n := sch.morningRun(morningNow()); n != 1 {
		t.Fatalf("首次应发送，实际 %d", n)
	}
	// 同一天再次运行（仍在 08:00 那一分钟）→ 不发。
	if n := sch.morningRun(morningNow()); n != 0 {
		t.Errorf("同一天第二次不应发送，实际 %d", n)
	}
	if fake.count(customSendPath) > 1 {
		t.Error("同一天只能发送一次")
	}
}

func TestMorningAllPastSkips(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "o1", nil)
	// 提醒时间 07:00（UTC 前一日 23:00）——问候时已过去 → for/else 不发。
	past := &model.Remind{
		Time:  time.Date(2026, 8, 26, 23, 0, 0, 0, time.UTC),
		Owner: "o1",
		Event: "早过",
	}
	s.SaveRemind(past)

	if n := sch.morningRun(morningNow()); n != 0 {
		t.Errorf("全部已过时应跳过，实际 %d", n)
	}
	if fake.called(customSendPath) {
		t.Error("全部已过时不应发送")
	}
}

func TestMorning45015SetsLastLogin(t *testing.T) {
	fake := &fakeWechat{errs: map[string]*wechat.ErrAPI{
		customSendPath: {Code: 45015, Message: "response in time out"},
	}}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "o1", nil)
	s.SaveRemind(morningRemind())

	if n := sch.morningRun(morningNow()); n != 0 {
		t.Errorf("45015 发送失败不应计数，实际 %d", n)
	}
	u, _ := s.GetUser("o1")
	exp := morningNow().Add(-48 * time.Hour)
	if u.LastLogin == nil || !u.LastLogin.Equal(exp) {
		t.Errorf("45015 后 last_login=%v 期望 %v", u.LastLogin, exp)
	}
}

func TestMorningSkipsInactiveOrUnsubscribed(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedMorningUser(s, "active", nil)
	s.SaveRemind(&model.Remind{Time: time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC), Owner: "active", Event: "晨会"})
	sch.seedMorningUser(s, "inactive", func(u *model.WechatUser) {
		l := morningNow().Add(-50 * time.Hour)
		u.LastLogin = &l
	})
	s.SaveRemind(&model.Remind{Time: time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC), Owner: "inactive", Event: "晨会"})
	sch.seedMorningUser(s, "unsub", func(u *model.WechatUser) {
		u.Subscribe = false
	})
	s.SaveRemind(&model.Remind{Time: time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC), Owner: "unsub", Event: "晨会"})

	// 只有 active 应收到。
	if n := sch.morningRun(morningNow()); n != 1 {
		t.Errorf("只应给 active 发送，实际 %d", n)
	}
}

func TestMorningHMMMFormat(t *testing.T) {
	// "08:00" 与 "08:00:30" 都应解析为 8:00。
	h, m, ok := parseMorningTime("08:00")
	if !ok || h != 8 || m != 0 {
		t.Errorf("08:00 → (%d,%d,%v)", h, m, ok)
	}
	h2, m2, ok2 := parseMorningTime("08:00:30")
	if !ok2 || h2 != 8 || m2 != 0 {
		t.Errorf("08:00:30 → (%d,%d,%v)", h2, m2, ok2)
	}
	if _, _, ok := parseMorningTime(""); ok {
		t.Error("空串应解析失败")
	}
}
