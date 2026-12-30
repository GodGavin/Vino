package api

import (
	"strconv"
	"strings"
	"time"
)

// 本文件复刻 remind/serializers.py 的字段级反序列化（DRF 3.6.4）：
//
//	TimestampField.to_internal_value: datetime.fromtimestamp(int(value)/1000.0, utc)
//	  int() 向零截断；纯数字字符串可解析；bool 按 0/1；None/list/dict 在 Python 中
//	  int() 抛 TypeError → 未捕获 → 500，Go 统一返回 'Invalid format'（documented deviation）。
//	  defer | IntegerField: bool 或非 (int,float,string) → 'A valid integer is required.'；
//	        int(data) 截断小数。
//	desc/title/external_url | CharField: 非字符串 → 'Not a valid string.'。
//	repeat | JSONField (postgres): 仅做 json.dumps/loads 往返 → 任意 JSON 都过；
//	  Go 模型限定为 dict of ints（documented deviation），非法 → 'Value must be valid JSON.'。
//	participants | ParticipantSerializer: 输入 = [p['id'] for p in 列表 if 用户存在且 subscribe]
//	  再 set 去重；Go 保留首次出现顺序（Python set 无序，documented deviation）。
//	  列表中混入非 dict / 缺 id / 非字符串 id 在 Python 中会 500，Go 返回
//	  'Not a valid list.'/'Not a valid dict.'/'This field is required.'/'Not a valid string.'。

// remindInput 一次请求体解析出的可写字段。指针 / 开关区分“未提供”与“空值”。
type remindInput struct {
	time            *time.Time
	deferV          *int
	desc            *string
	title           *string // 输入键名 title，写回 model.Event（TitleField(source='event')）
	repeatSet       bool
	repeat          map[string]int
	participantsSet bool
	participants    []string
	externalURL     *string
}

func (in *remindInput) deferOr(def int) int {
	if in.deferV == nil {
		return def
	}
	return *in.deferV
}

func (in *remindInput) descOr(def string) string {
	if in.desc == nil {
		return def
	}
	return *in.desc
}

func (in *remindInput) titleOr(def string) string {
	if in.title == nil {
		return def
	}
	return *in.title
}

func (in *remindInput) repeatOr(def map[string]int) map[string]int {
	if !in.repeatSet {
		return def
	}
	return in.repeat
}

func (in *remindInput) participantsOr(def []string) []string {
	if !in.participantsSet {
		return def
	}
	return in.participants
}

func (in *remindInput) externalOr(def string) string {
	if in.externalURL == nil {
		return def
	}
	return *in.externalURL
}

// parseTime 对应 TimestampField.to_internal_value。
func parseTime(v interface{}) (time.Time, bool) {
	var ms int64
	switch x := v.(type) {
	case float64:
		ms = int64(x) // int()：向零截断
	case string:
		if !strings.HasPrefix(x, "0x") && !strings.HasPrefix(x, "0X") {
			if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
				ms = n
				break
			}
		}
		return time.Time{}, false
	case bool:
		if x {
			ms = 1
		}
	default:
		return time.Time{}, false
	}
	return time.Unix(ms/1000, (ms%1000)*1e6).UTC(), true
}

// parseDefer 对应 IntegerField.to_internal_value（bool 直接失败）。
func parseDefer(v interface{}) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true // int()：截断小数
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return int(n), true
		}
	}
	return 0, false
}

// parseRepeat 复刻 JSONField 的宽松校验：Go 模型为 map[string]int。
// 接受 dict（值为数字，截断为 int）；null 在调用处单独处理为 nil。
func parseRepeat(v interface{}) (map[string]int, bool) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, false
	}
	out := make(map[string]int, len(m))
	for k, val := range m {
		f, ok := val.(float64)
		if !ok {
			return nil, false
		}
		out[k] = int(f)
	}
	return out, true
}

// parseParticipants 对应 ParticipantSerializer.to_internal_value（Go 版校验）。
func (s *Server) parseParticipants(v interface{}) ([]string, string) {
	lst, ok := v.([]interface{})
	if !ok {
		return nil, "Not a valid list."
	}
	var out []string
	seen := make(map[string]bool)
	for _, it := range lst {
		d, ok := it.(map[string]interface{})
		if !ok {
			return nil, "Not a valid dict."
		}
		idv, ok := d["id"]
		if !ok {
			return nil, "This field is required."
		}
		id, ok := idv.(string)
		if !ok {
			return nil, "Not a valid string."
		}
		if seen[id] {
			continue
		}
		u, err := s.Store.GetUser(id)
		if err != nil || !u.Subscribe {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, ""
}

// parseRemindInput 把请求体解析为 remindInput，返回字段错误（DRF 的 field errors）。
// isCreate 控制必填：只有 time 在 create 时必需（desc/title/repeat 均有 model 默认值）。
func (s *Server) parseRemindInput(body map[string]interface{}, isCreate bool) (*remindInput, map[string]string) {
	in := &remindInput{}
	fe := map[string]string{}

	if v, ok := body["time"]; ok {
		if t, ok := parseTime(v); ok {
			in.time = &t
		} else {
			fe["time"] = "Invalid format"
		}
	} else if isCreate {
		fe["time"] = "This field is required."
	}

	if v, ok := body["defer"]; ok {
		if d, ok := parseDefer(v); ok {
			in.deferV = &d
		} else {
			fe["defer"] = "A valid integer is required."
		}
	}

	if v, ok := body["desc"]; ok {
		if sv, ok := v.(string); ok {
			in.desc = &sv
		} else {
			fe["desc"] = "Not a valid string."
		}
	}

	if v, ok := body["title"]; ok {
		if sv, ok := v.(string); ok {
			in.title = &sv
		} else {
			fe["title"] = "Not a valid string."
		}
	}

	if v, ok := body["repeat"]; ok {
		if v == nil {
			in.repeatSet = true
			in.repeat = nil
		} else if m, ok := parseRepeat(v); ok {
			in.repeatSet = true
			in.repeat = m
		} else {
			fe["repeat"] = "Value must be valid JSON."
		}
	}

	if v, ok := body["participants"]; ok {
		if p, errMsg := s.parseParticipants(v); errMsg != "" {
			fe["participants"] = errMsg
		} else {
			in.participantsSet = true
			in.participants = p
		}
	}

	if v, ok := body["external_url"]; ok {
		if sv, ok := v.(string); ok {
			in.externalURL = &sv
		} else {
			fe["external_url"] = "Not a valid string."
		}
	}

	if len(fe) > 0 {
		return nil, fe
	}
	return in, nil
}
