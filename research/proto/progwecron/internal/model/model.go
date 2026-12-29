// Package model 定义 WeCronGo 的领域模型，对应 Django 应用里的
// wechat_user.WechatUser 与 remind.Remind。
package model

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// 重复关键字的字符串键，与 Python 版 REPEAT_KEY_* 常量一一对应。
const (
	RepeatKeyYear   = "year"
	RepeatKeyMonth  = "month"
	RepeatKeyDay    = "day"
	RepeatKeyWeek   = "week"
	RepeatKeyHour   = "hour"
	RepeatKeyMinute = "minute"
)

// repeatKeyOrder 用于 get_repeat_text 的确定性遍历（Python 默认选第一个非零键，顺序固定）。
var repeatKeyOrder = []string{RepeatKeyYear, RepeatKeyMonth, RepeatKeyDay, RepeatKeyWeek, RepeatKeyHour, RepeatKeyMinute}

// repeatChineseNames 复刻 Remind.get_repeat_text 里的 repeat_chinese_names。
var repeatChineseNames = map[string]string{
	RepeatKeyYear:   "年",
	RepeatKeyMonth:  "月",
	RepeatKeyDay:    "天",
	RepeatKeyWeek:   "周",
	RepeatKeyHour:   "小时",
	RepeatKeyMinute: "分钟",
}

// repeatDeltaUnits 复刻 reschedule 里的 delta_params_map：重复键 → relativedelta 参数字段名。
var repeatDeltaUnits = map[string]string{
	RepeatKeyYear:   "years",
	RepeatKeyMonth:  "months",
	RepeatKeyDay:    "days",
	RepeatKeyWeek:   "weeks",
	RepeatKeyHour:   "hours",
	RepeatKeyMinute: "minutes",
}

// KeyOriginalDay 复刻 reschedule 里保存“原计划日”的 repeat 键：
// 月底提醒跨小月时用之把原计划日固化下来（如每月 30 号 → 2 月 29 → 3 月 30）。
const KeyOriginalDay = "original_day"

// WechatUser 对应 wechat_user/models.py 的 WechatUser（AUTH_USER_MODEL）。
// 表名 user，主键 openid。
type WechatUser struct {
	OpenID           string     `db:"openid"`
	Subscribe        bool       `db:"subscribe"`
	Nickname         *string    `db:"nickname"`
	Sex              *int       `db:"sex"`
	City             *string    `db:"city"`
	Country          *string    `db:"country"`
	Province         *string    `db:"province"`
	Language         *string    `db:"language"`
	HeadImgURL       *string    `db:"headimgurl"`
	SubscribeTime    *time.Time `db:"subscribe_time"`
	Remark           *string    `db:"remark"`
	GroupID          *int       `db:"groupid"`
	MorningGreeting  string     `db:"morning_greeting"`  // TimeField: "08:00"
	NotifySubscription bool     `db:"notify_subscription"`
	Timezone         string     `db:"timezone"`
	Source           *string    `db:"source"`
	LastLogin        *time.Time `db:"last_login"`
}

// FullName 复刻 get_full_name()：返回昵称，空则返回空串（避免 'None'）。
func (u *WechatUser) FullName() string {
	if u.Nickname != nil {
		return *u.Nickname
	}
	return ""
}

// TimezoneName 复刻 WechatUser.get_timezone()：时区名非法时回退默认时区。
func (u *WechatUser) TimezoneName(defaultTZ string) string {
	if u.Timezone != "" {
		if _, err := time.LoadLocation(u.Timezone); err == nil {
			return u.Timezone
		}
	}
	return defaultTZ
}

// Remind 对应 remind/models/remind.py 的 Remind。表名 time_remind。
type Remind struct {
	ID         string            `db:"id"` // UUID hex
	Time       time.Time         `db:"time"`
	NotifyTime *time.Time        `db:"notify_time"`
	Defer      int               `db:"defer"` // 提前(负)/延后(正)分钟
	CreateTime time.Time         `db:"create_time"`
	Desc       string            `db:"desc"`
	Remark     string            `db:"remark"`
	Event      string            `db:"event"`
	MediaID    string            `db:"media_id"`
	ExternalURL string           `db:"external_url"`
	Repeat     map[string]int    `db:"repeat"`
	Owner      string            `db:"owner"` // openid
	Participants []string        `db:"participants"`
	Done       bool              `db:"done"`
}

// DefaultTitle “闹钟”，对应 Remind.default_title。
const DefaultTitle = "闹钟"

// Title 复刻 Remind.title()。
func (r *Remind) Title() string {
	if r.Event != "" {
		return r.Event
	}
	return DefaultTitle
}

// HasRepeat 复刻 Remind.has_repeat()：存在任一正数重复键即为 true。
func (r *Remind) HasRepeat() bool {
	for _, k := range repeatKeyOrder {
		if r.Repeat[k] > 0 {
			return true
		}
	}
	return false
}

// GetRepeatText 复刻 Remind.get_repeat_text()：按固定顺序返回首个非零重复键。
// 返回如 “每月”、“每两 周”、“每天”；无重复返回空串。
func (r *Remind) GetRepeatText() string {
	for _, key := range repeatKeyOrder {
		cnt, ok := r.Repeat[key]
		if !ok {
			continue
		}
		name, ok := repeatChineseNames[key]
		if !ok {
			continue
		}
		if cnt != 0 {
			prefix := ""
			if cnt != 1 {
				prefix = strconv.Itoa(cnt)
			}
			return "每" + prefix + name
		}
	}
	return ""
}

// LocalTimeString 复刻 Remind.local_time_string()：
// 默认格式 Y/n/j(D) G:i（如 2016/11/21(周一) 12:20）；当年则 n月j日(D) G:i。
func (r *Remind) LocalTimeString(loc *time.Location, now time.Time, fmtStr string) string {
	dt := r.Time.In(loc)
	if fmtStr == "" {
		fmtStr = "Y/n/j(D) G:i"
		if dt.Year() == now.In(loc).Year() {
			fmtStr = "n月j日(D) G:i"
		}
	}
	return FormatDjango(dt, fmtStr)
}

// TimeUntil 复刻 Remind.time_until()：返回 “11小时28分后”。
func (r *Remind) TimeUntil(now time.Time) string {
	return NatureTime(r.Time, now)
}

// NatureTimeDefer 复刻 Remind.nature_time_defer()：无 defer 返回 “准时”，
// 否则 “提前X周/天/小时/分钟” 或 “延后X周/…”。
func (r *Remind) NatureTimeDefer() string {
	if r.Defer == 0 {
		return "准时"
	}
	units := []struct {
		name    string
		minutes int
	}{
		{"周", 10080},
		{"天", 1440},
		{"小时", 60},
		{"分钟", 1},
	}
	for _, u := range units {
		if r.Defer%u.minutes == 0 {
			prefix := "延后"
			if r.Defer < 0 {
				prefix = "提前"
			}
			n := absInt(r.Defer) / u.minutes
			return prefix + " " + strconv.Itoa(n) + " " + u.name
		}
	}
	return ""
}

// AbsoluteURL 复刻 Remind.get_absolute_url()：
// 有 external_url 则直接用；否则 /reminds/#/<hex>，full 时在前面拼接 HOST_NAME。
func (r *Remind) AbsoluteURL(host string, full bool) string {
	if r.ExternalURL != "" {
		return r.ExternalURL
	}
	url := "/reminds/#/" + r.ID
	if full {
		return strings.TrimRight(host, "/") + url
	}
	return url
}

// SubscribedBy 复刻 Remind.subscribed_by(user)：创建者或参与者之一。
func (r *Remind) SubscribedBy(uid string) bool {
	if r.Owner == uid {
		return true
	}
	for _, p := range r.Participants {
		if p == uid {
			return true
		}
	}
	return false
}

// HasParticipant 判断 uid 是否已是参与者（add_participant 用之）。
func (r *Remind) HasParticipant(uid string) bool {
	for _, p := range r.Participants {
		if p == uid {
			return true
		}
	}
	return false
}

// SortRemindsByTime 按 time 升序排列（对应 objects.order_by('time')）。
func SortRemindsByTime(rs []*Remind) {
	sort.Slice(rs, func(i, j int) bool {
		return rs[i].Time.Before(rs[j].Time)
	})
}

// UpdateNotifyTime 复刻 Remind.update_notify_time()（幂等）：
// notify_time = time + defer 分钟。
func (r *Remind) UpdateNotifyTime() {
	t := r.Time.Add(time.Duration(r.Defer) * time.Minute)
	r.NotifyTime = &t
}

// Reschedule 复刻 Remind.reschedule(_now)：幂等。有重复项且 notify_time
// 已到期时按重复周期推进 time 并重算 notify_time，返回 true；无重复或未到期
// 返回 false；推进不动视为死循环，返回 false。
func (r *Remind) Reschedule(now time.Time) bool {
	if !r.HasRepeat() {
		return false
	}
	r.UpdateNotifyTime()
	if now.Before(*r.NotifyTime) {
		return false
	}
	// No repeat every minute
	delete(r.Repeat, RepeatKeyMinute)
	delta := map[string]int{}
	for key, unit := range repeatDeltaUnits {
		if v, ok := r.Repeat[key]; ok {
			delta[unit] = v // 键存在即计入（值为 0 时 relativedelta 无效果）
		}
	}

	lastNotifyTime := *r.NotifyTime
	originalDay := lastNotifyTime.Day()
	if v, ok := r.Repeat[KeyOriginalDay]; ok {
		originalDay = v
	}
	for !r.NotifyTime.After(now) { // while self.notify_time <= now
		r.Time = addRelativedelta(r.Time, delta)
		// fix monthly edge case
		if _, hasMonth := r.Repeat[RepeatKeyMonth]; hasMonth && r.Time.Day() != originalDay {
			if daysIn(r.Time.Year(), r.Time.Month()) >= originalDay {
				// time.replace(day=original_day) 成功
				r.Time = time.Date(r.Time.Year(), r.Time.Month(), originalDay,
					r.Time.Hour(), r.Time.Minute(), r.Time.Second(), r.Time.Nanosecond(), r.Time.Location())
			} else {
				// day 超出当月范围（如 2 月没有 30 号），固化原计划日
				r.Repeat[KeyOriginalDay] = originalDay
			}
		}
		r.UpdateNotifyTime()
		if !r.NotifyTime.After(lastNotifyTime) {
			// 死循环保护：notify_time 一点没推进
			return false
		}
	}
	return true
}

// addRelativedelta 复刻 dateutil.relativedelta 的叠加语义：years/months
// 折成月计数（year*12 + month），结果月按自然日末尾聚拢（dateutil 的
// “第二个参数溢出则钳到月末”，如 1 月 30 日 + 1 个月 = 2 月末）；
// days/weeks 以整天叠加，hours/minutes 按秒叠加。
func addRelativedelta(t time.Time, delta map[string]int) time.Time {
	if months := delta["months"] + delta["years"]*12; months != 0 {
		total := t.Year()*12 + (int(t.Month()) - 1) + months
		y := floorDiv(total, 12)
		m := floorMod(total, 12) + 1 // 1..12
		day := t.Day()
		if last := daysIn(y, time.Month(m)); day > last {
			day = last
		}
		t = time.Date(y, time.Month(m), day,
			t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	}
	t = t.AddDate(0, 0, delta["days"]+delta["weeks"]*7)
	t = t.Add(time.Duration(delta["hours"]) * time.Hour)
	t = t.Add(time.Duration(delta["minutes"]) * time.Minute)
	return t
}

// daysIn 返回 y 年 m 月的天数（m+1 月的 0 日即 m 月最后一天）。
func daysIn(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// floorDiv 向下取整除法（Go 的 / 对负数取整方向不对）。
func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// floorMod 向下取整取模（恒为非负，与 Python 的 % 一致）。
func floorMod(a, b int) int {
	return a - b*floorDiv(a, b)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
