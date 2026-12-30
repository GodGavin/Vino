package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// collectButtons 拍平 defaultMenuJSON 的所有（含嵌套 sub_button）按钮。
func collectButtons(v interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	switch t := v.(type) {
	case []interface{}:
		for _, e := range t {
			out = append(out, collectButtons(e)...)
		}
	case map[string]interface{}:
		out = append(out, t)
		if sb, ok := t["sub_button"]; ok {
			out = append(out, collectButtons(sb)...)
		}
	}
	return out
}

func TestMenuSubmitsDefaultMenu(t *testing.T) {
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	d := &stubDoer{status: 200, payload: `{"errcode":0,"errmsg":"ok"}`}
	out := &bytes.Buffer{}
	c := &CLI{Client: newTestClient(d, now), Stdout: out}

	if err := c.Menu(context.Background()); err != nil {
		t.Fatalf("Menu: %v", err)
	}
	if len(d.calls) != 1 {
		t.Fatalf("http calls = %d, want 1", len(d.calls))
	}
	req := d.calls[0]
	if req.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", req.Method)
	}
	if !strings.Contains(req.URL.Path, "/cgi-bin/menu/create") {
		t.Errorf("path = %s, want /cgi-bin/menu/create", req.URL.Path)
	}
	if got := req.URL.Query().Get("access_token"); got != "stub-token" {
		t.Errorf("access_token = %q, want stub-token", got)
	}

	var posted map[string]interface{}
	if err := json.Unmarshal(d.bodies[0], &posted); err != nil {
		t.Fatalf("bad JSON body: %v", err)
	}
	btns := collectButtons(posted["button"])
	if len(btns) == 0 {
		t.Fatalf("no buttons parsed from posted body")
	}

	// 期望的 key/name/url/type 覆盖（来自 menu.py：sub_button 逐字复刻）。
	wantKeys := map[string]bool{
		"time_remind_tomorrow": false, "time_remind_today": false,
		"time_remind_create": false, "donate": false,
	}
	wantURLs := map[string]bool{
		"http://wecron.betacat.io/reminds/#/settings": false,
		"http://wecron.betacat.io/reminds/":           false,
		"https://www.wjx.top/jq/15914889.aspx":        false,
		"https://github.com/polyrabbit/WeCron":        false,
		"https://hackernews.betacat.io/zh.html?utm_source=wecron": false,
		"https://github.com/polyrabbit/WeCron/blob/master/WeCron/remind/static/docs/raas.md": false,
	}
	wantTypes := map[string]bool{"view": false, "click": false}
	// 名称逐字复刻 menu.py（含 emoji/版权前缀）。
	wantNames := map[string]bool{"设置": false, "所有提醒": false, "明天": false, "今天": false,
		"使用方法": false, "😊意见反馈": false, "©源代码": false, "📰 Hacker News": false, "RaaS": false, "赞赏": false}

	for _, b := range btns {
		if k, ok := b["key"].(string); ok {
			wantKeys[k] = true
		}
		if u, ok := b["url"].(string); ok {
			wantURLs[u] = true
		}
		if ty, ok := b["type"].(string); ok {
			wantTypes[ty] = true
		}
		if n, ok := b["name"].(string); ok {
			wantNames[n] = true
		}
	}
	for k, seen := range wantKeys {
		if !seen {
			t.Errorf("button key %q missing from posted menu", k)
		}
	}
	for u, seen := range wantURLs {
		if !seen {
			t.Errorf("button URL %q missing from posted menu", u)
		}
	}
	for ty, seen := range wantTypes {
		if !seen {
			t.Errorf("button type %q missing", ty)
		}
	}
	for n, seen := range wantNames {
		if !seen {
			t.Errorf("button name %q missing", n)
		}
	}

	// stdout 应打印微信回执。
	if !strings.Contains(out.String(), `"errcode": 0`) {
		t.Errorf("stdout = %q, want errcode 0 echo", out.String())
	}
}

func TestMenuNilClient(t *testing.T) {
	c := &CLI{}
	if err := c.Menu(context.Background()); err == nil {
		t.Fatal("Menu with nil Client should error")
	}
}
