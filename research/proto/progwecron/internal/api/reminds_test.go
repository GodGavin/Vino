package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

const remindsTarget = "http://wecron.betacat.io/reminds/api/"
const showQRURL = "https://mp.weixin.qq.com/cgi-bin/showqrcode?ticket=TICKET123"

// decodeJSON 解析响应体为通用结构。
func decodeJSON(t *testing.T, body string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("响应不是合法 JSON：%v\nbody=%s", err, body)
	}
	return v
}

// obj 便捷类型断言。
func obj(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	m, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("期望 JSON 对象，实际 %T %v", v, v)
	}
	return m
}

func TestRemindsRequireAuth(t *testing.T) {
	s, _, _, _ := newAPI(t)
	code, hdr, _ := do(t, s.Handler(), http.MethodGet, remindsTarget, "", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", code)
	}
	if hdr.Get("WWW-Authenticate") == "" {
		t.Error("401 应带 WWW-Authenticate 头")
	}
}

func TestRemindCreate(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	ck := s.authedCookie("user-openid")
	ms := fixedNow().Add(48 * time.Hour).UnixMilli()
	body := fmt.Sprintf(`{"time":%d,"title":"测试提醒","desc":"买菜"}`, ms)
	code, resp := mustPOST(t, s, remindsTarget, body, ck)
	if code != http.StatusCreated {
		t.Fatalf("期望 201，实际 %d：%s", code, resp)
	}
	got := obj(t, decodeJSON(t, resp))
	if got["title"] != "测试提醒" {
		t.Errorf("title = %v", got["title"])
	}
	if got["desc"] != "买菜" {
		t.Errorf("desc = %v", got["desc"])
	}
	id, _ := got["id"].(string)
	if len(id) != 32 {
		t.Errorf("id = %q，期望 32-hex", got["id"])
	}
	// created=true 且创建者已订阅：participate_qrcode 仍给二维码。
	if got["participate_qrcode"] != showQRURL {
		t.Errorf("participate_qrcode = %v，期望 %s", got["participate_qrcode"], showQRURL)
	}
	// owner 是请求用户（已订阅）。
	owner := obj(t, got["owner"])
	if owner["id"] != "user-openid" {
		t.Errorf("owner.id = %v", owner["id"])
	}
	// 落库校验。
	qs, err := st.TimeReminds("user-openid")
	if err != nil || len(qs) != 1 {
		t.Fatalf("TimeReminds = %v, err=%v，期望 1 条", qs, err)
	}
	if qs[0].ID != id {
		t.Errorf("存储 ID = %q，期望 %q", qs[0].ID, id)
	}
}

func TestRemindCreatePastRejected(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	ck := s.authedCookie("user-openid")
	ms := fixedNow().Add(-24 * time.Hour).UnixMilli()
	code, resp := mustPOST(t, s, remindsTarget, fmt.Sprintf(`{"time":%d}`, ms), ck)
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	past := fixedNow().Add(-24 * time.Hour).UTC().Format("2006-01-02 15:04")
	want := fmt.Sprintf(`["不能设一个过去的提醒: %s"]`, past) + "\n"
	if resp != want {
		t.Errorf("过去提醒响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestRemindCreateMissingTime(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	ck := s.authedCookie("user-openid")
	code, resp := mustPOST(t, s, remindsTarget, `{"title":"x"}`, ck)
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	want := `{"time":["This field is required."]}` + "\n"
	if resp != want {
		t.Errorf("缺 time 响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestRemindCreateInvalidTime(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	ck := s.authedCookie("user-openid")
	code, resp := mustPOST(t, s, remindsTarget, `{"time":"not-a-time"}`, ck)
	if code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", code, resp)
	}
	want := `{"time":["Invalid format"]}` + "\n"
	if resp != want {
		t.Errorf("非法 time 响应\ngot:  %s\nwant: %s", resp, want)
	}
}

// TestRemindListSorted：TimeReminds 按 time 升序返回，分页从“今天 0 点”起。
func TestRemindListSorted(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	base := fixedNow()
	// 插入顺序与时间顺序交错。
	r1 := seedRemind(st, func(r *model.Remind) { r.Time = base.Add(48 * time.Hour); r.Owner = "user-openid" })
	r3 := seedRemind(st, func(r *model.Remind) { r.Time = base.Add(96 * time.Hour); r.Owner = "user-openid" })
	r2 := seedRemind(st, func(r *model.Remind) { r.Time = base.Add(72 * time.Hour); r.Owner = "user-openid" })
	_ = r1
	_ = r2
	_ = r3

	ck := s.authedCookie("user-openid")
	code, _, resp := do(t, s.Handler(), http.MethodGet, remindsTarget, "", ck)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	list := obj(t, decodeJSON(t, resp))
	if list["next"] != nil || list["previous"] != nil {
		t.Errorf("不足一页不应有 next/previous：next=%v prev=%v", list["next"], list["previous"])
	}
	results, ok := list["results"].([]interface{})
	if !ok || len(results) != 3 {
		t.Fatalf("results = %v，期望 3 条", list["results"])
	}
	var ids []string
	for _, r := range results {
		ids = append(ids, obj(t, r)["id"].(string))
	}
	want := []string{r1.ID, r2.ID, r3.ID}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("分页顺序 = %v，期望 %v", ids, want)
	}
}

func TestRemindListExcludesPastBeforeMidnight(t *testing.T) {
	// 今天本地 0 点（Asia/Shanghai 2026-08-27 00:00 = UTC 2026-08-26 16:00）之前的提醒被过滤。
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	seedRemind(st, func(r *model.Remind) { r.Time = fixedNow().Add(-48 * time.Hour); r.Owner = "user-openid" })
	ck := s.authedCookie("user-openid")
	code, _, resp := do(t, s.Handler(), http.MethodGet, remindsTarget, "", ck)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	list := obj(t, decodeJSON(t, resp))
	results, ok := list["results"].([]interface{})
	if !ok || len(results) != 0 {
		t.Errorf("今天之前应被过滤，实际 %v 条", len(results))
	}
}

func TestRemindRetrieve(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) { r.Owner = "user-openid" })
	code, _, resp := do(t, s.Handler(), http.MethodGet, remindsTarget+rm.ID+"/", "", s.authedCookie(u.OpenID))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	got := obj(t, decodeJSON(t, resp))
	if got["id"] != rm.ID {
		t.Errorf("id = %v", got["id"])
	}
	// 默认 title 为“闹钟”。
	if got["title"] != "闹钟" {
		t.Errorf("title = %v，期望 闹钟", got["title"])
	}
	// 已订阅用户非创建场景 → participate_qrcode 为 null。
	if got["participate_qrcode"] != nil {
		t.Errorf("participate_qrcode = %v，期望 null", got["participate_qrcode"])
	}
	// time 序列化为 epoch 毫秒。
	if tm, ok := got["time"].(float64); !ok || int64(tm) != rm.Time.UnixMilli() {
		t.Errorf("time = %v，期望 %d", got["time"], rm.Time.UnixMilli())
	}
	if pp := strings.TrimRight(remindsTarget, "/") + "/" + rm.ID + "/share_post/"; got["post_url"] != pp {
		t.Errorf("post_url = %v，期望 %s", got["post_url"], pp)
	}
}

func TestRemindRetrieveNotFound(t *testing.T) {
	s, st, _, _ := newAPI(t)
	u := seedUser(st, "user-openid", nil)
	code, _, resp := do(t, s.Handler(), http.MethodGet, remindsTarget+store.NewID()+"/", "", s.authedCookie(u.OpenID))
	if code != http.StatusNotFound {
		t.Fatalf("期望 404，实际 %d：%s", code, resp)
	}
	want := `{"detail":"Not found."}` + "\n"
	if resp != want {
		t.Errorf("404 响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestRemindDeleteForbidden(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	seedUser(st, "attacker-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) { r.Owner = "user-openid" })
	code, _, resp := do(t, s.Handler(), http.MethodDelete, remindsTarget+rm.ID+"/", "",
		s.authedCookie("attacker-openid"))
	if code != http.StatusForbidden {
		t.Fatalf("期望 403，实际 %d", code)
	}
	want := `{"detail":"Unauthorized!"}` + "\n"
	if resp != want {
		t.Errorf("403 响应\ngot:  %s\nwant: %s", resp, want)
	}
	if _, err := st.GetRemind(rm.ID); err != nil {
		t.Errorf("无权删除后提醒不应被删：%v", err)
	}
}

func TestRemindDeleteOwner(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) { r.Owner = "user-openid" })
	code, _, resp := do(t, s.Handler(), http.MethodDelete, remindsTarget+rm.ID+"/", "",
		s.authedCookie("user-openid"))
	if code != http.StatusNoContent {
		t.Fatalf("期望 204，实际 %d：%s", code, resp)
	}
	if resp != "" {
		t.Errorf("204 应有空 body，实际 %q", resp)
	}
	if _, err := st.GetRemind(rm.ID); err == nil {
		t.Error("删除后提醒仍存在")
	}
}

func TestRemindDeleteParticipantRemovesSelf(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	seedUser(st, "p-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) {
		r.Owner = "user-openid"
		r.Participants = []string{"p-openid"}
	})
	code, _, resp := do(t, s.Handler(), http.MethodDelete, remindsTarget+rm.ID+"/", "",
		s.authedCookie("p-openid"))
	if code != http.StatusNoContent {
		t.Fatalf("期望 204，实际 %d：%s", code, resp)
	}
	got, err := st.GetRemind(rm.ID)
	if err != nil {
		t.Fatalf("删除参与者后提醒应保留：%v", err)
	}
	if len(got.Participants) != 0 {
		t.Errorf("participants = %v，期望为空", got.Participants)
	}
}

func TestRemindPatchParticipantParticipates(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	seedUser(st, "p-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) {
		r.Owner = "user-openid"
		r.Participants = []string{}
	})
	body := `{"participants":[{"id":"p-openid"}]}`
	code, _, resp := do(t, s.Handler(), http.MethodPatch, remindsTarget+rm.ID+"/", body,
		s.authedCookie("p-openid"))
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	got, err := st.GetRemind(rm.ID)
	if err != nil {
		t.Fatalf("取提醒失败：%v", err)
	}
	if !reflect.DeepEqual(got.Participants, []string{"p-openid"}) {
		t.Errorf("participants = %v，期望 [p-openid]", got.Participants)
	}
	// 序列化 participants 含 p。
	if !strings.Contains(resp, `"participants":[{"nickname":"测试用户","headimgurl":null,"id":"p-openid"}]`) {
		t.Errorf("participants 序列化：%s", resp)
	}
}

// TestRemindPatchNonParticipantNoBody：非 owner 非 participant，body 非纯 participants → 403。
func TestRemindPatchNonParticipantNoBody(t *testing.T) {
	s, st, _, _ := newAPI(t)
	seedUser(st, "user-openid", nil)
	seedUser(st, "outsider-openid", nil)
	rm := seedRemind(st, func(r *model.Remind) { r.Owner = "user-openid" })
	body := `{"title":"越权改标题"}`
	code, _, resp := do(t, s.Handler(), http.MethodPatch, remindsTarget+rm.ID+"/", body,
		s.authedCookie("outsider-openid"))
	if code != http.StatusForbidden {
		t.Fatalf("期望 403，实际 %d：%s", code, resp)
	}
	want := `{"detail":"Unauthorized!"}` + "\n"
	if resp != want {
		t.Errorf("403 响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestRemindQRCode(t *testing.T) {
	s, _, _, _ := newAPI(t)
	pk := store.NewID() // 不查 DB，任何 32-hex 都可。
	code, _, resp := do(t, s.Handler(), http.MethodGet, remindsTarget+pk+"/qrcode/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", code, resp)
	}
	want := `{"qrcodeUrl":"` + showQRURL + `"}` + "\n"
	if resp != want {
		t.Errorf("qrcode 响应\ngot:  %s\nwant: %s", resp, want)
	}
}

func TestRemindRedirect(t *testing.T) {
	s, _, _, _ := newAPI(t)
	pk := store.NewID()
	code, hdr, _ := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/reminds/"+pk+"/", "", nil)
	if code != http.StatusFound {
		t.Fatalf("期望 302，实际 %d", code)
	}
	if loc := hdr.Get("Location"); loc != "/reminds/#/"+pk {
		t.Errorf("Location = %q，期望 /reminds/#/%s", loc, pk)
	}
}

func TestIndexAndNotFound(t *testing.T) {
	s, _, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	// / 首页（common_index.html）→ 200。
	code, hdr, body := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("首页期望 200，实际 %d", code)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q，期望 text/html", ct)
	}
	if !strings.Contains(body, "WeCron 首页") {
		t.Errorf("首页应渲染出模板内容，实际 %q", body)
	}
	// 其它路径 → 404。
	code, _, _ = do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/not-a-real-path", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("未知路径期望 404，实际 %d", code)
	}
}
