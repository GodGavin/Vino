package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"myos/wecron/internal/wechat"
)

// stubDoer 返回固定响应（status + payload）的假 HTTP 客户端，并记录每次调用的
// 请求与请求体，用于断言提交给微信的 method/URL/body。
type stubDoer struct {
	mu      sync.Mutex
	status  int
	payload string
	calls   []*http.Request
	bodies  [][]byte
}

func (s *stubDoer) Do(req *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(req.Body)
	s.mu.Lock()
	s.calls = append(s.calls, req)
	s.bodies = append(s.bodies, b)
	s.mu.Unlock()
	return &http.Response{
		StatusCode: s.status,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewBufferString(s.payload)),
	}, nil
}

// newTestClient 构造带预置 token 的微信客户端（fake Doer 不再打 /cgi-bin/token）。
// now 注入给 client.Now，保证 token 过期判断完全确定。
func newTestClient(d wechat.Doer, now time.Time) *wechat.Client {
	ts := &wechat.MemoryTokenStore{}
	ts.Set("stub-token", now.Add(time.Hour))
	c := wechat.NewClient("test-appid", "test-secret", d)
	c.SetTokenStore(ts)
	c.Now = func() time.Time { return now }
	return c
}

// batchEchoDoer：对 /cgi-bin/user/info/batchget 解析 openid 列表并回显合成
// UserInfo（openid = 请求中的 openid）。decide 决定每个 openid 的订阅状态
// （nil 默认 1）；extra 注入不在请求里的额外用户（模拟微信返回了本地没有的号）。
type batchEchoDoer struct {
	calls int
	mu    sync.Mutex
	// decide 返回该 openid 的 subscribe；nil 默认全 1
	decide func(openid string) int
	extra  []wechat.UserInfo
}

func (d *batchEchoDoer) Do(req *http.Request) (*http.Response, error) {
	var body struct {
		UserList []struct {
			OpenID string `json:"openid"`
		} `json:"user_list"`
	}
	raw, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(raw, &body)

	var infos []wechat.UserInfo
	for _, l := range body.UserList {
		sub := 1
		if d.decide != nil {
			sub = d.decide(l.OpenID)
		}
		infos = append(infos, wechat.UserInfo{
			OpenID:    l.OpenID,
			Subscribe: sub,
			Nickname:  "新昵称-" + l.OpenID,
			Sex:       1,
		})
	}
	infos = append(infos, d.extra...)
	payload, _ := json.Marshal(map[string]interface{}{"user_info_list": infos})

	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(payload)),
	}, nil
}

func (d *batchEchoDoer) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// alwaysErrDoer：任何请求都返回错误，模拟微信接口不可用。
type alwaysErrDoer struct {
	msg string
}

func (d *alwaysErrDoer) Do(req *http.Request) (*http.Response, error) {
	return nil, errors.New(d.msg)
}
