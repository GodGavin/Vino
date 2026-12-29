package wechat

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// AuthorizeURL 构造网页授权 URL，对应 wechatpy 的 WeChatOAuth.authorize_url：
//   https://open.weixin.qq.com/connect/oauth2/authorize?appid=..&redirect_uri=..&response_type=code&scope=..&state=..#wechat_redirect
//
// redirect_uri 用 urllib.quote(..., safe='') 编码（空格→%20，Go QueryEscape 用 '+'
// 表示空格，需替换对齐）；scope 与 state 原样追加，不做二次编码——调用方需先
// 对 state 做 quote_plus（见 WWWAuthenticateHeaderMixIn 的用法）。
func (c *Client) AuthorizeURL(redirectURI, scope, state string) string {
	return "https://open.weixin.qq.com/connect/oauth2/authorize?appid=" +
		url.QueryEscape(c.AppID) +
		"&redirect_uri=" + quoteKeepSafeEmpty(redirectURI) +
		"&response_type=code&scope=" + scope +
		"&state=" + state + "#wechat_redirect"
}

// quoteKeepSafeEmpty 对齐 Python urllib.quote(s, safe='')：unreserved 之外全部 %XX，
// 空格编码为 %20（QueryEscape 输出 '+',必须替换），'/' 也必须转义。
func quoteKeepSafeEmpty(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// FetchOAuthAccessToken 对应 wechatpy WeChatOAuth.fetch_access_token(code, redirect_uri)：
// GET https://api.weixin.qq.com/sns/oauth2/access_token
//   ?appid=..&secret=..&code=..&grant_type=authorization_code[&redirect_uri=..]
// 此接口无需全局 access_token。返回其中的 openid；errcode!=0 时返回 *ErrAPI。
func (c *Client) FetchOAuthAccessToken(ctx context.Context, code, redirectURI string) (openid string, err error) {
	u := apiBase + "/sns/oauth2/access_token?appid=" + url.QueryEscape(c.AppID) +
		"&secret=" + url.QueryEscape(c.AppSecret) +
		"&code=" + url.QueryEscape(code) +
		"&grant_type=authorization_code"
	if redirectURI != "" {
		u += "&redirect_uri=" + url.QueryEscape(redirectURI)
	}
	var out struct {
		Errcode int    `json:"errcode"`
		Errmsg  string `json:"errmsg"`
		OpenID  string `json:"openid"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		return "", err
	}
	if out.Errcode != 0 {
		return "", &ErrAPI{Code: out.Errcode, Message: out.Errmsg}
	}
	return out.OpenID, nil
}
