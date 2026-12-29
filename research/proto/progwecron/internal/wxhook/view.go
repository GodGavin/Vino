package wxhook

import (
	"crypto/sha1"
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"myos/wecron/internal/wechat"
)

// CheckSignature 复刻 wechatpy.utils.check_signature：
// 对 sorted([token, timestamp, nonce]) 拼接串做 SHA1，与 signature 常量时间比较。
func CheckSignature(token, signature, timestamp, nonce string) bool {
	parts := []string{token, timestamp, nonce}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	got := fmt.Sprintf("%x", sum)
	// 与 wechatpy 一致：直接比较字符串（hex 固定长度，用常量时间比较更稳）。
	return subtle.ConstantTimeCompare([]byte(got), []byte(signature)) == 1
}

// WeChatHook 对应 wxhook/views.py 的 WeiXinHook（csrffree，绕签名校验）。
type WeChatHook struct {
	Handler   *Handler
	SignToken string
}

// ServeHTTP 复刻 WeiXinHook 的 dispatch：先校验签名，失败回 "Welcome to WeCron"。
func (h *WeChatHook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	signature := q.Get("signature")
	timestamp := q.Get("timestamp")
	nonce := q.Get("nonce")

	if !CheckSignature(h.SignToken, signature, timestamp, nonce) {
		fmt.Fprint(w, "Welcome to WeCron")
		return
	}

	switch r.Method {
	case http.MethodGet:
		echo := q.Get("echostr")
		if echo == "" {
			echo = "Welcome, you have successfully authorized!"
		}
		fmt.Fprint(w, echo)
	case http.MethodPost:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			fmt.Fprintf(w, "Illegal message from weixin: \n%s", string(body))
			return
		}
		msg, err := wechat.ParseMessage(string(body))
		if err != nil {
			fmt.Fprintf(w, "Illegal message from weixin: \n%s", string(body))
			return
		}
		resp := h.Handler.handleMessage(r.Context(), msg)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		fmt.Fprint(w, resp)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// NewWeChatHook 便捷构造。
func NewWeChatHook(handler *Handler, signToken string) *WeChatHook {
	return &WeChatHook{Handler: handler, SignToken: signToken}
}
