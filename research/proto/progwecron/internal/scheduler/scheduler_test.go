package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// fixedNow 固定“当前时刻”（UTC），与 store 的 Now 注入一致，保证调度确定性。
func fixedNow() time.Time { return time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC) }

// recordedReq 记录一次微信 API 请求。
type recordedReq struct {
	path string
	body string
}

// fakeWechat 记录所有请求，可按路径注入微信错误码。
type fakeWechat struct {
	mu   sync.Mutex
	reqs []recordedReq
	errs map[string]*wechat.ErrAPI
}

func (f *fakeWechat) Do(req *http.Request) (*http.Response, error) {
	b := []byte(nil)
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		b = raw
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, recordedReq{path: req.URL.Path, body: string(b)})
	e := f.errs[req.URL.Path]
	f.mu.Unlock()
	if e != nil {
		return jsonResp(e), nil
	}
	if req.URL.Path == "/cgi-bin/token" {
		return jsonResp(map[string]interface{}{"access_token": "tok123", "expires_in": 7200}), nil
	}
	return jsonResp(struct{}{}), nil
}

func (f *fakeWechat) called(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if r.path == path {
			return true
		}
	}
	return false
}

func (f *fakeWechat) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.reqs {
		if r.path == path {
			n++
		}
	}
	return n
}

func (f *fakeWechat) anyBody(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if strings.Contains(r.body, sub) {
			return true
		}
	}
	return false
}

func jsonResp(v interface{}) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: 200, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(b)),
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
}

const customSendPath = "/cgi-bin/message/custom/send"
const templateSendPath = "/cgi-bin/message/template/send"

// newTestScheduler 组装带固定时钟的调度器与记录型微信客户端。
func newTestScheduler(t *testing.T, fake *fakeWechat) (*Scheduler, *store.MemoryStore, *wechat.Client) {
	t.Helper()
	s := store.NewMemoryStore()
	now := fixedNow()
	s.Now = func() time.Time { return now }
	c := wechat.NewClient("appid", "secret", fake)
	sch := New(s, c, "http://wecron.betacat.io")
	sch.Now = func() time.Time { return now }
	sch.Logf = t.Logf
	return sch, s, c
}

// seedUser 预置用户：默认已订阅、时区上海、48h 内活跃。
func (s *Scheduler) seedUser(store store.Store, openid string, mutate func(*model.WechatUser)) {
	now := fixedNow()
	l := now.Add(-time.Hour)
	u := &model.WechatUser{
		OpenID:    openid,
		Subscribe: true,
		Nickname:  ptr("UserName"),
		Timezone:  "Asia/Shanghai",
		LastLogin: &l,
	}
	if mutate != nil {
		mutate(u)
	}
	store.SaveUser(u)
}

func ptr(s string) *string { return &s }

// dueRemind 构造一条 notify_time 恰好在固定时刻的“到期”提醒（无重复，保存不会被重排）。
func dueRemind() *model.Remind {
	return &model.Remind{
		Time:  fixedNow(),
		Owner: "owner",
		Event: "开会",
		Desc:  "开会讨论需求",
	}
}

func TestProcessDueSendsTextWhenActive(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedUser(s, "owner", nil)
	r := dueRemind()
	s.SaveRemind(r)

	wait := sch.processOnce()

	// 活跃用户优先走文本客服消息，且成功后不再发模板
	if !fake.called(customSendPath) {
		t.Error("应发送客服文本消息")
	}
	if fake.called(templateSendPath) {
		t.Error("文本成功时不应再发模板消息")
	}
	body := ""
	for _, rr := range fake.reqs {
		if rr.path == customSendPath {
			body = rr.body
		}
	}
	for _, want := range []string{`"msgtype":"text"`, "开会", "开会讨论需求", "时间：2026/8/27(周四) 20:00", "详情", "wecron.betacat.io/reminds/#/"} {
		if !strings.Contains(body, want) {
			t.Errorf("客服消息应包含 %q，实际:\n%s", want, body)
		}
	}
	// 发送后标记 done，无下一个任务 → 返回负数
	got, _ := s.GetRemind(r.ID)
	if !got.Done {
		t.Error("发送后应标记 done=true")
	}
	if wait >= 0 {
		t.Errorf("无下一个任务应返回负数，实际 %v", wait)
	}
}

func TestProcessTextButNotifiedBefore(t *testing.T) {
	// 用户 48h+ 未活跃：不发文本，只发模板；本地时间用用户时区格式化
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedUser(s, "owner", func(u *model.WechatUser) {
		l := fixedNow().Add(-50 * time.Hour)
		u.LastLogin = &l
	})
	s.SaveRemind(dueRemind())

	sch.processOnce()

	if fake.called(customSendPath) {
		t.Error("不活跃用户不应发送文本消息")
	}
	if !fake.called(templateSendPath) {
		t.Error("应发送模板消息")
	}
	body := ""
	for _, rr := range fake.reqs {
		if rr.path == templateSendPath {
			body = rr.body
		}
	}
	if !strings.Contains(body, "template_id") || !strings.Contains(body, "#459ae9") {
		t.Errorf("模板消息字段异常:\n%s", body)
	}
	if !strings.Contains(body, "开会讨论需求") {
		t.Errorf("模板 keyword1 应含 desc: %s", body)
	}
}

func TestProcess45015FallsBackToTemplate(t *testing.T) {
	fake := &fakeWechat{errs: map[string]*wechat.ErrAPI{
		customSendPath: {Code: 45015, Message: "response in time out"},
	}}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedUser(s, "owner", nil)
	s.SaveRemind(dueRemind())

	sch.processOnce()

	if !fake.called(templateSendPath) {
		t.Error("45015 后应回退发送模板消息")
	}
	// 45015 → last_login 被推到 49 小时前，用户不再处于 48h 活跃窗口
	u, _ := s.GetUser("owner")
	want := fixedNow().Add(-49 * time.Hour)
	if u.LastLogin == nil || !u.LastLogin.Equal(want) {
		t.Errorf("last_login=%v 期望 %v", u.LastLogin, want)
	}
}

func TestProcess43101UnsubscribesUser(t *testing.T) {
	fake := &fakeWechat{errs: map[string]*wechat.ErrAPI{
		templateSendPath: {Code: 43101, Message: "user not subscribed"},
	}}
	sch, s, _ := newTestScheduler(t, fake)
	// 用户需处于模板消息分支：48h+ 没活跃（不发文本）
	sch.seedUser(s, "owner", func(u *model.WechatUser) {
		l := fixedNow().Add(-50 * time.Hour)
		u.LastLogin = &l
	})
	r := dueRemind()
	s.SaveRemind(r)

	sch.processOnce()

	// 模板消息返回 43101 → 用户退订；用户数 <=100 时把用户连同其创建的提醒整删
	if _, err := s.GetUser("owner"); err != store.ErrNotFound {
		t.Errorf("43101 后用户应被删除，实际 err=%v", err)
	}
	// 复刻 Python：unsubscribe() 删掉提醒后，_process_jobs 末尾 r.save()
	// 会把它重新 INSERT 回来（done=True 尘埃落定）。
	got, err := s.GetRemind(r.ID)
	if err != nil {
		t.Fatalf("回存后的提醒应仍存在，实际 err=%v", err)
	}
	if !got.Done {
		t.Error("回存后的提醒应标记 done=true")
	}
}

func TestProcessSkipsUnsubscribedUser(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedUser(s, "owner", func(u *model.WechatUser) {
		u.Subscribe = false
	})
	s.SaveRemind(dueRemind())

	sch.processOnce()

	if fake.called(customSendPath) || fake.called(templateSendPath) {
		t.Error("未订阅用户不应收到任何通知")
	}
}

func TestProcessSendsToParticipantsOnce(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	sch.seedUser(s, "owner", nil)
	sch.seedUser(s, "p1", nil)
	r := dueRemind()
	r.Participants = []string{"p1", "owner"} // owner 既创建又重复参与，应去重
	s.SaveRemind(r)

	sch.processOnce()

	if n := fake.count(customSendPath); n != 2 {
		t.Errorf("应给 owner+p1 发 2 条文本，实际 %d", n)
	}
}

func TestProcessNextWake(t *testing.T) {
	fake := &fakeWechat{}
	sch, s, _ := newTestScheduler(t, fake)
	// 一条两小时后到期的提醒：processOnce 应返回约 2 小时的正等待时长
	s.SaveRemind(&model.Remind{
		Time:  fixedNow().Add(2 * time.Hour),
		Owner: "owner",
		Event: "未来事件",
	})
	wait := sch.processOnce()
	if wait <= 0 || wait > 3*time.Hour {
		t.Errorf("下次唤醒应约 2 小时，实际 %v", wait)
	}
}

func TestSchedulerStartStop(t *testing.T) {
	fake := &fakeWechat{}
	sch, _, _ := newTestScheduler(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	sch.Start(ctx)
	done := make(chan struct{})
	go func() { sch.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 应在 2 秒内退出")
	}
	cancel()
}

func TestSchedulerKickWakesIdleLoop(t *testing.T) {
	// 无任务时循环应休眠；Kick 之后应立即再轮询（这里只验证不阻塞、能正常退出）。
	fake := &fakeWechat{}
	sch, _, _ := newTestScheduler(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	sch.Start(ctx)
	sch.Kick()
	sch.Kick() // 非阻塞，通道带缓冲，不 panic 即视为通过
	time.Sleep(20 * time.Millisecond)
	sch.Stop()
	cancel()
}

func TestMessageParamsRawText(t *testing.T) {
	fake := &fakeWechat{}
	sch, _, _ := newTestScheduler(t, fake)
	now := fixedNow()

	active := &model.WechatUser{OpenID: "a", Nickname: ptr("A"), Timezone: "Asia/Shanghai"}
	l := now.Add(-time.Hour)
	active.LastLogin = &l
	r := dueRemind()
	p := sch.messageParams(r, active, now)
	if p.RawText == "" {
		t.Fatal("活跃用户应生成 raw_text")
	}
	for _, want := range []string{"开会", "开会讨论需求", "时间：2026/8/27(周四) 20:00", "提醒：准时", "<a href=\"", "详情</a>"} {
		if !strings.Contains(p.RawText, want) {
			t.Errorf("raw_text 应包含 %q，实际:\n%s", want, p.RawText)
		}
	}
	if !strings.Contains(p.Data["first"]["value"], "\U0001F552") {
		t.Errorf("模板 first 应以时钟表情开头: %q", p.Data["first"]["value"])
	}

	inactive := &model.WechatUser{OpenID: "b", Nickname: ptr("B"), Timezone: "Asia/Shanghai"}
	l2 := now.Add(-50 * time.Hour)
	inactive.LastLogin = &l2
	p2 := sch.messageParams(r, inactive, now)
	if p2.RawText != "" {
		t.Error("48h+ 未活跃用户不应生成 raw_text")
	}
}
