package checker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// fixedT 固定“当前时刻”（UTC），checker.Now 打桩用。
var fixedT = time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)

// fakeDoer 本地应答微信 API：token + 模板/文本消息（记录模板 payload）。
type fakeDoer struct {
	templateBodies []map[string]interface{}
	textContents   []string
}

func (d *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/cgi-bin/token":
		return doerJSON(map[string]interface{}{"access_token": "tok", "expires_in": 7200}), nil
	case "/cgi-bin/message/template/send":
		var m map[string]interface{}
		_ = json.NewDecoder(req.Body).Decode(&m)
		d.templateBodies = append(d.templateBodies, m)
		return doerJSON(map[string]interface{}{"errcode": 0, "errmsg": "ok"}), nil
	case "/cgi-bin/message/custom/send":
		var m struct {
			Text struct{ Content string } `json:"text"`
		}
		_ = json.NewDecoder(req.Body).Decode(&m)
		d.textContents = append(d.textContents, m.Text.Content)
		return doerJSON(map[string]interface{}{"errcode": 0, "errmsg": "ok"}), nil
	}
	return doerJSON(map[string]interface{}{"errcode": 40001, "errmsg": "invalid credential"}), nil
}

func doerJSON(v interface{}) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: 200, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(b)),
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
}

func sp(s string) *string { return &s }

// seedCheckUser 预置已订阅用户。
func seedCheckUser(t *testing.T, st store.Store, openid string) {
	t.Helper()
	if err := st.SaveUser(&model.WechatUser{OpenID: openid, Nickname: sp("测试用户"), Subscribe: true}); err != nil {
		t.Fatal(err)
	}
}

// seedQuotaProfile 预置有额度的 profile（memo 自动生成）。
func seedQuotaProfile(t *testing.T, st store.Store, owner string) *model.EosramProfile {
	t.Helper()
	p := &model.EosramProfile{OwnerID: owner, Reward: 20}
	if err := st.SaveEosProfile(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// testChecker 构造 checker（注入复用 doer 的微信客户端，Host 用测试域）。
func testChecker(t *testing.T, doer *fakeDoer, st store.Store, host string) *Checker {
	t.Helper()
	c := wechat.NewClient("appid", "secret", doer)
	ch := New(st, c, host)
	ch.Logf = t.Logf
	return ch
}

// TestGetRAMPrice：get_table_rows 返回 base/quote → quote/base*1024。
func TestGetRAMPrice(t *testing.T) {
	st := store.NewMemoryStore()
	ch := testChecker(t, &fakeDoer{}, st, "")
	ch.Fetch = func(ctx context.Context, url string, body []byte) ([]byte, error) {
		if url != bpAPI+"/v1/chain/get_table_rows" {
			t.Errorf("Fetch url = %s, want %s", url, bpAPI+"/v1/chain/get_table_rows")
		}
		return []byte(`{"rows":[{"base":{"balance":"2000000000 RAM"},"quote":{"balance":"50000.0000 EOS"}}]}`), nil
	}
	price, err := ch.getRAMPrice(context.Background())
	if err != nil {
		t.Fatalf("getRAMPrice: %v", err)
	}
	want := 50000.0 / 2000000000.0 * 1024.0
	if price != want {
		t.Errorf("price = %v, want %v", price, want)
	}
}

// TestUpdateRechargeHistory：按 memo 匹配累加 recharge；未知 memo 与非法
// quantity 跳过。
func TestUpdateRechargeHistory(t *testing.T) {
	st := store.NewMemoryStore()
	ch := testChecker(t, &fakeDoer{}, st, "")
	t0 := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)
	p := &model.EosramProfile{Memo: "memo-1", OwnerID: "user-1", LastUpdate: t0.Add(-time.Hour)}
	if err := st.SaveEosProfile(p); err != nil {
		t.Fatal(err)
	}
	block := t0.Format("2006-01-02T15:04:05")
	ch.Fetch = func(ctx context.Context, url string, body []byte) ([]byte, error) {
		return []byte(`{"actions":[
			{"block_time":"` + block + `","action_trace":{"act":{
				"account":"eosio.token","name":"transfer",
				"data":{"to":"bitcoinrocks","from":"funder1","memo":"memo-1","quantity":"5.0000 EOS"}}}},
			{"block_time":"` + block + `","action_trace":{"act":{
				"account":"eosio.token","name":"transfer",
				"data":{"to":"bitcoinrocks","from":"funder2","memo":"unknown-memo","quantity":"3.0000 EOS"}}}},
			{"block_time":"` + block + `","action_trace":{"act":{
				"account":"eosio.token","name":"transfer",
				"data":{"to":"bitcoinrocks","from":"funder3","memo":"memo-1","quantity":"abc EOS"}}}}
		]}`), nil
	}
	if err := ch.updateRechargeHistory(context.Background()); err != nil {
		t.Fatalf("updateRechargeHistory: %v", err)
	}
	p2, err := st.GetEosProfileByMemo("memo-1")
	if err != nil {
		t.Fatal(err)
	}
	if p2.Recharge != 5 {
		t.Errorf("Recharge = %v, want 5", p2.Recharge)
	}
	if p2.EosAccount == nil || *p2.EosAccount != "funder1" {
		t.Errorf("EosAccount = %v, want funder1", p2.EosAccount)
	}
	if !p2.LastUpdate.Equal(t0) {
		t.Errorf("LastUpdate = %v, want %v", p2.LastUpdate, t0)
	}
}

// TestToggleAbsPriceAlert 触发与解除：价格越过阈值 → 发模板消息 + done=true；
// 价格回落 → done=false（不再发）。
func TestToggleAbsPriceAlert(t *testing.T) {
	st := store.NewMemoryStore()
	doer := &fakeDoer{}
	ch := testChecker(t, doer, st, "https://wecron.betacat.io")
	ch.Now = func() time.Time { return fixedT }
	seedCheckUser(t, st, "user-1")
	seedQuotaProfile(t, st, "user-1")
	thr := 0.5
	tid := ""
	x := &model.PriceThresholdChange{Threshold: &thr, Increase: true, Owner: "user-1"}
	if err := st.SaveEosThreshold(x); err != nil {
		t.Fatal(err)
	}
	tid = x.ID

	// 触发：当前价 0.526 > 0.5。
	ch.toggleAbsPriceAlert(context.Background(), 0.526)
	t1, _ := st.GetEosThreshold(tid, "user-1")
	if !t1.Done {
		t.Errorf("threshold not done after trigger")
	}
	if len(doer.templateBodies) != 1 {
		t.Fatalf("template sends = %d, want 1", len(doer.templateBodies))
	}
	body := doer.templateBodies[0]
	if body["touser"] != "user-1" {
		t.Errorf("touser = %v, want user-1", body["touser"])
	}
	data := body["data"].(map[string]interface{})
	first := data["first"].(map[string]interface{})["value"].(string)
	if !strings.HasPrefix(first, "⚠ EOS Ram价格上涨超过0.5") {
		t.Errorf("first = %q", first)
	}
	if kw := data["keyword2"].(map[string]interface{})["value"].(string); kw != "当前价格 0.526" {
		t.Errorf("keyword2 = %q", kw)
	}

	// 解除：当前价 0.4 ≤ 0.5（不再发送）。
	ch.toggleAbsPriceAlert(context.Background(), 0.4)
	t2, _ := st.GetEosThreshold(tid, "user-1")
	if t2.Done {
		t.Errorf("threshold still done after rearm")
	}
	if len(doer.templateBodies) != 1 {
		t.Errorf("rearm must not send; sends = %d", len(doer.templateBodies))
	}
}

// TestTogglePricePercentChange：按 (price-pivot)/pivot 触发/解除；title 里
// period 60 呈现为 "1.0小时"；remark 带当前波动。
func TestTogglePricePercentChange(t *testing.T) {
	st := store.NewMemoryStore()
	doer := &fakeDoer{}
	ch := testChecker(t, doer, st, "https://wecron.betacat.io")
	ch.Now = func() time.Time { return fixedT }
	seedCheckUser(t, st, "user-1")
	seedQuotaProfile(t, st, "user-1")
	thr := 10.0
	pid := ""
	x := &model.PricePercentageChange{Threshold: &thr, Increase: true, Owner: "user-1", Period: 60}
	if err := st.SaveEosPercent(x); err != nil {
		t.Fatal(err)
	}
	pid = x.ID
	// 基准价：60 分钟前 100。
	if err := st.SaveEosHistory(&model.PriceHistory{Time: fixedT.Add(-60 * time.Minute), Price: 100}); err != nil {
		t.Fatal(err)
	}

	// 涨到 120 → 波动 20% > 10% → 触发。
	ch.togglePricePercentChange(context.Background(), 120)
	p1, _ := st.GetEosPercent(pid, "user-1")
	if !p1.Done {
		t.Errorf("percent not done after trigger")
	}
	if len(doer.templateBodies) != 1 {
		t.Fatalf("template sends = %d, want 1", len(doer.templateBodies))
	}
	first := doer.templateBodies[0]["data"].(map[string]interface{})["first"].(map[string]interface{})["value"].(string)
	if want := "⚠ EOS Ram价格1.0小时内上涨超过10.0%\n"; first != want {
		t.Errorf("first = %q, want %q", first, want)
	}
	remark := doer.templateBodies[0]["data"].(map[string]interface{})["remark"].(map[string]interface{})["value"].(string)
	if !strings.HasPrefix(remark, "当前波动：20.00%") {
		t.Errorf("remark = %q", remark)
	}

	// 回落 105 → 波动 5% ≤ 10% → 解除（不再发）。
	ch.togglePricePercentChange(context.Background(), 105)
	p2, _ := st.GetEosPercent(pid, "user-1")
	if p2.Done {
		t.Errorf("percent still done after rearm")
	}
	if len(doer.templateBodies) != 1 {
		t.Errorf("rearm must not send; sends = %d", len(doer.templateBodies))
	}
}

// TestRunOnce：price 拉取 + 绝对阈值触发 + 充值记录走完一轮，且告警后
// User 侧 profile used 递增。
func TestRunOnce(t *testing.T) {
	st := store.NewMemoryStore()
	doer := &fakeDoer{}
	ch := testChecker(t, doer, st, "https://wecron.betacat.io")
	ch.Now = func() time.Time { return fixedT }
	seedCheckUser(t, st, "user-1")
	seedQuotaProfile(t, st, "user-1")
	thr := 40.0
	x := &model.PriceThresholdChange{Threshold: &thr, Increase: false, Owner: "user-1"}
	if err := st.SaveEosThreshold(x); err != nil {
		t.Fatal(err)
	}
	tid := x.ID
	block := fixedT.Format("2006-01-02T15:04:05")
	ch.Fetch = func(ctx context.Context, url string, body []byte) ([]byte, error) {
		switch {
		case strings.Contains(url, "get_table_rows"):
			return []byte(`{"rows":[{"base":{"balance":"2000000000 RAM"},"quote":{"balance":"80000.0000 EOS"}}]}`), nil
		default:
			return []byte(`{"actions":[{"block_time":"` + block + `","action_trace":{"act":{
				"account":"eosio.token","name":"transfer",
				"data":{"to":"bitcoinrocks","from":"funder9","memo":"` + "whatever" + `","quantity":"7.0000 EOS"}}}}]}`), nil
		}
	}
	if err := ch.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	// 当前价 = 80000/2000000000*1024 = 0.04096 < 40 → 下跌阈值 40 触发。
	t1, _ := st.GetEosThreshold(tid, "user-1")
	if !t1.Done {
		t.Errorf("down threshold not triggered")
	}
	if len(doer.templateBodies) != 1 {
		t.Errorf("template sends = %d, want 1", len(doer.templateBodies))
	}
	p, _ := st.GetEosProfileByOwner("user-1")
	if p.Used != 1 {
		t.Errorf("used = %d, want 1", p.Used)
	}
}
