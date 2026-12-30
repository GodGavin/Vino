// Package api 复刻 WeCron 的 REST API、OAuth 登录与前端页面
// （Django 1.8 + DRF 3.6.4）。Web 界面的数据入口：/reminds/api/*、
// /profile/api/*、/login/weixin/、/reminds/<id>/ 跳转；页面与素材：
// /、/reminds/（SPA）、/reminds/static/*（静态资源）、/reminds/media/*
// （微信媒体代理）、/reminds/api/<id>/share_post/（分享海报）。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// Server 对应多个 DRF View 的合集（RemindViewSet / ProfileViewSet /
// OAuthComplete / qr_code_view / RedirectView）。依赖以字段注入，风格与
// internal/wxhook.Handler 一致，便于测试用假 Store/Client。
type Server struct {
	Store     store.Store
	Client    *wechat.Client
	Host      string // HOST_NAME，域名；用于生成绝对地址（未配置时用请求 Host）
	DefaultTZ string
	SecretKey string

	// OnRemindSaved 提醒保存/删除后回调（可选，main 里连 scheduler.Kick）。
	OnRemindSaved func(r *model.Remind)

	// Now 提供“当前时刻”（UTC），默认 time.Now；测试可注入。
	Now func() time.Time
	// Logf 记录日志，默认丢弃。
	Logf func(format string, args ...interface{})

	// ThrottleUserRate 全局用户限流（对应 UserRateThrottle 的 'user':'1000/day'）。
	ThrottleUserRate string
	// ThrottleRates 各 scope 的限流（对应 ScopedRateThrottle，'remind.create':'20/hour'）。
	ThrottleRates map[string]string

	// Assets 前端资源（模板/静态/海报素材）来源；未注入时从磁盘探测
	// WeCron/WeCron 项目根（见 assets.go），测试可注入 mapAssets。
	Assets AssetSource
	// FetchURL 下载远端图片（分享海报的头像/二维码），未注入时用带
	// 超时与大小上限的默认 http 客户端（maxBytes 为空则用 4MiB）。
	FetchURL func(ctx context.Context, url string, maxBytes int64) ([]byte, error)

	thOnce sync.Once
	th     *throttleManager

	qrOnce sync.Once
	qr     *qrcodeCache
}

// New 便捷构造。defaultTZ 为空时用 Asia/Shanghai。
func New(s store.Store, c *wechat.Client, host, defaultTZ, secretKey string) *Server {
	return &Server{
		Store:     s,
		Client:    c,
		Host:      host,
		DefaultTZ: defaultTZ,
		SecretKey: secretKey,
	}
}

// now 返回当前时刻，UTC。
func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// logf 输出日志，未配置则丢弃。
func (s *Server) logf(format string, args ...interface{}) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// defaultTZ 返回默认时区。
func (s *Server) defaultTZ() string {
	if s.DefaultTZ != "" {
		return s.DefaultTZ
	}
	return "Asia/Shanghai"
}

// hamcKey 会话签名密钥。
func (s *Server) secret() string {
	return s.SecretKey
}

// throttleManager 供 checkThrottles 使用（惰性构造，跨请求共享）。
func (s *Server) throttleManager() *throttleManager {
	s.thOnce.Do(func() {
		s.th = newThrottleManager(s.Now)
	})
	return s.th
}

// qrcodes 供 qr_code_view / participate_qrcode 使用（惰性构造）。
func (s *Server) qrcodes() *qrcodeCache {
	s.qrOnce.Do(func() {
		s.qr = newQrcodeCache(s.Client, s.Now)
	})
	return s.qr
}

// throttleUserRate 返回全局用户限流（对应 UserRateThrottle 的 'user':'1000/day'）。
func (s *Server) throttleUserRate() string {
	if s.ThrottleUserRate != "" {
		return s.ThrottleUserRate
	}
	return "1000/day"
}

// remindQRCode 复刻 remind/views.py 的 qr_code_view：GET qrcode 接口，无认证、
// 不校验提醒是否存在，直接返回 {'qrcodeUrl': get_qrcode_url(remind_id)}。
func (s *Server) remindQRCode(w http.ResponseWriter, r *http.Request, pk string) {
	u, err := s.qrcodes().url(r.Context(), pk)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, jsonv{{"qrcodeUrl", u}})
}

// Handler 组装路由 mux，复刻 wecron/urls.py + remind/urls.py + wechat_user/urls.py
// 中除 wxhook 与 eosram 外的部分：
//
//	/reminds/                         SPA 首页（remind/templates/index.html）
//	/reminds/<pk>/                    302 -> /reminds/#/<pk>
//	/static/*                         静态资源（Django staticfiles，remind 优先于 common）
//	/reminds/api/                     GET list + POST create
//	/reminds/api/<pk>/                GET retrieve + PATCH partial_update + DELETE destroy
//	/reminds/api/<pk>/qrcode/         GET 参与二维码（qr_code_view）
//	/reminds/api/<pk>/share_post/     分享海报（share_post_view）
//	/reminds/media/<media_id>         media 代理（media_proxy）
//	/profile/api/                     GET retrieve + PATCH partial_update
//	/login/weixin/                    GET OAuthComplete
//	/                                 营销首页（common_index.html）
//	/under_construction               建设中页（under_construction.html）
//	/eosram/                          eosram 价格提醒（任务 #7）
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/login/weixin/", s.handleOAuthComplete)
	mux.Handle("/reminds/api/", s.remindAPIPath())
	mux.HandleFunc("/reminds/media/", s.mediaProxy)
	mux.HandleFunc("/reminds/", s.handleRemindsPrefix)
	mux.Handle("/profile/api/", s.profileAPIPath())
	mux.Handle("/eosram/api/", s.eosramAPIPath())
	mux.HandleFunc("/eosram/", s.handleEosramPrefix)
	mux.HandleFunc("/static/", s.serveStatic)
	mux.HandleFunc("/", s.handleRoot)
	return mux
}

// pkPattern 匹配 /reminds/<32hex>/；对应 ^reminds/(?P<pk>\w{32})。
var pkPattern = regexp.MustCompile(`^/reminds/(\w{32})/?$`)

// remindAPIPath 处理 /reminds/api/ 前缀的路由（含子串 qrcode/ 等）。
func (s *Server) remindAPIPath() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/reminds/api/")
		switch {
		case rest == "":
			s.remindCollection(w, r)
		case qrPattern.MatchString(rest):
			s.remindQRCode(w, r, qrPattern.FindStringSubmatch(rest)[1])
		case sharePattern.MatchString(rest):
			s.sharePost(w, r, sharePattern.FindStringSubmatch(rest)[1])
		default:
			if m := detailPattern.FindStringSubmatch(rest); m != nil {
				s.remindDetail(w, r, m[1])
				return
			}
			http.NotFound(w, r)
		}
	})
}

var detailPattern = regexp.MustCompile(`^(\w{32})/?$`)
var qrPattern = regexp.MustCompile(`^(\w{32})/qrcode/?$`)
var sharePattern = regexp.MustCompile(`^(\w{32})/share_post/?$`)

// profileAPIPath 处理 /profile/api/。
func (s *Server) profileAPIPath() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/profile/api/")
		if rest != "" && rest != "/" {
			http.NotFound(w, r)
			return
		}
		s.profileView(w, r)
	})
}

// baseURL 对应 Django 的 request._current_scheme_host()：scheme://host。
// 代理头 X-Forwarded-Proto / X-Forwarded-Host 优先，与常见部署一致。
func (s *Server) baseURL(r *http.Request) string {
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	if fwd := r.Header.Get("X-Forwarded-Proto"); fwd != "" {
		proto = strings.Split(fwd, ",")[0]
	}
	host := r.Host
	if s.Host != "" {
		host = s.Host
	} else if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		host = strings.Split(fwd, ",")[0]
	}
	return proto + "://" + host
}

// fullURL 对应 Django 的 request.build_absolute_uri()（含 query string）。
func (s *Server) fullURL(r *http.Request) string {
	return s.baseURL(r) + r.URL.RequestURI()
}

// jsonv 是一个保持插入顺序的 JSON 对象（DRF 用 OrderedDict 渲染，字段序固定；
// Go 的 map 无序，这里精确复刻字段顺序）。
type jsonv [][2]interface{}

// MarshalJSON 实现 json.Marshaler，按插入顺序输出。
func (o jsonv) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(kv[0])
		if err != nil {
			return nil, err
		}
		// DRF 数字按 Decimal 解析、DjangoJSONEncoder 按 float 渲染：整数值
		// 恒带 .0。json.Number 保留原文（如 "1"}），这里统一转 pyFloat 形态，
		// 使 PATCH echo 与 Django 的 JsonResponse(request.data) 逐字一致。
		if n, ok := kv[1].(json.Number); ok {
			if f, err := n.Float64(); err == nil {
				b.Write(k)
				b.WriteByte(':')
				b.WriteString(model.PyFloat(f))
				continue
			}
		}
		v, err := json.Marshal(kv[1])
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// jsonMap 把普通 map 转成 jsonv（顺序无关场合用）。
func jsonMap(m map[string]interface{}) jsonv {
	out := make(jsonv, 0, len(m))
	for k, v := range m {
		out = append(out, [2]interface{}{k, v})
	}
	return out
}

// writeJSON 写出 JSON 响应，Content-Type application/json。
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // 与 Django 不同，但避免 <a> 等被转义
	_ = enc.Encode(v)
}

// apiError 对应 DRF 的 APIException：status + detail。
// detail 为字符串时渲染 {"detail": ...}，为数组时渲染 JSON 数组，
// 为 jsonv 时原样输出（字段校验错误）。
func (s *Server) apiError(w http.ResponseWriter, r *http.Request, status int, detail interface{}) {
	var body interface{} = jsonv{{"detail", detail}}
	switch d := detail.(type) {
	case jsonv:
		body = d
	case []string:
		body = d
	}
	if status == http.StatusUnauthorized {
		// WWWAuthenticateHeaderMixIn：401 时带 authorize URL。
		w.Header().Set("WWW-Authenticate", s.authorizeURL(r))
	}
	writeJSON(w, status, body)
}

var _ = jsonMap
