package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// fixedNow 固定“当前时刻”（UTC），对应 Python 测试的 timezone.now() 打桩。
func fixedNow() time.Time { return time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC) }

// fakeDoer 本地处理微信 API 请求（无需真实网络），按 URL.Path 分发。
type fakeDoer struct {
	mu     sync.Mutex
	onPath map[string]func(*http.Request) (*http.Response, error)
}

func (f *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fn, ok := f.onPath[req.URL.Path]; ok {
		return fn(req)
	}
	return &http.Response{
		StatusCode: 404, Status: "404 Not Found",
		Body: io.NopCloser(strings.NewReader("")), Header: http.Header{},
	}, nil
}

func jsonResponse(v interface{}) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: 200, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(b)),
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
}

// newAPI 构造检测用 API Server：内存 store + fake 微信客户端。
// fake 预置 /cgi-bin/token、/cgi-bin/qrcode/create、/sns/oauth2/access_token：
//   - code=bad  → errcode 错误（OAuth 失败）
//   - code=guest→ 返回新 openid（guest-openid，DB 无此用户）
//   - 其它      → 返回 user-openid（DB 预置用户）
func newAPI(t *testing.T, opts ...func(*Server)) (*Server, *store.MemoryStore, *fakeDoer, *wechat.Client) {
	t.Helper()
	fake := &fakeDoer{
		onPath: map[string]func(*http.Request) (*http.Response, error){
			"/cgi-bin/token": func(*http.Request) (*http.Response, error) {
				return jsonResponse(map[string]interface{}{"access_token": "1234567890", "expires_in": 7200}), nil
			},
			"/cgi-bin/ticket/getticket": func(*http.Request) (*http.Response, error) {
				return jsonResponse(map[string]interface{}{"ticket": "JSAPI_TICKET", "expires_in": 7200}), nil
			},
			"/cgi-bin/qrcode/create": func(*http.Request) (*http.Response, error) {
				return jsonResponse(map[string]interface{}{
					"ticket": "TICKET123", "expire_seconds": 2592000,
					"url": "http://weixin.qq.com/q/TICKET123",
				}), nil
			},
			"/cgi-bin/media/get": func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("media_id") == "missing" {
					return jsonResponse(map[string]interface{}{"errcode": 40007, "errmsg": "invalid media_id"}), nil
				}
				return &http.Response{
					StatusCode: 200, Status: "200 OK",
					Body:   io.NopCloser(strings.NewReader("fake-media-bytes")),
					Header: http.Header{"Content-Type": []string{"image/jpeg"}},
				}, nil
			},
			"/sns/oauth2/access_token": func(r *http.Request) (*http.Response, error) {
				switch r.URL.Query().Get("code") {
				case "bad":
					return jsonResponse(map[string]interface{}{"errcode": 40029, "errmsg": "invalid code"}), nil
				case "guest":
					return jsonResponse(map[string]interface{}{"access_token": "t", "openid": "guest-openid"}), nil
				default:
					return jsonResponse(map[string]interface{}{"access_token": "t", "openid": "user-openid"}), nil
				}
			},
		},
	}
	c := wechat.NewClient("wxb000", "secret", fake)
	s := store.NewMemoryStore()
	srv := &Server{
		Store:     s,
		Client:    c,
		Host:      "wecron.betacat.io",
		DefaultTZ: "Asia/Shanghai",
		SecretKey: "test-secret-key",
		Now:       fixedNow,
		Logf:      t.Logf,
	}
	for _, o := range opts {
		o(srv)
	}
	return srv, s, fake, c
}

func strPtr(s string) *string { return &s }

// seedUser 预置用户（默认已订阅、时区 Shanghai、早安 08:00）。
func seedUser(s store.Store, openid string, mutate func(*model.WechatUser)) *model.WechatUser {
	u := &model.WechatUser{
		OpenID:             openid,
		Nickname:           strPtr("测试用户"),
		Subscribe:          true,
		Timezone:           "Asia/Shanghai",
		MorningGreeting:    "08:00",
		NotifySubscription: true,
	}
	if mutate != nil {
		mutate(u)
	}
	if err := s.SaveUser(u); err != nil {
		panic(err)
	}
	return u
}

// seedRemind 预置一条提醒（ID 自动生成，时间设为 48h 后 → 保证晚于“今天 0 点”分页起点）。
func seedRemind(s store.Store, mutate func(*model.Remind)) *model.Remind {
	r := &model.Remind{
		ID:         store.NewID(),
		Time:       fixedNow().Add(48 * time.Hour),
		CreateTime: fixedNow(),
	}
	if mutate != nil {
		mutate(r)
	}
	if err := s.SaveRemind(r); err != nil {
		panic(err)
	}
	return r
}

// authedCookie 生成一个远期失效的会话 cookie（规避测试机器真实时钟依赖）。
func (s *Server) authedCookie(openid string) *http.Cookie {
	exp := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	return &http.Cookie{Name: sessionCookieName, Value: s.SignSession(openid, exp)}
}

// cookieFromHeader 把 Set-Cookie 头的前半段（name=value）转成 *http.Cookie。
func cookieFromHeader(setCookieHeader string) *http.Cookie {
	kv := strings.SplitN(setCookieHeader, ";", 2)[0]
	p := strings.SplitN(kv, "=", 2)
	return &http.Cookie{Name: p[0], Value: p[1]}
}

// do 执行一次 HTTP 请求并返回 (状态码, 响应头, 响应体字符串)。
func do(t *testing.T, h http.Handler, method, target string, body string, cookie *http.Cookie) (int, http.Header, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Header(), rec.Body.String()
}

// mustPOST 快捷 POST（body 为 JSON）。
func mustPOST(t *testing.T, s *Server, target, body string, ck *http.Cookie) (int, string) {
	t.Helper()
	code, _, resp := do(t, s.Handler(), http.MethodPost, target, body, ck)
	return code, resp
}

// mustPatch 快捷 PATCH（profile 只公开 GET/PATCH，DRF PATCH 语义）。
func mustPatch(t *testing.T, s *Server, target, body string, ck *http.Cookie) (int, string) {
	t.Helper()
	code, _, resp := do(t, s.Handler(), http.MethodPatch, target, body, ck)
	return code, resp
}
