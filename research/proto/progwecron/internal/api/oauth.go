package api

import (
	"context"
	"net/http"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// 本文件复刻 wechat_user/views.py 的 OAuthComplete 与 backends.py 的
// WechatBackend.authenticate：
//
//	GET /login/weixin/?code=..&state=..：
//	  redirect_to = state（缺省 '/'）；
//	  已登录（session 有效）→ 302 跳转 redirect_to；
//	  有 code → fetch_access_token(code) 换 openid：
//	    成功且 DB 有该用户 → login 并 302 跳状；
//	    成功但 DB 无 → make_guest(openid, nickname=openid)（不落库）→ login 302；
//	    OAuth 失败（WeChatOAuthException）→ 落到 403；
//	  其余情况 → HttpResponseForbidden("验证失败")。

// handleOAuthComplete 对应 OAuthComplete。
func (s *Server) handleOAuthComplete(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	// redirect_to = request.GET.get('state', '/')：键缺失 → '/'，存在但空 → ''。
	redirectTo := "/"
	if vals, ok := qs["state"]; ok && len(vals) > 0 {
		redirectTo = vals[0]
	}
	if redirectTo == "" {
		// Django 对 HttpResponseRedirect('') 会写 Location: ''（浏览器解析为当前页，
		// 形成回环）；这里收敛为 '/'（安全偏差，实际 never 发生）。
		redirectTo = "/"
	}

	// request.user.is_authenticated()：由 AuthenticationMiddleware 依 session 判定。
	if _, ok := s.sessionOpenid(r); ok {
		http.Redirect(w, r, redirectTo, http.StatusFound)
		return
	}

	if _, ok := qs["code"]; ok {
		if user := s.authenticateByCode(r.Context(), qs.Get("code"), s.fullURL(r)); user != nil {
			// login(request, user)：设置会话 cookie。
			s.setSessionCookie(w, user.OpenID)
			http.Redirect(w, r, redirectTo, http.StatusFound)
			return
		}
	}

	// HttpResponseForbidden("验证失败")：Content-Type text/html; charset=utf-8。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte("验证失败"))
}

// authenticateByCode 对应 WechatBackend.authenticate：
// code 换 openid；DB 命中返回用户（可能 subscribe=False），未命中返回 guest，
// OAuth 失败返回 nil。
func (s *Server) authenticateByCode(ctx context.Context, code, redirectURI string) *model.WechatUser {
	openid, err := s.Client.FetchOAuthAccessToken(ctx, code, redirectURI)
	if err != nil {
		s.logf("oauth: fetch access token: %v", err)
		return nil
	}
	u, err := s.Store.GetUser(openid)
	if err != nil {
		if err == store.ErrNotFound {
			// make_guest(pk=openid, nickname=openid)：不落库。
			return makeGuest(openid)
		}
		s.logf("oauth: get user: %v", err)
		return nil
	}
	return u
}
