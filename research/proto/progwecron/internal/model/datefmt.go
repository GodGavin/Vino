package model

import (
	"strconv"
	"strings"
	"time"
)

// chineseWeekday 复刻 Django zh-hans locale 的 WEEK_DAYS（date_format 里的 D 格式符）。
var chineseWeekday = []string{
	0: "周日",
	1: "周一",
	2: "周二",
	3: "周三",
	4: "周四",
	5: "周五",
	6: "周六",
}

// weekDayNames 复刻 Django 英文 WEEK_DAYS，用于喜忌转换等（暂留）。
var weekDayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// FormatDjango 复刻 django.utils.formats.date_format(dt, format, use_l10n=True) 的 zh-hans 行为。
// 支持 WeCron 用到的全部格式符：Y m n d j D l G H h i s（其它字符原样输出）。
func FormatDjango(dt time.Time, format string) string {
	var b strings.Builder
	runes := []rune(format)
	w := int(dt.Weekday())
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case 'Y':
			b.WriteString(strconv.Itoa(dt.Year()))
		case 'y':
			b.WriteString(two(dt.Year() % 100))
		case 'm':
			b.WriteString(two(int(dt.Month())))
		case 'n':
			b.WriteString(strconv.Itoa(int(dt.Month())))
		case 'd':
			b.WriteString(two(dt.Day()))
		case 'j':
			b.WriteString(strconv.Itoa(dt.Day()))
		case 'D':
			b.WriteString(chineseWeekday[w])
		case 'l':
			b.WriteString(weekDayNames[w])
		case 'G':
			b.WriteString(strconv.Itoa(dt.Hour()))
		case 'g':
			h := dt.Hour() % 12
			if h == 0 {
				h = 12
			}
			b.WriteString(strconv.Itoa(h))
		case 'H':
			b.WriteString(two(dt.Hour()))
		case 'h':
			h := dt.Hour() % 12
			if h == 0 {
				h = 12
			}
			b.WriteString(two(h))
		case 'i':
			b.WriteString(two(dt.Minute()))
		case 's':
			b.WriteString(two(dt.Second()))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func two(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}
