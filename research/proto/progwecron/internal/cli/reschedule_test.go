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

// newReschedFixture 造一个“补调度”场景：saveNow（store 时钟）让提醒在保存时
// 保持“未到期”，runNow（CLI 时钟）让重复提醒变成“过期待补”。
// r1：重复、runNow 当天 09:00 到期 → 应推进到次日；
// r2：一次性、runNow 当天 08:00 → Reschedule 返回 false 不打印；
// r3：重复、notify_time 在次日 → SameDay 过滤掉。
func newReschedFixture(t *testing.T, saveNow time.Time) (*store.MemoryStore, string) {
	t.Helper()
	ms := store.NewMemoryStore()
	ms.Now = func() time.Time { return saveNow }
	nick := "小测"
	if err := ms.SaveUser(&model.WechatUser{OpenID: "u1", Subscribe: true, Nickname: &nick}); err != nil {
		t.Fatal(err)
	}
	mustSaveRemind(t, ms, &model.Remind{ID: "r1", Owner: "u1", Desc: "晨会",
		Time: time.Date(2026, 8, 29, 9, 0, 0, 0, time.UTC), Repeat: map[string]int{"day": 1}})
	mustSaveRemind(t, ms, &model.Remind{ID: "r2", Owner: "u1", Desc: "一次",
		Time: time.Date(2026, 8, 29, 8, 0, 0, 0, time.UTC)})
	mustSaveRemind(t, ms, &model.Remind{ID: "r3", Owner: "u1", Desc: "未来",
		Time: time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC), Repeat: map[string]int{"day": 1}})
	return ms, "u1"
}

func mustSaveRemind(t *testing.T, ms *store.MemoryStore, r *model.Remind) {
	t.Helper()
	if err := ms.SaveRemind(r); err != nil {
		t.Fatal(err)
	}
}

// 默认“今天”：r1 被推进到次日 09:00，r2/r3 不动；只打印 r1 一行 + Reschedule done。
func TestRescheduleAdvancesDueRepeat(t *testing.T) {
	saveNow := time.Date(2026, 8, 29, 0, 0, 0, 0, time.UTC)
	runNow := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	ms, _ := newReschedFixture(t, saveNow)
	out := &bytes.Buffer{}
	c := &CLI{
		Store:     ms,
		Stdout:    out,
		Now:       func() time.Time { return runNow },
		DefaultTZ: "Asia/Shanghai",
	}
	if err := c.Reschedule(context.Background(), nil); err != nil {
		t.Fatalf("Reschedule: %v", err)
	}

	if got := strings.Count(out.String(), "小测: 晨会 (2026"); got != 1 {
		t.Errorf("describe lines for 晨会 = %d, want 1\nstdout=%q", got, out.String())
	}
	if !strings.HasSuffix(out.String(), "Reschedule done\n") {
		t.Errorf("stdout should end with Reschedule done: %q", out.String())
	}

	r1, err := ms.GetRemind("r1")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)
	if !r1.Time.Equal(want) {
		t.Errorf("r1.Time = %v, want %v", r1.Time, want)
	}
	if r1.Done {
		t.Errorf("r1.Done = true, want false (reschedule re-arms)")
	}

	r2, _ := ms.GetRemind("r2")
	if !r2.Time.Equal(time.Date(2026, 8, 29, 8, 0, 0, 0, time.UTC)) || r2.Done {
		t.Errorf("r2 不应被改动: %v done=%v", r2.Time, r2.Done)
	}
	r3, _ := ms.GetRemind("r3")
	if !r3.Time.Equal(time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("r3 不应被改动: %v", r3.Time)
	}
}

// 显式日期参数 + 非法日期参数。
func TestRescheduleExplicitAndInvalidDate(t *testing.T) {
	saveNow := time.Date(2026, 8, 29, 0, 0, 0, 0, time.UTC)
	runNow := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)

	// 显式日期 = 明天：r1（今天）落在窗口外 → 不推进。
	ms, _ := newReschedFixture(t, saveNow)
	out := &bytes.Buffer{}
	c := &CLI{Store: ms, Stdout: out, Now: func() time.Time { return runNow }, DefaultTZ: "Asia/Shanghai"}
	if err := c.Reschedule(context.Background(), []string{"2026-08-30"}); err != nil {
		t.Fatalf("Reschedule: %v", err)
	}
	if strings.Contains(out.String(), "小测: 晨会") {
		t.Errorf("r1 不应属于 08-30 窗口: %q", out.String())
	}
	if r1, _ := ms.GetRemind("r1"); !r1.Time.Equal(time.Date(2026, 8, 29, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("r1 不应被推进: %v", r1.Time)
	}

	// 非法日期 → 报错。
	err := c.Reschedule(context.Background(), []string{"2026-13-40"})
	if err == nil || !strings.Contains(err.Error(), "invalid date") {
		t.Errorf("err = %v, want invalid date", err)
	}
}
