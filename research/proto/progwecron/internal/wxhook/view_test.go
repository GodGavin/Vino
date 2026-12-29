package wxhook

import (
	"crypto/sha1"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// sign 复刻 wechatpy.utils.check_signature 的签名串计算，供测试构造合法请求。
func sign(token, timestamp, nonce string) string {
	parts := []string{token, timestamp, nonce}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return fmt.Sprintf("%x", sum)
}

func TestCheckSignature(t *testing.T) {
	// 官方/历史测试向量：token '123', timestamp '1500000000', nonce 'nonce123'
	token, timestamp, nonce := "123", "1500000000", "nonce123"
	good := sign(token, timestamp, nonce)
	if good != "4e0d68d587d1433257aa2d409f1e4d3a431c0a89" {
		t.Fatalf("测试向量不符: got %s", good)
	}
	if !CheckSignature(token, good, timestamp, nonce) {
		t.Error("合法签名应通过校验")
	}
	if CheckSignature(token, "deadbeef", timestamp, nonce) {
		t.Error("伪造签名不应通过校验")
	}
	if CheckSignature(token, good, timestamp, "wrong-nonce") {
		t.Error("nonce 不匹配不应通过校验")
	}
	if CheckSignature(token, good, timestamp, "") {
		t.Error("缺少 nonce 不应通过校验")
	}
}

// newHook 构造带签名 token 的 webhook。
func newHook(t *testing.T) *WeChatHook {
	h, _, _, _ := newEnv(t)
	return NewWeChatHook(h, "test-token")
}

func TestWeChatHookInvalidSignature(t *testing.T) {
	h := newHook(t)
	req := httptest.NewRequest(http.MethodGet, "/wxhook?signature=abc&timestamp=1&nonce=2", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Body.String() != "Welcome to WeCron" {
		t.Errorf("非法签名应返回 Welcome to WeCron，实际 %q", rec.Body.String())
	}
}

func TestWeChatHookEcho(t *testing.T) {
	h := newHook(t)
	ts, nonce := "1500000000", "nonce123"
	u := fmt.Sprintf("/wxhook?signature=%s&timestamp=%s&nonce=%s&echostr=%s",
		sign("test-token", ts, nonce), ts, nonce, "hello-wecron")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Body.String() != "hello-wecron" {
		t.Errorf("GET 应回显 echostr，实际 %q", rec.Body.String())
	}
}

func TestWeChatHookEchoFallback(t *testing.T) {
	h := newHook(t)
	ts, nonce := "1500000000", "nonce123"
	u := fmt.Sprintf("/wxhook?signature=%s&timestamp=%s&nonce=%s",
		sign("test-token", ts, nonce), ts, nonce)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if !strings.Contains(rec.Body.String(), "successfully authorized") {
		t.Errorf("GET 无 echostr 应回授权成功文案，实际 %q", rec.Body.String())
	}
}

func TestWeChatHookPostText(t *testing.T) {
	h, s, _, _ := newEnv(t)
	seedUser(s, "FromUser", nil)
	hook := NewWeChatHook(h, "test-token")
	body := textMsgFor("FromUser", "提醒我明天上午十点开会")

	ts, nonce := "1500000000", "nonce123"
	u := fmt.Sprintf("/wxhook?signature=%s&timestamp=%s&nonce=%s",
		sign("test-token", ts, nonce), ts, nonce)
	req := httptest.NewRequest(http.MethodPost, u, strings.NewReader(body))
	rec := httptest.NewRecorder()
	hook.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST 应 200，实际 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/xml") {
		t.Errorf("Content-Type=%q，期望 text/xml", ct)
	}
	if !strings.Contains(rec.Body.String(), "时间:") {
		t.Errorf("应含 时间:，实际:\n%s", rec.Body.String())
	}
}

func TestWeChatHookBadXML(t *testing.T) {
	h := newHook(t)
	ts, nonce := "1500000000", "nonce123"
	u := fmt.Sprintf("/wxhook?signature=%s&timestamp=%s&nonce=%s",
		sign("test-token", ts, nonce), ts, nonce)
	req := httptest.NewRequest(http.MethodPost, u, strings.NewReader("<not-xml"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Illegal message from weixin") {
		t.Errorf("坏 XML 应返回 Illegal message，实际 %q", rec.Body.String())
	}
}

func TestWeChatHookMethodNotAllowed(t *testing.T) {
	h := newHook(t)
	ts, nonce := "1500000000", "nonce123"
	u := fmt.Sprintf("/wxhook?signature=%s&timestamp=%s&nonce=%s",
		sign("test-token", ts, nonce), ts, nonce)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, u, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT 应 405，实际 %d", rec.Code)
	}
}
