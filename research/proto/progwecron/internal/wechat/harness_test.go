package wechat

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// jsonResp 构造 200 JSON 响应。
func jsonResp(t *testing.T, v interface{}) *http.Response {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(raw))),
	}
}

// fakeDoer 记录所有请求，并把 /cgi-bin/token 替换为固定 access_token（test-token），
// 其余请求按 pages 顺序返回（耗尽后重复最后一页）。
type fakeDoer struct {
	t      *testing.T
	reqs   []*http.Request
	bodies []string
	pages  []*http.Response
}

// newFakeDoer 构造 fakeDoer；pages 之外的响应按 FIFO 出队。
func newFakeDoer(t *testing.T, pages ...interface{}) *fakeDoer {
	f := &fakeDoer{t: t}
	for _, p := range pages {
		f.pages = append(f.pages, jsonResp(t, p))
	}
	return f
}

// Do 实现 Doer。
func (f *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	f.reqs = append(f.reqs, req)
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		if err != nil {
			f.t.Fatal(err)
		}
		f.bodies = append(f.bodies, string(b))
	}
	if strings.Contains(req.URL.Path, "/cgi-bin/token") {
		return jsonResp(f.t, map[string]interface{}{
			"access_token": "test-token", "expires_in": 7200, "errcode": 0, "errmsg": "ok",
		}), nil
	}
	if len(f.pages) == 0 {
		f.t.Fatalf("fakeDoer 未配置响应: %s %s", req.Method, req.URL)
	}
	head := f.pages[0]
	if len(f.pages) > 1 {
		f.pages = f.pages[1:]
	}
	return head, nil
}

// last 返回最后一次请求。
func (f *fakeDoer) last() *http.Request {
	f.t.Helper()
	if len(f.reqs) == 0 {
		f.t.Fatal("没有记录到请求")
	}
	return f.reqs[len(f.reqs)-1]
}

// lastBody 返回最后一次请求的 body（需为 JSON）。
func (f *fakeDoer) lastBody() string {
	f.t.Helper()
	if len(f.bodies) == 0 {
		f.t.Fatal("没有记录到请求体")
	}
	return f.bodies[len(f.bodies)-1]
}
