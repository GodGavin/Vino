package parser

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"time"
)

// ParseError 对应 Python 的 ParseError。
type ParseError struct{ Msg string }

func (e ParseError) Error() string { return e.Msg }
func newErr(format string, a ...interface{}) error {
	return ParseError{Msg: "/:no亲，" + fmt.Sprintf(format, a...)}
}

const (
	REPEAT_KEY_YEAR  = "year"
	REPEAT_KEY_MONTH = "month"
	REPEAT_KEY_DAY   = "day"
	REPEAT_KEY_WEEK  = "week"
	REPEAT_KEY_HOUR  = "hour"
	REPEAT_KEY_MINUTE= "minute"
)

const DEFAULT_HOUR = 8
const DEFAULT_MINUTE = 0

// ParseResult 解析结果（与模型解耦）。
type ParseResult struct {
	Time   time.Time
	Repeat map[string]int
	Desc   string
	Event  string
}

// LocalParser 移植自 local_parser.py。
type LocalParser struct {
	now          time.Time
	// RemindNow 复刻 remind 模块级 now（Remind.reschedule 使用的独立 now 来源）。
	// 零值时回退 p.now。仅供测试/复刻 reschedule 的独立 now 使用。
	RemindNow    time.Time
	timeFields   map[string]int
	deltaFields  map[string]int
	repeat       map[string]int
	words        []Token
	idx          int
	afternoon    bool
	parseBegin   int
}

func NewLocalParser(now time.Time) *LocalParser {
	return &LocalParser{now: now}
}

// SkipWords 匹配时被忽略的停顿词。
var skipWords = map[string]bool{
	"的": true, "。": true, "，": true, "’": true, "‘": true, "！": true, "？": true,
}

func (p *LocalParser) ParseByRules(text string) (result *ParseResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err, result = e, nil
			} else {
				panic(r)
			}
		}
	}()
	p.words = Tokenize(ParseCnNumber(text))
	p.idx = 0
	p.timeFields = map[string]int{}
	p.deltaFields = map[string]int{}
	p.repeat = map[string]int{}
	p.afternoon = false

	for p.HasNext() {
		p.parseBegin = p.Index()
		p.ConsumeRepeat()
		if p.ConsumeYearPeriod() != 0 || p.ConsumeMonthPeriod() != 0 || p.ConsumeDayPeriod() != 0 {
		}
		if p.ConsumeWeekdayPeriod() != 0 || p.ConsumeHourPeriod() != 0 || p.ConsumeMinutePeriod() != 0 || p.ConsumeSecondPeriod() != 0 {
		}
		if p.ConsumeYear() != 0 || p.ConsumeMonth() != 0 || p.ConsumeDay() != 0 {
		}
		p.ConsumeHour()

		if p.Index() != p.parseBegin {
			p.ConsumeWord("准时")
			p.ConsumeWord("是")
			if p.ConsumeWord("提醒") {
				p.ConsumeWord("我")
			}
			if p.CurrentTag() == "v" && p.PeekNextWord(1) == "我" {
				p.Advance(2)
			}
			p.ConsumeToEnd()
			t := p.now
			if err := applyDelta(&t, p.deltaFields); err != nil {
				return nil, newErr("时间或者日期超范围了")
			}
			if err := applyReplace(&t, p.timeFields); err != nil {
				return nil, newErr("时间或者日期超范围了")
			}
			res := &ParseResult{Time: t, Repeat: p.repeat, Desc: text, Event: p.doWhat()}
			// 对应 Python：remind = Remind(...); remind.reschedule()，
			// reschedule 使用模块级 remind.now（默认同 p.now，可经 RemindNow 配置）。
			rn := p.now
			if !p.RemindNow.IsZero() {
				rn = p.RemindNow
			}
			rescheduleResult(res, rn)
			return res, nil
		}
		p.Advance(1)
	}
	return nil, nil
}

func (p *LocalParser) doWhat() string {
	var b strings.Builder
	for _, t := range p.words[p.idx:] {
		b.WriteString(t.Word)
	}
	return b.String()
}

func (p *LocalParser) ConsumeToEnd() int {
	return len(p.words) - p.idx
}

// ---- 基础词元操作 ----

func (p *LocalParser) CurrentWord() string {
	for {
		if p.idx >= len(p.words) {
			return ""
		}
		w := p.words[p.idx]
		if strings.TrimSpace(w.Word) == "" || skipWords[w.Word] {
			p.words = append(p.words[:p.idx], p.words[p.idx+1:]...)
			continue
		}
		return w.Word
	}
}

func (p *LocalParser) CurrentTag() string {
	for {
		if p.idx >= len(p.words) {
			return ""
		}
		w := p.words[p.idx]
		if strings.TrimSpace(w.Word) == "" || w.Word == "的" {
			p.words = append(p.words[:p.idx], p.words[p.idx+1:]...)
			continue
		}
		return w.Flag
	}
}

func (p *LocalParser) PeekNextWord(step int) string {
	b := p.Index()
	var sb strings.Builder
	for i := 0; i < step; i++ {
		p.Advance(1)
		sb.WriteString(p.CurrentWord())
	}
	p.SetIndex(b)
	return sb.String()
}

func (p *LocalParser) Index() int          { return p.idx }
func (p *LocalParser) SetIndex(i int)      { p.idx = i }
func (p *LocalParser) HasNext() bool       { return p.idx < len(p.words) }
func (p *LocalParser) Advance(step int)    { p.idx += step }

func (p *LocalParser) ConsumeWord(words ...string) bool {
	cw := p.CurrentWord()
	for _, w := range words {
		if cw == w {
			p.Advance(1)
			return true
		}
	}
	return false
}

// ConsumeDigit 消费一个整数词元。
func (p *LocalParser) ConsumeDigit(consume ...bool) (int, bool) {
	cw := p.CurrentWord()
	cons := true
	if len(consume) > 0 {
		cons = consume[0]
	}
	if allDecimal(cw) {
		d, err := strconv.Atoi(cw)
		if err != nil {
			return 0, false
		}
		if cons {
			p.Advance(1)
		}
		return d, true
	}
	return 0, false
}

func allDecimal(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ---- 时段/重复消费规则 ----

func (p *LocalParser) ConsumeRepeat() int {
	begin := p.Index()
	if p.ConsumeWord("每", "每隔") {
		p.ConsumeWord("间隔")
		repeatCount, ok := p.ConsumeDigit()
		if !ok {
			repeatCount = 1
		}
		if repeatCount > 100 {
			panicErr(newErr("时间跨度太大哦~"))
		}
		p.ConsumeWord("个")
		if p.ConsumeWord("年") && p.ConsumeMonth() != 0 {
			p.repeat[REPEAT_KEY_YEAR] = repeatCount
			return p.Index() - begin
		} else if p.ConsumeWord("月") && p.ConsumeDay() != 0 {
			p.repeat[REPEAT_KEY_MONTH] = repeatCount
			return p.Index() - begin
		} else if p.ConsumeWord("天") {
			p.repeat[REPEAT_KEY_DAY] = repeatCount
			if p.ConsumeHour() == 0 {
				p.timeFields["hour"] = DEFAULT_HOUR
				p.timeFields["minute"] = DEFAULT_MINUTE
			}
			return p.Index() - begin
		} else if cw := p.CurrentWord(); cw == "周" || cw == "星期" {
			if pn := p.PeekNextWord(1); pn == "周" || pn == "星期" {
				p.ConsumeWord("周", "星期")
			}
			if p.ConsumeWeekdayPeriod() != 0 {
				p.repeat[REPEAT_KEY_WEEK] = repeatCount
				return p.Index() - begin
			}
		} else if p.ConsumeWord("小时") {
			p.ConsumeMinute()
			if repeatCount < 12 {
				panicErr(newErr("每%d小时的提醒太频繁了，现在还只支持间隔12个小时以上的重复提醒哦~", repeatCount))
			}
			p.repeat[REPEAT_KEY_HOUR] = repeatCount
			return p.Index() - begin
		} else if p.ConsumeWord("分", "分钟") {
			panicErr(newErr("暂不支持分钟级别的重复提醒哦~"))
		} else if p.ConsumeWord("工作日") {
			panicErr(newErr("暂不支持工作日提醒哦，请换成每天试试~"))
		}
	}
	p.SetIndex(begin)
	return 0
}

func (p *LocalParser) ConsumeYear() int {
	begin := p.Index()
	year, ok := p.ConsumeDigit()
	if !ok || !p.ConsumeWord("年", "-", "/", ".") {
		p.SetIndex(begin)
		return 0
	}
	if p.ConsumeMonth() != 0 {
		if year > 3000 {
			panicErr(newErr("恕不能保证%d年的服务", year))
		}
		if year < p.now.Year() {
			panicErr(newErr("起码设个今年的提醒吧，公元%d年几个意思？", year))
		}
		p.timeFields["year"] = year
		return p.Index() - begin
	}
	return 0
}

func (p *LocalParser) ConsumeMonth() int {
	begin := p.Index()
	if p.ConsumeWord("农历", "阴历") {
		panicErr(newErr("暂不支持设置农历提醒哦~"))
	}
	if p.ConsumeWord("工作日") {
		panicErr(newErr("暂不支持工作日提醒哦~"))
	}
	month, ok := p.ConsumeDigit()
	if !ok || !p.ConsumeWord("月", "-", "/", ".") {
		p.SetIndex(begin)
		return 0
	}
	if month > 12 {
		panicErr(newErr("一年哪有%d个月！", month))
	}
	if p.ConsumeDay() != 0 {
		p.timeFields["month"] = month
		return p.Index() - begin
	}
	p.SetIndex(begin)
	return 0
}

func (p *LocalParser) ConsumeDay() int {
	begin := p.Index()
	if strings.HasSuffix(p.CurrentWord(), "节") {
		panicErr(newErr("暂不支持各种节假日提醒哦~"))
	}
	day, ok := p.ConsumeDigit()
	if !ok || (!p.ConsumeWord("日", "号") && begin == p.parseBegin) {
		p.SetIndex(begin)
		return 0
	}
	if day > 31 {
		panicErr(newErr("一个月哪有%d天！", day))
	}
	p.timeFields["day"] = day
	p.ConsumeWord("(", "（")
	if p.ConsumeWord("周", "星期") {
		if !p.ConsumeWord("日", "天") {
			p.ConsumeDigit()
		}
		p.ConsumeWord(")", "）")
	}
	if p.ConsumeHour() == 0 {
		p.timeFields["hour"] = DEFAULT_HOUR
		p.timeFields["minute"] = DEFAULT_MINUTE
	}
	p.ExcludeTimeRange(p.ConsumeDay)
	return p.Index() - begin
}

func (p *LocalParser) ConsumeHour() int {
	begin1 := p.Index()
	if p.ConsumeWord("凌晨", "半夜", "夜里", "深夜") {
		p.afternoon = false
		p.deltaFields["days"] = 1
		p.timeFields["hour"] = 0
		p.timeFields["minute"] = DEFAULT_MINUTE
	} else if p.ConsumeWord("早", "早上", "早晨", "今早", "上午") {
		p.afternoon = false
		p.timeFields["hour"] = DEFAULT_HOUR
		p.timeFields["minute"] = DEFAULT_MINUTE
	} else if p.ConsumeWord("中午") {
		p.afternoon = false
		p.timeFields["hour"] = 12
		p.timeFields["minute"] = DEFAULT_MINUTE
	} else if p.ConsumeWord("下午") {
		p.afternoon = true
		p.timeFields["hour"] = 13
		p.timeFields["minute"] = DEFAULT_MINUTE
	} else if p.ConsumeWord("傍晚") {
		p.afternoon = true
		p.timeFields["hour"] = 18
		p.timeFields["minute"] = DEFAULT_MINUTE
	} else if p.ConsumeWord("晚上", "今晚") {
		p.afternoon = true
		p.timeFields["hour"] = 20
		p.timeFields["minute"] = DEFAULT_MINUTE
	}

	begin2 := p.Index()
	hour, ok := p.ConsumeDigit()
	if !ok || !p.ConsumeWord("点", "点钟", "点整", ":", "：", ".", "時", "时") {
		p.SetIndex(begin2)
		return p.Index() - begin1
	}
	if p.afternoon && hour == 0 {
		p.deltaFields["days"] = 1
	} else if hour < 12 {
		if p.afternoon || (p.now.Hour() >= 12 && len(p.timeFields) == 0 &&
			len(p.deltaFields) == 0 && len(p.repeat) == 0) {
			hour += 12
		}
	}
	if !(0 <= hour && hour <= 24) {
		panicErr(newErr("一天哪有%d小时！", hour))
	}
	p.timeFields["hour"] = hour
	if p.ConsumeMinute() == 0 {
		p.timeFields["minute"] = DEFAULT_MINUTE
	}
	p.ExcludeTimeRange(p.ConsumeHour)
	return p.Index() - begin1
}

func (p *LocalParser) ConsumeMinute() int {
	begin := p.Index()
	if minute, ok := p.ConsumeDigit(); ok {
		if !(0 <= minute && minute <= 60) {
			panicErr(newErr("一小时哪有%d分钟！", minute))
		}
		p.timeFields["minute"] = minute
		p.ConsumeWord("分", "分钟", ":")
		p.ConsumeSecond()
	} else if p.ConsumeWord("半") {
		p.timeFields["minute"] = 30
	} else if p.CurrentWord() == "1" && p.PeekNextWord(1) == "刻" {
		p.Advance(2)
		p.timeFields["minute"] = 15
	} else if p.CurrentWord() == "3" && p.PeekNextWord(1) == "刻" {
		p.Advance(2)
		p.timeFields["minute"] = 45
	}
	return p.Index() - begin
}

func (p *LocalParser) ConsumeSecond() int {
	begin := p.Index()
	if second, ok := p.ConsumeDigit(); ok {
		if p.ConsumeWord("秒", "秒钟") {
			if !(0 <= second && second <= 60) {
				panicErr(newErr("一分钟哪有%d秒！", second))
			}
			p.timeFields["second"] = second
			return p.Index() - begin
		}
	}
	p.SetIndex(begin)
	return 0
}

func (p *LocalParser) ExcludeTimeRange(next func() int) {
	ri := p.Index()
	if p.ConsumeWord("到", "至", "-", "~") {
		if next() != 0 {
			panicErr(newErr("暂不支持设置连续时间段的提醒(如:周一至周五、下午3点到5点)，请分开设置试试~"))
		}
	}
	p.SetIndex(ri)
}

func (p *LocalParser) ConsumeYearPeriod() int {
	begin := p.Index()
	if p.ConsumeWord("今年") {
		p.deltaFields["years"] = 0
	} else if p.ConsumeWord("明年") {
		p.deltaFields["years"] = 1
	} else if p.ConsumeWord("后年") {
		p.deltaFields["years"] = 2
	} else {
		if tmp, ok := p.ConsumeDigit(); ok && p.CurrentWord() == "年" {
			if pn := p.PeekNextWord(1); pn == "后" || pn == "以后" {
				p.deltaFields["years"] = tmp
				p.Advance(2)
			}
		}
	}
	if _, ok := p.deltaFields["years"]; !ok {
		p.SetIndex(begin)
		return 0
	}
	p.ConsumeWord("的")
	if p.deltaFields["years"] >= 100 {
		panicErr(newErr("恕不能保证%d年后的服务啊！", p.deltaFields["years"]))
	}
	p.ConsumeMonth()
	return p.Index() - begin
}

func (p *LocalParser) ConsumeMonthPeriod() int {
	begin := p.Index()
	if p.ConsumeWord("下个月", "下月") {
		p.deltaFields["months"] = 1
	} else if allDecimal(p.CurrentWord()) {
		if tmp, ok := p.ConsumeDigit(); ok {
			p.ConsumeWord("个")
			if p.CurrentWord() == "月" {
				if pn := p.PeekNextWord(1); pn == "后" || pn == "以后" {
					p.deltaFields["months"] = tmp
					p.Advance(2)
				}
			}
		}
	}
	if _, ok := p.deltaFields["months"]; !ok {
		p.SetIndex(begin)
		return 0
	}
	p.ConsumeWord("的")
	if p.deltaFields["months"] > 100 {
		panicErr(newErr("%d个月跨度太大哦~", p.deltaFields["months"]))
	}
	p.ConsumeDay()
	return p.Index() - begin
}

func (p *LocalParser) ConsumeDayPeriod() int {
	begin := p.Index()
	hasHour := false
	hour := DEFAULT_HOUR
	days := -1
	switch {
	case p.ConsumeWord("今天"):
		days = 0
	case p.ConsumeWord("今早"):
		days = 0
		p.afternoon = false
	case p.ConsumeWord("今晚"):
		days = 0
		p.afternoon = true
		hour = 20
	case p.ConsumeWord("明天", "明日", "明儿"):
		days = 1
	case p.ConsumeWord("明早"):
		days = 1
		p.afternoon = false
	case p.ConsumeWord("明晚"):
		days = 1
		p.afternoon = true
		hour = 20
	case p.ConsumeWord("后天"):
		days = 2
	case p.ConsumeWord("大后天"):
		days = 3
	default:
		if tmp, ok := p.ConsumeDigit(); ok && p.ConsumeWord("天") {
			if p.ConsumeWord("后", "以后") {
				days = tmp
			} else if p.ConsumeHourPeriod() != 0 {
				days = tmp
				hasHour = true
			}
		}
	}
	if days < 0 {
		p.SetIndex(begin)
		return 0
	}
	if days > 1000 {
		panicErr(newErr("%d天跨度太大哦~", days))
	}
	p.deltaFields["days"] = days
	p.ConsumeWord("(", "（")
	if p.ConsumeWord("周", "星期") {
		if !p.ConsumeWord("日", "天") {
			p.ConsumeDigit()
		}
		p.ConsumeWord(")", "）")
	}
	if !hasHour && p.ConsumeHour() == 0 {
		p.timeFields["hour"] = hour
		// Python: random.randint(0, 3)
		p.timeFields["minute"] = rand.Intn(4)
	}
	return p.Index() - begin
}

func (p *LocalParser) ConsumeWeekdayPeriod() int {
	begin := p.Index()
	weekday := -1
	weekDelta := 0
	if p.ConsumeWord("周", "下周", "下个周", "星期", "下星期", "下个星期", "礼拜", "下礼拜", "下个礼拜") {
		if p.ConsumeWord("日", "天") {
			weekday = 6
		} else if _, ok := p.ConsumeDigit(false); ok {
			weekday = p.consumeDigitPull() - 1
			if !(0 <= weekday && weekday <= 5) {
				panicErr(newErr("一周哪有%d天！", weekday+1))
			}
			// Python: self.now.weekday() (Monday=0)；Go Weekday() 为 Sunday=0
			if pyNow := (int(p.now.Weekday()) + 6) % 7; pyNow == weekday {
				weekDelta = 1
			}
		}
	} else if allDecimal(p.CurrentWord()) {
		if tmp, ok := p.ConsumeDigit(); ok {
			p.ConsumeWord("个")
			if cw := p.CurrentWord(); (cw == "周" || cw == "星期" || cw == "礼拜") {
				if pn := p.PeekNextWord(1); pn == "后" || pn == "以后" {
					weekDelta = tmp
					p.Advance(2)
				}
			}
		}
	}
	if weekday >= 0 {
		p.deltaFields["weekday"] = weekday
		p.deltaFields["days"] = 1
	} else if weekDelta != 0 {
		if weekDelta > 100 {
			panicErr(newErr("%d星期跨度太大哦~", weekDelta))
		}
		p.deltaFields["weeks"] = weekDelta
	} else {
		p.SetIndex(begin)
		return 0
	}
	if p.ConsumeHour() == 0 {
		p.timeFields["hour"] = DEFAULT_HOUR
		p.timeFields["minute"] = DEFAULT_MINUTE
	}
	p.ExcludeTimeRange(p.ConsumeWeekdayPeriod)
	return p.Index() - begin
}

// consumeDigitPull 消费词元并返回数字。
func (p *LocalParser) consumeDigitPull() int {
	d, _ := p.ConsumeDigit()
	return d
}

func (p *LocalParser) ConsumeHourPeriod() int {
	begin := p.Index()
	if allDecimal(p.CurrentWord()) {
		tmp, _ := p.ConsumeDigit()
		p.ConsumeWord("个")
		if (p.ConsumeWord("半小时") || (p.ConsumeWord("半") && p.ConsumeWord("钟头"))) &&
			p.ConsumeWord("后", "以后") {
			p.deltaFields["hours"] = tmp
			p.deltaFields["minutes"] = 30
		} else if p.ConsumeWord("小时", "钟头") {
			if p.ConsumeWord("后", "以后") || p.ConsumeMinutePeriod() != 0 {
				p.deltaFields["hours"] = tmp
			}
		}
	} else if p.ConsumeWord("半小时") || (p.ConsumeWord("半个") && p.ConsumeWord("小时", "钟头")) {
		if p.ConsumeWord("后", "以后") {
			p.deltaFields["hours"] = 0
			p.deltaFields["minutes"] = 30
		}
	}
	if _, ok := p.deltaFields["hours"]; !ok {
		p.SetIndex(begin)
		return 0
	}
	if p.deltaFields["hours"] > 100 {
		panicErr(newErr("%d小时跨度太大哦~", p.deltaFields["hours"]))
	}
	return p.Index() - begin
}

func (p *LocalParser) ConsumeMinutePeriod() int {
	begin := p.Index()
	if minuteDelta, ok := p.ConsumeDigit(); ok {
		if p.ConsumeWord("分", "分钟") {
			p.ConsumeSecondPeriod()
			p.ConsumeWord("后", "以后")
			if minuteDelta > 1000 {
				panicErr(newErr("%d分钟跨度太大哦~", minuteDelta))
			}
			p.deltaFields["minutes"] = minuteDelta
			return p.Index() - begin
		}
	} else if p.ConsumeWord("等会", "一会", "一会儿") {
		p.deltaFields["minutes"] = 10
		return p.Index() - begin
	}
	p.SetIndex(begin)
	return 0
}

func (p *LocalParser) ConsumeSecondPeriod() int {
	begin := p.Index()
	if secondDelta, ok := p.ConsumeDigit(); ok {
		if p.ConsumeWord("秒", "秒钟") {
			p.ConsumeWord("后", "以后")
			if secondDelta > 10000 {
				panicErr(newErr("%d秒跨度太大哦~", secondDelta))
			}
			p.deltaFields["seconds"] = secondDelta
			return p.Index() - begin
		}
	}
	p.SetIndex(begin)
	return 0
}

// panicErr 复用 Python 的 raise ParseError 流程。
func panicErr(err error) {
	panic(err)
}

// ---- 时间运算 ----

// applyDelta 对应 Python `now += relativedelta(**delta)`（local_parser.py:153）：
// - years/months 采用 dateutil 的"月末 clamp"（1/31 + 1个月 => 2月底）；
// - days/weeks/hours/minutes/seconds 自然进位；
// - weekday 在其它字段进位后的日期上做 dateutil ">=目标" 修正（Python Monday=0）。
func applyDelta(t *time.Time, d map[string]int) error {
	mon := int64(int(t.Month()) - 1 + d["years"]*12 + d["months"])
	yy := t.Year() + int(mon/12)
	md := mon % 12
	if md < 0 {
		yy--
		md += 12
	}
	mm := int(md) + 1
	day := t.Day()
	if last := lastDayOfMonth(yy, mm); day > last {
		day = last
	}
	// days/weeks 自然进位
	day += d["days"] + d["weeks"]*7
	base := time.Date(yy, time.Month(mm), day, 0, 0, 0, 0, t.Location())
	if wd, ok := d["weekday"]; ok {
		cur := (int(base.Weekday()) + 6) % 7 // Go Sunday=0 -> Python Monday=0
		delta := (wd - cur + 7) % 7
		base = base.AddDate(0, 0, delta)
	}
	nt := time.Date(base.Year(), base.Month(), base.Day(),
		t.Hour()+d["hours"], t.Minute()+d["minutes"], t.Second()+d["seconds"], 0, t.Location())
	*t = nt
	return nil
}

// lastDayOfMonth 返回 (y, m) 所在月份的天数（m 可为 12 越界的简化写法）。
func lastDayOfMonth(y, m int) int {
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// hasRepeat 复刻 Remind.has_repeat 语义：repeat 非空且至少有一个正步长。
func hasRepeat(repeat map[string]int) bool {
	if len(repeat) == 0 {
		return false
	}
	for _, v := range repeat {
		if v > 0 {
			return true
		}
	}
	return false
}

// rescheduleResult 复刻 Remind.reschedule（remind/models/remind.py:209）：
// 把重复提醒的时间推进到未来（相对 now），并处理 monthly edge case 与死循环保护。
func rescheduleResult(res *ParseResult, now time.Time) bool {
	if !hasRepeat(res.Repeat) {
		return false
	}
	notify := res.Time
	if now.Before(notify) {
		return false
	}
	delete(res.Repeat, REPEAT_KEY_MINUTE) // 不允许每分钟重复
	delta := map[string]int{}
	for k, v := range res.Repeat {
		switch k {
		case REPEAT_KEY_YEAR:
			delta["years"] = v
		case REPEAT_KEY_MONTH:
			delta["months"] = v
		case REPEAT_KEY_DAY:
			delta["days"] = v
		case REPEAT_KEY_WEEK:
			delta["weeks"] = v
		case REPEAT_KEY_HOUR:
			delta["hours"] = v
		case REPEAT_KEY_MINUTE:
			delta["minutes"] = v
		}
	}
	const originalDayKey = "original_day"
	lastNotify := notify
	originalDay := lastNotify.Day()
	if od, ok := res.Repeat[originalDayKey]; ok {
		originalDay = od
	}
	for !now.Before(notify) {
		if err := applyDelta(&res.Time, delta); err != nil {
			return false
		}
		// monthly edge case：(如)每月30号，二月份应取月末
		if _, ok := res.Repeat[REPEAT_KEY_MONTH]; ok {
			if res.Time.Day() != originalDay {
				cand := time.Date(res.Time.Year(), res.Time.Month(), originalDay,
					res.Time.Hour(), res.Time.Minute(), res.Time.Second(), 0, res.Time.Location())
				if cand.Day() == originalDay {
					res.Time = cand
				} else {
					res.Repeat[originalDayKey] = originalDay
				}
			}
		}
		notify = res.Time
		if !notify.After(lastNotify) {
			return false // 死循环保护
		}
	}
	return true
}

func applyReplace(t *time.Time, f map[string]int) error {
	yy := t.Year()
	if v, ok := f["year"]; ok {
		yy = v
	}
	m := int(t.Month())
	if v, ok := f["month"]; ok {
		m = v
	}
	d := t.Day()
	if v, ok := f["day"]; ok {
		d = v
	}
	hh := t.Hour()
	if v, ok := f["hour"]; ok {
		hh = v
	}
	mi := t.Minute()
	if v, ok := f["minute"]; ok {
		mi = v
	}
	ss := t.Second()
	if v, ok := f["second"]; ok {
		ss = v
	}
	nt := time.Date(yy, time.Month(m), d, hh, mi, ss, 0, t.Location())
	if nt.Day() != d {
		return fmt.Errorf("invalid date")
	}
	*t = nt
	return nil
}
