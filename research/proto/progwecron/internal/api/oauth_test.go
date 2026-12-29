package api

import (
	"net/http"
	"strings"
	"testing"
)

// baseTarget 测试用绝对地址前缀（对应 Server.Host）。
const baseTarget = "http://wecron.betacat.io/login/weixin/"

func loginReq(t *testing.T, s *Server, query string, ck *http.Cookie) (int, http.Header, string) {
	t.Helper()
	return do(t, s.Handler(), http.MethodGet, baseTarget+query, "", ck)
}

func TestOAuthNoCredentialForbidden(t *testing.T) {
	s, _, _, _ := newAPI(t)
	code, hdr, body := loginReq(t, s, "", nil)
	if code != http.StatusForbidden {
		t.Fatalf("期望 403，实际 %d", code)
	}
	if ct := hdr.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q，期望 text/html; charset=utf-8", ct)
	}
	if body != "验证失败" {
		t.Errorf("body = %q，期望 验证失败", body)
	}
}

func TestOAuthSessionRedirectsToState(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	ck := s.authedCookie(u.OpenID)

	code, hdr, _ := loginReq(t, s, "?state=/reminds/", ck)
	if code != http.StatusFound {
		t.Fatalf("期望 302，实际 %d", code)
	}
	if loc := hdr.Get("Location"); loc != "/reminds/" {
		t.Errorf("Location = %q，期望 /reminds/", loc)
	}
}

func TestOAuthSessionMissingStateDefaultsRoot(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	ck := s.authedCookie(u.OpenID)

	code, hdr, _ := loginReq(t, s, "", ck)
	if code != http.StatusFound || hdr.Get("Location") != "/" {
		t.Errorf("期望 302 /，实际 %d Location=%q", code, hdr.Get("Location"))
	}
}

func TestOAuthSessionEmptyStateConvergesRoot(t *testing.T) {
	// state= 存在但为空：Django 会写空 Location（回环）；Go 收敛为 '/'。
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	ck := s.authedCookie(u.OpenID)

	code, hdr, _ := loginReq(t, s, "?state=", ck)
	if code != http.StatusFound || hdr.Get("Location") != "/" {
		t.Errorf("期望 302 /，实际 %d Location=%q", code, hdr.Get("Location"))
	}
}

func TestOAuthCodeExistingUserLogsIn(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)

	code, hdr, _ := loginReq(t, s, "?code=good&state=/x", nil)
	if code != http.StatusFound {
		t.Fatalf("期望 302，实际 %d", code)
	}
	if loc := hdr.Get("Location"); loc != "/x" {
		t.Errorf("Location = %q，期望 /x", loc)
	}
	sc := hdr.Get("Set-Cookie")
	if !strings.Contains(sc, "sessionid=") {
		t.Fatalf("缺少 sessionid cookie：%q", sc)
	}
	// 用新会话访问 profile 应返回原用户。
	ck := cookieFromHeader(sc)
	_, _, body := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/profile/api/", "", ck)
	if !strings.Contains(body, `"id":"user-openid"`) {
		t.Errorf("profile 未返回登录用户：%s", body)
	}
}

func TestOAuthCodeGuestLogsIn(t *testing.T) {
	s, _, _, _ := newAPI(t)

	code, hdr, _ := loginReq(t, s, "?code=guest", nil)
	if code != http.StatusFound {
		t.Fatalf("期望 302，实际 %d", code)
	}
	sc := hdr.Get("Set-Cookie")
	if !strings.Contains(sc, "sessionid=") {
		t.Fatalf("缺少 sessionid cookie：%q", sc)
	}
	ck := cookieFromHeader(sc)
	_, _, body := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/profile/api/", "", ck)
	// guest：id=guest-openid，未落库（nickname=openid）。
	if !strings.Contains(body, `"id":"guest-openid"`) {
		t.Errorf("guest profile = %s", body)
	}
	if !strings.Contains(body, `"nickname":"guest-openid"`) {
		t.Errorf("guest nickname 应为 openid：%s", body)
	}
}

func TestOAuthBadCodeForbidden(t *testing.T) {
	s, _, _, _ := newAPI(t)
	code, _, body := loginReq(t, s, "?code=bad", nil)
	if code != http.StatusForbidden || body != "验证失败" {
		t.Errorf("期望 403 验证失败，实际 %d %q", code, body)
	}
}

func TestOAuthExistingSessionSkipsCode(t *testing.T) {
	// 已认证优先：即使带坏 code，也应 302 而不是 403。
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	ck := s.authedCookie(u.OpenID)

	code, hdr, _ := loginReq(t, s, "?code=bad&state=/z", ck)
	if code != http.StatusFound || hdr.Get("Location") != "/z" {
		t.Errorf("期望 302 /z，实际 %d Location=%q", code, hdr.Get("Location"))
	}
}
