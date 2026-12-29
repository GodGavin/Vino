// 共享的 Store 语义测试：MemoryStore 与 SQLiteStore 都通过 exerciseStore
// 跑同一套用例，确保两个实现对外行为一致（normalize / participants /
// 查询边界 / 排序确定性等）。newStore 负责构造被测 Store 并注入“当前时刻”。
package store

import (
	"reflect"
	"testing"
	"time"

	"myos/wecron/internal/model"
)

func exerciseStore(t *testing.T, newStore func(t *testing.T, now func() time.Time) Store) {
	t.Helper()
	now := func() time.Time {
		return time.Date(2026, 8, 29, 4, 0, 0, 0, time.UTC)
	}
	// 当日某个时刻（UTC），供提醒的 time 字段用。
	tAt := func(h, m int) time.Time {
		return time.Date(2026, 8, 29, h, m, 0, 0, time.UTC)
	}

	t.Run("users", func(t *testing.T) {
		s := newStore(t, now)
		nickA, nickB := "Alice", "Bob"
		// 故意乱序写入，验证 ListUsers 按 OpenID 升序。
		uB := &model.WechatUser{OpenID: "u-b", Subscribe: true, Nickname: &nickB}
		uA := &model.WechatUser{OpenID: "u-a", Subscribe: false, Nickname: &nickA}
		if err := s.SaveUser(uA); err != nil {
			t.Fatalf("SaveUser: %v", err)
		}
		if err := s.SaveUser(uB); err != nil {
			t.Fatalf("SaveUser: %v", err)
		}

		got, err := s.ListUsers()
		if err != nil {
			t.Fatalf("ListUsers: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("ListUsers len=%d want 2", len(got))
		}
		if got[0].OpenID != "u-a" || got[1].OpenID != "u-b" {
			t.Errorf("ListUsers 未按 openid 升序: %q", []string{got[0].OpenID, got[1].OpenID})
		}

		// GetUser 返回深拷贝：改返回值不应污染已存数据。
		u, err := s.GetUser("u-b")
		if err != nil {
			t.Fatalf("GetUser: %v", err)
		}
		u.Subscribe = !u.Subscribe
		u2, _ := s.GetUser("u-b")
		if u2.Subscribe != true {
			t.Errorf("GetUser 返回了共享引用，修改污染了原数据")
		}

		if err := s.DeleteUser("u-a"); err != nil {
			t.Fatalf("DeleteUser: %v", err)
		}
		if _, err := s.GetUser("u-a"); err != ErrNotFound {
			t.Errorf("删除后 GetUser 应返回 ErrNotFound, got %v", err)
		}
	})

	t.Run("remind-normalize", func(t *testing.T) {
		s := newStore(t, now)
		r := &model.Remind{
			Desc:   "meeting",
			Time:   tAt(6, 0),
			Defer:  -10, // 提前 10 分钟（正数延后、负数提前；notify_time = time + defer 分钟）
			Repeat: map[string]int{model.RepeatKeyDay: 1},
		}
		if err := s.SaveRemind(r); err != nil {
			t.Fatalf("SaveRemind: %v", err)
		}
		if r.ID == "" {
			t.Error("SaveRemind 未自动生成 ID")
		}
		// normalizeRemind 已写入：create_time=now、notify_time=time+defer。
		if !r.CreateTime.Equal(now()) {
			t.Errorf("create_time=%v want %v", r.CreateTime, now())
		}
		wantNT := tAt(5, 50)
		if r.NotifyTime == nil || !r.NotifyTime.Equal(wantNT) {
			t.Errorf("notify_time=%v want %v", r.NotifyTime, wantNT)
		}

		g, err := s.GetRemind(r.ID)
		if err != nil {
			t.Fatalf("GetRemind: %v", err)
		}
		if g.Desc != "meeting" {
			t.Errorf("GetRemind.Desc=%q want meeting", g.Desc)
		}
		// 深拷贝：修改返回值不影响原数据。
		oldRepeat := reflect.ValueOf(g.Repeat).Pointer()
		g.Repeat["day"] = 999
		g2, _ := s.GetRemind(r.ID)
		if g2.Repeat["day"] != 1 {
			t.Errorf("GetRemind 修改污染了原数据（Repeat 共享）")
		}
		if reflect.ValueOf(g2.Repeat).Pointer() == oldRepeat {
			t.Errorf("GetRemind 的 Repeat map 与存储共享")
		}
	})

	t.Run("list-reminds-sorted", func(t *testing.T) {
		s := newStore(t, now)
		for _, id := range []string{"id-c", "id-a", "id-b"} {
			if err := s.SaveRemind(&model.Remind{ID: id, Time: tAt(6, 0)}); err != nil {
				t.Fatalf("SaveRemind(%s): %v", id, err)
			}
		}
		l, err := s.ListReminds()
		if err != nil {
			t.Fatalf("ListReminds: %v", err)
		}
		if len(l) != 3 {
			t.Fatalf("ListReminds len=%d want 3", len(l))
		}
		want := []string{"id-a", "id-b", "id-c"}
		for i, w := range want {
			if l[i].ID != w {
				t.Errorf("ListReminds[%d].ID=%q want %q（升序）", i, l[i].ID, w)
			}
		}
	})

	t.Run("participants-and-owner-queries", func(t *testing.T) {
		s := newStore(t, now)
		for _, u := range []*model.WechatUser{
			{OpenID: "o1", Subscribe: true},
			{OpenID: "p1", Subscribe: true},
		} {
			if err := s.SaveUser(u); err != nil {
				t.Fatal(err)
			}
		}
		r1 := &model.Remind{ID: "r1", Owner: "o1", Participants: []string{"p1"}, Time: tAt(8, 0)}
		r2 := &model.Remind{ID: "r2", Owner: "p1", Participants: []string{"o1"}, Time: tAt(9, 0)}
		if err := s.SaveRemind(r1); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveRemind(r2); err != nil {
			t.Fatal(err)
		}

		// AddParticipant 三分支。
		if ok, err := s.AddParticipant("r1", "newbie"); !ok || err != nil {
			t.Errorf("AddParticipant 新参与者应 (true,nil), got (%v,%v)", ok, err)
		}
		if ok, err := s.AddParticipant("r1", "o1"); ok || err != nil {
			t.Errorf("创建者 AddParticipant 应 (false,nil), got (%v,%v)", ok, err)
		}
		if ok, err := s.AddParticipant("r1", "newbie"); ok || err != nil {
			t.Errorf("重复参与者 AddParticipant 应 (false,nil), got (%v,%v)", ok, err)
		}
		if _, err := s.AddParticipant("missing", "x"); err != ErrNotFound {
			t.Errorf("不存在的提醒 AddParticipant 应 ErrNotFound, got %v", err)
		}

		// TimeReminds = owner ∪ participants，按 time 升序。
		for uid, wantIDs := range map[string][]string{
			"o1": {"r1", "r2"},
			"p1": {"r1", "r2"},
		} {
			tr, err := s.TimeReminds(uid)
			if err != nil {
				t.Fatalf("TimeReminds(%s): %v", uid, err)
			}
			ids := make([]string, 0, len(tr))
			for _, r := range tr {
				ids = append(ids, r.ID)
			}
			if !reflect.DeepEqual(ids, wantIDs) {
				t.Errorf("TimeReminds(%s)=%v want %v", uid, ids, wantIDs)
			}
		}
		// 全量替换 participants（对齐 PATCH 语义）。
		r1.Participants = []string{"another"}
		if err := s.SaveRemind(r1); err != nil {
			t.Fatal(err)
		}
		g, _ := s.GetRemind("r1")
		if !reflect.DeepEqual(g.Participants, []string{"another"}) {
			t.Errorf("SaveRemind 未全量替换 participants: %v", g.Participants)
		}
		tr, _ := s.TimeReminds("p1")
		if len(tr) != 1 || tr[0].ID != "r2" {
			t.Errorf("替换后 p1 的提醒应为 [r2], got %v", remindIDs(tr))
		}

		// RemindsCreated / CountCreatedReminds / DeleteRemindsOfUser。
		rc, _ := s.RemindsCreated("o1")
		if !reflect.DeepEqual(remindIDs(rc), []string{"r1"}) {
			t.Errorf("RemindsCreated(o1)=%v want [r1]", remindIDs(rc))
		}
		if n, _ := s.CountCreatedReminds("o1"); n != 1 {
			t.Errorf("CountCreatedReminds(o1)=%d want 1", n)
		}
		if err := s.DeleteRemindsOfUser("o1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetRemind("r1"); err != ErrNotFound {
			t.Errorf("DeleteRemindsOfUser 后 r1 应不存在, got %v", err)
		}
		if _, err := s.GetRemind("r2"); err != nil {
			t.Errorf("DeleteRemindsOfUser 不该删别人的 r2: %v", err)
		}
	})

	t.Run("search-and-next", func(t *testing.T) {
		s := newStore(t, now)
		items := []*model.Remind{
			{ID: "id-a", Time: tAt(10, 0)},
			{ID: "id-b", Time: tAt(11, 0)},
			{ID: "id-c", Time: tAt(12, 0), Done: true}, // done 的被排除
			{ID: "id-d", Time: tAt(13, 0)},
		}
		for _, r := range items {
			if err := s.SaveRemind(r); err != nil {
				t.Fatal(err)
			}
		}

		// 闭区间 [10:30, 12:30]：只含 id-b（id-c done）。
		found, err := s.SearchReminds(tAt(10, 30), tAt(12, 30))
		if err != nil {
			t.Fatalf("SearchReminds: %v", err)
		}
		if !reflect.DeepEqual(remindIDs(found), []string{"id-b"}) {
			t.Errorf("SearchReminds=[%v] want [id-b]", remindIDs(found))
		}
		// 闭区间含端点。
		found, _ = s.SearchReminds(tAt(13, 0), tAt(13, 0))
		if !reflect.DeepEqual(remindIDs(found), []string{"id-d"}) {
			t.Errorf("SearchReminds 闭区间端点=[%v] want [id-d]", remindIDs(found))
		}

		// NextRemindAfter 严格大于。
		for _, c := range []struct {
			after time.Time
			want  string
			err   error
		}{
			{tAt(10, 0), "id-b", nil},
			{tAt(12, 59), "id-d", nil},
			{tAt(13, 0), "", ErrNotFound},
		} {
			got, err := s.NextRemindAfter(c.after)
			if err != c.err {
				t.Errorf("NextRemindAfter(%v) err=%v want %v", c.after, err, c.err)
				continue
			}
			if err == nil && got.ID != c.want {
				t.Errorf("NextRemindAfter(%v)=%s want %s", c.after, got.ID, c.want)
			}
		}
	})

	t.Run("first-id-greater", func(t *testing.T) {
		s := newStore(t, now)
		for _, id := range []string{"apple", "apply", "banana"} {
			if err := s.SaveRemind(&model.Remind{ID: id, Time: tAt(6, 0)}); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range []struct {
			prefix string
			want   string
			err    error
		}{
			{"appl", "apple", nil},
			{"apple", "apply", nil},
			{"banana", "", ErrNotFound},
		} {
			got, err := s.FirstRemindIDGreaterThan(c.prefix)
			if err != c.err {
				t.Errorf("FirstRemindIDGreaterThan(%s) err=%v want %v", c.prefix, err, c.err)
				continue
			}
			if err == nil && got.ID != c.want {
				t.Errorf("FirstRemindIDGreaterThan(%s)=%s want %s", c.prefix, got.ID, c.want)
			}
		}
	})

	t.Run("transfer-reminds", func(t *testing.T) {
		s := newStore(t, now)
		for _, r := range []*model.Remind{
			{ID: "r1", Owner: "old1", Time: tAt(8, 0)},
			{ID: "r2", Owner: "old1", Time: tAt(9, 0)},
			{ID: "r3", Owner: "old2", Time: tAt(10, 0)},
		} {
			if err := s.SaveRemind(r); err != nil {
				t.Fatal(err)
			}
		}
		// 迁移 old1 → new1：只迁 old1 的两条。
		n, err := s.TransferReminds("old1", "new1")
		if err != nil {
			t.Fatalf("TransferReminds: %v", err)
		}
		if n != 2 {
			t.Errorf("TransferReminds 迁移数=%d want 2", n)
		}
		// 迁移后观察：r1/r2 归属 new1，r3 仍是 old2。
		rc, _ := s.RemindsCreated("new1")
		if !reflect.DeepEqual(remindIDs(rc), []string{"r1", "r2"}) {
			t.Errorf("迁移后 new1 的提醒=%v want [r1 r2]", remindIDs(rc))
		}
		if n2, _ := s.CountCreatedReminds("old1"); n2 != 0 {
			t.Errorf("迁移后 old1 提醒数=%d want 0", n2)
		}
		if n3, _ := s.CountCreatedReminds("old2"); n3 != 1 {
			t.Errorf("old2 提醒数应不受影响=%d want 1", n3)
		}
		// 不存在的 from → 0，不报错。
		if n4, err := s.TransferReminds("nobody", "new1"); err != nil || n4 != 0 {
			t.Errorf("TransferReminds(nobody) = (%d,%v) want (0,nil)", n4, err)
		}
	})

	t.Run("tokens", func(t *testing.T) {
		s := newStore(t, now)
		if _, err := s.GetOpenIDByToken("missing"); err != ErrNotFound {
			t.Errorf("未设置 token 应 ErrNotFound, got %v", err)
		}
		if err := s.SetToken("tk1", "o1"); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetOpenIDByToken("tk1")
		if err != nil || got != "o1" {
			t.Errorf("GetOpenIDByToken(tk1)=(%q,%v) want (o1,nil)", got, err)
		}
		// 重复 token 覆盖。
		if err := s.SetToken("tk1", "o2"); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetOpenIDByToken("tk1"); got != "o2" {
			t.Errorf("覆盖后 GetOpenIDByToken(tk1)=%q want o2", got)
		}
	})
}

func remindIDs(rs []*model.Remind) []string {
	ids := make([]string, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}
