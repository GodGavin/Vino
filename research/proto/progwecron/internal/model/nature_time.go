package model

import (
	"strconv"
	"strings"
	"time"
)

// delta2dict 复刻 remind/utils.py 的 delta2dict：
// 把时长绝对值拆成 年/天/小时/分钟/秒/毫秒 各档整数。
func delta2dict(d time.Duration) map[string]int {
	if d < 0 {
		d = -d
	}
	days := int64(d / (24 * time.Hour))
	secs := int64(d/time.Second) % (24 * 3600)
	micro := int64(d/time.Microsecond) % 1_000_000
	return map[string]int{
		"年": int(days / 365),
		"天": int(days % 365),
		"小时": int(secs / 3600),
		"分钟": int(secs/60) % 60,
		"秒":   int(secs % 60),
		"毫秒": int(micro),
	}
}

// NatureTime 复刻 remind/utils.py 的 nature_time：
// 返回 “11小时28分后” 形式的中文相对时间。
// precision 最多输出多少个非零单位，默认 2。
func NatureTime(dt time.Time, now time.Time) string {
	// Django 的 now 会自动去零秒；这里同样把“现在”取整到秒。
	now = now.Truncate(time.Second)
	delta := dt.Sub(now)

	theTense := "{}后"
	if delta < 0 {
		theTense = "{}前"
	}

	d := delta2dict(delta)
	var hlist []string
	count := 0
	units := []string{"年", "天", "小时", "分钟", "秒", "毫秒"}
	for _, unit := range units {
		if count >= 2 { // precision=2，Python 默认
			break
		}
		if d[unit] == 0 {
			continue // 跳过 0
		}
		if len(hlist) > 0 && unit == units[len(units)-1] {
			break // 跳过 “X秒XX毫秒”
		}
		hlist = append(hlist, strconv.Itoa(d[unit])+unit)
		count++
	}
	human := strings.Join(hlist, "")
	return strings.Replace(theTense, "{}", human, 1)
}
