package api

// 本文件复刻 wecron/urls.py 的前端路由与 remind/views.py 的 IndexView：
//
//	/                        → common/templates/common_index.html（营销首页）
//	/under_construction(/)   → common/templates/under_construction.html
//	/reminds/                → remind/templates/index.html（SPA 首页）
//	/reminds/<32hex>         → 302 /reminds/#/<pk>（公众号菜单链接）
//
// IndexView 把 JS-SDK 签名四元组注入 SPA 模板：{{ appId }}（公众号 AppID）、
// {{ nonce_str }}（32 位随机串）、{{ timestamp }}（Unix 秒）、{{ signature }}，
// 以及 {{ request.user.pk }}（会话 openid，匿名用户为空串）。

import (
	"errors"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"

	"myos/wecron/internal/wechat"
)

// handleRoot 对应 wecron/urls.py 的 ^$ 与 ^under_construction$（TemplateView）。
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		s.renderTemplate(w, r, "common/templates/common_index.html", nil)
	case "/under_construction", "/under_construction/":
		s.renderTemplate(w, r, "common/templates/under_construction.html", nil)
	default:
		http.NotFound(w, r)
	}
}

// handleRemindsPrefix 处理 /reminds/ 前缀：SPA 首页与 <32hex> 跳转
// （RedirectView，permanent=False）。
func (s *Server) handleRemindsPrefix(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/reminds" || r.URL.Path == "/reminds/" {
		s.handleRemindsIndex(w, r)
		return
	}
	if m := pkPattern.FindStringSubmatch(r.URL.Path); m != nil {
		http.Redirect(w, r, "/reminds/#/"+m[1], http.StatusFound)
		return
	}
	http.NotFound(w, r)
}

// renderTemplate 读取模板、渲染 Django 变量并输出 text/html。
func (s *Server) renderTemplate(w http.ResponseWriter, r *http.Request, rel string, vars map[string]string) {
	src, err := s.asset().Read(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(renderDjangoTemplate(string(src), vars)))
}

// handleRemindsIndex 复刻 remind/views.py 的 IndexView：取 jsapi_ticket 后
// 计算 JS-SDK 签名，vars 供模板 {{ }} 替换。
func (s *Server) handleRemindsIndex(w http.ResponseWriter, r *http.Request) {
	ticket, err := s.Client.GetJsapiTicket(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	nonce := randNonce(32)
	ts := strconv.FormatInt(s.now().Unix(), 10)
	fullURL := s.fullURL(r)
	vars := map[string]string{
		"appId":           s.Client.AppID,
		"nonce_str":       nonce,
		"timestamp":       ts,
		"signature":       wechat.JsapiSignature(ticket, nonce, ts, fullURL),
		"request.user.pk": s.sessionUserID(r),
	}
	s.renderTemplate(w, r, "remind/templates/index.html", vars)
}

// sessionUserID 对应模板变量 {{ request.user.pk }}：会话已认证返回 openid，
// 匿名用户（AnonymousUser.pk=None）返回空串。
func (s *Server) sessionUserID(r *http.Request) string {
	if openid, ok := s.sessionOpenid(r); ok {
		return openid
	}
	return ""
}

// randNonce 复刻 wechatpy.utils.random_string：从 ascii_letters+digits
// （62 字符集）随机取 n 个。
func randNonce(n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[rand.IntN(len(alphabet))]
	}
	return string(b)
}
