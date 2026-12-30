package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// 会话 cookie 名称：对应 Django 默认 SESSION_COOKIE_NAME。
const sessionCookieName = "sessionid"

// sessionMaxAge 会话有效期：SESSION_COOKIE_AGE = 30 天。
const sessionMaxAge = 30 * 24 * time.Hour

// Token 前缀：DRF TokenAuthentication 的 "Authorization: Token <t>"，大小写不敏感。
const tokenPrefix = "Token "

// makeGuest 复刻 wechat_user/backends.py 的 make_guest()：
// 构造一个内存用户（subscribe=False，save 为 no-op，不落库），
// 使得未注册用户也能以“已认证”身份使用 API。
func makeGuest(openid string) *model.WechatUser {
	return &model.WechatUser{
		OpenID:    openid,
		Subscribe: false,
		Nickname:  &openid,
	}
}

// getUser 返回 DB 用户，不存在则返回 guest（对应 WechatBackend.get_user）。
func (s *Server) getUser(openid string) (*model.WechatUser, error) {
	u, err := s.Store.GetUser(openid)
	if err != nil {
		if err == store.ErrNotFound {
			return makeGuest(openid), nil
		}
		return nil, err
	}
	return u, nil
}

// authenticate 复刻 DRF APIView 的 perform_authentication：依次尝试
// SessionAuthentication 与 TokenAuthentication，返回用户（可能为 guest）；
// 均未命中返回 (nil, false) 表示匿名。
func (s *Server) authenticate(r *http.Request) (*model.WechatUser, bool) {
	// SessionAuthentication
	if openid, ok := s.sessionOpenid(r); ok {
		u, err := s.getUser(openid)
		if err == nil && u != nil {
			return u, true
		}
	}
	// TokenAuthentication
	if t := tokenFromHeader(r); t != "" {
		if openid, err := s.Store.GetOpenIDByToken(t); err == nil {
			u, err := s.getUser(openid)
			if err == nil && u != nil {
				return u, true
			}
		}
	}
	return nil, false
}

// requireUser 要求已认证（logged-in，即非匿名）：未认证返回 401 +
// WWW-Authenticate（对应 IsAuthenticated permission + WWWAuthenticateHeaderMixIn）。
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*model.WechatUser, bool) {
	u, ok := s.authenticate(r)
	if !ok {
		s.apiError(w, r, http.StatusUnauthorized,
			"Authentication credentials were not provided.")
		return nil, false
	}
	return u, true
}

// tokenFromHeader 提取 "Authorization: Token <t>" 中的 token；其它 scheme 一律忽略。
func tokenFromHeader(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > len(tokenPrefix) && strings.EqualFold(h[:len(tokenPrefix)], strings.TrimSpace(tokenPrefix)) {
		return strings.TrimSpace(h[len(tokenPrefix):])
	}
	return ""
}

// SignSession 签名会话 cookie 值：payload = openid|unixSec，加 HMAC-SHA256。
// cookie = base64url(payload) + "." + hex(hmac)。
func (s *Server) SignSession(openid string, exp time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString(
		[]byte(openid + "|" + strconv.FormatInt(exp.Unix(), 10)))
	return payload + "." + signHMAC(s.secret(), payload)
}

// sessionOpenid 解析并校验会话 cookie，返回其中的 openid。
func (s *Server) sessionOpenid(r *http.Request) (string, bool) {
	ck, err := r.Cookie(sessionCookieName)
	if err != nil {
		return "", false
	}
	payload, sig, ok := splitSigned(ck.Value)
	if !ok || !hmacOK(s.secret(), payload, sig) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", false
	}
	openid, expStr, ok := cut2(string(raw), '|')
	if !ok {
		return "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return openid, true
}

// splitSigned 拆分 "payload.sig"。
func splitSigned(v string) (payload, sig string, ok bool) {
	i := strings.LastIndexByte(v, '.')
	if i <= 0 || i == len(v)-1 {
		return "", "", false
	}
	return v[:i], v[i+1:], true
}

// signHMAC 计算 HMAC-SHA256(s, payload) 的 hex。
func signHMAC(s, payload string) string {
	m := hmac.New(sha256.New, []byte(s))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

// hmacOK 常量时间比较签名。
func hmacOK(s, payload, wantHex string) bool {
	got := signHMAC(s, payload)
	return hmac.Equal([]byte(got), []byte(wantHex))
}

// cut2 按分隔字节切两段。
func cut2(s string, sep byte) (string, string, bool) {
	i := strings.IndexByte(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// authorizeURL 复刻 WWWAuthenticateHeaderMixIn：生成微信 OAuth2 授权链接，
// 用作 401 响应的 WWW-Authenticate。
//
//	state = quote_plus(X-Referer || Referer || '/')
//	redirect_uri = 当前 scheme+host + /login/weixin/
//	https://open.weixin.qq.com/connect/oauth2/authorize?appid=..&redirect_uri=..&response_type=code&scope=snsapi_base&state=..#wechat_redirect
func (s *Server) authorizeURL(r *http.Request) string {
	referer := r.Header.Get("X-Referer")
	if referer == "" {
		referer = r.Header.Get("Referer")
	}
	if referer == "" {
		referer = "/"
	}
	state := url.QueryEscape(referer) // 对应 urllib.quote_plus
	redirectURI := s.baseURL(r) + "/login/weixin/"
	return "https://open.weixin.qq.com/connect/oauth2/authorize?appid=" +
		url.QueryEscape(s.Client.AppID) +
		"&redirect_uri=" + quoteKeepSafeEmpty(redirectURI) + // urllib.quote(..., safe='')
		"&response_type=code&scope=snsapi_base&state=" + state + "#wechat_redirect"
}

// quoteKeepSafeEmpty 对齐 Python urllib.quote(s, safe='')：QueryEscape 的空格
// 用 '+'，改成 '%20'；'/'、'#' 等保持 %XX。
func quoteKeepSafeEmpty(sst string) string {
	return strings.ReplaceAll(url.QueryEscape(sst), "+", "%20")
}

// getIdent 对应 DRF throttle 的 get_ident()（NUM_PROXIES=None）：
// 有 X-Forwarded-For 则去掉所有空白后拼接，否则取 remote_addr（去掉端口）。
func getIdent(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.Join(strings.Fields(xff), "")
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// setSessionCookie 按 30 天会话有效期设置 sessionid cookie（对应 auth_login 后
// Django 的 session 行为；SameSite 默认不设置，Path=/、HttpOnly）。
func (s *Server) setSessionCookie(w http.ResponseWriter, openid string) {
	exp := s.now().Add(sessionMaxAge)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.SignSession(openid, exp),
		Path:     "/",
		MaxAge:   int(sessionMaxAge.Seconds()),
		HttpOnly: true,
	})
}
