package cli

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

func mustSaveUser(t *testing.T, ms *store.MemoryStore, openid string, subscribe bool) {
	t.Helper()
	if err := ms.SaveUser(&model.WechatUser{OpenID: openid, Subscribe: subscribe}); err != nil {
		t.Fatal(err)
	}
}

// 阶段一合并：单个订阅用户 + seed=1276（Intn(2) 前 10 次恒 0，totalSize=1 时
// 每轮窗口都覆盖到该用户）→ 资料合并入库、10 次 batchget、无清理。
func TestUpdateUserMergesSingleUser(t *testing.T) {
	now := time.Date(2026, 8, 29, 6, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	oldName := "老名字"
	if err := ms.SaveUser(&model.WechatUser{OpenID: "u-a", Subscribe: true, Nickname: &oldName}); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveRemind(&model.Remind{ID: "r1", Owner: "u-a", Time: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	d := &batchEchoDoer{} // decide nil → 全部 subscribe=1
	out := &bytes.Buffer{}
	c := &CLI{
		Store:     ms,
		Client:    newTestClient(d, now),
		Stdout:    out,
		Now:       func() time.Time { return now },
		Rand:      rand.New(rand.NewSource(1276)),
		DefaultTZ: "Asia/Shanghai",
	}
	if err := c.UpdateUser(context.Background()); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}

	if n := d.callCount(); n != rounds {
		t.Errorf("batchget calls = %d, want %d", n, rounds)
	}
	got, err := ms.GetUser("u-a")
	if err != nil {
		t.Fatalf("u-a should still exist: %v", err)
	}
	if !got.Subscribe || got.Nickname == nil || *got.Nickname != "新昵称-u-a" {
		t.Errorf("u-a nickname = %+v, want 新昵称-u-a", got.Nickname)
	}
	if got.Sex == nil || *got.Sex != 1 {
		t.Errorf("u-a sex = %+v, want 1", got.Sex)
	}
	if got.LastLogin == nil || !got.LastLogin.Equal(now) {
		t.Errorf("u-a last_login = %+v, want %v", got.LastLogin, now)
	}
	if _, err := ms.GetRemind("r1"); err != nil {
		t.Errorf("r1 should survive (owner subscribed): %v", err)
	}
	if !strings.Contains(out.String(), "updated 10 users, unsubscribed 0, cost(s): 0.000000") {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(out.String(), "deleted 0 reminds") || !strings.Contains(out.String(), "deleted 0 users") {
		t.Errorf("stdout = %q", out.String())
	}
}

// 完整流水：3 个用户（seed=743570，Intn(4) 前 10 次恒 0，窗口覆盖前 2 个订阅用户）。
// 微信回显 u-a 订阅、u-b 取关、外加本地不存在的 ghost（0 行影响→跳过但不省统计）。
// 阶段二/三：清理取关用户的提醒与用户。
func TestUpdateUserCleanup(t *testing.T) {
	now := time.Date(2026, 8, 29, 6, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	mustSaveUser(t, ms, "u-a", true)
	mustSaveUser(t, ms, "u-b", true)
	mustSaveUser(t, ms, "u-x", false) // 本就取关 → 直接清理
	if err := ms.SaveRemind(&model.Remind{ID: "r-a", Owner: "u-a", Time: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveRemind(&model.Remind{ID: "r-b", Owner: "u-b", Time: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	d := &batchEchoDoer{
		decide: func(openid string) int {
			if openid == "u-b" {
				return 0
			}
			return 1
		},
		extra: []wechat.UserInfo{{OpenID: "ghost", Subscribe: 0}},
	}
	out := &bytes.Buffer{}
	c := &CLI{
		Store:     ms,
		Client:    newTestClient(d, now),
		Stdout:    out,
		Now:       func() time.Time { return now },
		Rand:      rand.New(rand.NewSource(743570)),
		DefaultTZ: "Asia/Shanghai",
	}
	if err := c.UpdateUser(context.Background()); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}

	// 每轮：u-a(1)+u-b(1)=2 条合并且存在；unsubscribed = u-b + ghost = 2。
	if !strings.Contains(out.String(), "updated 20 users, unsubscribed 20, cost(s): 0.000000") {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(out.String(), "deleted 1 reminds") || !strings.Contains(out.String(), "deleted 2 users") {
		t.Errorf("stdout = %q", out.String())
	}

	// u-a 保留且资料合并；u-b（取关）、u-x（原取关）被清理；ghost 从不入库。
	ga, err := ms.GetUser("u-a")
	if err != nil {
		t.Fatalf("u-a should survive: %v", err)
	}
	if !ga.Subscribe || ga.Nickname == nil || *ga.Nickname != "新昵称-u-a" {
		t.Errorf("u-a = %s/%v", *ga.Nickname, ga.Subscribe)
	}
	for _, gone := range []string{"u-b", "u-x", "ghost"} {
		if _, err := ms.GetUser(gone); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("user %q should be gone, got err=%v", gone, err)
		}
	}
	// r-b（u-b 名下）删除、r-a 保留。
	if _, err := ms.GetRemind("r-b"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("r-b should be deleted, got err=%v", err)
	}
	if _, err := ms.GetRemind("r-a"); err != nil {
		t.Errorf("r-a should survive: %v", err)
	}
}

func TestUpdateUserNilClient(t *testing.T) {
	c := &CLI{Store: store.NewMemoryStore()}
	if err := c.UpdateUser(context.Background()); err == nil {
		t.Fatal("UpdateUser with nil Client should error")
	}
}

// 微信接口失败：单轮报错打印后继续，不中断后续轮次。
func TestUpdateUserAPIErrorContinues(t *testing.T) {
	now := time.Date(2026, 8, 29, 6, 0, 0, 0, time.UTC)
	ms := store.NewMemoryStore()
	mustSaveUser(t, ms, "u-a", true)
	boom := &alwaysErrDoer{msg: "network down"}
	out := &bytes.Buffer{}
	c := &CLI{
		Store:     ms,
		Client:    newTestClient(boom, now),
		Stdout:    out,
		Now:       func() time.Time { return now },
		Rand:      rand.New(rand.NewSource(1276)),
		DefaultTZ: "Asia/Shanghai",
	}
	if err := c.UpdateUser(context.Background()); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if !strings.Contains(out.String(), "network down") {
		t.Errorf("stdout should echo the batch error: %q", out.String())
	}
}
