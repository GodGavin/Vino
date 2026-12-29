package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const profileTarget = "http://wecron.betacat.io/profile/api/"

func TestProfileRequiresAuth(t *testing.T) {
	s, _, _, _ := newAPI(t)
	code, hdr, _ := do(t, s.Handler(), http.MethodGet, profileTarget, "", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", code)
	}
	if hdr.Get("WWW-Authenticate") == "" {
		t.Error("401 应带 WWW-Authenticate 头（authorize URL）")
	}
}

func TestProfileGet(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, _, body := do(t, s.Handler(), http.MethodGet, profileTarget, "", s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	want := "{\"nickname\":\"测试用户\",\"headimgurl\":null,\"id\":\"user-openid\"," +
		"\"morning_greeting\":\"08:00\",\"notify_subscription\":true,\"timezone\":\"Asia/Shanghai\"}\n"
	if body != want {
		t.Errorf("GET profile 响应\ngot:  %s\nwant: %s", body, want)
	}
}

// TestProfileReadOnlyIgnored：只读/未知字段在 PATCH 中被忽略（DRF 只校验可写字段）。
func TestProfileReadOnlyIgnored(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	body := `{"nickname":"黑客","id":"other-openid","unknown_key":123}`
	code, resp := mustPatch(t, s, profileTarget, body, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, `"nickname":"测试用户"`) {
		t.Errorf("nickname 不应被修改：%s", resp)
	}
	if !strings.Contains(resp, `"id":"user-openid"`) {
		t.Errorf("id 不应被修改：%s", resp)
	}
}

func TestProfilePatchMorningGreeting(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":"09:30"}`, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	// DRF TimeField 以 isoformat 存储，序列化带秒。
	if !strings.Contains(resp, `"morning_greeting":"09:30:00"`) {
		t.Errorf("morning_greeting 未归一化：%s", resp)
	}
}

func TestProfilePatchMorningMicro(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":"23:59:59.5"}`, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, `"morning_greeting":"23:59:59.500000"`) {
		t.Errorf("微秒未补零：%s", resp)
	}
}

func TestProfilePatchMorningInvalid(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":"8:5"}`, s.authedCookie(u.OpenID))
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	want := `{"morning_greeting":["Time has wrong format. Use one of these formats instead: hh:mm[:ss[.uuuuuu]]."]}`
	if resp != want+"\n" {
		t.Errorf("非法格式响应\ngot:  %s\nwant: %s", resp, want+"\n")
	}
}

func TestProfilePatchMorningHourInvalid(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":"24:00"}`, s.authedCookie(u.OpenID))
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, timeOnlyError) {
		t.Errorf("200 校验失败消息：%s", resp)
	}
}

// TestProfilePatchMorningNullNoop：null → 存 None；Go string 模型无法表达 → no-op。
func TestProfilePatchMorningNullNoop(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	if code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":"09:30"}`, s.authedCookie(u.OpenID)); code != http.StatusOK {
		t.Fatalf("预置失败 %d：%s", code, resp)
	}
	code, resp := mustPatch(t, s, profileTarget, `{"morning_greeting":null}`, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("null 期望 200，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, `"morning_greeting":"09:30:00"`) {
		t.Errorf("null 不应改动现值：%s", resp)
	}
}

func TestProfilePatchNotif(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"true", `{"notify_subscription":true}`, `"notify_subscription":true`},
		{"false", `{"notify_subscription":false}`, `"notify_subscription":false`},
		{"数字 1", `{"notify_subscription":1}`, `"notify_subscription":true`},
		{"数字 0", `{"notify_subscription":0}`, `"notify_subscription":false`},
		{"字符串 t", `{"notify_subscription":"t"}`, `"notify_subscription":true`},
		{"字符串 false", `{"notify_subscription":"false"}`, `"notify_subscription":false`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, st, _, _ := newAPI(t)
			u := seedUser(st, "user-openid", nil)
			code, resp := mustPatch(t, s, profileTarget, c.body, s.authedCookie(u.OpenID))
			if code != http.StatusOK {
				t.Fatalf("期望 200，实际 %d：%s", code, resp)
			}
			if !strings.Contains(resp, c.want) {
				t.Errorf("notify_subscription = %s，期望含 %s", resp, c.want)
			}
		})
	}
}

func TestProfilePatchNotifInvalid(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"notify_subscription":"maybe"}`, s.authedCookie(u.OpenID))
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	want := `{"notify_subscription":["\"maybe\" is not a valid boolean."]}`
	if resp != want+"\n" {
		t.Errorf("非法布尔响应\ngot:  %s\nwant: %s", resp, want+"\n")
	}
}

// TestProfilePatchNotifNullNoop：null → None → 不改。
func TestProfilePatchNotifNullNoop(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"notify_subscription":null}`, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("null 期望 200，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, `"notify_subscription":true`) {
		t.Errorf("null 不应改动现值：%s", resp)
	}
}

func TestProfilePatchTimezone(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, resp := mustPatch(t, s, profileTarget, `{"timezone":"  UTC  "}`, s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	if !strings.Contains(resp, `"timezone":"UTC"`) {
		t.Errorf("timezone 未 trim：%s", resp)
	}
}

func TestProfilePatchTimezoneErrors(t *testing.T) {
	long := strings.Repeat("a", 65)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"null", `{"timezone":null}`, `{"timezone":["This field may not be null."]}`},
		{"非字符串", `{"timezone":123}`, `{"timezone":["Not a valid string."]}`},
		{"空白", `{"timezone":"   "}`, `{"timezone":["This field may not be blank."]}`},
		{"超长", fmt.Sprintf(`{"timezone":%q}`, long), `{"timezone":["Ensure this field has no more than 64 characters."]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, st, _, _ := newAPI(t)
			u := seedUser(st, "user-openid", nil)
			code, resp := mustPatch(t, s, profileTarget, c.body, s.authedCookie(u.OpenID))
			if code != http.StatusBadRequest {
				t.Fatalf("期望 400，实际 %d：%s", code, resp)
			}
			if resp != c.want+"\n" {
				t.Errorf("时区错误响应\ngot:  %s\nwant: %s", resp, c.want+"\n")
			}
		})
	}
}

// TestProfileMultiErrorSorted：多字段错误按 field 名排序输出。
func TestProfileMultiErrorSorted(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	body := `{"morning_greeting":"8:5","timezone":null}`
	code, resp := mustPatch(t, s, profileTarget, body, s.authedCookie(u.OpenID))
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	// morning_greeting < timezone，按字典序。
	want := `{"morning_greeting":["Time has wrong format. Use one of these formats instead: hh:mm[:ss[.uuuuuu]]."],` +
		`"timezone":["This field may not be null."]}` + "\n"
	if resp != want {
		t.Errorf("多字段错误响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestProfileMethodNotAllowed(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, hdr, resp := do(t, s.Handler(), http.MethodPost, profileTarget, "", s.authedCookie(u.OpenID))
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("期望 405，实际 %d", code)
	}
	if allow := hdr.Get("Allow"); allow != "GET, PATCH" {
		t.Errorf("Allow = %q，期望 GET, PATCH", allow)
	}
	if resp != `{"detail":"Method \"POST\" not allowed."}`+"\n" {
		t.Errorf("405 响应：%s", resp)
	}
}

// TestProfileThrottle：UserRateThrottle 每请求计数；rate 1/min → 第二次拒绝。
func TestProfileThrottle(t *testing.T) {
	s, st, _, _ := newAPI(t, func(s *Server) { s.ThrottleUserRate = "1/min" })
	u := seedUser(st, "user-openid", nil)
	ck := s.authedCookie(u.OpenID)
	code, _, _ := do(t, s.Handler(), http.MethodGet, profileTarget, "", ck)
	if code != http.StatusOK {
		t.Fatalf("第一次期望 200，实际 %d", code)
	}
	code, hdr, resp := do(t, s.Handler(), http.MethodGet, profileTarget, "", ck)
	if code != http.StatusTooManyRequests {
		t.Fatalf("第二次期望 429，实际 %d：%s", code, resp)
	}
	if ra := hdr.Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After = %q，期望 60", ra)
	}
	want := `{"detail":"Request was throttled. Expected available in 60 seconds."}` + "\n"
	if resp != want {
		t.Errorf("429 响应\ngot:  %s\nwant: %s", resp, want)
	}
}
