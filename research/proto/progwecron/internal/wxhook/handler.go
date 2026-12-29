// Package wxhook 移植 WeCron 的 wxhook 消息处理：签名校验、webhook 入口
// 与 message_handler 的反射式分发。依赖通过 Handler 注入（Store/Client/时区），
// 每个消息一个 msgHandler，避免共享可变状态。
package wxhook

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"myos/wecron/internal/config"
	"myos/wecron/internal/model"
	"myos/wecron/internal/parser"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// Handler 协调消息处理所需的依赖。
type Handler struct {
	Store  store.Store
	Client *wechat.Client
	// Host 对应 settings.HOST_NAME，拼接分享/修改链接。
	Host string
	// DefaultTZ 默认时区，settings.TIME_ZONE；用户未设置或时区名非法时回退。
	DefaultTZ string

	// UtcNow 返回“当前时刻”（UTC）。默认 time.Now().UTC()，测试可注入固定时间。
	UtcNow func() time.Time
	// Logf 可选日志钩子，默认 log.Printf。
	Logf func(format string, args ...interface{})
}

// NewHandler 便捷构造。
func NewHandler(s store.Store, c *wechat.Client, cfg *config.Config) *Handler {
	return &Handler{
		Store:     s,
		Client:    c,
		Host:      cfg.HostName,
		DefaultTZ: cfg.TimeZone,
	}
}

func (h *Handler) utcNow() time.Time {
	if h.UtcNow != nil {
		return h.UtcNow()
	}
	return time.Now().UTC()
}

func (h *Handler) logf(format string, args ...interface{}) {
	if h.Logf != nil {
		h.Logf(format, args...)
	} else {
		log.Printf(format, args...)
	}
}

// msgHandler 一次消息处理的现场。
type msgHandler struct {
	h    *Handler
	msg  *wechat.Message
	user *model.WechatUser
	ctx  context.Context
	loc  *time.Location
}

// handleMessage 入口，对应 WechatMessage(msg).handle()。
func (h *Handler) handleMessage(ctx context.Context, msg *wechat.Message) string {
	user, err := h.getOrFetch(ctx, msg.Source)
	if err != nil {
		// 原版此处微信拉起 get_or_fetch 失败会 500；这里记录后返回空（微信会重试推送）。
		h.logf("wxhook: get_or_fetch '%s' failed: %v", msg.Source, err)
		return ""
	}
	m := &msgHandler{h: h, msg: msg, user: user, ctx: ctx}
	m.activateTimezone()
	return m.handle()
}

// getOrFetch 对应 UserManager.get_or_fetch：
// 存在则更新 last_login 并保存；否则调微信 GET /cgi-bin/user/info 并建模。
func (h *Handler) getOrFetch(ctx context.Context, openid string) (*model.WechatUser, error) {
	u, err := h.Store.GetUser(openid)
	if err == nil {
		now := h.utcNow()
		u.LastLogin = &now
		h.Store.SaveUser(u)
		return u, nil
	}
	if err != store.ErrNotFound {
		return nil, err
	}
	info, err := h.Client.GetUser(ctx, openid)
	if err != nil {
		return nil, err
	}
	u = userFromInfo(info, h.utcNow(), h.DefaultTZ)
	if u.OpenID == "" {
		u.OpenID = openid
	}
	if err := h.Store.SaveUser(u); err != nil {
		return nil, err
	}
	return u, nil
}

// userFromInfo 复刻 amend_model_params：subscribe_time epoch→UTC、
// subscribe int→bool、last_login=now、滤掉空字符串字段与新用户默认值。
func userFromInfo(info *wechat.UserInfo, now time.Time, defaultTZ string) *model.WechatUser {
	u := &model.WechatUser{
		OpenID:            info.OpenID,
		Subscribe:         info.Subscribe != 0,
		MorningGreeting:   "08:00",
		NotifySubscription: true, // 默认：提醒被订阅时通知创建者
		Timezone:          defaultTZ,
		LastLogin:         &now,
	}
	if info.SubscribeTime != 0 {
		t := time.Unix(info.SubscribeTime, 0).UTC()
		u.SubscribeTime = &t
	}
	u.Sex = intPtr(info.Sex)
	u.GroupID = intPtr(info.GroupID)
	u.Nickname = strPtrIfNotEmpty(info.Nickname)
	u.City = strPtrIfNotEmpty(info.City)
	u.Country = strPtrIfNotEmpty(info.Country)
	u.Province = strPtrIfNotEmpty(info.Province)
	u.Language = strPtrIfNotEmpty(info.Language)
	u.HeadImgURL = strPtrIfNotEmpty(info.HeadImgURL)
	u.Remark = strPtrIfNotEmpty(info.Remark)
	return u
}

func intPtr(v int) *int { return &v }

func strPtrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// activateTimezone 对应 user.activate_timezone()。
func (m *msgHandler) activateTimezone() {
	if loc, err := time.LoadLocation(m.user.TimezoneName(m.h.DefaultTZ)); err == nil {
		m.loc = loc
		return
	}
	m.loc = time.UTC
}

// parseLoc 返回解析所依赖的“本机时区”（对应 local_parser.py 的
// settings.TIME_ZONE，即 self.now = timezone.localtime()）。
func (h *Handler) parseLoc() *time.Location {
	if loc, err := time.LoadLocation(h.DefaultTZ); err == nil {
		return loc
	}
	return time.UTC
}

// event 复刻 getattr(message, 'event', '')。
func (m *msgHandler) event() string { return m.msg.Event }

// textReply 复刻 self.text_reply：截到 800 个字符（按 rune，微信限制 2048 字节）。
func (m *msgHandler) textReply(s string) string {
	r := []rune(s)
	if len(r) > 800 {
		s = string(r[:800])
	}
	return m.msg.TextReply(s)
}

// jsonMsg 复刻 self.json_msg：pretty-print 原始 XML 数据。
func (m *msgHandler) jsonMsg() string {
	b, _ := json.MarshalIndent(m.msg.Raw, "", "  ")
	return string(b)
}

// handle 复刻 WechatMessage.handle()：按类型反射分发。
func (m *msgHandler) handle() string {
	m.h.logf("Get a %s %s from %s", m.event(), m.msg.Type, m.user.FullName())
	switch strings.ToLower(m.msg.Type) {
	case "text":
		return m.handleText(nil)
	case "voice":
		return m.handleVoice()
	case "event":
		return m.handleEvent()
	case "location":
		return m.handleLocation()
	default:
		return m.handleUnknown()
	}
}

// handleEvent 复刻 handle_event()：按事件名反射分发。
func (m *msgHandler) handleEvent() string {
	switch strings.ToLower(m.event()) {
	case "subscribe":
		// 带 ticket+event_key 的 subscribe 是扫码关注，走 handle_subscribe_scan_event。
		if m.msg.Ticket != "" && m.msg.EventKey != "" {
			return m.handleSubscribeScanEvent()
		}
		return m.handleSubscribeEvent()
	case "scan": // handle_scan_event = handle_subscribe_scan_event
		return m.handleSubscribeScanEvent()
	case "unsubscribe":
		return m.handleUnsubscribeEvent()
	case "location":
		return m.handleLocationEvent()
	case "click":
		return m.handleClickEvent()
	default:
		return m.handleUnknownEvent()
	}
}

// eosRamPattern 复刻 re.search(r'(^eos\s*ram$)|(^ram$)', text, re.I)：
// 整串为 “eos+任意空白+ram” 或 “ram”（忽略大小写）。
var eosRamPattern = regexp.MustCompile(`(?i)^(eos\s*ram|ram)$`)

func isEosRam(s string) bool {
	return eosRamPattern.MatchString(s)
}

// handleText 复刻 handle_text(reminder=None)。
func (m *msgHandler) handleText(reminder *model.Remind) string {
	var err error
	if reminder == nil {
		if isEosRam(m.msg.Content) {
			return m.textReply(`EOS Ram价格提醒<a href="http://wecron.betacat.io/eosram/">请点击这里</a>`)
		}
		reminder, err = m.parseAndSaveRemind(m.msg.Content)
		if err != nil {
			if pe, ok := err.(parser.ParseError); ok {
				return m.textReply(pe.Msg)
			}
			if _, ok := err.(*wechat.ErrAPI); ok {
				// wechat 语义接口已不可用，当作解析失败落到 fallback 分支
			} else {
				m.h.logf("Semantic parse error: %v", err)
			}
			reminder = nil
		}
	}
	if reminder != nil {
		now := m.h.utcNow()
		lines := []string{
			fmt.Sprintf("/:ok将在%s提醒你%s", reminder.TimeUntil(now), reminder.Event),
			fmt.Sprintf("\n备注: %s", reminder.Desc),
			fmt.Sprintf("时间: %s", reminder.LocalTimeString(m.loc, now, "")),
		}
		if reminder.HasRepeat() {
			lines = append(lines, fmt.Sprintf("重复: %s", reminder.GetRepeatText()))
		}
		lines = append(lines, fmt.Sprintf("\n<a href=\"%s\">修改/分享</a>",
			reminder.AbsoluteURL(m.h.Host, true)))
		return m.textReply(strings.Join(lines, "\n"))
	}

	if m.msg.MediaID != "" { // 语音消息：识别出来的是…（识别率低）
		return m.textReply(fmt.Sprintf(
			"\U0001F648微信的语音转文字功能识别出来的是：\n\n“%s”\n\n是不是它又识别错了。。。要不直接发文字给我吧~",
			m.msg.Content))
	}
	return m.textReply(fmt.Sprintf(
		"\U0001F648抱歉，我还只是一个比较初级的定时机器人，理解不了您刚才所说的话：\n\n“%s”\n\n"+
			"或者您可以换个姿势告诉我该怎么定时，比如这样：\n\n"+
			"“两个星期后提醒我去复诊”。\n"+
			"“周五晚上提醒我打电话给老妈”。\n"+
			"“每月20号提醒我还信用卡[捂脸]”。", m.msg.Content))
}

// parseAndSaveRemind 复刻 todo_parser.parse + 绑定 owner/media_id + save：
// 规则不匹配时原版走微信语义接口（已不可用），我们抛 ErrAPI(-111)；
// 时间已过时抛 ParseError 提示“已经过去了”。
func (m *msgHandler) parseAndSaveRemind(content string) (*model.Remind, error) {
	// now 必须在“本机时区”下解析（对齐 Python 的 timezone.localtime(timezone.now())）。
	now := m.h.utcNow()
	p := parser.NewLocalParser(now.In(m.h.parseLoc()))
	res, err := p.ParseByRules(content)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, &wechat.ErrAPI{Code: -111, Message: "semantic no longer works, please contact the developer"}
	}
	if !res.Time.After(now) {
		return nil, parser.ParseError{Msg: fmt.Sprintf(
			"/:no%s已经过去了，请重设一个将来的提醒。\n\n消息: %s",
			res.Time.UTC().Format("2006-01-02 15:04"), content)}
	}
	r := &model.Remind{
		Time:   res.Time.UTC(), // DB 统一存 UTC（Django USE_TZ 语义：10 点上海 = 2 点 UTC）
		Repeat: res.Repeat,
		Desc:   content,
		Event:  res.Event,
		Owner:  m.user.OpenID,
		MediaID: m.msg.MediaID,
	}
	if err := m.h.Store.SaveRemind(r); err != nil {
		return nil, err
	}
	return r, nil
}

func (m *msgHandler) welcomeText() string {
	return fmt.Sprintf(
		"亲爱的 %s，恭喜您找到了一个好的时间管理工具！\n\n"+
			"现在，直接输入文字或者语音就可以快速创建提醒啦~ 请点击下面的“使用方法”查看如何创建提醒。\n\n"+
			"如果您觉得体验还不错，欢迎把微定时推荐给亲朋好友们，也欢迎大家的各种反馈\U0001F91D\n\n"+
			"PS 这是一个开源项目，代码都在<a href=\"https://github.com/polyrabbit/WeCron\">\U0001F449这里</a>，欢迎有开发技能的同学参与进来！",
		m.user.FullName())
}

func (m *msgHandler) handleSubscribeEvent() string {
	m.user.Subscribe = true
	m.h.Store.SaveUser(m.user)
	return m.textReply(m.welcomeText())
}

// handleSubscribeScanEvent 复刻 handle_subscribe_scan_event（=handle_scan_event）。
func (m *msgHandler) handleSubscribeScanEvent() string {
	if !m.user.Subscribe {
		m.user.Subscribe = true
		m.h.Store.SaveUser(m.user)
		// 先主动推送欢迎语（客服消息），下面再按场景回复主文本。
		if err := m.h.Client.SendText(m.ctx, wechat.TextMessageParams{
			ToUser:  m.user.OpenID,
			Content: m.welcomeText(),
		}); err != nil {
			m.h.logf("wxhook: send welcome to %s failed: %v", m.user.OpenID, err)
		}
	}

	scene := m.msg.SceneID()
	var (
		remind *model.Remind
		err    error
	)
	if allDigits(scene) {
		// legacy：数字场景 id，转十六进制后按 id__gt 前缀查最小一条。
		prefix := fmt.Sprintf("%s-0000-0000-0000-000000000000",
			fmt.Sprintf("%x", atoi(scene)))
		remind, err = m.h.Store.FirstRemindIDGreaterThan(prefix)
		if err != nil && err == store.ErrNotFound {
			remind = nil
		}
	} else if scene == "eos_ram_price" {
		m.h.logf("Get an EOS ram price subscription from %s", m.user.FullName())
		return m.textReply(fmt.Sprintf(
			"亲爱的 %s，欢迎订阅EOS Ram价格变动提醒！\n\n"+
				"点击<a href=\"http://wecron.betacat.io/eosram/\">\U0001F449这里</a>设置你的提醒",
			m.user.FullName()))
	} else {
		remind, err = m.h.Store.GetRemind(scene)
		if err != nil && err == store.ErrNotFound {
			remind = nil
		}
	}

	if remind != nil {
		added, aerr := m.h.Store.AddParticipant(remind.ID, m.user.OpenID)
		if aerr == nil && added {
			m.h.logf("User(%s) participants a remind(%s)", m.user.FullName(), remind.Title())
			m.notifyParticipantModified(remind, m.user, true)
		}
		return m.handleText(remind)
	}
	m.h.logf("Cannot find remind from scene id %s", scene)
	return m.textReply(fmt.Sprintf("处理不了的scene id呢: %s", scene))
}

func (m *msgHandler) handleUnsubscribeEvent() string {
	m.user.Subscribe = false
	cnt, err := m.h.Store.CountCreatedReminds(m.user.OpenID)
	if err != nil {
		m.user.Subscribe = true
		m.h.logf("wxhook: count reminds failed: %v", err)
		return m.msg.TextReply("Bye")
	}
	if cnt <= 100 {
		// 删除创建的提醒并删除用户
		m.h.Store.DeleteRemindsOfUser(m.user.OpenID)
		m.h.Store.DeleteUser(m.user.OpenID)
	} else {
		// 保留用户与提醒，仅标记退订
		m.h.Store.SaveUser(m.user)
	}
	return m.msg.TextReply("Bye")
}

// notifyParticipantModified 复刻 signal receiver：有新订阅者时通知创建者。
func (m *msgHandler) notifyParticipantModified(r *model.Remind, participant *model.WechatUser, add bool) {
	owner, err := m.h.Store.GetUser(r.Owner)
	if err != nil || !owner.NotifySubscription {
		return
	}
	settingsLink := fmt.Sprintf("\n<a href=\"%s\">通知设置</a>",
		strings.TrimRight(m.h.Host, "/")+"/reminds/#/settings")
	var notification string
	if add {
		notification = fmt.Sprintf("\U0001F389 %s订阅了你的提醒：<a href=\"%s\">%s</a>%s",
			participant.FullName(), r.AbsoluteURL(m.h.Host, true), r.Title(), settingsLink)
	} else {
		notification = fmt.Sprintf("\U0001F494 %s退出了你的提醒：<a href=\"%s\">%s</a>%s",
			participant.FullName(), r.AbsoluteURL(m.h.Host, true), r.Title(), settingsLink)
	}
	if owner.LastLogin != nil && m.h.utcNow().Sub(*owner.LastLogin) < 48*time.Hour {
		if err := m.h.Client.SendText(m.ctx, wechat.TextMessageParams{
			ToUser:  owner.OpenID,
			Content: notification,
		}); err != nil {
			m.h.logf("Failed to notify user %s for participant modification, %v", participant.FullName(), err)
		}
	} else {
		m.h.logf("Ignore sending participant modification to %s, for inactivity for a long time", owner.FullName())
	}
}

func (m *msgHandler) handleVoice() string {
	content := m.msg.Recognition
	if content == "" {
		content = m.speechToText(m.msg.MediaID)
	}
	if content == "" {
		m.h.logf(`No "recognition" field for media_id "%s" and speech_to_text returns nothing`, m.msg.MediaID)
		return m.textReply("\U0001F648哎呀，看起来微信的语音转文字功能又双叒叕罬蝃抽风了，请重试一遍，或者直接发文字给我~")
	}
	m.msg.Content = content
	return m.handleText(nil)
}

func (m *msgHandler) handleLocation() string {
	return m.handleLocationEvent()
}

func (m *msgHandler) handleLocationEvent() string {
	return m.textReply("\U0001F4AA基于地理位置的提醒正在开发中，敬请期待~\n" + m.jsonMsg())
}

// handleClickEvent 复刻 handle_click_event：按菜单 key 分发。
func (m *msgHandler) handleClickEvent() string {
	switch strings.ToLower(m.msg.EventKey) {
	case "time_remind_today":
		now := m.h.utcNow()
		reminds := m.timeRemindDate(now)
		list := m.formatRemindList(reminds, false)
		if len(list) > 0 {
			return m.textReply(fmt.Sprintf("/:sunHi %s, 你今天的提醒有:\n\n%s",
				m.user.FullName(), strings.Join(list, "\n")))
		}
		return m.textReply("/:coffee今天没有提醒，休息一下吧！")
	case "time_remind_tomorrow":
		tomorrow := m.h.utcNow().Add(24 * time.Hour)
		reminds := m.timeRemindDate(tomorrow)
		list := m.formatRemindList(reminds, true)
		if len(list) > 0 {
			return m.textReply(fmt.Sprintf("/:sunHi %s, 你明天的提醒有:\n\n%s",
				m.user.FullName(), strings.Join(list, "\n")))
		}
		return m.textReply("/:coffee明天还没有提醒，休息一下吧！")
	case "customer_service":
		m.h.logf("Transfer to customer service for %s", m.user.FullName())
		return m.msg.TransferCustomerServiceReply()
	case "join_group":
		m.h.logf("Sending 小密圈 QR code to %s", m.user.FullName())
		if err := m.h.Client.SendText(m.ctx, wechat.TextMessageParams{
			ToUser: m.user.OpenID, Content: "喜欢微定时？请加入微定时小密圈，欢迎各种反馈和建议~",
		}); err != nil {
			m.h.logf("wxhook: send_text(join_group) failed: %v", err)
		}
		return m.msg.ImageReply("S8Jjk9aHXZ7wXSwK1qqu2UnkQSAHid-VQv_kxNUZnMI")
	case "donate":
		m.h.logf("Sending donation QR code to %s", m.user.FullName())
		if err := m.h.Client.SendText(m.ctx, wechat.TextMessageParams{
			ToUser: m.user.OpenID,
			Content: "好的服务离不开大家的鼓励和支持，如果觉得微定时给你的生活带来了一丝便利，请使劲儿用赞赏来支持。",
		}); err != nil {
			m.h.logf("wxhook: send_text(donate) failed: %v", err)
		}
		return m.msg.ImageReply("7S0601j-TRXg9wK_KVwWO6dYbJF01T3qAeY7LZmfvss")
	case "add_friend":
		m.h.logf("Sending personal QR code to %s", m.user.FullName())
		if err := m.h.Client.SendText(m.ctx, wechat.TextMessageParams{
			ToUser: m.user.OpenID, Content: "长按下面的二维码，添加作者个人微信，等你来撩~",
		}); err != nil {
			m.h.logf("wxhook: send_text(add_friend) failed: %v", err)
		}
		return m.msg.ImageReply("7S0601j-TRXg9wK_KVwWOyIpME1FMy2eBhh6z8eyWrE")
	}
	return m.handleUnknownEvent()
}

// timeRemindDate 复刻 get_time_reminds().filter(time__date=d)：
// 创建+参与的提醒里，time 的 UTC 日期等于 d（USE_TZ 下 DB 按 UTC 取 date）。
func (m *msgHandler) timeRemindDate(date time.Time) []*model.Remind {
	all, err := m.h.Store.TimeReminds(m.user.OpenID)
	if err != nil {
		return nil
	}
	out := all[:0]
	for _, r := range all {
		if store.SameDay(r.Time, date, time.UTC) {
			out = append(out, r)
		}
	}
	return out
}

// formatRemindList 复刻 format_remind_list 静态方法：转发到抽取出来的
// model.FormatRemindList（与早安问候共用），行为不变。
func (m *msgHandler) formatRemindList(reminds []*model.Remind, nextRunFound bool) []string {
	return model.FormatRemindList(reminds, nextRunFound, m.loc, m.h.utcNow(), m.h.Host)
}

func (m *msgHandler) handleUnknown() string {
	return m.textReply(
		"/:jj如需设置提醒，只需用语音或文字告诉我就行了，比如这样：\n\n" +
			"“两个星期后提醒我去复诊”。\n" +
			"“周五晚上提醒我打电话给老妈”。\n" +
			"“每月20号提醒我还信用卡[捂脸]”。")
}

func (m *msgHandler) handleUnknownEvent() string {
	return m.handleUnknown()
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
