package cli

import (
	"context"
	"errors"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/wechat"
)

// batchSize 复刻 update_user.py 的 BATCH_SIZE=90（微信 batchget 上限 100，
// 90 留余量；随机抽样一窗条数）。
const batchSize = 90

// rounds 复刻 update_user.py 的 10 轮随机抽样。
const rounds = 10

// UpdateUser 复刻 update_user.py：三阶段——
//  1. check_subscribtion：随机抽样向微信核对订阅状态并合并更新资料；
//  2. clear_reminds：删除创建者不存在或未订阅的提醒；
//  3. clear_user：删除 subscribe=false 的用户。
func (c *CLI) UpdateUser(ctx context.Context) error {
	if c.Client == nil {
		return errors.New("update_user 需要配置微信 appid/secret 的 client")
	}
	if err := c.checkSubscription(ctx); err != nil {
		return err
	}
	c.clearReminds()
	c.clearUsers()
	return nil
}

// checkSubscription 复刻 update_user.check_subscribtion：original 对全量用户数
// 取随机 offset，在 subscribe=True && source 为空 的过滤列表上切 [offset:offset+90]，
// 调 batchget（≤100 直接透传），逐个 merge（对齐 amend_model_params）并统计。
func (c *CLI) checkSubscription(ctx context.Context) error {
	all, err := c.Store.ListUsers()
	if err != nil {
		return err
	}
	totalSize := len(all)
	// 过滤列表（subscribe=true && source is null），保持 ListUsers 的 openid 升序
	// 作为确定序（Django 默认按 -subscribe_time 排序，随机抽样下序无关紧要）。
	filtered := make([]string, 0, len(all))
	for _, u := range all {
		if u.Subscribe && u.Source == nil {
			filtered = append(filtered, u.OpenID)
		}
	}

	start := c.now()
	updated, unsubscribed := 0, 0
	for i := 0; i < rounds; i++ {
		// random.randint(0, total_size)，upper 含端点 → Intn(totalSize+1)
		offset := c.rng().Intn(totalSize + 1)
		end := offset + batchSize
		if end > len(filtered) {
			end = len(filtered)
		}
		var batch []string
		if offset <= len(filtered) {
			batch = filtered[offset:end]
		}

		// 调试行：原版 print user_id_list.query（Django SQL），这里打印等价的
		// SELECT 描述，便于人工核对抽样窗口。
		c.printfln(c.Stdout, "select openid from \"user\" where subscribe=true and source is null offset %d limit %d", offset, batchSize)
		if len(batch) == 0 {
			continue
		}
		infoList, err := c.Client.BatchGetUsers(ctx, batch)
		if err != nil {
			// 原版 except WeChatClientException: print e; continue
			c.printfln(c.Stdout, "%v", err)
			continue
		}
		for _, info := range infoList {
			if info.OpenID == "" {
				continue
			}
			local, err := c.Store.GetUser(info.OpenID)
			if err == nil {
				// .update(**amend_model_params(...))：openid 存在即 1 行受影响。
				mergeUserFromInfo(local, &info, c.now())
				if err := c.Store.SaveUser(local); err != nil {
					return err
				}
				updated++
			}
			// 不在本地（openid 未知）→ 0 行受影响 → 跳过；但取关计数照旧。
			if info.Subscribe == 0 {
				unsubscribed++
			}
		}
	}
	c.printfln(c.Stdout, "updated %d users, unsubscribed %d, cost(s): %f", updated, unsubscribed, c.now().Sub(start).Seconds())
	return nil
}

// mergeUserFromInfo 复刻 amend_model_params 合并到已有用户：
// 只覆盖微信返回并建模的字段，保留本地 morning_greeting/notify_subscription/timezone/source。
func mergeUserFromInfo(local *model.WechatUser, info *wechat.UserInfo, now time.Time) {
	local.Subscribe = info.Subscribe != 0
	nowUTC := now.UTC()
	local.LastLogin = &nowUTC
	if info.SubscribeTime != 0 {
		t := time.Unix(info.SubscribeTime, 0).UTC()
		local.SubscribeTime = &t
	}
	local.Sex = intPtr(info.Sex)
	local.GroupID = intPtr(info.GroupID)
	local.Nickname = strPtrIfNotEmpty(info.Nickname)
	local.City = strPtrIfNotEmpty(info.City)
	local.Country = strPtrIfNotEmpty(info.Country)
	local.Province = strPtrIfNotEmpty(info.Province)
	local.Language = strPtrIfNotEmpty(info.Language)
	local.HeadImgURL = strPtrIfNotEmpty(info.HeadImgURL)
	local.Remark = strPtrIfNotEmpty(info.Remark)
}

// clearReminds 复刻 clear_reminds：删除创建者不存在于已订阅用户中的提醒。
// 与原版一致：单步错误打印后继续（except DatabaseError → print e）。
func (c *CLI) clearReminds() int {
	users, err := c.Store.ListUsers()
	if err != nil {
		c.printfln(c.Stdout, "%v", err)
		return 0
	}
	subscribed := map[string]bool{}
	for _, u := range users {
		if u.Subscribe {
			subscribed[u.OpenID] = true
		}
	}
	reminds, err := c.Store.ListReminds()
	if err != nil {
		c.printfln(c.Stdout, "%v", err)
		return 0
	}
	n := 0
	for _, r := range reminds {
		if !subscribed[r.Owner] {
			if err := c.Store.DeleteRemind(r.ID); err != nil {
				c.printfln(c.Stdout, "%v", err)
				return n
			}
			n++
		}
	}
	c.printfln(c.Stdout, "deleted %d reminds", n)
	return n
}

// clearUsers 复刻 clear_user：删除 subscribe=false 的用户。
func (c *CLI) clearUsers() int {
	users, err := c.Store.ListUsers()
	if err != nil {
		c.printfln(c.Stdout, "%v", err)
		return 0
	}
	n := 0
	for _, u := range users {
		if !u.Subscribe {
			if err := c.Store.DeleteUser(u.OpenID); err != nil {
				c.printfln(c.Stdout, "%v", err)
				return n
			}
			n++
		}
	}
	c.printfln(c.Stdout, "deleted %d users", n)
	return n
}

func intPtr(v int) *int { return &v }

func strPtrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
