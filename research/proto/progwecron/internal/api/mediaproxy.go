package api

// 本文件复刻 remind/views.py 的 media_proxy：把微信临时素材原样转发给前端
// （图片/语音/视频）。微信返回 JSON 错误（errcode!=0）→ Http404。

import (
	"net/http"
	"strings"
)

// mediaProxy 处理 /reminds/media/<media_id>：GET /cgi-bin/media/get 转发
// 状态码、Content-Type 与 body。
func (s *Server) mediaProxy(w http.ResponseWriter, r *http.Request) {
	mediaID := strings.TrimPrefix(r.URL.Path, "/reminds/media/")
	if mediaID == "" {
		http.NotFound(w, r)
		return
	}
	status, contentType, body, err := s.Client.MediaGet(r.Context(), mediaID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
