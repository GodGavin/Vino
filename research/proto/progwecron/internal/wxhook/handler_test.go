package wxhook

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

// fixedNow 固定“当前时刻”（UTC），对应 Python 测试的 timezone.now() 打桩。
func fixedNow() time.Time { return time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC) }

// fakeDoer 本地处理微信 API 请求（无需真实网络），按 URL.Path 分发。
type fakeDoer struct {
	mu     sync.Mutex
	onPath map[string]func(*http.Request) (*http.Response, error)
	sent   []string // 记录 /cgi-bin/message/custom/send 的请求体
}

func (f *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.sent = append(f.sent, "") // 占位，仅 custom/send 分支真正记录
	f.mu.Unlock()
	if fn, ok := f.onPath[req.URL.Path]; ok {
		return fn(req)
	}
	return &http.Response{
		StatusCode: 404, Status: "404 Not Found",
		Body: io.NopCloser(strings.NewReader("")), Header: http.Header{},
	}, nil
}

func (f *fakeDoer) sentContains(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sent {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func jsonResponse(v interface{}) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: 200, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(b)),
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
}

func emptyBodyResponse() *http.Response {
	return &http.Response{
		StatusCode: 200, Status: "200 OK",
		Body: io.NopCloser(bytes.NewReader(nil)), Header: http.Header{},
	}
}

// newEnv 构造带 fake 微信客户端与内存 store 的 Handler。
// 返回 (Handler, Store, fakeDoer, Client)。
func newEnv(t *testing.T) (*Handler, *store.MemoryStore, *fakeDoer, *wechat.Client) {
	t.Helper()
	var fake *fakeDoer
	fake = &fakeDoer{
		onPath: map[string]func(*http.Request) (*http.Response, error){
			"/cgi-bin/token": func(*http.Request) (*http.Response, error) {
				return jsonResponse(map[string]interface{}{"access_token": "1234567890", "expires_in": 7200}), nil
			},
			"/cgi-bin/user/info": func(r *http.Request) (*http.Response, error) {
				return jsonResponse(wechat.UserInfo{
					Subscribe:     1,
					OpenID:        r.URL.Query().Get("openid"),
					Nickname:      "UserName",
					SubscribeTime: 1500000000,
					Sex:           1,
				}), nil
			},
			"/cgi-bin/message/custom/send": func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				fake.mu.Lock()
				fake.sent[len(fake.sent)-1] = string(b)
				fake.mu.Unlock()
				return jsonResponse(struct{}{}), nil
			},
			"/cgi-bin/media/get": func(*http.Request) (*http.Response, error) {
				return emptyBodyResponse(), nil // speech_to_text 下载空内容
			},
			"/cgi-bin/media/voice/addvoicetorecofortext": func(*http.Request) (*http.Response, error) {
				return jsonResponse(struct{}{}), nil
			},
			"/cgi-bin/media/voice/queryrecoresultfortext": func(*http.Request) (*http.Response, error) {
				return jsonResponse(map[string]interface{}{"result": ""}), nil
			},
		},
	}
	c := wechat.NewClient("123", "secret", fake)
	s := store.NewMemoryStore()
	h := &Handler{
		Store:     s,
		Client:    c,
		Host:      "http://wecron.betacat.io",
		DefaultTZ: "Asia/Shanghai",
		UtcNow:    fixedNow,
		Logf:      t.Logf,
	}
	return h, s, fake, c
}

func strPtr(s string) *string { return &s }

// seedUser 预置用户（默认未订阅、时区 Shanghai）。
func seedUser(s store.Store, openid string, mutate func(*model.WechatUser)) *model.WechatUser {
	u := &model.WechatUser{
		OpenID:   openid,
		Nickname: strPtr("UserName"),
		Timezone: "Asia/Shanghai",
	}
	if mutate != nil {
		mutate(u)
	}
	s.SaveUser(u)
	return u
}

// handleXML 解析并处理一条微信推送，返回回复 XML。
func handleXML(t *testing.T, h *Handler, body string) string {
	t.Helper()
	msg, err := wechat.ParseMessage(body)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	return h.handleMessage(context.Background(), msg)
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("期望响应包含 %q，实际:\n%s", want, got)
	}
}

func assertNotContains(t *testing.T, got, want string) {
	t.Helper()
	if strings.Contains(got, want) {
		t.Errorf("期望响应不包含 %q，实际:\n%s", want, got)
	}
}

// ---------- XML 构造 ----------

func textMsgFor(openid, content string) string {
	return `<xml>
<ToUserName><![CDATA[toUser]]></ToUserName>
<FromUserName><![CDATA[` + openid + `]]></FromUserName>
<CreateTime>1348831860</CreateTime>
<MsgType><![CDATA[text]]></MsgType>
<Content><![CDATA[` + content + `]]></Content>
<MsgId>12345678901234561</MsgId>
</xml>`
}

func voiceMsg(openid, mediaID, recognition string) string {
	rec := ""
	if recognition != "" {
		rec = "<Recognition><![CDATA[" + recognition + "]]></Recognition>\n"
	}
	return `<xml>
<ToUserName><![CDATA[toUser]]></ToUserName>
<FromUserName><![CDATA[` + openid + `]]></FromUserName>
<CreateTime>1357290913</CreateTime>
<MsgType><![CDATA[voice]]></MsgType>
<MediaId><![CDATA[` + mediaID + `]]></MediaId>
<Format><![CDATA[Format]]></Format>
` + rec + `<MsgId>12345678901234564</MsgId>
</xml>`
}

func eventMsg(openid, event, eventKey string) string {
	add := ""
	if eventKey != "" {
		add = "<EventKey><![CDATA[" + eventKey + "]]></EventKey>\n<Ticket><![CDATA[TICKET]]></Ticket>\n"
	}
	return `<xml>
<ToUserName><![CDATA[toUser]]></ToUserName>
<FromUserName><![CDATA[` + openid + `]]></FromUserName>
<CreateTime>123456789</CreateTime>
<MsgType><![CDATA[event]]></MsgType>
<Event><![CDATA[` + event + `]]></Event>
` + add + `</xml>`
}

// ---------- 消息处理测试 ----------

func TestTextCreateRemind(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, textMsgFor("FromUser", "提醒我明天上午十点开会"))
	assertContains(t, resp, "时间:")
	assertNotContains(t, resp, "重复:")

	rs, _ := s.RemindsCreated("FromUser")
	if len(rs) != 1 {
		t.Fatalf("期望保存 1 条提醒，实际 %d", len(rs))
	}
	if rs[0].Event != "开会" {
		t.Errorf("event=%q 期望 开会", rs[0].Event)
	}
	want := time.Date(2026, 8, 28, 2, 0, 0, 0, time.UTC) // 上海 10:00 == UTC 02:00
	if !rs[0].Time.Equal(want) {
		t.Errorf("time=%v 期望 %v", rs[0].Time, want)
	}
}

func TestRepeatText(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, textMsgFor("FromUser", "每月20号提醒我还信用卡"))
	assertContains(t, resp, "时间:")
	assertContains(t, resp, "重复:")
	assertContains(t, resp, "每月")
}

func TestTextPastTime(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, textMsgFor("FromUser", "2026年1月1号下午三点提醒我开会"))
	assertContains(t, resp, "已经过去了")
}

func TestTextUnparseable(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, textMsgFor("FromUser", "哈哈哈哈哈哈"))
	assertContains(t, resp, "理解不了您刚才所说的话")
}

func TestTextEosRam(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	for _, content := range []string{"EOS RAM", "eosram", "ram", "RAM", "Eos  Ram"} {
		resp := handleXML(t, h, textMsgFor("FromUser", content))
		assertContains(t, resp, "EOS Ram价格提醒")
	}
}

func TestVoiceWithRecognition(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, voiceMsg("FromUser", "media_id", "提醒我明天上午十点开会"))
	assertContains(t, resp, "时间:")

	rs, _ := s.RemindsCreated("FromUser")
	if len(rs) != 1 {
		t.Fatalf("期望保存 1 条提醒，实际 %d", len(rs))
	}
	if rs[0].MediaID != "media_id" {
		t.Errorf("media_id=%q 期望 media_id", rs[0].MediaID)
	}
}

func TestVoiceRecognitionLowRate(t *testing.T) {
	// 识别文本无法被解析 → 带 media_id 的“识别出来的是”回退
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, voiceMsg("FromUser", "media_id", "哈哈哈哈哈哈"))
	assertContains(t, resp, "识别出来的是")
}

func TestVoiceSpeechToTextEmpty(t *testing.T) {
	// 无 recognition，媒体下载为空 → “抽风了”
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, voiceMsg("FromUser", "media_id", ""))
	assertContains(t, resp, "抽风")
}

func TestUnknownMessageTypes(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	image := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>1357290913</CreateTime><MsgType><![CDATA[image]]></MsgType><PicUrl><![CDATA[this is a url]]></PicUrl><MediaId><![CDATA[media_id]]></MediaId><MsgId>1</MsgId></xml>`
	video := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>1357290913</CreateTime><MsgType><![CDATA[video]]></MsgType><MediaId><![CDATA[media_id]]></MediaId><ThumbMediaId><![CDATA[thumb_media_id]]></ThumbMediaId><MsgId>2</MsgId></xml>`
	shortvideo := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>1357290913</CreateTime><MsgType><![CDATA[shortvideo]]></MsgType><MediaId><![CDATA[media_id]]></MediaId><ThumbMediaId><![CDATA[thumb]]></ThumbMediaId><MsgId>3</MsgId></xml>`
	link := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>1351776360</CreateTime><MsgType><![CDATA[link]]></MsgType><Title><![CDATA[公众平台官网链接]]></Title><Description><![CDATA[公众平台官网链接]]></Description><Url><![CDATA[url]]></Url><MsgId>4</MsgId></xml>`

	for _, body := range []string{image, video, shortvideo, link} {
		resp := handleXML(t, h, body)
		assertContains(t, resp, "如需设置提醒")
	}
}

func TestLocationMessage(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	body := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>1351776360</CreateTime><MsgType><![CDATA[location]]></MsgType><Location_X>23.134521</Location_X><Location_Y>113.358803</Location_Y><Scale>20</Scale><Label><![CDATA[位置信息]]></Label><MsgId>5</MsgId></xml>`
	resp := handleXML(t, h, body)
	assertContains(t, resp, "基于地理位置的提醒")
}

func TestSubscribeEvent(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, eventMsg("FromUser", "subscribe", ""))
	assertContains(t, resp, "直接输入文字或者语音就可以快速创建提醒")

	u, err := s.GetUser("FromUser")
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if !u.Subscribe {
		t.Error("subscribe 事件后 subscribe 应为 true")
	}
}

func TestSubscribeScanEvent(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, eventMsg("FromUser", "subscribe", "qrscene_1832456703"))
	assertNotContains(t, resp, "直接输入文字或者语音就可以快速创建提醒") // 欢迎语走客服消息，不在回复里
	assertContains(t, resp, "处理不了的scene id呢")

	u, _ := s.GetUser("FromUser")
	if !u.Subscribe {
		t.Error("扫码关注后 subscribe 应为 true")
	}
}

func TestScanSceneJoinsRemind(t *testing.T) {
	h, s, fake, _ := newEnv(t)
	now := fixedNow()
	// 提醒创建者：48 小时内登录过且开了订阅通知
	seedUser(s, "owner", func(u *model.WechatUser) {
		l := now.Add(-time.Hour)
		u.LastLogin = &l
		u.Subscribe = true
		u.NotifySubscription = true
	})
	seedUser(s, "FromUser", nil)
	r := &model.Remind{Time: now.Add(time.Hour), Owner: "owner", Event: "集体会议"}
	if err := s.SaveRemind(r); err != nil {
		t.Fatalf("SaveRemind: %v", err)
	}

	resp := handleXML(t, h, eventMsg("FromUser", "SCAN", r.ID))
	assertContains(t, resp, "时间:") // handle_text(remind)

	got, _ := s.GetRemind(r.ID)
	if !got.HasParticipant("FromUser") {
		t.Error("扫码后 FromUser 应成为参与者")
	}
	if !fake.sentContains("订阅了你的提醒") {
		t.Error("创建者应收到订阅通知")
	}
}

func TestUnsubscribeEvent(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	resp := handleXML(t, h, eventMsg("FromUser", "unsubscribe", ""))
	if _, err := s.GetUser("FromUser"); err != store.ErrNotFound {
		t.Errorf("退订后用户应被删除，实际 err=%v", err)
	}
	assertContains(t, resp, "Bye")
}

func TestLocationEvent(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	body := `<xml><ToUserName><![CDATA[toUser]]></ToUserName><FromUserName><![CDATA[FromUser]]></FromUserName><CreateTime>123456789</CreateTime><MsgType><![CDATA[event]]></MsgType><Event><![CDATA[LOCATION]]></Event><Latitude>23.137466</Latitude><Longitude>113.352425</Longitude></xml>`
	resp := handleXML(t, h, body)
	assertContains(t, resp, "基于地理位置的提醒")
}

func TestClickToday(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	// 无提醒 → 今天没有
	empty := handleXML(t, h, eventMsg("FromUser", "CLICK", "time_remind_today"))
	assertContains(t, empty, "今天没有提醒")

	// 加一条今天(UTC 日期)的提醒
	s.SaveRemind(&model.Remind{
		Time:  time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC), // Shanghai 09:00
		Owner: "FromUser",
		Event: "睡觉",
	})
	resp := handleXML(t, h, eventMsg("FromUser", "CLICK", "time_remind_today"))
	assertContains(t, resp, "睡觉")
	assertContains(t, resp, "9:00") // G:i 无前导零
}

func TestClickTomorrow(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)

	empty := handleXML(t, h, eventMsg("FromUser", "CLICK", "time_remind_tomorrow"))
	assertContains(t, empty, "明天还没有提醒")

	s.SaveRemind(&model.Remind{
		Time:  time.Date(2026, 8, 28, 9, 30, 0, 0, time.UTC), // Shanghai 17:30
		Owner: "FromUser",
		Event: "开会",
	})
	resp := handleXML(t, h, eventMsg("FromUser", "CLICK", "time_remind_tomorrow"))
	assertContains(t, resp, "开会")
	assertContains(t, resp, "17:30")
}

func TestClickShowsParticipantReminds(t *testing.T) {
	// 参与者（非创建者）的“今天”列表应包含其参与的提醒
	h, s, _, _ := newEnv(t)
	seedUser(s, "owner", nil)
	seedUser(s, "FromUser", nil)
	s.SaveRemind(&model.Remind{
		Time:         time.Date(2026, 8, 27, 2, 0, 0, 0, time.UTC),
		Owner:        "owner",
		Event:        "吃饭",
		Participants: []string{"FromUser"},
	})

	resp := handleXML(t, h, eventMsg("FromUser", "CLICK", "time_remind_today"))
	assertContains(t, resp, "吃饭")
	assertContains(t, resp, "10:00") // Shanghai 10:00
}

func TestGetUserFromAPI(t *testing.T) {
	// 用户不存在 → 调 GET /cgi-bin/user/info 建模（含 last_login/subscribe_time epoch→UTC）
	h, s, _, _ := newEnv(t)

	resp := handleXML(t, h, textMsgFor("NewUser", "提醒我明天上午十点开会"))
	assertContains(t, resp, "时间:")

	u, err := s.GetUser("NewUser")
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if !u.Subscribe {
		t.Error("GetUser subscribe=1 应映射为 true")
	}
	if u.MorningGreeting != "08:00" {
		t.Errorf("morning_greeting=%q 期望 08:00", u.MorningGreeting)
	}
	if !u.NotifySubscription {
		t.Error("notify_subscription 默认应为 true")
	}
	if u.FullName() != "UserName" {
		t.Errorf("fullname=%q 期望 UserName", u.FullName())
	}
	want := time.Unix(1500000000, 0).UTC()
	if u.SubscribeTime == nil || !u.SubscribeTime.Equal(want) {
		t.Errorf("subscribe_time=%v 期望 %v", u.SubscribeTime, want)
	}
	if u.LastLogin == nil || !u.LastLogin.Equal(fixedNow()) {
		t.Errorf("last_login=%v 期望 %v", u.LastLogin, fixedNow())
	}
}
