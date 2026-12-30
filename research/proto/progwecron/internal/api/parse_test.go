package api

import (
	"reflect"
	"testing"
	"time"

	"myos/wecron/internal/model"
)

func TestParseTimeOnly(t *testing.T) {
	cases := []struct {
		name string
		in   interface{}
		want string
		ok   bool
	}{
		{"完整时分", "08:00", "08:00:00", true},
		{"小时补零", "8:05", "08:05:00", true},
		{"完整秒", "23:59:59", "23:59:59", true},
		{"毫秒一位", "23:59:59.5", "23:59:59.500000", true},
		{"微秒精确", "23:59:59.123456", "23:59:59.123456", true},
		{"微秒超长截断", "12:00:01.1234567", "12:00:01.123456", true},
		{"前缀匹配允许多余尾字符", "12:30 whatever", "12:30:00", true},
		{"分钟只一位", "8:5", "", false},
		{"小时越界", "24:00", "", false},
		{"分钟越界", "12:60", "", false},
		{"秒越界", "12:00:99", "", false},
		{"非字符串", 800, "", false},
		{"空串", "", "", false},
		{"无冒号", "0800", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseTimeOnly(c.in)
			if ok != c.ok || got != c.want {
				t.Errorf("parseTimeOnly(%v) = (%q, %v)，期望 (%q, %v)", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestParseNotif(t *testing.T) {
	cases := []struct {
		name    string
		in      interface{}
		seen    bool
		val     bool
		errMsg  string
	}{
		{"bool true", true, true, true, ""},
		{"bool false", false, true, false, ""},
		{"string t", "t", true, true, ""},
		{"string True", "True", true, true, ""},
		{"string 1", "1", true, true, ""},
		{"string f", "f", true, false, ""},
		{"string FALSE", "FALSE", true, false, ""},
		{"string 0", "0", true, false, ""},
		{"float 1", 1.0, true, true, ""},
		{"float 0", 0.0, true, false, ""},
		{"null 大写串", "NULL", false, false, ""},
		{"空串", "", false, false, ""},
		// Go 无 None 字面量；nil 等价于 JSON null。
		{"nil null", nil, false, false, ""},
		{"字符串 maybe", "maybe", false, false, `"maybe" is not a valid boolean.`},
		{"数字 2", 2.0, false, false, `"2" is not a valid boolean.`},
		{"列表", []interface{}{}, false, false, `"[]" is not a valid boolean.`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			seen, val, errMsg := parseNotif(c.in)
			if seen != c.seen || val != c.val || errMsg != c.errMsg {
				t.Errorf("parseNotif(%v) = (%v, %v, %q)，期望 (%v, %v, %q)",
					c.in, seen, val, errMsg, c.seen, c.val, c.errMsg)
			}
		})
	}
}

func TestParseTimezone(t *testing.T) {
	cases := []struct {
		name   string
		in     interface{}
		want   string
		errMsg string
	}{
		{"正常", "Asia/Shanghai", "Asia/Shanghai", ""},
		{"trim 空白", "  UTC  ", "UTC", ""},
		{"null", nil, "", "This field may not be null."},
		{"非字符串", 123, "", "Not a valid string."},
		{"纯空白", "   ", "", "This field may not be blank."},
		{"超64字符", string(make([]byte, 65)), "", "Ensure this field has no more than 64 characters."},
		{"恰好64字符", string(make([]byte, 64)), string(make([]byte, 64)), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, errMsg := parseTimezone(c.in)
			if got != c.want || errMsg != c.errMsg {
				t.Errorf("parseTimezone(%v) = (%q, %q)，期望 (%q, %q)", c.in, got, errMsg, c.want, c.errMsg)
			}
		})
	}
}

func TestParseTime(t *testing.T) {
	epoch := time.Unix(0, 0).UTC()
	ms1 := time.Unix(0, 1*1e6).UTC() // 1ms
	want := time.Unix(1500000000, 0).UTC()
	cases := []struct {
		name string
		in   interface{}
		want time.Time
		ok   bool
	}{
		{"float64 毫秒", 1500000000000.0, want, true},
		{"字符串毫秒", "1500000000000", want, true},
		{"字符串带空白", " 1500000000000 ", want, true},
		{"float64 零", 0.0, epoch, true},
		{"bool true → 1ms", true, ms1, true},
		{"bool false → 0", false, epoch, true},
		{"非数字字符串", "12:30", time.Time{}, false},
		{"十六进制前缀", "0x10", time.Time{}, false},
		{"nil", nil, time.Time{}, false},
		{"列表", []interface{}{}, time.Time{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseTime(c.in)
			if ok != c.ok || (ok && !got.Equal(c.want)) {
				t.Errorf("parseTime(%v) = (%v, %v)，期望 (%v, %v)", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestParseDefer(t *testing.T) {
	cases := []struct {
		name string
		in   interface{}
		want int
		ok   bool
	}{
		{"float64 截断", 3.9, 3, true},
		{"float64 负数", -90.0, -90, true},
		{"字符串", "5", 5, true},
		{"字符串带空白", " 10 ", 10, true},
		{"bool", true, 0, false},
		{"非数字字符串", "abc", 0, false},
		{"nil", nil, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseDefer(c.in)
			if got != c.want || ok != c.ok {
				t.Errorf("parseDefer(%v) = (%d, %v)，期望 (%d, %v)", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestParseRepeat(t *testing.T) {
	okCases := []struct {
		name string
		in   interface{}
		want map[string]int
	}{
		{"基本 dict", map[string]interface{}{"day": 2.0}, map[string]int{"day": 2}},
		{"小数截断", map[string]interface{}{"hour": 1.9}, map[string]int{"hour": 1}},
		{"多键", map[string]interface{}{"day": 1.0, "hour": 3.0}, map[string]int{"day": 1, "hour": 3}},
	}
	for _, c := range okCases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseRepeat(c.in)
			if !ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("parseRepeat(%v) = (%v, %v)，期望 (%v, true)", c.in, got, ok, c.want)
			}
		})
	}
	badCases := []struct {
		name string
		in   interface{}
	}{
		{"非 dict", "str", },
		{"值为字符串", map[string]interface{}{"day": "x"}, },
		{"值为列表", map[string]interface{}{"day": []interface{}{}}, },
		{"nil", nil, },
	}
	for _, c := range badCases {
		t.Run("非法"+c.name, func(t *testing.T) {
			if got, ok := parseRepeat(c.in); ok {
				t.Errorf("parseRepeat(%v) = (%v, true)，期望失败", c.in, got)
			}
		})
	}
}

func TestParseParticipants(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "a-openid", nil)
	seedUser(st, "b-openid", func(u *model.WechatUser) { u.Subscribe = false }) // 未订阅 → 过滤
	seedUser(st, "c-openid", nil)                                               // 不出现，用于 a 重复去重测试

	// 存在且订阅 + 去重
	lst := []interface{}{
		map[string]interface{}{"id": "a-openid"},
		map[string]interface{}{"id": "b-openid"},   // 未订阅 → 跳过
		map[string]interface{}{"id": "a-openid"},   // 重复 → 去重
		map[string]interface{}{"id": "ghost-openid"}, // DB 不存在 → 跳过
	}
	got, errMsg := s.parseParticipants(lst)
	if errMsg != "" {
		t.Fatalf("parseParticipants 意外错误 %q", errMsg)
	}
	if want := []string{"a-openid"}; !reflect.DeepEqual(got, want) {
		t.Errorf("parseParticipants = %v，期望 %v", got, want)
	}

	cases := []struct {
		name string
		in   interface{}
		want string
	}{
		{"非列表", "str", "Not a valid list."},
		{"元素非 dict", []interface{}{"str"}, "Not a valid dict."},
		{"缺 id", []interface{}{map[string]interface{}{"x": 1}}, "This field is required."},
		{"id 非字符串", []interface{}{map[string]interface{}{"id": 1}}, "Not a valid string."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errMsg := s.parseParticipants(c.in)
			if errMsg != c.want {
				t.Errorf("parseParticipants(%v) 错误 = %q，期望 %q", c.in, errMsg, c.want)
			}
		})
	}
}
