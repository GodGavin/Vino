package store

import (
	"database/sql"
	"time"

	"myos/wecron/internal/model"
)

// 本文件实现 EosramStore 的 SQLite 版本，语义与 MemoryStore（eosram.go）逐一对齐。
// SQL 要点：阈值排序用 `ORDER BY (threshold IS NULL) DESC, threshold DESC`
// 显式 NULLS-FIRST——SQLite 的 DESC 默认把 NULL 沉底，与 Django "-(threshold)" 相反。

// ---------------------------------------------------------------- EosramProfile

// GetEosProfileByOwner 实现 EosramStore。
func (s *SQLiteStore) GetEosProfileByOwner(owner string) (*model.EosramProfile, error) {
	row := s.db.QueryRow(`SELECT memo, owner_id, ref, reward, recharge, used, last_update, eos_account
		FROM eosram_price_profile WHERE owner_id = ? LIMIT 1`, owner)
	return s.scanProfile(row)
}

// GetEosProfileByMemo 实现 EosramStore。
func (s *SQLiteStore) GetEosProfileByMemo(memo string) (*model.EosramProfile, error) {
	row := s.db.QueryRow(`SELECT memo, owner_id, ref, reward, recharge, used, last_update, eos_account
		FROM eosram_price_profile WHERE memo = ?`, memo)
	return s.scanProfile(row)
}

const eosProfileCols = `memo, owner_id, ref, reward, recharge, used, last_update, eos_account`

func (s *SQLiteStore) scanProfile(r rowScanner) (*model.EosramProfile, error) {
	var p model.EosramProfile
	var ownerSQL, refSQL, acctSQL sql.NullString
	var lastUpdate int64
	err := r.Scan(&p.Memo, &ownerSQL, &refSQL, &p.Reward, &p.Recharge, &p.Used,
		&lastUpdate, &acctSQL)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.OwnerID = ownerSQL.String // owner_id null 按空串处理（模型为 string）
	p.Ref = nsStr(refSQL)
	p.EosAccount = nsStr(acctSQL)
	p.LastUpdate = fromMs(lastUpdate)
	return &p, nil
}

// SaveEosProfile 实现 EosramStore。新记录补齐 Django 字段默认值：
// memo 为空则生成并回写；reward 默认 20、last_update 默认 now（同 MemoryStore）。
func (s *SQLiteStore) SaveEosProfile(p *model.EosramProfile) error {
	if p.Memo == "" {
		p.GenerateMemo()
	}
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM eosram_price_profile WHERE memo = ?)`,
		p.Memo).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if p.Reward == 0 {
			p.Reward = model.EosProfileDefaultReward
		}
		if p.LastUpdate.IsZero() {
			p.LastUpdate = s._now()
		}
	}
	_, err := s.db.Exec(`INSERT INTO eosram_price_profile (`+eosProfileCols+`)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(memo) DO UPDATE SET
			owner_id=excluded.owner_id, ref=excluded.ref, reward=excluded.reward,
			recharge=excluded.recharge, used=excluded.used,
			last_update=excluded.last_update, eos_account=excluded.eos_account`,
		p.Memo, p.OwnerID, nsStrPtr(p.Ref), p.Reward, p.Recharge, p.Used,
		unixMs(p.LastUpdate), nsStrPtr(p.EosAccount))
	return err
}

// ---------------------------------------------------------------- PriceThresholdChange

const eosThresholdCols = `id, done, threshold, increase, owner`

func scanEosThreshold(r rowScanner) (*model.PriceThresholdChange, error) {
	var t model.PriceThresholdChange
	var done, increase int64
	var thrSQL sql.NullFloat64
	err := r.Scan(&t.ID, &done, &thrSQL, &increase, &t.Owner)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Done = intBool(done)
	t.Increase = intBool(increase)
	t.Threshold = nsFloat(thrSQL)
	return &t, nil
}

func (s *SQLiteStore) collectThresholds(rows *sql.Rows) ([]*model.PriceThresholdChange, error) {
	defer rows.Close()
	var out []*model.PriceThresholdChange
	for rows.Next() {
		t, err := scanEosThreshold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListEosThresholdsByOwner 实现 EosramStore（-threshold 降序，NULLS-FIRST）。
func (s *SQLiteStore) ListEosThresholdsByOwner(owner string) ([]*model.PriceThresholdChange, error) {
	rows, err := s.db.Query(`SELECT `+eosThresholdCols+` FROM eosram_price_threshold_change
		WHERE owner = ?
		ORDER BY (threshold IS NULL) DESC, threshold DESC`, owner)
	if err != nil {
		return nil, err
	}
	return s.collectThresholds(rows)
}

// GetEosThreshold 实现 EosramStore（按 id + owner，owner 不符视为不存在，
// 此时查询无行，scanEosThreshold 把 ErrNoRows 归一化为 ErrNotFound）。
func (s *SQLiteStore) GetEosThreshold(id, owner string) (*model.PriceThresholdChange, error) {
	row := s.db.QueryRow(`SELECT `+eosThresholdCols+` FROM eosram_price_threshold_change
		WHERE id = ? AND owner = ?`, id, owner)
	return scanEosThreshold(row)
}

// SaveEosThreshold 实现 EosramStore（id 空时生成 uuid hex 并回写调用方）。
func (s *SQLiteStore) SaveEosThreshold(t *model.PriceThresholdChange) error {
	if t.ID == "" {
		t.ID = NewID()
	}
	_, err := s.db.Exec(`INSERT INTO eosram_price_threshold_change (`+eosThresholdCols+`)
		VALUES (?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			done=excluded.done, threshold=excluded.threshold,
			increase=excluded.increase, owner=excluded.owner`,
		t.ID, boolInt(t.Done), nullFloat(t.Threshold), boolInt(t.Increase), t.Owner)
	return err
}

func (s *SQLiteStore) DeleteEosThreshold(id string) error {
	_, err := s.db.Exec(`DELETE FROM eosram_price_threshold_change WHERE id = ?`, id)
	return err
}

// CountEosThresholdsByOwner 实现 EosramStore。
func (s *SQLiteStore) CountEosThresholdsByOwner(owner string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM eosram_price_threshold_change WHERE owner = ?`, owner).Scan(&n)
	return n, err
}

// EosThresholdsForAlert 实现 EosramStore：done=False 且阈值满足当前价格。
func (s *SQLiteStore) EosThresholdsForAlert(price float64) ([]*model.PriceThresholdChange, error) {
	rows, err := s.db.Query(`SELECT `+eosThresholdCols+` FROM eosram_price_threshold_change
		WHERE done = 0 AND threshold IS NOT NULL AND (
			(increase = 1 AND threshold <= ?) OR (increase = 0 AND threshold >= ?)
		)
		ORDER BY (threshold IS NULL) DESC, threshold DESC`, price, price)
	if err != nil {
		return nil, err
	}
	return s.collectThresholds(rows)
}

// EosThresholdsForRearm 实现 EosramStore：done=True 且条件已不满足。
func (s *SQLiteStore) EosThresholdsForRearm(price float64) ([]*model.PriceThresholdChange, error) {
	rows, err := s.db.Query(`SELECT `+eosThresholdCols+` FROM eosram_price_threshold_change
		WHERE done = 1 AND threshold IS NOT NULL AND (
			(increase = 1 AND threshold >= ?) OR (increase = 0 AND threshold <= ?)
		)
		ORDER BY (threshold IS NULL) DESC, threshold DESC`, price, price)
	if err != nil {
		return nil, err
	}
	return s.collectThresholds(rows)
}

// nullFloat 把 *float64 转可空值（nil → NULL）。
func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// ---------------------------------------------------------------- PricePercentageChange

const eosPercentCols = `id, done, threshold, increase, owner, period`

func scanEosPercent(r rowScanner) (*model.PricePercentageChange, error) {
	var p model.PricePercentageChange
	var done, increase int64
	var thrSQL sql.NullFloat64
	err := r.Scan(&p.ID, &done, &thrSQL, &increase, &p.Owner, &p.Period)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Done = intBool(done)
	p.Increase = intBool(increase)
	p.Threshold = nsFloat(thrSQL)
	return &p, nil
}

func (s *SQLiteStore) collectPercents(rows *sql.Rows) ([]*model.PricePercentageChange, error) {
	defer rows.Close()
	var out []*model.PricePercentageChange
	for rows.Next() {
		p, err := scanEosPercent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListEosPercentsByOwner 实现 EosramStore（-threshold 降序，NULLS-FIRST）。
func (s *SQLiteStore) ListEosPercentsByOwner(owner string) ([]*model.PricePercentageChange, error) {
	rows, err := s.db.Query(`SELECT `+eosPercentCols+` FROM eosram_price_percent_change
		WHERE owner = ?
		ORDER BY (threshold IS NULL) DESC, threshold DESC`, owner)
	if err != nil {
		return nil, err
	}
	return s.collectPercents(rows)
}

// GetEosPercent 实现 EosramStore（按 id + owner）。
func (s *SQLiteStore) GetEosPercent(id, owner string) (*model.PricePercentageChange, error) {
	row := s.db.QueryRow(`SELECT `+eosPercentCols+` FROM eosram_price_percent_change
		WHERE id = ? AND owner = ?`, id, owner)
	return scanEosPercent(row)
}

// SaveEosPercent 实现 EosramStore（id 空时生成并回写）。
func (s *SQLiteStore) SaveEosPercent(p *model.PricePercentageChange) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	_, err := s.db.Exec(`INSERT INTO eosram_price_percent_change (`+eosPercentCols+`)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			done=excluded.done, threshold=excluded.threshold,
			increase=excluded.increase, owner=excluded.owner, period=excluded.period`,
		p.ID, boolInt(p.Done), nullFloat(p.Threshold), boolInt(p.Increase), p.Owner, p.Period)
	return err
}

func (s *SQLiteStore) DeleteEosPercent(id string) error {
	_, err := s.db.Exec(`DELETE FROM eosram_price_percent_change WHERE id = ?`, id)
	return err
}

// CountEosPercentsByOwner 实现 EosramStore。
func (s *SQLiteStore) CountEosPercentsByOwner(owner string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM eosram_price_percent_change WHERE owner = ?`, owner).Scan(&n)
	return n, err
}

// EosPercentsActive 实现 EosramStore：全部 threshold 非空的百分比提醒。
func (s *SQLiteStore) EosPercentsActive() ([]*model.PricePercentageChange, error) {
	rows, err := s.db.Query(`SELECT ` + eosPercentCols + ` FROM eosram_price_percent_change
		WHERE threshold IS NOT NULL
		ORDER BY (threshold IS NULL) DESC, threshold DESC`)
	if err != nil {
		return nil, err
	}
	return s.collectPercents(rows)
}

// ---------------------------------------------------------------- PriceHistory

// SaveEosHistory 实现 EosramStore。
func (s *SQLiteStore) SaveEosHistory(h *model.PriceHistory) error {
	_, err := s.db.Exec(`INSERT INTO eosram_price_history (time, price) VALUES (?, ?)`,
		unixMs(h.Time), h.Price)
	return err
}

// EosHistoryDeleteBefore 实现 EosramStore（清理 time < t 的历史）。
func (s *SQLiteStore) EosHistoryDeleteBefore(t time.Time) error {
	_, err := s.db.Exec(`DELETE FROM eosram_price_history WHERE time < ?`, unixMs(t))
	return err
}

// EosHistoryBetween 实现 EosramStore：返回 [from, to] 内历史，time 升序。
func (s *SQLiteStore) EosHistoryBetween(from, to time.Time) ([]*model.PriceHistory, error) {
	rows, err := s.db.Query(`SELECT time, price FROM eosram_price_history
		WHERE time BETWEEN ? AND ? ORDER BY time`, unixMs(from), unixMs(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.PriceHistory
	for rows.Next() {
		var t int64
		var price float64
		if err := rows.Scan(&t, &price); err != nil {
			return nil, err
		}
		out = append(out, &model.PriceHistory{Time: fromMs(t), Price: price})
	}
	return out, rows.Err()
}

