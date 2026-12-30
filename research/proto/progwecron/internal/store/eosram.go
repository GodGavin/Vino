package store

import (
	"sort"
	"time"

	"myos/wecron/internal/model"
)

// EosramStore eosram 价格提醒的数据访问（对应 eosram/models 各 Manager）。
// GetXxx 语义与其余 Store 一致：不存在返回 ErrNotFound。
type EosramStore interface {
	// EosramProfile
	// GetEosProfileByOwner 按 owner_id 查询 profile（.filter(owner_id=..).first()）。
	GetEosProfileByOwner(owner string) (*model.EosramProfile, error)
	// GetEosProfileByMemo 按 memo 主键查询（充值对账用）。
	GetEosProfileByMemo(memo string) (*model.EosramProfile, error)
	// SaveEosProfile 保存（存在则更新、不存在则创建）。
	SaveEosProfile(p *model.EosramProfile) error

	// PriceThresholdChange（Meta.ordering=["-threshold"]）
	// ListEosThresholdsByOwner 返回某用户全部阈值提醒，threshold 降序。
	ListEosThresholdsByOwner(owner string) ([]*model.PriceThresholdChange, error)
	// GetEosThreshold 按 id + owner 查询（patch 循环的 queryset 按 owner 过滤）。
	GetEosThreshold(id, owner string) (*model.PriceThresholdChange, error)
	SaveEosThreshold(t *model.PriceThresholdChange) error
	DeleteEosThreshold(id string) error
	// CountEosThresholdsByOwner 用户阈值提醒数（>100 时拒绝再创建）。
	CountEosThresholdsByOwner(owner string) (int, error)
	// EosThresholdsForAlert 触发条件：done=False 且阈值满足当前价格——
	// increase=True: threshold<=price（价格上穿）；increase=False: threshold>=price（下穿）。
	EosThresholdsForAlert(price float64) ([]*model.PriceThresholdChange, error)
	// EosThresholdsForRearm 解除条件：done=True 且条件已不满足——
	// increase=True: threshold>=price（价格跌回阈值下）；increase=False: threshold<=price。
	EosThresholdsForRearm(price float64) ([]*model.PriceThresholdChange, error)

	// PricePercentageChange（Meta.ordering=["-threshold"]）
	ListEosPercentsByOwner(owner string) ([]*model.PricePercentageChange, error)
	GetEosPercent(id, owner string) (*model.PricePercentageChange, error)
	SaveEosPercent(p *model.PricePercentageChange) error
	DeleteEosPercent(id string) error
	// CountEosPercentsByOwner 用户百分比提醒数（>100 时拒绝再创建）。
	CountEosPercentsByOwner(owner string) (int, error)
	// EosPercentsActive 全部 threshold 非空的百分比提醒（checkPrice 遍历用）。
	EosPercentsActive() ([]*model.PricePercentageChange, error)

	// PriceHistory（Meta.ordering=["time"]）
	SaveEosHistory(h *model.PriceHistory) error
	// EosHistoryDeleteBefore 删除 time < t 的历史（清理 2 小时前的记录）。
	EosHistoryDeleteBefore(t time.Time) error
	// EosHistoryBetween 返回 [from, to] 内的历史，time 升序（取 first 为基准价）。
	EosHistoryBetween(from, to time.Time) ([]*model.PriceHistory, error)
}

// ---------------------------------------------------------------- MemoryStore

func cloneEosProfile(p *model.EosramProfile) *model.EosramProfile {
	c := *p
	if p.Ref != nil {
		v := *p.Ref
		c.Ref = &v
	}
	if p.EosAccount != nil {
		v := *p.EosAccount
		c.EosAccount = &v
	}
	return &c
}

func cloneEosThreshold(t *model.PriceThresholdChange) *model.PriceThresholdChange {
	c := *t
	if t.Threshold != nil {
		v := *t.Threshold
		c.Threshold = &v
	}
	return &c
}

func cloneEosPercent(p *model.PricePercentageChange) *model.PricePercentageChange {
	c := *p
	if p.Threshold != nil {
		v := *p.Threshold
		c.Threshold = &v
	}
	return &c
}

// thresholdDesc 定义“-threshold”降序：nil 视为正无穷、排在最前
// （对应 MySQL ORDER BY threshold DESC 的 NULLS FIRST）。
func thresholdDesc(a, b *float64) bool {
	if a == nil {
		return b != nil
	}
	if b == nil {
		return false
	}
	return *a > *b
}

// GetEosProfileByOwner 实现 EosramStore。
func (s *MemoryStore) GetEosProfileByOwner(owner string) (*model.EosramProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.OwnerID == owner {
			return cloneEosProfile(p), nil
		}
	}
	return nil, ErrNotFound
}

// GetEosProfileByMemo 实现 EosramStore。
func (s *MemoryStore) GetEosProfileByMemo(memo string) (*model.EosramProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.profiles[memo]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneEosProfile(p), nil
}

// SaveEosProfile 实现 EosramStore。新记录补齐 Django 字段默认值：
// memo=generate_memo、reward=20、last_update=now（同 Django save() 回写主键）。
func (s *MemoryStore) SaveEosProfile(p *model.EosramProfile) error {
	cp := cloneEosProfile(p)
	if cp.Memo == "" {
		cp.GenerateMemo()
		p.Memo = cp.Memo
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.profiles[cp.Memo]; !ok {
		if cp.Reward == 0 {
			cp.Reward = model.EosProfileDefaultReward
		}
		if cp.LastUpdate.IsZero() {
			cp.LastUpdate = s._now()
		}
	}
	s.profiles[cp.Memo] = cp
	return nil
}

// ListEosThresholdsByOwner 实现 EosramStore。
func (s *MemoryStore) ListEosThresholdsByOwner(owner string) ([]*model.PriceThresholdChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PriceThresholdChange
	for _, t := range s.threshold {
		if t.Owner == owner {
			out = append(out, cloneEosThreshold(t))
		}
	}
	sort.Slice(out, func(i, j int) bool { return thresholdDesc(out[i].Threshold, out[j].Threshold) })
	return out, nil
}

// GetEosThreshold 实现 EosramStore。
func (s *MemoryStore) GetEosThreshold(id, owner string) (*model.PriceThresholdChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.threshold[id]
	if !ok || t.Owner != owner {
		return nil, ErrNotFound
	}
	return cloneEosThreshold(t), nil
}

// SaveEosThreshold 实现 EosramStore（id 空时生成 uuid hex 并回写调用方，
// 同 Django save() 设置主键；checker 触发时按原 id 更新）。
func (s *MemoryStore) SaveEosThreshold(t *model.PriceThresholdChange) error {
	cp := cloneEosThreshold(t)
	if cp.ID == "" {
		cp.ID = NewID()
		t.ID = cp.ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.threshold[cp.ID] = cp
	return nil
}

// DeleteEosThreshold 实现 EosramStore。
func (s *MemoryStore) DeleteEosThreshold(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.threshold, id)
	return nil
}

// CountEosThresholdsByOwner 实现 EosramStore。
func (s *MemoryStore) CountEosThresholdsByOwner(owner string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, t := range s.threshold {
		if t.Owner == owner {
			n++
		}
	}
	return n, nil
}

// EosThresholdsForAlert 实现 EosramStore。
func (s *MemoryStore) EosThresholdsForAlert(price float64) ([]*model.PriceThresholdChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PriceThresholdChange
	for _, t := range s.threshold {
		if t.Done || t.Threshold == nil {
			continue
		}
		if (t.Increase && *t.Threshold <= price) || (!t.Increase && *t.Threshold >= price) {
			out = append(out, cloneEosThreshold(t))
		}
	}
	return out, nil
}

// EosThresholdsForRearm 实现 EosramStore。
func (s *MemoryStore) EosThresholdsForRearm(price float64) ([]*model.PriceThresholdChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PriceThresholdChange
	for _, t := range s.threshold {
		if !t.Done || t.Threshold == nil {
			continue
		}
		if (t.Increase && *t.Threshold >= price) || (!t.Increase && *t.Threshold <= price) {
			out = append(out, cloneEosThreshold(t))
		}
	}
	return out, nil
}

// ListEosPercentsByOwner 实现 EosramStore。
func (s *MemoryStore) ListEosPercentsByOwner(owner string) ([]*model.PricePercentageChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PricePercentageChange
	for _, p := range s.percent {
		if p.Owner == owner {
			out = append(out, cloneEosPercent(p))
		}
	}
	sort.Slice(out, func(i, j int) bool { return thresholdDesc(out[i].Threshold, out[j].Threshold) })
	return out, nil
}

// GetEosPercent 实现 EosramStore。
func (s *MemoryStore) GetEosPercent(id, owner string) (*model.PricePercentageChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.percent[id]
	if !ok || p.Owner != owner {
		return nil, ErrNotFound
	}
	return cloneEosPercent(p), nil
}

// SaveEosPercent 实现 EosramStore（id 回写同上）。
func (s *MemoryStore) SaveEosPercent(p *model.PricePercentageChange) error {
	cp := cloneEosPercent(p)
	if cp.ID == "" {
		cp.ID = NewID()
		p.ID = cp.ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.percent[cp.ID] = cp
	return nil
}

// DeleteEosPercent 实现 EosramStore。
func (s *MemoryStore) DeleteEosPercent(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.percent, id)
	return nil
}

// CountEosPercentsByOwner 实现 EosramStore。
func (s *MemoryStore) CountEosPercentsByOwner(owner string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, p := range s.percent {
		if p.Owner == owner {
			n++
		}
	}
	return n, nil
}

// EosPercentsActive 实现 EosramStore。
func (s *MemoryStore) EosPercentsActive() ([]*model.PricePercentageChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PricePercentageChange
	for _, p := range s.percent {
		if p.Threshold == nil {
			continue
		}
		out = append(out, cloneEosPercent(p))
	}
	return out, nil
}

// SaveEosHistory 实现 EosramStore。
func (s *MemoryStore) SaveEosHistory(h *model.PriceHistory) error {
	cp := *h
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, &cp)
	return nil
}

// EosHistoryDeleteBefore 实现 EosramStore。
func (s *MemoryStore) EosHistoryDeleteBefore(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.history[:0]
	for _, h := range s.history {
		if h.Time.Before(t) {
			continue
		}
		keep = append(keep, h)
	}
	s.history = keep
	return nil
}

// EosHistoryBetween 实现 EosramStore。
func (s *MemoryStore) EosHistoryBetween(from, to time.Time) ([]*model.PriceHistory, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.PriceHistory
	for _, h := range s.history {
		if h.Time.Before(from) || h.Time.After(to) {
			continue
		}
		cp := *h
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// compile-time 断言：MemoryStore 实现 EosramStore。
var _ EosramStore = (*MemoryStore)(nil)
