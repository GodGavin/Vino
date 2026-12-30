// Package wechat 复刻 WeCron 的 common/wechat_client.py：一个全局无状态、
// 带 access_token 缓存（session storage）的微信公众号客户端，
// 以及 wechatpy 提供的消息/回复 XML 解析渲染（message.go）。
package wechat

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// apiBase 微信 API 根地址（与 wechatpy WECHAT_API_URL 一致）。
const apiBase = "https://api.weixin.qq.com"

// ErrAPI 微信 API 返回错误（对应 wechatpy.WeChatException.errmsg）。
type ErrAPI struct {
	Code    int    `json:"errcode"`
	Message string `json:"errmsg"`
}

func (e *ErrAPI) Error() string {
	return fmt.Sprintf("wechat api error %d: %s", e.Code, e.Message)
}

// Doer 抽象 HTTP 客户端，便于测试替换（测试用 httptest server 或 fake）。
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// TokenStore 缓存 access_token（对应 wechatpy 的 session storage）。
// 语义：一旦 Set，Get 在 expiresAt 之前可持续取到；过期后不再返回。
type TokenStore interface {
	Get() (token string, expiresAt time.Time, ok bool)
	Set(token string, expiresAt time.Time)
}

// MemoryTokenStore 内存版 TokenStore（进程内共享）。
type MemoryTokenStore struct {
	mu        sync.RWMutex
	token     string
	expiresAt time.Time
}

// Get 实现 TokenStore。
func (s *MemoryTokenStore) Get() (string, time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.token == "" {
		return "", time.Time{}, false
	}
	return s.token, s.expiresAt, true
}

// Set 实现 TokenStore。
func (s *MemoryTokenStore) Set(token string, expiresAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
	s.expiresAt = expiresAt
}

// Client 微信公众号客户端。零值是无效的，用 NewClient 构造。
type Client struct {
	AppID     string
	AppSecret string

	http     Doer
	tokens   TokenStore
	tokenURL string // 便于测试注入

	mu       sync.Mutex // 保护 token 的并发刷新

	// Now 用于 token 过期判断，默认为 time.Now（测试可注入）。
	Now func() time.Time

	ticketMu    sync.Mutex // 保护 jsapi ticket 的并发刷新
	jsapiTicket string
	jsapiExpire time.Time
}

// NewClient 构造微信客户端。httpc 为 nil 时使用 http.DefaultClient。
func NewClient(appid, secret string, httpc Doer) *Client {
	if httpc == nil {
		httpc = http.DefaultClient
	}
	return &Client{
		AppID:     appid,
		AppSecret: secret,
		http:      httpc,
		tokens:    &MemoryTokenStore{},
		tokenURL:  apiBase + "/cgi-bin/token",
	}
}

// SetTokenStore 替换 token 缓存（默认为内存版）。
func (c *Client) SetTokenStore(ts TokenStore) {
	c.tokens = ts
}

// TokenStore 返回当前 token 缓存。
func (c *Client) TokenStore() TokenStore {
	return c.tokens
}

// AccessToken 获取（或缓存）access_token。
// 对应 wechatpy 的 client.access_token：GET /cgi-bin/token?grant_type=client_credential&appid=..&secret=..
func (c *Client) AccessToken(ctx context.Context) (string, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if tok, exp, ok := c.tokens.Get(); ok {
		// wechatpy 在实际过期前 5 秒即视为过期，这里同样预留缓冲。
		if now().Before(exp.Add(-5 * time.Second)) {
			return tok, nil
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// 双检：拿到锁后再次检查缓存。
	if tok, exp, ok := c.tokens.Get(); ok {
		if now().Before(exp.Add(-5 * time.Second)) {
			return tok, nil
		}
	}

	u := c.tokenURL + "?grant_type=client_credential&appid=" + url.QueryEscape(c.AppID) +
		"&secret=" + url.QueryEscape(c.AppSecret)
	var resp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Errcode     int    `json:"errcode"`
		Errmsg      string `json:"errmsg"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
		return "", err
	}
	if resp.AccessToken == "" || resp.Errcode != 0 {
		return "", &ErrAPI{Code: resp.Errcode, Message: resp.Errmsg}
	}
	expires := now().Add(time.Duration(resp.ExpiresIn) * time.Second)
	c.tokens.Set(resp.AccessToken, expires)
	return resp.AccessToken, nil
}

// doJSON 发送带 access_token 的 JSON 请求并解码响应。
// 微信接口返回 {errcode, errmsg} 或业务数据；errcode!=0 视为错误。
func (c *Client) doJSON(ctx context.Context, method, u string, in, out interface{}) error {
	req, err := c.build(ctx, method, u, in)
	if err != nil {
		return err
	}
	h, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer h.Body.Close()
	body, err := io.ReadAll(h.Body)
	if err != nil {
		return err
	}
	return c.decode(body, out)
}

// build 构造请求：in 为 nil 时无 body，否则 JSON。
func (c *Client) build(ctx context.Context, method, u string, in interface{}) (*http.Request, error) {
	if in == nil {
		return http.NewRequestWithContext(ctx, method, u, nil)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	return req, nil
}

// decode 校验微信错误码并解出 out。
func (c *Client) decode(body []byte, out interface{}) error {
	// 错误响应：{"errcode":..,"errmsg":..}；业务响应不含 errcode。
	var errObj ErrAPI
	if err := json.Unmarshal(body, &errObj); err == nil && errObj.Code != 0 {
		return &ErrAPI{Code: errObj.Code, Message: errObj.Message}
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return err
		}
	}
	return nil
}

// UserInfo 对应 GET /cgi-bin/user/info 的返回字段（修改模型需要的部分）。
type UserInfo struct {
	Subscribe     int    `json:"subscribe"`
	OpenID        string `json:"openid"`
	Nickname      string `json:"nickname"`
	Sex           int    `json:"sex"`
	City          string `json:"city"`
	Country       string `json:"country"`
	Province      string `json:"province"`
	Language      string `json:"language"`
	HeadImgURL    string `json:"headimgurl"`
	SubscribeTime int64  `json:"subscribe_time"`
	Remark        string `json:"remark"`
	GroupID       int    `json:"groupid"`
	TagIDList     []int  `json:"tagid_list"`
	SubscribeScene string `json:"subscribe_scene"`
	QRScene       int    `json:"qr_scene"`
	QRSceneStr    string `json:"qr_scene_str"`
}

// GetUser 对应 wechat_client.user.get(openid)。
func (c *Client) GetUser(ctx context.Context, openid string) (*UserInfo, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	u := apiBase + "/cgi-bin/user/info?access_token=" + url.QueryEscape(token) +
		"&openid=" + url.QueryEscape(openid) + "&lang=zh_CN"
	var out UserInfo
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TextMessageParams 对应 message.send_text 的 payload。
type TextMessageParams struct {
	ToUser  string
	Content string
}

// SendText 对应 wechat_client.message.send_text(user_id, content)：
// 发送客服文本消息。
func (c *Client) SendText(ctx context.Context, p TextMessageParams) error {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return err
	}
	u := apiBase + "/cgi-bin/message/custom/send?access_token=" + url.QueryEscape(token)
	payload := map[string]interface{}{
		"touser":  p.ToUser,
		"msgtype": "text",
		"text":    map[string]string{"content": p.Content},
	}
	var out struct{}
	return c.doJSON(ctx, http.MethodPost, u, payload, &out)
}

// TemplateMessageParams 对应 message.send_template 的 payload。
type TemplateMessageParams struct {
	ToUser     string
	TemplateID string
	URL        string
	TopColor   string
	Data       map[string]map[string]string
}

// SendTemplate 对应 wechat_client.message.send_template(**params)：
// 发送模板消息。params 里的 top_color 转换成微信字段 topcolor。
func (c *Client) SendTemplate(ctx context.Context, p TemplateMessageParams) error {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return err
	}
	u := apiBase + "/cgi-bin/message/template/send?access_token=" + url.QueryEscape(token)
	payload := map[string]interface{}{
		"touser":      p.ToUser,
		"template_id": p.TemplateID,
		"url":         p.URL,
		"data":        p.Data,
	}
	if p.TopColor != "" {
		payload["topcolor"] = p.TopColor
	}
	var out struct{}
	return c.doJSON(ctx, http.MethodPost, u, payload, &out)
}

// MediaDownloadURL 构造媒体下载 URL（对应 media.get_url // get）。
// 返回完整 https 地址，供后端直接下载。
func (c *Client) MediaDownloadURL(ctx context.Context, mediaID string) (string, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return "", err
	}
	return apiBase + "/cgi-bin/media/get?access_token=" + url.QueryEscape(token) +
		"&media_id=" + url.QueryEscape(mediaID), nil
}

// GetResp GET 原始响应：body 与 header（header 用于提取
// Content-Disposition 里的原始文件名，见 speech 语音识别）。
type GetResp struct {
	Body   []byte
	Header http.Header
}

// Get 对任意完整 URL 发起 GET（对应 wechat_client.get(url)）。
func (c *Client) Get(ctx context.Context, rawURL string) (*GetResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	h, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer h.Body.Close()
	body, err := io.ReadAll(h.Body)
	if err != nil {
		return nil, err
	}
	return &GetResp{Body: body, Header: h.Header}, nil
}

// Post 对任意完整 URL 发起空 body 的 POST（对应 speech_to_text 里
// wechat_client.post(text_url) 查识别结果），返回 JSON。
func (c *Client) Post(ctx context.Context, rawURL string) (map[string]interface{}, error) {
	var out map[string]interface{}
	if err := c.doJSON(ctx, http.MethodPost, rawURL, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PostMultipart 对应 wechat_client.post(url, data=fields, files={fname: content})：
// 以 multipart/form-data 提交文件（语音识别接口用）。
// 与 requests 的 files 语义对齐：multipart 的字段名与文件名都取 fname。
func (c *Client) PostMultipart(ctx context.Context, rawURL string, files map[string][]byte, fields map[string]string) (map[string]interface{}, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range fields {
		if err := mw.WriteField(name, content); err != nil {
			return nil, err
		}
	}
	for fname, content := range files {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fname, fname))
		h.Set("Content-Type", "application/octet-stream")
		fw, err := mw.CreatePart(h)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(content); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	h, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer h.Body.Close()
	body, err := io.ReadAll(h.Body)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := c.decode(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// QrcodeTicket 二维码 API 返回。
type QrcodeTicket struct {
	Ticket string `json:"ticket"`
	ExpireSeconds int `json:"expire_seconds"`
	URL   string `json:"url"`
}

// CreateQrcode 对应 wechat_client.qrcode.create({...})：创建带场景值的临时二维码。
func (c *Client) CreateQrcode(ctx context.Context, scene string, expireSeconds int) (*QrcodeTicket, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	u := apiBase + "/cgi-bin/qrcode/create?access_token=" + url.QueryEscape(token)
	payload := map[string]interface{}{
		"expire_seconds": expireSeconds,
		"action_name":    "QR_STR_SCENE",
		"action_info": map[string]interface{}{
			"scene": map[string]string{"scene_str": scene},
		},
	}
	var out *QrcodeTicket
	if err := c.doJSON(ctx, http.MethodPost, u, payload, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// QrcodeURL 对应 wechat_client.qrcode.get_url(ticket)：返回二维码图片地址。
func QrcodeURL(ticket string) string {
	return "https://mp.weixin.qq.com/cgi-bin/showqrcode?ticket=" + url.QueryEscape(ticket)
}

// GetJsapiTicket 获取 jsapi_ticket（JS-SDK 签名用），进度内存缓存。
// 对应 wechatpy jsapi.Jsapi.get_jsapi_ticket：
// GET /cgi-bin/ticket/getticket?access_token=..&type=jsapi。
// 缓存语义与 access_token 一致（过期前 5 秒视为过期）。
func (c *Client) GetJsapiTicket(ctx context.Context) (string, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	c.ticketMu.Lock()
	defer c.ticketMu.Unlock()
	if c.jsapiTicket != "" && now().Before(c.jsapiExpire.Add(-5*time.Second)) {
		return c.jsapiTicket, nil
	}
	token, err := c.AccessToken(ctx)
	if err != nil {
		return "", err
	}
	u := apiBase + "/cgi-bin/ticket/getticket?access_token=" + url.QueryEscape(token) + "&type=jsapi"
	var resp struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expires_in"`
		Errcode   int    `json:"errcode"`
		Errmsg    string `json:"errmsg"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
		return "", err
	}
	if resp.Ticket == "" || resp.Errcode != 0 {
		return "", &ErrAPI{Code: resp.Errcode, Message: resp.Errmsg}
	}
	c.jsapiTicket = resp.Ticket
	c.jsapiExpire = now().Add(time.Duration(resp.ExpiresIn) * time.Second)
	return resp.Ticket, nil
}

// JsapiSignature 计算微信 JS-SDK 签名：把 jsapi_ticket、noncestr、
// timestamp、url 四个参数按字典序排序用 & 连接，再作 SHA-1。
// 对应 wechatpy jsapi.Jsapi.get_jsapi_signature 与微信官方签名算法。
func JsapiSignature(ticket, nonceStr, timestamp, rawURL string) string {
	params := []string{ticket, nonceStr, timestamp, rawURL}
	sort.Strings(params)
	sum := sha1.Sum([]byte(strings.Join(params, "&")))
	return fmt.Sprintf("%x", sum[:])
}

// CreateMenu 对应 wechat_client.menu.create(menu)：创建（或覆盖）公众号自定义菜单。
// menu 为完整菜单对象（含 "button" 键），body 原样提交，返回微信回执 JSON。
func (c *Client) CreateMenu(ctx context.Context, menu map[string]interface{}) (map[string]interface{}, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	u := apiBase + "/cgi-bin/menu/create?access_token=" + url.QueryEscape(token)
	var out map[string]interface{}
	if err := c.doJSON(ctx, http.MethodPost, u, menu, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// MaterialItem 永久素材库单项（material/batchget 返回的 item 元素）。
type MaterialItem struct {
	MediaID    string `json:"media_id"`
	Name       string `json:"name"`
	UpdateTime int64  `json:"update_time"`
	URL        string `json:"url"`
}

// MaterialResult batchget_material 聚合结果：TotalCount 为素材总数，Items 汇总全部分页。
type MaterialResult struct {
	TotalCount int            `json:"total_count"`
	Items      []MaterialItem `json:"-"`
}

// BatchGetMaterial 拉取某一类型永久素材清单（/cgi-bin/material/batchget），自动分页聚合。
// class ∈ {"image","video","voice","news"}；微信单次上限 20 条，循环 offset 直到取完。
func (c *Client) BatchGetMaterial(ctx context.Context, class string) (*MaterialResult, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	u := apiBase + "/cgi-bin/material/batchget?access_token=" + url.QueryEscape(token)
	const pageSize = 20
	out := &MaterialResult{}
	for offset := 0; ; offset += pageSize {
		payload := map[string]interface{}{"type": class, "offset": offset, "count": pageSize}
		var page struct {
			TotalCount int            `json:"total_count"`
			Items      []MaterialItem `json:"item"`
		}
		if err := c.doJSON(ctx, http.MethodPost, u, payload, &page); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, page.Items...)
		if offset == 0 {
			out.TotalCount = page.TotalCount
		}
		if offset+pageSize >= page.TotalCount || len(page.Items) == 0 {
			break
		}
	}
	return out, nil
}

// BatchGetUsers 对应 wechat_client.user.get_batch（/cgi-bin/user/info/batchget）：
// 批量拉取用户资料。openids 须 ≤100（微信单次上限），调用方负责分片。
// 注意：已取关的 openid 不会出现在 user_info_list 中，调用方据此判定订阅失效。
func (c *Client) BatchGetUsers(ctx context.Context, openids []string) ([]UserInfo, error) {
	token, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	u := apiBase + "/cgi-bin/user/info/batchget?access_token=" + url.QueryEscape(token)
	list := make([]map[string]string, 0, len(openids))
	for _, o := range openids {
		list = append(list, map[string]string{"openid": o, "lang": "zh_CN"})
	}
	payload := map[string]interface{}{"user_list": list}
	var out struct {
		UserInfoList []UserInfo `json:"user_info_list"`
	}
	if err := c.doJSON(ctx, http.MethodPost, u, payload, &out); err != nil {
		return nil, err
	}
	return out.UserInfoList, nil
}

// MediaGet 下载微信媒体（media_proxy 用），返回状态码、Content-Type 与 body。
// 对应 wechatpy media.Media.download + StreamingHttpResponse 转发。
// 微信返回 JSON 错误（errcode!=0）→ ErrAPI（调用方转 404）。
func (c *Client) MediaGet(ctx context.Context, mediaID string) (status int, contentType string, body []byte, err error) {
	rawURL, err := c.MediaDownloadURL(ctx, mediaID)
	if err != nil {
		return 0, "", nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, "", nil, err
	}
	h, err := c.http.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer h.Body.Close()
	body, err = io.ReadAll(h.Body)
	if err != nil {
		return 0, "", nil, err
	}
	// 微信错误响应是 JSON，errcode!=0 → 抛出（Python 的 WeChatClientException）。
	var errObj ErrAPI
	if json.Unmarshal(body, &errObj) == nil && errObj.Code != 0 {
		return 0, "", nil, &ErrAPI{Code: errObj.Code, Message: errObj.Message}
	}
	return h.StatusCode, h.Header.Get("Content-Type"), body, nil
}
