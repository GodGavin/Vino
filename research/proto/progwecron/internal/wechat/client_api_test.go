package wechat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// bodyMap 解析请求体 JSON。
func bodyMap(t *testing.T, raw string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("请求体非 JSON: %v (%s)", err, raw)
	}
	return m
}

func TestCreateMenu(t *testing.T) {
	f := newFakeDoer(t, map[string]interface{}{"errcode": 0, "errmsg": "ok"})
	c := NewClient("appid", "secret", f)

	menu := map[string]interface{}{
		"button": []interface{}{
			map[string]interface{}{"type": "view", "name": "我的提醒", "url": "http://x/#/reminds"},
		},
	}
	if _, err := c.CreateMenu(context.Background(), menu); err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}

	req := f.last()
	if req.Method != "POST" {
		t.Errorf("method=%s want POST", req.Method)
	}
	if !strings.Contains(req.URL.String(), "/cgi-bin/menu/create") {
		t.Errorf("url=%s 应含 /cgi-bin/menu/create", req.URL)
	}
	if req.URL.Query().Get("access_token") != "test-token" {
		t.Errorf("access_token=%q want test-token", req.URL.Query().Get("access_token"))
	}
	body := bodyMap(t, f.lastBody())
	btns, ok := body["button"].([]interface{})
	if !ok || len(btns) != 1 {
		t.Errorf("body[button]=%v want 1 个按钮", body["button"])
	}
}

func TestCreateMenuErrcode(t *testing.T) {
	f := newFakeDoer(t, map[string]interface{}{"errcode": 40013, "errmsg": "invalid appid"})
	c := NewClient("appid", "secret", f)
	_, err := c.CreateMenu(context.Background(), map[string]interface{}{"button": []interface{}{}})
	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Code != 40013 {
		t.Fatalf("CreateMenu err=%v want ErrAPI(40013)", err)
	}
}

func TestBatchGetMaterialPagination(t *testing.T) {
	item := func(id string) map[string]interface{} {
		return map[string]interface{}{"media_id": id, "name": id + ".jpg", "update_time": 100, "url": "http://u/" + id}
	}
	var page1, page2 []interface{}
	for i := 0; i < 20; i++ {
		page1 = append(page1, item(fmt.Sprintf("m%02d", i)))
	}
	for i := 0; i < 5; i++ {
		page2 = append(page2, item(fmt.Sprintf("m%02d", i+20)))
	}
	f := newFakeDoer(t,
		map[string]interface{}{"total_count": 25, "item_count": 20, "item": page1},
		map[string]interface{}{"total_count": 25, "item_count": 5, "item": page2},
	)
	c := NewClient("appid", "secret", f)

	res, err := c.BatchGetMaterial(context.Background(), "image")
	if err != nil {
		t.Fatalf("BatchGetMaterial: %v", err)
	}
	if res.TotalCount != 25 || len(res.Items) != 25 {
		t.Fatalf("res.TotalCount=%d len(Items)=%d want 25/25", res.TotalCount, len(res.Items))
	}
	if res.Items[0].MediaID != "m00" || res.Items[24].MediaID != "m24" {
		t.Errorf("Items 顺序/拼接错误: 首=%s 末=%s", res.Items[0].MediaID, res.Items[24].MediaID)
	}
	if res.Items[0].URL != "http://u/m00" {
		t.Errorf("Items[0].URL=%q", res.Items[0].URL)
	}

	// 两次 POST（token 请求是 GET 无 body）→ 断言第二页 offset=20。
	if len(f.bodies) != 2 {
		t.Fatalf("POST 次数=%d want 2", len(f.bodies))
	}
	p1 := bodyMap(t, f.bodies[0])
	if p1["type"] != "image" || int(p1["offset"].(float64)) != 0 || int(p1["count"].(float64)) != 20 {
		t.Errorf("第一页 body=%v", p1)
	}
	p2 := bodyMap(t, f.bodies[1])
	if int(p2["offset"].(float64)) != 20 {
		t.Errorf("第二页 offset=%v want 20", p2["offset"])
	}
}

func TestBatchGetUsers(t *testing.T) {
	f := newFakeDoer(t, map[string]interface{}{
		"user_info_list": []interface{}{
			map[string]interface{}{"openid": "o1", "subscribe": 1, "nickname": "nick"},
		},
	})
	c := NewClient("appid", "secret", f)

	infos, err := c.BatchGetUsers(context.Background(), []string{"o1", "o2"})
	if err != nil {
		t.Fatalf("BatchGetUsers: %v", err)
	}
	if len(infos) != 1 || infos[0].OpenID != "o1" || infos[0].Nickname != "nick" {
		t.Fatalf("infos=%+v want 仅保留订阅用户", infos)
	}

	req := f.last()
	if !strings.Contains(req.URL.String(), "/cgi-bin/user/info/batchget") {
		t.Errorf("url=%s 应含 /cgi-bin/user/info/batchget", req.URL)
	}
	body := bodyMap(t, f.lastBody())
	list, ok := body["user_list"].([]interface{})
	if !ok || len(list) != 2 {
		t.Fatalf("user_list=%v want 2 项", body["user_list"])
	}
	first := list[0].(map[string]interface{})
	if first["openid"] != "o1" || first["lang"] != "zh_CN" {
		t.Errorf("user_list[0]=%v want {openid:o1, lang:zh_CN}", first)
	}
}
