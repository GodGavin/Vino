package model

import (
	"math"
	"strconv"
)

// PyFloat 复刻 Python 的 str(float) / repr(float)，即 JSON 序列化 float 的
// 表现形式：整数值浮点补 .0（str(1.0) == "1.0"，json.dumps 也用 "1.0"），
// 其余用最短往返十进制（Go 的 %v 会把 1.0 缩成 "1"，这里修正）。
// 供 eosram 的消息文案（"超过1.0"）与 JSON 输出（threshold: 1.0）共用。
func PyFloat(v float64) string {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
