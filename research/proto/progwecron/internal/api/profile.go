package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"myos/wecron/internal/model"
)

// 本文件复刻 wechat_user/views.py 的 ProfileViewSet 与 wechat_user/serializers.py
// 的 UserSerializer：
//
//	http_method_names = ['patch', 'get']
//	get_object() 返回 request.user（无归属校验）。
//	可写字段（read_only: nickname/headimgurl/id）：
//	  morning_greeting     TimeField(max_length 无, null=True, default='08:00')
//	                       → required=False, allow_null=True；null → None；
//	                         其余走 django.utils.dateparse.parse_time（前缀匹配），
//	                         归一化存 isoformat('HH:MM:SS[.ffffff]')。
//	  notify_subscription  NullBooleanField(default=True) → required=False，
//	                       恒 allow_null=True；TRUE/FALSE/NULL 值集合见下。
//	  timezone             CharField(max_length=64, default=settings.TIME_ZONE，
//	                       非 null 非 blank) → required=False, allow_null=False,
//	                       allow_blank=False, trim_whitespace=True。

// profileView 处理 /profile/api/：GET retrieve / PATCH partial_update。
// 全串行仅 401（认证）前置；节流只有 UserRateThrottle（ScopedRateThrottle 无
// scope 恒放行，'user':'1000/day' 每请求计数）。
func (s *Server) profileView(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	allowed, wait := s.throttleManager().check("", getIdent(r), "", s.throttleUserRate())
	if !allowed {
		s.writeThrottled(w, r, wait)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, serializeUser(user))
	case http.MethodPatch:
		s.profilePatch(w, r, user)
	default:
		s.methodNotAllowed(w, r, "GET, PATCH")
	}
}

// profilePatch 对应 UpdateModelMixin.partial_update：只更新 body 中提供的可写字段，
// 校验失败 → 400（字段错误），成功 → 200 返回序列化后的完整用户。
func (s *Server) profilePatch(w http.ResponseWriter, r *http.Request, user *model.WechatUser) {
	body, err := readObject(r)
	if err != nil {
		s.apiError(w, r, http.StatusBadRequest, "JSON parse error")
		return
	}
	in, fe := s.parseProfileInput(body)
	if len(fe) > 0 {
		s.fieldError(w, r, fe)
		return
	}
	// get_object() = request.user，setattr 后 save()。
	if in.morningSet {
		user.MorningGreeting = in.morning
	}
	if in.notifySet {
		user.NotifySubscription = in.notif
	}
	if in.timezoneSet {
		user.Timezone = in.timezone
	}
	if err := s.Store.SaveUser(user); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serializeUser(user))
}

// profileInput 一次 /profile/api/ PATCH 解析出的可写字段。
type profileInput struct {
	morningSet  bool
	morning     string
	notifySet   bool
	notif       bool
	timezoneSet bool
	timezone    string
}

// timeOnlyError DRF 的时间格式错误文案（humanized 'hh:mm[:ss[.uuuuuu]]'）。
const timeOnlyError = "Time has wrong format. Use one of these formats instead: hh:mm[:ss[.uuuuuu]]."

// parseProfileInput 依 UserSerializer 校验 morning_greeting / notify_subscription /
// timezone；读字段（nickname/headimgurl/id）与未知键一律忽略（DRF 只校验可写字段）。
func (s *Server) parseProfileInput(body map[string]interface{}) (*profileInput, map[string]string) {
	in := &profileInput{}
	fe := map[string]string{}

	if v, ok := body["morning_greeting"]; ok {
		if v == nil {
			// TimeField(null=True)：null → None 持久化。Go 模型字段为非指针 string，
			// 无法表达 null，故 no-op（documented deviation）：不改动现值。
		} else if out, ok := parseTimeOnly(v); ok {
			in.morningSet = true
			in.morning = out
		} else {
			fe["morning_greeting"] = timeOnlyError
		}
	}

	if v, ok := body["notify_subscription"]; ok {
		seen, val, errMsg := parseNotif(v)
		in.notifySet = seen
		in.notif = val
		if errMsg != "" {
			fe["notify_subscription"] = errMsg
		}
	}

	if v, ok := body["timezone"]; ok {
		if out, errMsg := parseTimezone(v); errMsg != "" {
			fe["timezone"] = errMsg
		} else {
			in.timezoneSet = true
			in.timezone = out
		}
	}

	if len(fe) > 0 {
		return nil, fe
	}
	return in, nil
}

// timeOnlyRe 对应 django.utils.dateparse.time_re：^ 起锚、前缀匹配（不要求结尾）。
// Django 用 re.match（从开头匹配，允许多余尾部字符）。
var timeOnlyRe = regexp.MustCompile(`^(?P<hour>\d{1,2}):(?P<minute>\d{2})(?::(?P<second>\d{2})(?:\.(?P<microsecond>\d{1,6})\d*)?)?`)

// parseTimeOnly 复刻 parse_time + time()：返回 Django 字段保存后序列化的
// isoformat()（'HH:MM:SS'，微秒非零加 '.ffffff'）；非字符串或越界 → (_, false)。
func parseTimeOnly(v interface{}) (string, bool) {
	str, ok := v.(string)
	if !ok {
		return "", false // TypeError
	}
	m := timeOnlyRe.FindStringSubmatch(str)
	if m == nil {
		return "", false
	}
	hour, err1 := strconv.Atoi(m[1])
	minute, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return "", false
	}
	second := 0
	if m[3] != "" {
		if second, err1 = strconv.Atoi(m[3]); err1 != nil {
			return "", false
		}
	}
	micro := 0
	if m[4] != "" {
		// microsecond.ljust(6, '0')
		raw := m[4]
		if len(raw) < 6 {
			raw += strings.Repeat("0", 6-len(raw))
		}
		micro, _ = strconv.Atoi(raw)
	}
	// time(hour, minute, second, microsecond) 越界抛 ValueError → invalid。
	if hour > 23 || minute > 59 || second > 59 {
		return "", false
	}
	out := fmt.Sprintf("%02d:%02d:%02d", hour, minute, second)
	if micro != 0 {
		out += fmt.Sprintf(".%06d", micro)
	}
	return out, true
}

// parseNotif 复刻 DRF 3.6.4 NullBooleanField.to_internal_value：
// 值集合按 Python set 的 ==/hash 语义判定（float64(1)==1、float64(0)==0）。
// 返回 (是否设置, 归一化值, 错误文案)；null 值为“设置但落值 null”——Go 的
// bool 字段无法表达 null，与 morning_greeting 同理 no-op（documented deviation），
// 这里返回 seen=false，调用方不改动现值。
func parseNotif(v interface{}) (seen, val bool, errMsg string) {
	switch x := v.(type) {
	case nil:
		// JSON null → Python None ∈ NULL_VALUES → 返回 None → no-op（不改现值）。
		return false, false, ""
	case bool:
		return true, x, ""
	case string:
		switch x {
		case "t", "T", "true", "True", "TRUE", "1":
			return true, true, ""
		case "f", "F", "false", "False", "FALSE", "0":
			return true, false, ""
		case "n", "N", "null", "Null", "NULL", "":
			return false, false, "" // NULL_VALUES → None → no-op
		}
	case float64:
		if x == 1.0 {
			return true, true, ""
		}
		if x == 0.0 {
			return true, false, ""
		}
	}
	return false, false, fmt.Sprintf(`"%v" is not a valid boolean.`, v)
}

// parseTimezone 复刻 CharField(max_length=64, allow_null/blank=False, trim_whitespace=True)。
// DRF 校验顺序：null → 'This field may not be null.'；非字符串 → 'Not a valid string.'；
// trim 后空 → 'This field may not be blank.'；超长（MaxLengthValidator）→
// 'Ensure this field has no more than 64 characters.'。
func parseTimezone(v interface{}) (string, string) {
	if v == nil {
		return "", "This field may not be null."
	}
	str, ok := v.(string)
	if !ok {
		return "", "Not a valid string."
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return "", "This field may not be blank."
	}
	if len(str) > 64 {
		return "", "Ensure this field has no more than 64 characters."
	}
	return str, ""
}
