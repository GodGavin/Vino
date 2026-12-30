package model

import (
	"testing"
	"time"
)

func TestNotifyTimeUpdate(t *testing.T) {
	// 移植 test_test_notify_time_update：
	// 保存后 notify_time == time；改 defer 后再存，notify_time 重算为 time+defer。
	n := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	r := &Remind{Time: n, Owner: "miao", Event: "吃饭", Desc: "吃饭饭"}
	r.UpdateNotifyTime()
	if r.NotifyTime == nil || !r.NotifyTime.Equal(n) {
		t.Fatalf("notify_time=%v 期望 %v", r.NotifyTime, n)
	}
	r.Defer = -10
	r.Reschedule(n.Add(time.Hour)) // 未到期场景，不影响
	r.UpdateNotifyTime()           // pre_save 结尾总会重算一次
	want := n.Add(-10 * time.Minute)
	if !r.NotifyTime.Equal(want) {
		t.Fatalf("notify_time=%v 期望 %v", r.NotifyTime, want)
	}
	if got := r.NatureTimeDefer(); got != "提前 10 分钟" {
		t.Fatalf("nature_time_defer=%q 期望 提前 10 分钟", got)
	}
}

func TestReschedule(t *testing.T) {
	// 移植 test_reschedule：n=now-10min，repeat={day:1}, defer=-60。
	// 保存（pre_save）后 notify_time 应推进一整天再提前 60 分钟。
	n := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	now := n.Add(10 * time.Minute) // “当前时刻”比提醒晚 10 分钟
	r := &Remind{
		Time:   n,
		Defer:  -60,
		Repeat: map[string]int{RepeatKeyDay: 1},
	}
	normalizeR := func() {
		if r.Reschedule(now) {
			r.Done = false
		}
		r.UpdateNotifyTime()
	}
	normalizeR()
	want := n.Add(-60*time.Minute + 24*time.Hour)
	if !r.NotifyTime.Equal(want) {
		t.Fatalf("notify_time=%v 期望 %v", r.NotifyTime, want)
	}
	if r.Time.Day() != n.Add(24*time.Hour).Day() {
		t.Fatalf("time 未按天推进: %v", r.Time)
	}
}

func TestRescheduleMonthlyEdgeCase(t *testing.T) {
	// 移植 test_reschedule_monthly_edge_case：1 月 30 日 + 1 个月应聚拢到
	// 2 月 29 日（2024 闰年），而不是归一化到 3 月 1 日；下一次纠正回 3 月 30 日。
	initial := time.Date(2024, 1, 30, 10, 0, 0, 0, time.UTC)
	r := &Remind{
		Time:   initial,
		Event:  "月底提醒",
		Repeat: map[string]int{RepeatKeyMonth: 1},
	}

	if !r.Reschedule(initial) {
		t.Fatal("第一次 reschedule 应返回 true")
	}
	want1 := time.Date(2024, 2, 29, 10, 0, 0, 0, time.UTC)
	if !r.NotifyTime.Equal(want1) {
		t.Fatalf("notify_time=%v 期望 %v", r.NotifyTime, want1)
	}

	if !r.Reschedule(*r.NotifyTime) {
		t.Fatal("第二次 reschedule 应返回 true")
	}
	want2 := time.Date(2024, 3, 30, 10, 0, 0, 0, time.UTC)
	if !r.NotifyTime.Equal(want2) {
		t.Fatalf("notify_time=%v 期望 %v", r.NotifyTime, want2)
	}
}

func TestRescheduleNoRepeat(t *testing.T) {
	r := &Remind{Time: time.Now()}
	if r.Reschedule(time.Now()) {
		t.Error("无重复项应返回 false")
	}
	// 无重复项调用不得修改 NotifyTime
	if r.NotifyTime != nil {
		t.Errorf("NotifyTime 不应被设置: %v", r.NotifyTime)
	}
}

func TestRescheduleNotDue(t *testing.T) {
	n := time.Now().Add(3 * 24 * time.Hour)
	r := &Remind{Time: n, Repeat: map[string]int{RepeatKeyDay: 1}}
	if r.Reschedule(time.Now()) {
		t.Error("未到期不应重排（返回 false）")
	}
}

func TestRescheduleMinuteDeadLoop(t *testing.T) {
	// 只重复“分钟”会被 delete 掉，delta 为空，notify_time 推不动 → 死循环保护。
	n := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	r := &Remind{Time: n, Repeat: map[string]int{RepeatKeyMinute: 5}}
	if r.Reschedule(n.Add(time.Minute)) {
		t.Error("纯分钟重复应触发死循环保护（返回 false）")
	}
}

func TestAddRelativedeltaClamps(t *testing.T) {
	// 天数/周/时：Jan 15 + 1 天 + 2 周 + 6 小时 = Jan 30 06:00
	got := addRelativedelta(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		map[string]int{"days": 1, "weeks": 2, "hours": 6})
	want := time.Date(2026, 1, 30, 6, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("addRelativedelta=%v 期望 %v", got, want)
	}

	// 月末聚拢：2024-01-31 + 1 个月 = 2024-02-29（闰年钳到月末，而非 3 月 2 日）
	got = addRelativedelta(time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC), map[string]int{"months": 1})
	want = time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("month clamp=%v 期望 %v", got, want)
	}
}
