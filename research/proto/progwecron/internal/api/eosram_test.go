package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// thr 构造一条绝对阈值提醒（threshold 非空）。
func thr(threshold float64, increase, done bool, owner string) *model.PriceThresholdChange {
	return &model.PriceThresholdChange{Threshold: &threshold, Increase: increase, Done: done, Owner: owner}
}

// jsonv 辅助：取键值 / 键序（jsonv 为有序对象）。

func (o jsonv) get(key string) (interface{}, bool) { return ojGet(o, key) }

func (o jsonv) keys() []string {
	out := make([]string, 0, len(o))
	for _, kv := range o {
		out = append(out, kv[0].(string))
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// decodeAlerts 把 GET 响应解码为 jsonv，并断言 200。
func decodeAlerts(t *testing.T, body string) jsonv {
	t.Helper()
	obj, err := decodeOrdered([]byte(body))
	if err != nil {
		t.Fatalf("decode alerts %s: %v", body, err)
	}
	return obj
}

// firstThr / firstPct 取响应里 threshold/percent 数组的首个元素（断言类型）。
func firstThr(t *testing.T, obj jsonv) jsonv {
	t.Helper()
	v, _ := obj.get("threshold")
	arr, ok := v.([]interface{})
	if !ok || len(arr) == 0 {
		t.Fatalf("threshold array missing/empty: %v", v)
	}
	el, ok := arr[0].(jsonv)
	if !ok {
		t.Fatalf("threshold element not jsonv: %T", arr[0])
	}
	return el
}

// TestEosIndexSignedVars：登录后访问 IndexView，校验 JS-SDK 签名变量、EOS
// 收款账户、可用额度与 memo 均被渲染进模板。
func TestEosIndexSignedVars(t *testing.T) {
	s, st, _, _ := newAPI(t)
	user := seedUser(st, "user-openid", nil)
	_ = st.SaveEosProfile(&model.EosramProfile{
		OwnerID: user.OpenID,
		Memo:    "memo-x",
		Reward:  20,
		Recharge: 5, // 5/0.002 = 2500，额度富余
		Used:    3,
	})
	ck := s.authedCookie(user.OpenID)
	_, _, body := do(t, s.Handler(), http.MethodGet, "/eosram/", "", ck)
	for _, want := range []string{
		`appId: 'wxb000'`,
		`signature: '`,
		`eosAccount = "bitcoinrocks"`,
		`availableQuota = `,
		`memo-x`, // eosram_profile.memo
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index body missing %q", want)
		}
	}
}

// TestEosramGetShape：GET 返回 threshold/percent 两个有序数组，字段序与
// 序列化器一致（threshold 按 -threshold 排序），整值 float 按 pyFloat 输出。
func TestEosramGetShape(t *testing.T) {
	s, st, _, _ := newAPI(t)
	user := seedUser(st, "user-openid", nil)
	if err := st.SaveEosThreshold(thr(250, true, false, user.OpenID)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEosThreshold(thr(300.5, false, true, user.OpenID)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEosPercent(&model.PricePercentageChange{
		Threshold: f64p(250), Increase: true, Owner: user.OpenID, Period: 60,
	}); err != nil {
		t.Fatal(err)
	}
	code, _, body := do(t, s.Handler(), http.MethodGet, "/eosram/api/", "", s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("GET alerts = %d: %s", code, body)
	}
	obj := decodeAlerts(t, body)

	// 顶部结构 threshold → percent。
	if k := obj.keys(); !equalStrings(k, []string{"threshold", "percent"}) {
		t.Errorf("top keys = %v", k)
	}
	arr := obj.getArr(t, "threshold")
	if len(arr) != 2 {
		t.Fatalf("threshold len = %d", len(arr))
	}
	// Meta.ordering=["-threshold"] → 300.5 在前。
	if raw := arr[0].(jsonv).getRaw(t, "threshold"); raw != "300.5" {
		t.Errorf("first threshold value = %q, want 300.5", raw)
	}
	// 字段序：id, threshold, increase, done, owner。
	first := arr[0].(jsonv)
	if k := first.keys(); !equalStrings(k, []string{"id", "threshold", "increase", "done", "owner"}) {
		t.Errorf("threshold keys = %v", k)
	}
	// 整数值 250 → pyFloat "250.0"。
	if raw := arr[1].(jsonv).getRaw(t, "threshold"); raw != "250.0" {
		t.Errorf("threshold 250 rendered as %q, want 250.0", raw)
	}

	// percent：字段序 id, done, threshold, increase, owner, period。
	pctArr := obj.getArr(t, "percent")
	if len(pctArr) != 1 {
		t.Fatalf("percent len = %d", len(pctArr))
	}
	p := pctArr[0].(jsonv)
	if k := p.keys(); !equalStrings(k, []string{"id", "done", "threshold", "increase", "owner", "period"}) {
		t.Errorf("percent keys = %v", k)
	}
	if v, _ := p.get("period"); v.(json.Number).String() != "60" {
		t.Errorf("period = %v, want 60", v)
	}
}

// TestEosramPatchInsertEcho：无 id 有 threshold → 插入；回显中 id 写回（追加
// 在对象末尾），且 threshold 按 pyFloat 输出（200 → 200.0）。
func TestEosramPatchInsertEcho(t *testing.T) {
	s, st, _, _ := newAPI(t)
	user := seedUser(st, "user-openid", nil)
	payload := `{"threshold":[{"increase":true,"threshold":200.0}],"percent":[]}`
	code, body := mustPatch(t, s, "/eosram/api/", payload, s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("PATCH insert = %d: %s", code, body)
	}
	root := decodeAlerts(t, body)
	el := firstThr(t, root)
	idVal, ok := el.get("id")
	if !ok {
		t.Fatalf("echo missing id: %s", body)
	}
	id, ok := idVal.(string)
	if !ok || len(id) != 32 {
		t.Fatalf("echo id = %v (%T), want 32-hex", idVal, idVal)
	}
	// id 追加在对象末尾。
	if k := el.keys(); k[len(k)-1] != "id" {
		t.Errorf("id not last key: %v", k)
	}
	// 库中真正插入且归属正确。
	got, err := st.GetEosThreshold(id, user.OpenID)
	if err != nil {
		t.Fatalf("GetEosThreshold: %v", err)
	}
	if !got.Increase || *got.Threshold != 200.0 || got.Done {
		t.Errorf("inserted = %+v", got)
	}
	// echo 的 threshold 为 pyFloat 形态。
	if raw := el.getRaw(t, "threshold"); raw != "200.0" {
		t.Errorf("echo threshold = %q, want 200.0", raw)
	}
}

// TestEosramPatchUpdateAndDelete：有 id 有 threshold → 更新（echo 保留 id）；
// 有 id 无 threshold → 删除（echo 移除 id 键）。
func TestEosramPatchUpdateAndDelete(t *testing.T) {
	s, st, _, _ := newAPI(t)
	user := seedUser(st, "user-openid", nil)
	tid := mustSaveThreshold(t, st, thr(100, true, false, user.OpenID))

	// update：id + threshold=150, increase=false。
	payload := `{"threshold":[{"id":"` + tid + `","threshold":150,"increase":false}],"percent":[]}`
	code, body := mustPatch(t, s, "/eosram/api/", payload, s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("PATCH update = %d: %s", code, body)
	}
	got, err := st.GetEosThreshold(tid, user.OpenID)
	if err != nil {
		t.Fatalf("GetEosThreshold after update: %v", err)
	}
	if got.Increase || *got.Threshold != 150.0 {
		t.Errorf("after update = %+v", got)
	}
	if idVal, _ := firstThr(t, decodeAlerts(t, body)).get("id"); idVal != tid {
		t.Errorf("echo id after update = %v, want %s", idVal, tid)
	}

	// delete：id + 无 threshold → DB 删除、echo 移除 id 键。
	payload = `{"threshold":[{"id":"` + tid + `"}],"percent":[]}`
	code, body = mustPatch(t, s, "/eosram/api/", payload, s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("PATCH delete = %d: %s", code, body)
	}
	if _, err := st.GetEosThreshold(tid, user.OpenID); err != store.ErrNotFound {
		t.Errorf("after delete err = %v, want ErrNotFound", err)
	}
	if _, ok := firstThr(t, decodeAlerts(t, body)).get("id"); ok {
		t.Errorf("echo still has id after delete: %s", body)
	}
}

// TestEosramPatchOverLimit：插入时 owner 已 >100 条 → 立即回显 errMsg，
// 且不回退到建 profile（Python 的 return）。
func TestEosramPatchOverLimit(t *testing.T) {
	s, st, _, _ := newAPI(t)
	user := seedUser(st, "user-openid", nil)
	for i := 0; i < 101; i++ {
		f := float64(i)
		if err := st.SaveEosThreshold(&model.PriceThresholdChange{
			Threshold: &f, Increase: true, Owner: user.OpenID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	payload := `{"threshold":[{"increase":true,"threshold":200.0}],"percent":[]}`
	code, body := mustPatch(t, s, "/eosram/api/", payload, s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("PATCH over-limit = %d: %s", code, body)
	}
	if !strings.Contains(body, "保存失败，你的提醒数超过100啦~") {
		t.Errorf("missing errMsg: %s", body)
	}
	if _, err := st.GetEosProfileByOwner(user.OpenID); err == nil {
		t.Errorf("profile created despite over-limit return")
	}
}

// TestEosramPatchRefInvite：无 profile 用户带 ?ref=memo PATCH → 建 profile，
// 邀请人 Reward+=10，并向邀请人发文本消息（fake doer 记录调用）。
func TestEosramPatchRefInvite(t *testing.T) {
	s, st, fake, _ := newAPI(t)
	inviter := seedUser(st, "inviter-openid", nil)
	invitorProfile := &model.EosramProfile{OwnerID: inviter.OpenID}
	if err := st.SaveEosProfile(invitorProfile); err != nil { // memo 自动生成
		t.Fatal(err)
	}
	sent := false
	fake.onPath["/cgi-bin/message/custom/send"] = func(r *http.Request) (*http.Response, error) {
		sent = true
		return jsonResponse(map[string]interface{}{"errcode": 0, "errmsg": "ok"}), nil
	}

	user := seedUser(st, "user-openid", nil)
	payload := `{"threshold":[],"percent":[]}`
	code, body := mustPatch(t, s, "/eosram/api/?ref="+invitorProfile.Memo, payload, s.authedCookie(user.OpenID))
	if code != http.StatusOK {
		t.Fatalf("PATCH ref = %d: %s", code, body)
	}
	up, err := st.GetEosProfileByOwner(user.OpenID)
	if err != nil {
		t.Fatalf("user profile not created: %v", err)
	}
	if up.Ref == nil || *up.Ref != invitorProfile.Memo {
		t.Errorf("user profile ref = %v, want %s", up.Ref, invitorProfile.Memo)
	}
	ip2, err := st.GetEosProfileByMemo(invitorProfile.Memo)
	if err != nil {
		t.Fatal(err)
	}
	if ip2.Reward != 20+model.EosInviteReward {
		t.Errorf("inviter reward = %d, want %d", ip2.Reward, 20+model.EosInviteReward)
	}
	if !sent {
		t.Errorf("expected a text message to inviter")
	}
}

// --- jsonv 测试辅助 ---

func (o jsonv) getArr(t *testing.T, key string) []interface{} {
	t.Helper()
	v, _ := o.get(key)
	arr, ok := v.([]interface{})
	if !ok {
		t.Fatalf("%s not an array: %v (%T)", key, v, v)
	}
	return arr
}

// getRaw 返回数字键的原文（json.Number 保留响应的字面量，如 "250.0"），
// 供 pyFloat 形态比对；decodeOrdered 走 UseNumber，数字统一为 json.Number。
func (o jsonv) getRaw(t *testing.T, key string) string {
	t.Helper()
	v, _ := o.get(key)
	switch x := v.(type) {
	case json.Number:
		return x.String()
	case json.RawMessage:
		if !json.Valid(x) {
			t.Fatalf("%s not valid JSON: %q", key, x)
		}
		return string(x)
	}
	t.Fatalf("%s not a number: %v (%T)", key, v, v)
	return ""
}

func f64p(v float64) *float64 { return &v }

// mustSaveThreshold 保存一条阈值提醒并返回其 id（SaveEosThreshold 会生成 id）。
func mustSaveThreshold(t *testing.T, st store.Store, x *model.PriceThresholdChange) string {
	t.Helper()
	if err := st.SaveEosThreshold(x); err != nil {
		t.Fatal(err)
	}
	return x.ID
}

// strictNum 把 json.Number / json.RawMessage 统一成 float64。
func strictNum(t *testing.T, v interface{}) float64 {
	t.Helper()
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			t.Fatalf("json.Number %s: %v", x, err)
		}
		return f
	case json.RawMessage:
		var f float64
		if err := json.Unmarshal(x, &f); err != nil {
			t.Fatalf("unmarshal %s: %v", x, err)
		}
		return f
	}
	t.Fatalf("value %v (%T) not numeric", v, v)
	return 0
}
