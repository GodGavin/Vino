package cli

import (
	"context"
	"fmt"
	"time"
)

// twins 一对“新旧账号”：新号（source 为空、昵称匹配）与持有提醒的老号。
type twins struct {
	newID, oldID string
}

// SyncHistory 复刻 sync_history.py 的参数解析：
//   - 给出昵称 → 按昵称迁移；
//   - 仅 --since-yesterday → 遍历近两日新关注的 source 为空用户逐个迁移；
//   - 否则报 invalid arguments。
func (c *CLI) SyncHistory(ctx context.Context, args []string) error {
	var nickname string
	sinceYesterday := false
	for _, a := range args {
		if a == "--since-yesterday" {
			sinceYesterday = true
		} else if nickname == "" {
			nickname = a
		} else {
			return fmt.Errorf("invalid arguments")
		}
	}
	switch {
	case nickname != "":
		return c.syncUserHistory(ctx, nickname, "")
	case sinceYesterday:
		yesterday := c.now().Add(-48 * time.Hour) // 原版 timezone.now() - timedelta(days=2)
		users, err := c.Store.ListUsers()
		if err != nil {
			return err
		}
		for _, u := range users {
			// filter(subscribe_time__gte=yesterday, source__isnull=True)
			if u.Source != nil {
				continue
			}
			if u.SubscribeTime == nil || u.SubscribeTime.Before(yesterday) {
				continue
			}
			if err := c.syncUserHistory(ctx, u.FullName(), u.OpenID); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("invalid arguments")
	}
}

// syncUserHistory 复刻 sync_history.sync_user_history：在全部用户里按 twin 条件
// 找“新号 ↔ 老号”配对；0 对打印提示，>1 对报 ambiguous，恰 1 对迁移提醒。
//
// twin 条件（对应 twin_query 的 join 谓词）：
//   new.source 为空、old.source 非空、new.openid!=old.openid、
//   nickname/sex/city/country/province/language/timezone 五全等，
//   且 old 名下存在提醒（exists）。openid 非空时额外限定 new.openid=openid。
func (c *CLI) syncUserHistory(ctx context.Context, nickname, openid string) error {
	users, err := c.Store.ListUsers()
	if err != nil {
		return err
	}
	reminds, err := c.Store.ListReminds()
	if err != nil {
		return err
	}
	// 老号必须有提醒：exists(select * from time_remind where owner_id=old.openid)
	oldOwnsRemind := map[string]bool{}
	for _, r := range reminds {
		oldOwnsRemind[r.Owner] = true
	}

	var found []twins
	for _, nu := range users {
		if nu.Source != nil {
			continue
		}
		if nu.Nickname == nil || *nu.Nickname != nickname {
			continue
		}
		if openid != "" && nu.OpenID != openid {
			continue
		}
		for _, ou := range users {
			if ou.OpenID == nu.OpenID {
				continue
			}
			if ou.Source == nil || !oldOwnsRemind[ou.OpenID] {
				continue
			}
			if !eqStrPtr(nu.Nickname, ou.Nickname) || !eqIntPtr(nu.Sex, ou.Sex) ||
				!eqStrPtr(nu.City, ou.City) || !eqStrPtr(nu.Country, ou.Country) ||
				!eqStrPtr(nu.Province, ou.Province) || !eqStrPtr(nu.Language, ou.Language) ||
				nu.Timezone != ou.Timezone {
				continue
			}
			found = append(found, twins{newID: nu.OpenID, oldID: ou.OpenID})
		}
	}

	switch {
	case len(found) == 0:
		c.printfln(c.Stdout, "no twins found matching nickname=%s", nickname)
		return nil
	case len(found) != 1:
		// 原版 RuntimeError('found %d twins for %s, ambiguous!\nsql: \n%s')；
		// 这里省略尾部 Django SQL 转储，保留核心错误信息。
		return fmt.Errorf("found %d twins for %s, ambiguous!", len(found), nickname)
	default:
		pair := found[0]
		n, err := c.Store.TransferReminds(pair.oldID, pair.newID)
		if err != nil {
			return err
		}
		c.printfln(c.Stdout, "migrate %s(%s -> %s), records %d", nickname, pair.oldID, pair.newID, n)
		return nil
	}
}

func eqStrPtr(a, b *string) bool { return a != nil && b != nil && *a == *b }
func eqIntPtr(a, b *int) bool    { return a != nil && b != nil && *a == *b }
