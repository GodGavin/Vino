package store

import (
	"sort"
	"sync"
	"time"

	"myos/wecron/internal/model"
)

// MemoryStore 一个并发安全的内存实现。数据以深拷贝存取，
// 调用方对返回对象的修改不会污染已存数据。
type MemoryStore struct {
	mu      sync.RWMutex
	users   map[string]*model.WechatUser
	reminds map[string]*model.Remind
	tokens  map[string]string // token → openid
	// eosram 价格提醒（owner 索引用 map[openid]…，保持与 Django FK 一致）。
	profiles  map[string]*model.EosramProfile // memo → profile
	threshold map[string]*model.PriceThresholdChange
	percent   map[string]*model.PricePercentageChange
	history   []*model.PriceHistory
	// Now 提供“当前时刻”，供保存时通知时间/重排使用（测试可注入，默认 time.Now）。
	Now func() time.Time
}

// NewMemoryStore 创建空的内存存储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:     make(map[string]*model.WechatUser),
		reminds:   make(map[string]*model.Remind),
		tokens:    make(map[string]string),
		profiles:  make(map[string]*model.EosramProfile),
		threshold: make(map[string]*model.PriceThresholdChange),
		percent:   make(map[string]*model.PricePercentageChange),
	}
}

func (s *MemoryStore) _now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func cloneUser(u *model.WechatUser) *model.WechatUser {
	c := *u // 字段中指针/切片/映射需要深拷贝
	if u.Nickname != nil {
		v := *u.Nickname
		c.Nickname = &v
	}
	if u.Sex != nil {
		v := *u.Sex
		c.Sex = &v
	}
	if u.City != nil {
		v := *u.City
		c.City = &v
	}
	if u.Country != nil {
		v := *u.Country
		c.Country = &v
	}
	if u.Province != nil {
		v := *u.Province
		c.Province = &v
	}
	if u.Language != nil {
		v := *u.Language
		c.Language = &v
	}
	if u.HeadImgURL != nil {
		v := *u.HeadImgURL
		c.HeadImgURL = &v
	}
	if u.SubscribeTime != nil {
		v := *u.SubscribeTime
		c.SubscribeTime = &v
	}
	if u.Remark != nil {
		v := *u.Remark
		c.Remark = &v
	}
	if u.GroupID != nil {
		v := *u.GroupID
		c.GroupID = &v
	}
	if u.LastLogin != nil {
		v := *u.LastLogin
		c.LastLogin = &v
	}
	if u.Source != nil {
		v := *u.Source
		c.Source = &v
	}
	return &c
}

func cloneRemind(r *model.Remind) *model.Remind {
	c := *r
	if r.NotifyTime != nil {
		v := *r.NotifyTime
		c.NotifyTime = &v
	}
	if r.Repeat != nil {
		c.Repeat = make(map[string]int, len(r.Repeat))
		for k, v := range r.Repeat {
			c.Repeat[k] = v
		}
	}
	c.Participants = append([]string(nil), r.Participants...)
	return &c
}

// GetUser 实现 Store。
func (s *MemoryStore) GetUser(openid string) (*model.WechatUser, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[openid]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneUser(u), nil
}

// SaveUser 实现 Store。
func (s *MemoryStore) SaveUser(u *model.WechatUser) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[u.OpenID] = cloneUser(u)
	return nil
}

// DeleteUser 实现 Store。
func (s *MemoryStore) DeleteUser(openid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.users, openid)
	return nil
}

// SaveRemind 实现 Store。
func (s *MemoryStore) SaveRemind(r *model.Remind) error {
	normalizeRemind(r, s._now())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reminds[r.ID] = cloneRemind(r)
	return nil
}

// SearchReminds 实现 Store。
func (s *MemoryStore) SearchReminds(from, to time.Time) ([]*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.Remind
	for _, r := range s.reminds {
		if r.Done || r.NotifyTime == nil {
			continue
		}
		nt := *r.NotifyTime
		if !nt.Before(from) && !nt.After(to) { // from <= nt <= to
			out = append(out, cloneRemind(r))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].NotifyTime.Before(*out[j].NotifyTime)
	})
	return out, nil
}

// NextRemindAfter 实现 Store。
func (s *MemoryStore) NextRemindAfter(t time.Time) (*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best *model.Remind
	for _, r := range s.reminds {
		if r.Done || r.NotifyTime == nil {
			continue
		}
		nt := *r.NotifyTime
		if !nt.After(t) {
			continue
		}
		if best == nil || nt.Before(*best.NotifyTime) {
			best = r
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return cloneRemind(best), nil
}

// GetRemind 实现 Store。
func (s *MemoryStore) GetRemind(id string) (*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.reminds[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneRemind(r), nil
}

// DeleteRemind 实现 Store。
func (s *MemoryStore) DeleteRemind(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reminds, id)
	return nil
}

// DeleteRemindsOfUser 实现 Store。
func (s *MemoryStore) DeleteRemindsOfUser(openid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.reminds {
		if r.Owner == openid {
			delete(s.reminds, id)
		}
	}
	return nil
}

// CountCreatedReminds 实现 Store。
func (s *MemoryStore) CountCreatedReminds(openid string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, r := range s.reminds {
		if r.Owner == openid {
			n++
		}
	}
	return n, nil
}

// RemindsCreated 实现 Store。
func (s *MemoryStore) RemindsCreated(openid string) ([]*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*model.Remind
	for _, r := range s.reminds {
		if r.Owner == openid {
			out = append(out, cloneRemind(r))
		}
	}
	model.SortRemindsByTime(out)
	return out, nil
}

// TimeReminds 实现 Store：用户创建 + 参与的提醒，按 time 升序。
func (s *MemoryStore) TimeReminds(openid string) ([]*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	var out []*model.Remind
	for _, r := range s.reminds {
		if r.Owner == openid || contains(r.Participants, openid) {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			out = append(out, cloneRemind(r))
		}
	}
	model.SortRemindsByTime(out)
	return out, nil
}

// FirstRemindIDGreaterThan 实现 Store：id 字典序严格大于 prefix 的最小一条。
func (s *MemoryStore) FirstRemindIDGreaterThan(prefix string) (*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best *model.Remind
	for _, r := range s.reminds {
		if r.ID <= prefix {
			continue
		}
		if best == nil || r.ID < best.ID {
			best = r
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return cloneRemind(best), nil
}

// ListUsers 实现 Store：返回全部用户，按 OpenID 升序（保证确定性，与 SQLite 对齐）。
func (s *MemoryStore) ListUsers() ([]*model.WechatUser, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.users))
	for id := range s.users {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*model.WechatUser, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneUser(s.users[id]))
	}
	return out, nil
}

// ListReminds 实现 Store：返回全部提醒，按 ID 升序（保证确定性，与 SQLite 对齐）。
func (s *MemoryStore) ListReminds() ([]*model.Remind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.reminds))
	for id := range s.reminds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*model.Remind, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneRemind(s.reminds[id]))
	}
	return out, nil
}

// TransferReminds 实现 Store：累计 from 的全部提醒改挂 to（改的是内存副本，
// 返回后可经 ListReminds 观察），返回迁移条数。
func (s *MemoryStore) TransferReminds(from, to string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, r := range s.reminds {
		if r.Owner != from {
			continue
		}
		r.Owner = to
		s.reminds[id] = cloneRemind(r)
		n++
	}
	return n, nil
}

// AddParticipant 实现 Store。
func (s *MemoryStore) AddParticipant(id, uid string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reminds[id]
	if !ok {
		return false, ErrNotFound
	}
	if r.Owner == uid || contains(r.Participants, uid) {
		return false, nil
	}
	r.Participants = append(r.Participants, uid)
	s.reminds[id] = cloneRemind(r)
	return true, nil
}

// SetToken 实现 TokenStore。
func (s *MemoryStore) SetToken(token, openid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[token] = openid
	return nil
}

// GetOpenIDByToken 实现 TokenStore。
func (s *MemoryStore) GetOpenIDByToken(token string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	openid, ok := s.tokens[token]
	if !ok {
		return "", ErrNotFound
	}
	return openid, nil
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// compile-time 断言：MemoryStore 实现 Store。
var _ Store = (*MemoryStore)(nil)
