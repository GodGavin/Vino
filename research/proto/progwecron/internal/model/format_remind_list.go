package model

import (
	"fmt"
	"time"
)

// FormatRemindList 复刻 WeCron 的 format_remind_list 静态方法：生成提醒列表文本行
// （每行“表情 时间 - <a>标题</a>”）。wxhook 的“今天/明天提醒”与早安问候共用。
//
// nextRunFound 表示在第一个 ≤ 当前时刻的提醒之后的“最近未来提醒”是否已确定：
// 找到一个就置为 true 并用 Soon 表情，保持整个列表只有一个箭头（与 Python 一致，
// 因为 reminds 已按 time 升序）。
func FormatRemindList(reminds []*Remind, nextRunFound bool, loc *time.Location, now time.Time, host string) []string {
	var list []string
	for _, rem := range reminds {
		emoji := "\U0001F552" // Clock
		if rem.Time.Before(now) {
			emoji = "\U00002713 " // Done
		} else if !nextRunFound {
			nextRunFound = true
			emoji = "\U0001F51C" // Soon
		}
		list = append(list, fmt.Sprintf("%s %s - <a href=\"%s\">%s</a>",
			emoji, rem.LocalTimeString(loc, now, "G:i"),
			rem.AbsoluteURL(host, true), rem.Title()))
	}
	return list
}
