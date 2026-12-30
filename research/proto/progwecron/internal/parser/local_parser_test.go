package parser

import (
	"strings"
	"testing"
	"time"
)

// fixedNow 对应 Python ground truth 的 now = 2026-08-27 08:00:00 +08:00（周四）。
func fixedNow(t *testing.T) time.Time {
	return time.Date(2026, 8, 27, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))
}

type expect struct {
	repeat map[string]int
	time   string // "2006-01-02 15:04:05"；为 "#ERR:<substr>" 时表示期望 ParseError 且消息含 substr；"#NONE" 表示期望无结果
	event  string
}

// mutate 在解析前调整 parser 状态（复刻 Python 测试的 setattr(p,'now',...)/remind_mod.now 打桩）。
type mutateFn func(p *LocalParser) *LocalParser

// withHourMinute 仅重设 now 的小时/分钟。
func withHourMinute(h, m int) mutateFn {
	return func(p *LocalParser) *LocalParser {
		old := p.now
		p.now = time.Date(old.Year(), old.Month(), old.Day(), h, m, 0, 0, old.Location())
		return p
	}
}

// withFull 整体替换 now 的年月日。
func withFull(y, mo, d int) mutateFn {
	return func(p *LocalParser) *LocalParser {
		old := p.now
		p.now = time.Date(y, time.Month(mo), d, old.Hour(), old.Minute(), 0, 0, old.Location())
		return p
	}
}

func noReschedRemindNow(day int) mutateFn {
	return func(p *LocalParser) *LocalParser {
		old := p.now
		p.RemindNow = time.Date(old.Year(), old.Month(), day, old.Hour(), old.Minute(), 0, 0, old.Location())
		return p
	}
}

var cases = []struct {
	name   string
	text   string
	mutate mutateFn
	exp    expect
}{
	{`parse_failed`, `哈哈哈哈哈哈`, nil, expect{time: "#NONE"}},
	{`parse_year`, `吃吃吃2016年三月十五号下午三点四十提醒我睡觉`, withFull(2016, 3, 15), expect{time: "2016-03-15 15:40:00", event: "睡觉"}},
	{`parse_hour_implicit_morning`, `三点四十五分钟提醒我还二百三十四块钱`, withHourMinute(2, 0), expect{time: "2026-08-27 03:45:00", event: "还234块钱"}},
	{`parse_hour_implicit_afternoon`, `三点四十五分钟提醒我还二百三十四块钱`, withHourMinute(12, 0), expect{time: "2026-08-27 15:45:00", event: "还234块钱"}},
	{`parse_hour_morning`, `早上十点提醒我发送牛轧糖`, nil, expect{time: "2026-08-27 10:00:00", event: "发送牛轧糖"}},
	{`parse_hour_night`, `今天晚上二十二点提醒我拿快递`, nil, expect{time: "2026-08-27 22:00:00", event: "拿快递"}},
	{`parse_hour_night2`, `今晚八点半导体制冷片`, nil, expect{time: "2026-08-27 20:00:00", event: "半导体制冷片"}},
	{`parse_half_day`, `10日下午八点半提醒我移动公司`, nil, expect{time: "2026-08-10 20:30:00", event: "移动公司"}},
	{`parse_minute_period`, `一分钟后提醒我`, nil, expect{time: "2026-08-27 08:01:00", event: ""}},
	{`parse_second_period`, `一分五十九秒后提醒我`, nil, expect{time: "2026-08-27 08:01:59", event: ""}},
	{`parse_hour_period_minute`, `一小时三十分后提醒我`, nil, expect{time: "2026-08-27 09:30:00", event: ""}},
	{`parse_hour_period_half`, `两个半小时后提醒我`, nil, expect{time: "2026-08-27 10:30:00", event: ""}},
	{`parse_hour_period_only_halfA`, `半小时后提醒我同步`, nil, expect{time: "2026-08-27 08:30:00", event: "同步"}},
	{`parse_hour_period_only_halfB`, `半个钟头后提醒我同步`, nil, expect{time: "2026-08-27 08:30:00", event: "同步"}},
	{`parse_day_period`, `明天九点58提醒秒杀流量`, nil, expect{time: "2026-08-28 09:58:00", event: "秒杀流量"}},
	{`parse_day_period_halfA`, `明晚八点去看电影`, nil, expect{time: "2026-08-28 20:00:00", event: "去看电影"}},
	{`parse_day_period_halfB`, `今晚八点去看电影`, nil, expect{time: "2026-08-27 20:00:00", event: "去看电影"}},
	{`parse_midnight`, `晚上零点提醒我 我姐生日`, nil, expect{time: "2026-08-28 00:00:00", event: "我姐生日"}},
	{`parse_midnight2`, `凌晨零点提醒我 我姐生日`, nil, expect{time: "2026-08-28 00:00:00", event: "我姐生日"}},
	{`parse_punctA`, `明天09:30提醒我把门的报告递交上去`, nil, expect{time: "2026-08-28 09:30:00", event: "把门的报告递交上去"}},
	{`parse_punctB`, `明天09：30提醒我把门的报告递交上去`, nil, expect{time: "2026-08-28 09:30:00", event: "把门的报告递交上去"}},
	{`parse_date_out_of_range`, `六月三十一号`, nil, expect{time: "#ERR:时间或者日期超范围了"}},
	{`parse_time_rangeA`, `2017年11月12日 11:00-12:00 安美宝一包`, withFull(2017, 11, 12), expect{time: "#ERR:暂不支持设置连续时间段的提醒"}},
	{`parse_time_rangeB`, `星期一到星期五提醒我早上六点半起床`, nil, expect{time: "#ERR:暂不支持设置连续时间段的提醒"}},
	{`parse_time_rangeC`, `三号~五号吃饭`, nil, expect{time: "#ERR:暂不支持设置连续时间段的提醒"}},
	{`parse_no_extra_12h`, `12:45报加班`, withHourMinute(12, 15), expect{time: "2026-08-27 12:45:00", event: "报加班"}},
	{`parse_weekday`, `周五下午提醒我发信息给花花`, nil, expect{time: "2026-08-28 13:00:00", event: "发信息给花花"}},
	{`parse_todays_weekday`, `周四下午提醒我发信息给花花`, nil, expect{time: "2026-09-03 13:00:00", event: "发信息给花花"}},
	{`parse_weekday_period`, `两个星期后下午提醒我发信息给花花`, nil, expect{time: "2026-09-10 13:00:00", event: "发信息给花花"}},
	{`parse_next_weekday`, `下个星期一提醒我吃饭。`, nil, expect{time: "2026-08-31 08:00:00", event: "吃饭"}},
	{`parse_weekday_wrong_seg_A`, `礼拜天晚上八点半提醒我找入团申请`, nil, expect{time: "2026-08-30 20:30:00", event: "找入团申请"}},
	{`parse_weekday_wrong_seg_B`, `周日晚上八点半提醒我找入团申请`, nil, expect{time: "2026-08-30 20:30:00", event: "找入团申请"}},
	{`parse_weekday_wrong_seg_C`, `周天晚上八点半提醒我找入团申请`, nil, expect{time: "2026-08-30 20:30:00", event: "找入团申请"}},
	{`parse_weekday_paren`, `明天(周四)晚上19点`, nil, expect{time: "2026-08-28 19:00:00", event: ""}},
	{`parse_month_period`, `三个月后的早上提醒我写代码`, nil, expect{time: "2026-11-27 08:00:00", event: "写代码"}},
	{`parse_month_period_day`, `下个月三号早上写代码`, nil, expect{time: "2026-09-03 08:00:00", event: "写代码"}},
	{`parse_year_period_day`, `明年五月十五号叫我起床`, nil, expect{time: "2027-05-15 08:00:00", event: "起床"}},
	{`parse_word_segmentation`, `下月5号提醒杨二所还1600，刀正英1900`, nil, expect{time: "2026-09-05 08:00:00", event: "杨2所还1600，刀正英1900"}},
	{`parse_stop_words`, `11月19号 的8点？，。   的  团费`, nil, expect{time: "2026-11-19 08:00:00", event: "团费"}},
	{`parse_date_no_ending`, `2026-12-16 09:10:00`, nil, expect{time: "2026-12-16 09:10:00", event: "00"}},
	{`parse_repeat_year`, `每年1月22号生日`, nil, expect{repeat: map[string]int{"year": 1}, time: "2027-01-22 08:00:00", event: "生日"}},
	{`parse_nongli`, `农历`, nil, expect{time: "#ERR:暂不支持设置农历提醒"}},
	{`parse_nongliA`, `每年农历八月初九提醒我生日`, nil, expect{time: "#ERR:暂不支持设置农历提醒"}},
	{`parse_nongliB`, `每年阴历八月初九提醒我生日`, nil, expect{time: "#ERR:暂不支持设置农历提醒"}},
	{`parse_repeat_no_resched`, `每月20号提醒我还信用卡`, noReschedRemindNow(1), expect{repeat: map[string]int{"month": 1}, time: "2026-08-20 08:00:00", event: "还信用卡"}},
	{`parse_repeat_with_resched`, `每月20号提醒我还信用卡`, noReschedRemindNow(21), expect{repeat: map[string]int{"month": 1}, time: "2026-09-20 08:00:00", event: "还信用卡"}},
	{`parse_repeat_day`, `每天晚上8点`, nil, expect{repeat: map[string]int{"day": 1}, time: "2026-08-27 20:00:00", event: ""}},
	{`parse_ignored_words`, `明早10点中意`, nil, expect{time: "2026-08-28 10:00:00", event: "中意"}},
	{`parse_o_clock_A`, `请提醒我13点钟坐高铁`, nil, expect{time: "2026-08-27 13:00:00", event: "坐高铁"}},
	{`parse_o_clock_B`, `请提醒我13点整坐高铁`, nil, expect{time: "2026-08-27 13:00:00", event: "坐高铁"}},
	{`parse_repeat_day_implicit`, `每天七点半提醒我起床`, nil, expect{repeat: map[string]int{"day": 1}, time: "2026-08-28 07:30:00", event: "起床"}},
	{`parse_repeat_week_A`, `每两周一10点`, withHourMinute(20, 0), expect{repeat: map[string]int{"week": 2}, time: "2026-08-31 10:00:00", event: ""}},
	{`parse_repeat_week_B`, `每两周周一上午10点`, withHourMinute(20, 0), expect{repeat: map[string]int{"week": 2}, time: "2026-08-31 10:00:00", event: ""}},
	{`parse_repeat_week_C`, `每两周的周一上午10点`, withHourMinute(20, 0), expect{repeat: map[string]int{"week": 2}, time: "2026-08-31 10:00:00", event: ""}},
	{`parse_repeat_hour`, `每23个小时`, nil, expect{repeat: map[string]int{"hour": 23}, time: "2026-08-28 07:00:00", event: ""}},
	{`parse_repeat_throttle_A`, `每分钟提醒我一次`, nil, expect{time: "#ERR:分钟级别的重复提醒"}},
	{`parse_repeat_throttle_B`, `每两小时`, nil, expect{time: "#ERR:每2小时的提醒太频繁了"}},
}

func TestGolden59(t *testing.T) {
	now := fixedNow(t)
	for _, c := range cases {
		p := NewLocalParser(now)
		if c.mutate != nil {
			p = c.mutate(p)
		}
		runOne(t, c.name, c.text, c.exp, p)
	}
}

func runOne(t *testing.T, name, text string, exp expect, p *LocalParser) {
	t.Helper()
	res, err := p.ParseByRules(text)
	if exp.time == "#NONE" {
		if res != nil || err != nil {
			t.Errorf("[%s] %q: 期望无结果，得到 res=%+v err=%v", name, text, res, err)
		}
		return
	}
	if strings.HasPrefix(exp.time, "#ERR:") {
		want := exp.time[len("#ERR:"):]
		if err == nil {
			t.Errorf("[%s] %q: 期望 %q, 但无错误（res=%+v）", name, text, want, res)
			return
		}
		if pe, ok := err.(ParseError); !ok {
			t.Errorf("[%s] %q: 期望 ParseError，得到 %T: %v", name, text, err, err)
			return
		} else if !strings.Contains(pe.Msg, want) {
			t.Errorf("[%s] %q: 错误消息 %q 不含 %q", name, text, pe.Msg, want)
		}
		return
	}
	if err != nil {
		t.Errorf("[%s] %q: 意外错误: %v", name, text, err)
		return
	}
	if res == nil {
		t.Errorf("[%s] %q: 期望非 nil", name, text)
		return
	}
	gotTime := res.Time.Format("2006-01-02 15:04:05")
	if gotTime != exp.time {
		t.Errorf("[%s] %q: time=%q 期望 %q", name, text, gotTime, exp.time)
	}
	for k, v := range exp.repeat {
		if res.Repeat[k] != v {
			t.Errorf("[%s] %q: repeat[%s]=%d 期望 %d（全量=%v）", name, text, k, res.Repeat[k], v, res.Repeat)
		}
	}
	if len(res.Repeat) != len(exp.repeat) {
		t.Errorf("[%s] %q: repeat=%v 期望 %v", name, text, res.Repeat, exp.repeat)
	}
	if res.Event != exp.event {
		t.Errorf("[%s] %q: event=%q 期望 %q", name, text, res.Event, exp.event)
	}
}

// TestDayPeriodRandomMinute 对应 Python 的 random.randint(0,3)：
// 今晚/N天后 无显式时刻时 minute ∈ [0,3]，hour 由时段决定（今晚=20、99天后=8）。
func TestDayPeriodRandomMinute(t *testing.T) {
	now := fixedNow(t)
	tests := []struct {
		text, wantDate, wantHour string
	}{
		{`今晚提醒我去拿合同`, "2026-08-27", "20"},
		{`九十九天后秒杀流量`, "2026-12-04", "08"},
	}
	for _, tt := range tests {
		res, err := NewLocalParser(now).ParseByRules(tt.text)
		if err != nil {
			t.Errorf("%q: 意外错误: %v", tt.text, err)
			continue
		}
		if res == nil {
			t.Errorf("%q: 期望非 nil", tt.text)
			continue
		}
		got := res.Time.Format("2006-01-02 15:04:05")
		if got[:10] != tt.wantDate || got[11:13] != tt.wantHour {
			t.Errorf("%q: 日期/小时=%q 期望 %s %s 点", tt.text, got, tt.wantDate, tt.wantHour)
		}
		if m := res.Time.Minute(); m < 0 || m > 3 {
			t.Errorf("%q: minute=%d 期望 ∈ [0,3]", tt.text, m)
		}
	}
}
