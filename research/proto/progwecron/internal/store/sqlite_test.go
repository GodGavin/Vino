package store

import (
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"myos/wecron/internal/model"
)

// newSQLiteTest 构造 :memory: 的 SQLiteStore 并注入固定“当前时刻”。
func newSQLiteTest(t *testing.T, now func() time.Time) Store {
	t.Helper()
	s, err := NewSQLiteStore(":memory:")
	if err != nil {
		t.Fatalf("NewSQLiteStore(:memory:): %v", err)
	}
	s.Now = now
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestSQLiteStoreExercise 与 MemoryStore 跑同一套共享语义套件。
func TestSQLiteStoreExercise(t *testing.T) {
	exerciseStore(t, newSQLiteTest)
}

// TestSQLiteEosram 覆盖 EosramStore 的 NULL 往返、排序与触发/解除条件语义。
func TestSQLiteEosram(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 8, 29, 4, 0, 0, 0, time.UTC) }
	s := newSQLiteTest(t, now)

	thr := func(id string, done, increase bool, thr *float64) {
		t.Helper()
		if err := s.SaveEosThreshold(&model.PriceThresholdChange{
			ID: id, Done: done, Increase: increase, Threshold: thr, Owner: "o1",
		}); err != nil {
			t.Fatalf("SaveEosThreshold(%s): %v", id, err)
		}
	}
	lo, hi := 100.0, 200.0
	thr("t-nil", false, true, nil)      // nil threshold：触发/解除查询必须忽略
	thr("t-up", false, true, &lo)       // 上穿：threshold<=price 触发
	thr("t-down", false, false, &hi)    // 下穿：threshold>=price 触发
	thr("t-done", true, true, &lo)      // done=true 不参与触发
	thr("t-nildone", true, false, nil)  // done=true 且 nil：不参与解除

	// 触发条件：increase=true → threshold<=price（上穿）；increase=false → threshold>=price（下穿）。
	// price=150 → t-up(100<=150) 与 t-down(200>=150) 都触发（done、nil 被排除），
	// 结果按 threshold 降序 → [t-down(200), t-up(100)]。
	alerts, err := s.EosThresholdsForAlert(150)
	if err != nil {
		t.Fatalf("EosThresholdsForAlert: %v", err)
	}
	if got := eosThresholdIDs(alerts); reflect.DeepEqual(got, []string{"t-nil"}) || reflect.DeepEqual(got, []string{}) {
		t.Errorf("ForAlert(150)=%v want [t-down t-up]", got)
	} else if len(got) != 2 || contains(got, "t-nil") || contains(got, "t-done") {
		t.Errorf("ForAlert(150)=%v 应含 t-down/t-up，排除 nil 与 done", got)
	}

	// price=250 → t-up(100<=250) 触发、t-down(200>=250 不触发) → 只 t-up。
	alerts, _ = s.EosThresholdsForAlert(250)
	if !reflect.DeepEqual(eosThresholdIDs(alerts), []string{"t-up"}) {
		t.Errorf("ForAlert(250)=%v want [t-up]", eosThresholdIDs(alerts))
	}

	// price=50 → t-up(100<=50 否)、t-down(200>=50 触发) → 只 t-down。
	alerts, _ = s.EosThresholdsForAlert(50)
	if !reflect.DeepEqual(eosThresholdIDs(alerts), []string{"t-down"}) {
		t.Errorf("ForAlert(50)=%v want [t-down]", eosThresholdIDs(alerts))
	}

	// 解除：done=true 且条件已不满足。t-nildone(Incr=false, thr=nil) 被忽略；
	// t-done(up,100)：price=50 时 100>=50 → 解除。
	rearms, err := s.EosThresholdsForRearm(50)
	if err != nil {
		t.Fatalf("EosThresholdsForRearm: %v", err)
	}
	if !reflect.DeepEqual(eosThresholdIDs(rearms), []string{"t-done"}) {
		t.Errorf("ForRearm(50)=%v want [t-done]", eosThresholdIDs(rearms))
	}

	// NULLS-FIRST 排序：-threshold 序 = [nil×2, 200, 100, 100]（nil 视为 +∞ 排最前）。
	// 注：并列/同为 nil 之间次序不定，只校验“nil 全在数值前 + 数值降序”两条性质。
	others, err := s.ListEosThresholdsByOwner("o1")
	if err != nil {
		t.Fatalf("ListEosThresholdsByOwner: %v", err)
	}
	if len(others) != 5 {
		t.Fatalf("ListEosThresholdsByOwner len=%d want 5", len(others))
	}
	if others[0].Threshold != nil || others[1].Threshold != nil {
		t.Errorf("NULLS-FIRST：前两个应是 nil, got %v", eosThresholdIDs(others))
	}
	var last float64 = 1e18
	for i := 2; i < len(others); i++ {
		if others[i].Threshold == nil {
			t.Errorf("nil 应全部排在最前, got %v", eosThresholdIDs(others))
			break
		}
		if *others[i].Threshold > last {
			t.Errorf("非 nil 应按阈值降序, got %v", eosThresholdIDs(others))
			break
		}
		last = *others[i].Threshold
	}

	// GetEosThreshold：id+owner 匹配；owner 不符视为不存在。
	if g, err := s.GetEosThreshold("t-up", "o1"); err != nil || g == nil || *g.Threshold != 100 {
		t.Errorf("GetEosThreshold(t-up,o1)=(%v,%v)", g, err)
	}
	if _, err := s.GetEosThreshold("t-up", "o2"); err != ErrNotFound {
		t.Errorf("owner 不符应 ErrNotFound, got %v", err)
	}

	// Count / active。
	if n, _ := s.CountEosThresholdsByOwner("o1"); n != 5 {
		t.Errorf("CountEosThresholdsByOwner(o1)=%d want 5", n)
	}

	// percent：EosPercentsActive 只返回 threshold 非空。
	per := func(id string, thr *float64) {
		t.Helper()
		if err := s.SaveEosPercent(&model.PricePercentageChange{
			ID: id, Threshold: thr, Period: 60, Owner: "o1",
		}); err != nil {
			t.Fatalf("SaveEosPercent(%s): %v", id, err)
		}
	}
	p50 := 50.0
	per("p-nil", nil)
	per("p-set", &p50)
	act, err := s.EosPercentsActive()
	if err != nil {
		t.Fatalf("EosPercentsActive: %v", err)
	}
	if !reflect.DeepEqual(eosPercentIDs(act), []string{"p-set"}) {
		t.Errorf("EosPercentsActive=%v want [p-set]", eosPercentIDs(act))
	}

	// profile：新记录默认值 + memo 回写 + 重复保存不重设默认。
	p := &model.EosramProfile{OwnerID: "o1"}
	if err := s.SaveEosProfile(p); err != nil {
		t.Fatalf("SaveEosProfile: %v", err)
	}
	if p.Memo == "" {
		t.Fatal("SaveEosProfile 未回写 memo")
	}
	gp, err := s.GetEosProfileByOwner("o1")
	if err != nil {
		t.Fatalf("GetEosProfileByOwner: %v", err)
	}
	if gp.Memo != p.Memo || gp.Reward != model.EosProfileDefaultReward {
		t.Errorf("新 profile 应带默认 reward=%d, got %+v", model.EosProfileDefaultReward, gp)
	}
	if gp.EosAccount != nil {
		t.Errorf("未设置 eos_account 应返 nil, got %v", *gp.EosAccount)
	}
	// 更新已存在 profile：不重设 reward、不重设 last_update。
	gp.Reward = 99
	if err := s.SaveEosProfile(gp); err != nil {
		t.Fatalf("SaveEosProfile(update): %v", err)
	}
	gp2, _ := s.GetEosProfileByOwner("o1")
	if gp2.Reward != 99 {
		t.Errorf("更新保存后 reward 应保留 99, got %d", gp2.Reward)
	}
	if !gp2.LastUpdate.Equal(gp.LastUpdate) {
		t.Errorf("更新保存不应重设 last_update")
	}

	// history：Between 闭区间 + time 升序；DeleteBefore。
	t0 := time.Date(2026, 8, 29, 3, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 8, 29, 4, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 8, 29, 5, 0, 0, 0, time.UTC)
	for _, h := range []*model.PriceHistory{{Time: t2, Price: 3}, {Time: t0, Price: 1}, {Time: t1, Price: 2}} {
		if err := s.SaveEosHistory(h); err != nil {
			t.Fatalf("SaveEosHistory: %v", err)
		}
	}
	btw, err := s.EosHistoryBetween(t0, t1)
	if err != nil {
		t.Fatalf("EosHistoryBetween: %v", err)
	}
	if len(btw) != 2 || btw[0].Price != 1 || btw[1].Price != 2 {
		t.Errorf("EosHistoryBetween(t0,t1)=%+v want [1,2] 升序", historyPrices(btw))
	}
	if err := s.EosHistoryDeleteBefore(t1); err != nil {
		t.Fatalf("EosHistoryDeleteBefore: %v", err)
	}
	btw, _ = s.EosHistoryBetween(t0, t2)
	if !reflect.DeepEqual(historyPrices(btw), []float64{2, 3}) {
		t.Errorf("DeleteBefore 后应剩 [2,3], got %v", historyPrices(btw))
	}
}

func eosThresholdIDs(ts []*model.PriceThresholdChange) []string {
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	return ids
}
func eosPercentIDs(ps []*model.PricePercentageChange) []string {
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	return ids
}
func historyPrices(hs []*model.PriceHistory) []float64 {
	out := make([]float64, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.Price)
	}
	return out
}

// TestSQLiteParticipantOrder 参与者在同一提醒内保插入序（rowid 序）。exercise 套件
// 只验证全量替换，这里补多元素顺序。
func TestSQLiteParticipantOrder(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 8, 29, 4, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name  string
		parts []string
	}{
		{"abc", []string{"a1", "b2", "c3"}},
		{"single", []string{"only"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSQLiteTest(t, now)
			r := &model.Remind{ID: "r1", Participants: tc.parts, Time: now()}
			if err := s.SaveRemind(r); err != nil {
				t.Fatal(err)
			}
			g, err := s.GetRemind("r1")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g.Participants, tc.parts) {
				t.Errorf("GetRemind participants=%v want %v（保序）", g.Participants, tc.parts)
			}
		})
	}
}

// TestSQLiteConcurrentWrites 并发写不报 database is locked（busy_timeout+连接池）。
// 用文件库验证多连接下 WAL 的读写并行不会互相锁死。
func TestSQLiteConcurrentWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wecrongo_test.db")
	s, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("NewSQLiteStore(file): %v", err)
	}
	defer s.Close()

	var wg sync.WaitGroup
	const goroutines = 8
	const each = 50
	errs := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if err := s.SaveRemind(&model.Remind{
					ID:   "",
					Time: time.Now().UTC(),
					Desc: "conc",
				}); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发写失败: %v", err)
	}
	list, err := s.ListReminds()
	if err != nil {
		t.Fatalf("ListReminds: %v", err)
	}
	if len(list) != goroutines*each {
		t.Errorf("并发写入条数=%d want %d", len(list), goroutines*each)
	}
}
