package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// newProfileUser 造一个“新号”（source nil，昵称/资料齐全）或“老号”（source 非空）。
// watchTime 为 SubscribeTime（老号关注从微信带来的时间，新号 source 用户可能为 nil）。
func newProfileUser(openid, nickname, source, tz string, watchTime time.Time) *model.WechatUser {
	u := &model.WechatUser{
		OpenID:    openid,
		Subscribe: true,
		Nickname:  strPtrIfNotEmpty(nickname),
		Sex:       intPtr(1),
		City:      strPtrIfNotEmpty("北京"),
		Country:   strPtrIfNotEmpty("中国"),
		Province:  strPtrIfNotEmpty("北京"),
		Language:  strPtrIfNotEmpty("zh_CN"),
		Timezone:  tz,
	}
	if source != "" {
		u.Source = strPtrIfNotEmpty(source)
	}
	if !watchTime.IsZero() {
		u.SubscribeTime = &watchTime
	}
	return u
}

func seedRemind(ms *store.MemoryStore, id, owner string) {
	if err := ms.SaveRemind(&model.Remind{ID: id, Owner: owner, Time: time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)}); err != nil {
		panic(err)
	}
}

// 主流程：昵称命中唯一 twin → 迁移提醒到新号。
func TestSyncHistoryMigratesTwin(t *testing.T) {
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	ms.SaveUser(newProfileUser("new-1", "小明", "", "Asia/Shanghai", now))
	// 完全匹配的老号：old-1 持有提醒 → 唯一 twin
	ms.SaveUser(newProfileUser("old-1", "小明", "ottawa", "Asia/Shanghai", now))
	seedRemind(ms, "r1", "old-1")
	// 时区不同的老号 → 不匹配（即便有提醒）
	ms.SaveUser(newProfileUser("old-2", "小明", "ottawa", "UTC", now))
	seedRemind(ms, "r2", "old-2")
	// 资料全等但无提醒的老号 → 不匹配（exists 条件）
	ms.SaveUser(newProfileUser("old-3", "小明", "ottawa", "Asia/Shanghai", now))

	out := &bytes.Buffer{}
	c := &CLI{Store: ms, Stdout: out, Now: func() time.Time { return now }, DefaultTZ: "Asia/Shanghai"}

	if err := c.SyncHistory(context.Background(), []string{"小明"}); err != nil {
		t.Fatalf("SyncHistory: %v", err)
	}
	if !strings.Contains(out.String(), "migrate 小明(old-1 -> new-1), records 1") {
		t.Errorf("stdout = %q", out.String())
	}
	// r1 归属迁移：owner 变 new-1，仍存在；旧号名下为 0
	if n := mustCount(ms, "new-1"); n != 1 {
		t.Errorf("reminds owned by new-1 = %d, want 1", n)
	}
	if n := mustCount(ms, "old-1"); n != 0 {
		t.Errorf("reminds owned by old-1 = %d, want 0", n)
	}
	if _, err := ms.GetRemind("r1"); err != nil {
		t.Errorf("r1 should still exist: %v", err)
	}
	// r2（old-2）未被迁移
	if n := mustCount(ms, "old-2"); n != 1 {
		t.Errorf("reminds owned by old-2 = %d, want 1", n)
	}
}

// 无匹配：打印 no twins 提示，不报错。
func TestSyncHistoryNoTwins(t *testing.T) {
	ms := store.NewMemoryStore()
	ms.SaveUser(newProfileUser("new-1", "小明", "", "Asia/Shanghai", time.Time{}))
	out := &bytes.Buffer{}
	c := &CLI{Store: ms, Stdout: out}

	if err := c.SyncHistory(context.Background(), []string{"无人"}); err != nil {
		t.Fatalf("SyncHistory: %v", err)
	}
	if !strings.Contains(out.String(), "no twins found matching nickname=无人") {
		t.Errorf("stdout = %q", out.String())
	}
}

// 多个候选：报 ambiguous 且不迁移。
func TestSyncHistoryAmbiguous(t *testing.T) {
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	ms.SaveUser(newProfileUser("new-1", "小明", "", "Asia/Shanghai", now))
	ms.SaveUser(newProfileUser("old-1", "小明", "ottawa", "Asia/Shanghai", now))
	ms.SaveUser(newProfileUser("old-2", "小明", "weibo", "Asia/Shanghai", now))
	seedRemind(ms, "r1", "old-1")
	seedRemind(ms, "r2", "old-2")

	out := &bytes.Buffer{}
	c := &CLI{Store: ms, Stdout: out, Now: func() time.Time { return now }, DefaultTZ: "Asia/Shanghai"}
	err := c.SyncHistory(context.Background(), []string{"小明"})
	if err == nil || !strings.Contains(err.Error(), "found 2 twins for 小明") {
		t.Fatalf("err = %v, want ambiguous", err)
	}
}

// --since-yesterday：只处理近两日新关注（source nil），老用户跳过。
func TestSyncHistorySinceYesterday(t *testing.T) {
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	// 1 小时前关注 → 窗口内 → 应迁移
	ms.SaveUser(newProfileUser("new-2", "小红", "", "Asia/Shanghai", now.Add(-1*time.Hour)))
	ms.SaveUser(newProfileUser("old-4", "小红", "ottawa", "Asia/Shanghai", now))
	seedRemind(ms, "r4", "old-4")
	// 3 天前关注 → 窗口外 → 跳过
	ms.SaveUser(newProfileUser("new-3", "小蓝", "", "Asia/Shanghai", now.Add(-72*time.Hour)))
	ms.SaveUser(newProfileUser("old-5", "小蓝", "ottawa", "Asia/Shanghai", now))
	seedRemind(ms, "r5", "old-5")

	out := &bytes.Buffer{}
	c := &CLI{Store: ms, Stdout: out, Now: func() time.Time { return now }, DefaultTZ: "Asia/Shanghai"}
	if err := c.SyncHistory(context.Background(), []string{"--since-yesterday"}); err != nil {
		t.Fatalf("SyncHistory: %v", err)
	}
	if !strings.Contains(out.String(), "migrate 小红(old-4 -> new-2), records 1") {
		t.Errorf("stdout = %q, want 小红 migration", out.String())
	}
	if strings.Contains(out.String(), "小蓝") {
		t.Errorf("stdout should not migrate 小蓝 (out of window): %q", out.String())
	}
	if n := mustCount(ms, "old-4"); n != 0 {
		t.Errorf("old-4 reminds = %d, want 0 after migrate", n)
	}
	if n := mustCount(ms, "old-5"); n != 1 {
		t.Errorf("old-5 reminds = %d, want 1 (untouched)", n)
	}
}

// 参数错误：无参数 / 多个昵称 → invalid arguments。
func TestSyncHistoryInvalidArgs(t *testing.T) {
	ms := store.NewMemoryStore()
	c := &CLI{Store: ms}
	for _, args := range [][]string{nil, {"a", "b"}} {
		err := c.SyncHistory(context.Background(), args)
		if err == nil || err.Error() != "invalid arguments" {
			t.Errorf("args=%v err=%v, want invalid arguments", args, err)
		}
	}
}

func mustCount(ms *store.MemoryStore, openid string) int {
	reminds, err := ms.RemindsCreated(openid)
	if err != nil {
		panic(err)
	}
	return len(reminds)
}
