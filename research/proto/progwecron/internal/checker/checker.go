// Package checker 复刻 eosram 的价格检查与管理命令
// WeCron/WeCron/eosram/management/commands/checkPrice.py，并承载
// eosram/models/profile.py 的 send_wechat_alert / add_reward 发送逻辑
// （API 侧 PATCH 创建 profile 的邀请奖励也调到这里，避免循环依赖）。
package checker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// checkPrice.py 常量。
const (
	// EOSAccount 收款 EOS 账户（update_recharge_history 的 to 过滤）。
	EOSAccount = "bitcoinrocks"
	// eosramTemplateID send_wechat_alert 用的模板消息 id。
	eosramTemplateID = "2piojX2y-fxOFiNeVaLahNItiKaeVaZENnRd1_cpwYQ"
	// checkInterval Command.handle 的轮询间隔（10 分钟）。
	checkInterval = 10 * time.Minute
	// fetchTimeout 复刻 requests.post(timeout=10)。
	fetchTimeout = 10 * time.Second
	// historyWindow 价格历史保留窗口（2 小时）。
	historyWindow = 2 * time.Hour
)

// UA 复刻 checkPrice.py 的浏览器 UA。
const UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_13_6) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/67.0.3396.99 Safari/537.36"

// bpAPI 复刻 BP_API_POOL（pool 现只留 eos.greymass.com）。
var bpAPI = "https://eos.greymass.com"

// Checker 复刻 checkPrice.py 的 Command。依赖注入风格与 api.Server 一致：
// Now / Logf / Fetch 均可由测试覆写。
type Checker struct {
	Store  store.Store
	Client *wechat.Client
	Host   string // HOST_NAME，用于发送提醒/邀请通知的落地链接

	// Now 提供“当前时刻”（UTC），默认 time.Now。
	Now func() time.Time
	// Logf 记录日志，默认丢弃。
	Logf func(format string, args ...interface{})
	// Fetch 复刻 requests.post：POST JSON，返回响应体。
	// 未注入时用带超时、UA 的默认客户端（见 httpFetch）。
	Fetch func(ctx context.Context, url string, body []byte) ([]byte, error)
}

// New 便捷构造。
func New(s store.Store, c *wechat.Client, host string) *Checker {
	return &Checker{Store: s, Client: c, Host: host}
}

func (ch *Checker) now() time.Time {
	if ch.Now != nil {
		return ch.Now().UTC()
	}
	return time.Now().UTC()
}

func (ch *Checker) logf(format string, args ...interface{}) {
	if ch.Logf != nil {
		ch.Logf(format, args...)
	}
}

// httpFetch 默认 Fetch：POST JSON（带 UA），10 秒超时，非 2xx 报错
// （复刻 requests.post + raise_for_status）。
func httpFetch(ctx context.Context, url string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("POST %s: %s", url, resp.Status)
	}
	return data, nil
}

// fetch 返回可用的 Fetch。
func (ch *Checker) fetch(ctx context.Context, url string, body []byte) ([]byte, error) {
	if ch.Fetch != nil {
		return ch.Fetch(ctx, url, body)
	}
	return httpFetch(ctx, url, body)
}

// RunOnce 复刻 Command.handle 的一次迭代：check_ram_price() 后
// update_recharge_history()。任一网络失败返回 error（Loop 记录后继续）。
func (ch *Checker) RunOnce(ctx context.Context) error {
	price, err := ch.checkRamPrice(ctx)
	if err != nil {
		return err
	}
	ch.toggleAbsPriceAlert(ctx, price)
	ch.togglePricePercentChange(ctx, price)
	return ch.updateRechargeHistory(ctx)
}

// getRAMPrice 复刻 get_ram_price()：查 rammarket 表，返回 quote/base*1024。
func (ch *Checker) getRAMPrice(ctx context.Context) (float64, error) {
	payload := []byte(`{"json":"true","code":"eosio","scope":"eosio","table":"rammarket","limit":"10"}`)
	data, err := ch.fetch(ctx, bpAPI+"/v1/chain/get_table_rows", payload)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Rows []struct {
			Base  struct{ Balance string } `json:"base"`
			Quote struct{ Balance string } `json:"quote"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, err
	}
	if len(resp.Rows) == 0 {
		return 0, fmt.Errorf("get_table_rows: empty rows")
	}
	base, err1 := balanceFloat(resp.Rows[0].Base.Balance)
	quote, err2 := balanceFloat(resp.Rows[0].Quote.Balance)
	if err1 != nil || err2 != nil {
		return 0, fmt.Errorf("bad balance: %v %v", resp.Rows[0].Base.Balance, resp.Rows[0].Quote.Balance)
	}
	return quote / base * 1024, nil
}

// balanceFloat 复刻 float(balance.split(' ')[0])。
func balanceFloat(balance string) (float64, error) {
	head := balance
	if i := strings.IndexByte(balance, ' '); i >= 0 {
		head = balance[:i]
	}
	return strconv.ParseFloat(head, 64)
}

// numberDigits 复刻 quantity.replace('.', '', 1).isdigit()：去掉第一个小数点后
// 其余必须全为数字。"" 返回 false（Python str.isdigit 对空串为 False）。
func numberDigits(s string) bool {
	if s == "" {
		return false
	}
	dot := 0
	for _, r := range s {
		if r == '.' {
			if dot++; dot > 1 {
				return false
			}
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// updateRechargeHistory 复刻 update_recharge_history()：拉最近转账，按 memo
// 匹配 profile 累加 recharge。
func (ch *Checker) updateRechargeHistory(ctx context.Context) error {
	payload, _ := json.Marshal(map[string]string{"account_name": EOSAccount})
	data, err := ch.fetch(ctx, bpAPI+"/v1/history/get_actions", payload)
	if err != nil {
		return err
	}
	var resp struct {
		Actions []struct {
			BlockTime  string `json:"block_time"`
			ActionTrace struct {
				Act struct {
					Account string `json:"account"`
					Name    string `json:"name"`
					Data    struct {
						To       string `json:"to"`
						From     string `json:"from"`
						Memo     string `json:"memo"`
						Quantity string `json:"quantity"`
					} `json:"data"`
				} `json:"act"`
			} `json:"action_trace"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return err
	}
	for _, action := range resp.Actions {
		act := action.ActionTrace.Act
		if !strings.EqualFold(act.Account, "eosio.token") || act.Name != "transfer" || act.Data.To != EOSAccount {
			continue
		}
		if act.Data.Memo == "" {
			continue
		}
		profile, err := ch.Store.GetEosProfileByMemo(act.Data.Memo)
		if err != nil {
			continue
		}
		blockTime, err := time.Parse(time.RFC3339Nano, action.BlockTime+"Z")
		if err != nil {
			continue
		}
		if !profile.LastUpdate.Before(blockTime) {
			continue // last_update >= block_time
		}
		quantity := strings.Replace(act.Data.Quantity, " EOS", "", 1)
		if !numberDigits(quantity) {
			continue
		}
		profile.LastUpdate = blockTime
		eosAccount := act.Data.From
		profile.EosAccount = &eosAccount
		q, _ := strconv.ParseFloat(quantity, 64)
		profile.Recharge += q
		if err := ch.Store.SaveEosProfile(profile); err != nil {
			return err
		}
		ch.logf("User(%s) recharges %s EOS", profileName(ch.Store, profile.OwnerID), quantity)
	}
	return nil
}

// toggleAbsPriceAlert 复刻 toggle_abs_price_alert(price)：触发/解除绝对阈值提醒。
func (ch *Checker) toggleAbsPriceAlert(ctx context.Context, price float64) {
	alerts, err := ch.Store.EosThresholdsForAlert(price)
	if err != nil {
		ch.logf("EosThresholdsForAlert: %v", err)
		return
	}
	for _, t := range alerts {
		title := "EOS Ram价格" + incEmpty(t.Increase) + "超过" + model.PyFloat(*t.Threshold)
		ch.SendRamAlert(ctx, t.Owner, title, "当前价格 "+model.PyFloat(price), "提醒价格："+model.PyFloat(*t.Threshold))
		t.Done = true
		if err := ch.Store.SaveEosThreshold(t); err != nil {
			ch.logf("SaveEosThreshold: %v", err)
		}
	}
	rearms, err := ch.Store.EosThresholdsForRearm(price)
	if err != nil {
		ch.logf("EosThresholdsForRearm: %v", err)
		return
	}
	for _, t := range rearms {
		t.Done = false
		if err := ch.Store.SaveEosThreshold(t); err != nil {
			ch.logf("SaveEosThreshold: %v", err)
		}
	}
}

// incEmpty 复刻 '上涨' if change.increase else '下跌'。
func incEmpty(increase bool) string {
	if increase {
		return "上涨"
	}
	return "下跌"
}

// togglePricePercentChange 复刻 toggle_price_percent_change(price)：记录价格历史、
// 清理 2 小时前记录、按百分比波动触发/解除提醒。
func (ch *Checker) togglePricePercentChange(ctx context.Context, price float64) {
	now := ch.now()
	if err := ch.Store.SaveEosHistory(&model.PriceHistory{Time: now, Price: price}); err != nil {
		ch.logf("SaveEosHistory: %v", err)
	}
	if err := ch.Store.EosHistoryDeleteBefore(now.Add(-historyWindow)); err != nil {
		ch.logf("EosHistoryDeleteBefore: %v", err)
	}
	changes, err := ch.Store.EosPercentsActive()
	if err != nil {
		ch.logf("EosPercentsActive: %v", err)
		return
	}
	for _, c := range changes {
		minutesAgo := now.Add(-time.Duration(c.Period) * time.Minute)
		pivot, err := ch.Store.EosHistoryBetween(minutesAgo.Add(-time.Minute), minutesAgo)
		if err != nil || len(pivot) == 0 {
			continue
		}
		base := pivot[0].Price
		if base == 0 {
			continue
		}
		changePct := 100.0 * (price - base) / base
		if (c.Increase && changePct >= *c.Threshold) || (!c.Increase && changePct*-1 > *c.Threshold) {
			if !c.Done {
				periodHuman := fmt.Sprintf("%d分钟", c.Period)
				if c.Period%60 == 0 {
					// Python3 真除法：60/60 == 1.0 → "1.0小时"。
					periodHuman = model.PyFloat(float64(c.Period)/60) + "小时"
				}
				title := fmt.Sprintf("EOS Ram价格%s内%s超过%s%%", periodHuman, incEmpty(c.Increase), model.PyFloat(*c.Threshold))
				ch.SendRamAlert(ctx, c.Owner, title, "当前价格 "+model.PyFloat(price),
					fmt.Sprintf("当前波动：%.2f%%", changePct))
				c.Done = true
				if err := ch.Store.SaveEosPercent(c); err != nil {
					ch.logf("SaveEosPercent: %v", err)
				}
			}
		} else if c.Done {
			c.Done = false
			if err := ch.Store.SaveEosPercent(c); err != nil {
				ch.logf("SaveEosPercent: %v", err)
			}
		}
	}
}

// checkRamPrice 复刻 check_ram_price()。
func (ch *Checker) checkRamPrice(ctx context.Context) (float64, error) {
	price, err := ch.getRAMPrice(ctx)
	if err != nil {
		return 0, err
	}
	ch.logf("Current price is %f", price)
	return price, nil
}

// SendRamAlert 复刻 alert_user + Profile.send_wechat_alert：按 openid 找（或建）
// profile，额度够且已订阅则发送模板消息，成功后 used+=1。
func (ch *Checker) SendRamAlert(ctx context.Context, owner, title, content, additional string) {
	profile, err := ch.Store.GetEosProfileByOwner(owner)
	if err != nil {
		profile = &model.EosramProfile{OwnerID: owner}
		if err := ch.Store.SaveEosProfile(profile); err != nil {
			ch.logf("SaveEosProfile: %v", err)
			return
		}
	}
	user, err := ch.Store.GetUser(owner)
	if err != nil {
		ch.logf("User id %s not found, skip sending ram price alert", owner)
		return
	}
	uname := user.FullName()
	if !user.Subscribe {
		ch.logf("User %s has unsubscribed, skip sending ram price alert", uname)
		return
	}
	if !profile.HasQuota() {
		ch.logf("User(%s) has no sufficient quota for this notification, charged %f EOS", uname, profile.Recharge)
		return
	}
	avail := profile.AvailableQuota()
	if avail < 10 {
		additional += fmt.Sprintf("\n剩余提醒：%d次\n\n为避免接受不到提醒，请点击详情尽快充值EOS", int(avail))
	} else {
		additional += "\n\n点击详情更改提醒价格"
	}
	url := hostJoin(ch.Host, "/eosram/?from=notification")
	param := wechat.TemplateMessageParams{
		ToUser:     owner,
		TemplateID: eosramTemplateID,
		URL:        url,
		TopColor:   "#459ae9",
		Data: map[string]map[string]string{
			"first": {"value": "⚠ " + title + "\n", "color": "#459ae9"},
			"keyword1": {"value": model.FormatDjango(ch.now().In(timezoneShanghai()), "n月j日 G:i")},
			"keyword2": {"value": content},
			"remark":   {"value": additional},
		},
	}
	if err := ch.Client.SendTemplate(ctx, param); err != nil {
		ch.logf("Failed to send ram price alert(%s) to user %s: %v", title, uname, err)
		return
	}
	profile.Used++
	if err := ch.Store.SaveEosProfile(profile); err != nil {
		ch.logf("SaveEosProfile: %v", err)
	}
	ch.logf("Successfully send ram price alert(%s) to user %s", title, uname)
}

// AddReward 复刻 Profile.add_reward(invitee)：给邀请者加奖励次数并通过消息发送通知。
func (ch *Checker) AddReward(ctx context.Context, invitor, invitee *model.EosramProfile) {
	quant := model.EosInviteReward
	invitor.Reward += quant
	if err := ch.Store.SaveEosProfile(invitor); err != nil {
		ch.logf("SaveEosProfile: %v", err)
		return
	}
	owner, err := ch.Store.GetUser(invitor.OwnerID)
	if err != nil {
		ch.logf("User id %s not found, skip sending invite award", invitor.OwnerID)
		return
	}
	ch.logf("%s invites %s", profileName(ch.Store, invitor.OwnerID), profileName(ch.Store, invitee.OwnerID))
	uname := owner.FullName()
	if !owner.Subscribe {
		ch.logf("User %s has unsubscribed, skip sending invite award", uname)
		return
	}
	rawText := fmt.Sprintf("❤ 新的提醒奖励\n\n奖励次数：%d次\n邀请朋友：%s\n\n<a href=\"%s\">详情</a>",
		quant, profileName(ch.Store, invitee.OwnerID), hostJoin(ch.Host, "/eosram/?from=invite"))
	if err := ch.Client.SendText(ctx, wechat.TextMessageParams{ToUser: owner.OpenID, Content: rawText}); err != nil {
		ch.logf("Failed to send invite award notification to user %s: %v", uname, err)
		return
	}
	ch.logf("Successfully send ram price invite award notification to user %s in text mode", uname)
}

// profileName 复刻 Profile.get_name()：owner_id 对应用户的 get_full_name()，
// 用户不存在返回 '未知'（get_full_name 本身可为空串）。
func profileName(s store.Store, openid string) string {
	u, err := s.GetUser(openid)
	if err != nil {
		return "未知"
	}
	return u.FullName()
}

// hostJoin 复刻 urljoin(host, path)：host 为空时直接用 path。
func hostJoin(host, path string) string {
	if host == "" {
		return path
	}
	return host + path
}

// timezoneShanghai 缓存 Asia/Shanghai 时区（send_wechat_alert 的 localtime）。
func timezoneShanghai() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.UTC
	}
	return loc
}

// Loop 复刻 Command.handle：RunOnce → 每 10 分钟重复，直到 ctx 取消。
// 单次失败记录日志并继续（不终止循环）。
func (ch *Checker) Loop(ctx context.Context) {
	if err := ch.RunOnce(ctx); err != nil {
		ch.logf("check ram price: %v", err)
	}
	t := time.NewTicker(checkInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := ch.RunOnce(ctx); err != nil {
				ch.logf("check ram price: %v", err)
			}
		}
	}
}
