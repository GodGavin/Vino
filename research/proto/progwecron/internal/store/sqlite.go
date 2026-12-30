package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	// The SQLite database/sql driver (wecronplat.Driver = "wecronsqlite") is
	// registered by the Windows platform module myos/wecronplat (modernc.org/
	// sqlite + its Windows libc); importing wecronplat records the module
	// dependency and keeps the driver out of the crossos application image.
	"myos/wecronplat"

	"myos/wecron/internal/model"
)

// SQLiteStore 是 Store 接口的持久化实现（对应原版 Django ORM + PostgreSQL 的角色）。
// 使用 modernc.org/sqlite（纯 Go、无 CGO）、database/sql 驱动名 "sqlite"，
// 表名/列名对齐 Django 模型，时间统一 unix 毫秒 INTEGER（UTC），布尔 0/1。
type SQLiteStore struct {
	db *sql.DB
	// Now 供“当前时刻”注入（保存时通知时间/重排使用，测试可固定）。
	Now func() time.Time
}

// compile-time 断言：SQLiteStore 实现 Store。
var _ Store = (*SQLiteStore)(nil)

// sqliteDSN 拼装 DSN：busy_timeout 防止并发写报 database is locked；
// foreign_keys 开启外键语义（此处主要靠应用层保证，主动启用与 Django 对齐）；
// 文件库额外 WAL（读写不互斥）；:memory: 单连接规避 modernc 每连接独立内存库。
func sqliteDSN(path string) string {
	if path == "" || path == ":memory:" {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	}
	return path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
}

// NewSQLiteStore 打开（必要时创建）数据库并幂等建表。path 为 :memory: 或空时
// 使用内存库（测试用单连接）。任何步骤失败都返回错误，调用方可回退 MemoryStore。
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	db, err := sql.Open(wecronplat.Driver, sqliteDSN(path))
	if err != nil {
		return nil, err
	}
	if path == "" || path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	s := &SQLiteStore{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite migrate: %w", err)
	}
	return s, nil
}

// Close 关闭底层连接（程序退出时调用）。
func (s *SQLiteStore) Close() error { return s.db.Close() }

// 表结构（与 Python 的 wechat_user/models.py、remind/models、eosram/models 对齐）。
var sqliteSchema = []string{
	`CREATE TABLE IF NOT EXISTS wechat_user (
		openid TEXT PRIMARY KEY,
		subscribe INTEGER NOT NULL DEFAULT 0,
		nickname TEXT,
		sex INTEGER,
		city TEXT,
		country TEXT,
		province TEXT,
		language TEXT,
		headimgurl TEXT,
		subscribe_time INTEGER,
		remark TEXT,
		groupid INTEGER,
		morning_greeting TEXT NOT NULL DEFAULT '',
		notify_subscription INTEGER NOT NULL DEFAULT 0,
		timezone TEXT NOT NULL DEFAULT '',
		source TEXT,
		last_login INTEGER
	)`,
	`CREATE TABLE IF NOT EXISTS time_remind (
		id TEXT PRIMARY KEY,
		time INTEGER NOT NULL,
		notify_time INTEGER NOT NULL,
		defer INTEGER NOT NULL DEFAULT 0,
		"desc" TEXT NOT NULL DEFAULT '',
		remark TEXT NOT NULL DEFAULT '',
		done INTEGER NOT NULL DEFAULT 0,
		create_time INTEGER NOT NULL,
		event TEXT NOT NULL DEFAULT '',
		media_id TEXT NOT NULL DEFAULT '',
		external_url TEXT NOT NULL DEFAULT '',
		owner TEXT NOT NULL DEFAULT '',
		repeat TEXT NOT NULL DEFAULT '{}'
	)`,
	`CREATE INDEX IF NOT EXISTS idx_time_remind_done_notify
		ON time_remind(done, notify_time)`,
	`CREATE TABLE IF NOT EXISTS time_remind_participants (
		remind_id TEXT NOT NULL,
		openid TEXT NOT NULL,
		UNIQUE(remind_id, openid)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_trp_openid
		ON time_remind_participants(openid)`,
	// access_token 登录令牌 → openid（对应 Django rest_framework 的 authtoken_token）。
	`CREATE TABLE IF NOT EXISTS wechat_user_tokens (
		token TEXT PRIMARY KEY,
		openid TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS eosram_price_profile (
		memo TEXT PRIMARY KEY,
		owner_id TEXT,
		ref TEXT,
		reward INTEGER NOT NULL DEFAULT 0,
		recharge REAL NOT NULL DEFAULT 0,
		used INTEGER NOT NULL DEFAULT 0,
		last_update INTEGER NOT NULL,
		eos_account TEXT
	)`,
	`CREATE TABLE IF NOT EXISTS eosram_price_threshold_change (
		id TEXT PRIMARY KEY,
		done INTEGER NOT NULL DEFAULT 0,
		threshold REAL,
		increase INTEGER NOT NULL DEFAULT 0,
		owner TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS eosram_price_percent_change (
		id TEXT PRIMARY KEY,
		done INTEGER NOT NULL DEFAULT 0,
		threshold REAL,
		increase INTEGER NOT NULL DEFAULT 0,
		owner TEXT NOT NULL DEFAULT '',
		period INTEGER NOT NULL DEFAULT 60
	)`,
	`CREATE TABLE IF NOT EXISTS eosram_price_history (
		time INTEGER NOT NULL,
		price REAL NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_eph_time
		ON eosram_price_history(time)`,
}

func (s *SQLiteStore) migrate() error {
	for _, q := range sqliteSchema {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- 工具

func (s *SQLiteStore) _now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// ms 与 time.Time 互转（unix 毫秒，UTC）。
func unixMs(t time.Time) int64 { return t.UTC().UnixMilli() }
func fromMs(v int64) time.Time { return time.UnixMilli(v).UTC() }

// nullMs 把 *time.Time 转可空毫秒（nil → NULL）。
func nullMs(p *time.Time) any {
	if p == nil {
		return nil
	}
	return unixMs(*p)
}

// marshalRepeat 复刻 Django JSONField 的存取：空 map 存 "{}"。
func marshalRepeat(m map[string]int) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// parseRepeat 从 DB 列的 JSON 还原 Repeat；空/"{}" → nil map（HasRepeat 对 nil map 安全）。
func parseRepeat(s string) map[string]int {
	if s == "" || s == "{}" || s == "null" {
		return nil
	}
	m := map[string]int{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	return m
}

// sql.Null* 转模型指针。
func nsStr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	out := v.String
	return &out
}
func nsInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	out := int(v.Int64)
	return &out
}
func nsTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	out := fromMs(v.Int64)
	return &out
}

func nsFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	out := v.Float64
	return &out
}

// nsStrPtr 把 *string 转可空值（nil → NULL）。
func nsStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// bool 与 INTEGER 互转。
func boolInt(b bool) any {
	if b {
		return 1
	}
	return 0
}
func intBool(v int64) bool { return v != 0 }

const userCols = `openid, subscribe, nickname, sex, city, country, province, language,
	headimgurl, subscribe_time, remark, groupid, morning_greeting,
	notify_subscription, timezone, source, last_login`

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的 Scan。
type rowScanner interface{ Scan(dest ...any) error }

func scanUser(r rowScanner) (*model.WechatUser, error) {
	var u model.WechatUser
	var subscribeFlag, notifyFlag, sexSQL, gidSQL, subTimeSQL, lastLoginSQL sql.NullInt64
	err := r.Scan(&u.OpenID, &subscribeFlag, &u.Nickname, &sexSQL,
		&u.City, &u.Country, &u.Province, &u.Language, &u.HeadImgURL,
		&subTimeSQL, &u.Remark, &gidSQL, &u.MorningGreeting, &notifyFlag,
		&u.Timezone, &u.Source, &lastLoginSQL)
	if err != nil {
		return nil, err
	}
	u.Subscribe = intBool(subscribeFlag.Int64)
	u.NotifySubscription = intBool(notifyFlag.Int64)
	u.Sex = nsInt(sexSQL)
	u.GroupID = nsInt(gidSQL)
	u.SubscribeTime = nsTime(subTimeSQL)
	u.LastLogin = nsTime(lastLoginSQL)
	return &u, nil
}

const remindCols = `id, time, notify_time, defer, "desc", remark, done,
	create_time, event, media_id, external_url, owner, repeat`

func scanRemind(r rowScanner) (*model.Remind, error) {
	var rm model.Remind
	var tm, ctime, done int64
	var ntSQL sql.NullInt64
	var repSQL string
	err := r.Scan(&rm.ID, &tm, &ntSQL, &rm.Defer, &rm.Desc, &rm.Remark, &done,
		&ctime, &rm.Event, &rm.MediaID, &rm.ExternalURL, &rm.Owner, &repSQL)
	if err != nil {
		return nil, err
	}
	rm.Time = fromMs(tm)
	rm.CreateTime = fromMs(ctime)
	rm.Done = intBool(done)
	if ntSQL.Valid {
		nt := fromMs(ntSQL.Int64)
		rm.NotifyTime = &nt
	}
	rm.Repeat = parseRepeat(repSQL)
	return &rm, nil
}

// loadParticipants 按插入顺序（rowid）取某提醒的全部参与者。
func (s *SQLiteStore) loadParticipants(id string) ([]string, error) {
	rows, err := s.db.Query(`SELECT openid FROM time_remind_participants
		WHERE remind_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// scanRemindErr 把 sql.ErrNoRows 归一化为 ErrNotFound。
func scanRemindErr(err error) error {
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	return err
}

// ---------------------------------------------------------------- UserStore

// GetUser 实现 Store。
func (s *SQLiteStore) GetUser(openid string) (*model.WechatUser, error) {
	row := s.db.QueryRow(`SELECT `+userCols+` FROM wechat_user WHERE openid = ?`, openid)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}

// SaveUser 实现 Store（UPSERT 全列覆盖，NULL 回写可清空字段）。
func (s *SQLiteStore) SaveUser(u *model.WechatUser) error {
	_, err := s.db.Exec(`INSERT INTO wechat_user (`+userCols+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(openid) DO UPDATE SET
			subscribe=excluded.subscribe, nickname=excluded.nickname,
			sex=excluded.sex, city=excluded.city, country=excluded.country,
			province=excluded.province, language=excluded.language,
			headimgurl=excluded.headimgurl, subscribe_time=excluded.subscribe_time,
			remark=excluded.remark, groupid=excluded.groupid,
			morning_greeting=excluded.morning_greeting,
			notify_subscription=excluded.notify_subscription,
			timezone=excluded.timezone, source=excluded.source,
			last_login=excluded.last_login`,
		u.OpenID, boolInt(u.Subscribe), u.Nickname, u.Sex,
		u.City, u.Country, u.Province, u.Language, u.HeadImgURL,
		nullMs(u.SubscribeTime), u.Remark, u.GroupID, u.MorningGreeting,
		boolInt(u.NotifySubscription), u.Timezone, u.Source, nullMs(u.LastLogin))
	return err
}

// DeleteUser 实现 Store。
func (s *SQLiteStore) DeleteUser(openid string) error {
	_, err := s.db.Exec(`DELETE FROM wechat_user WHERE openid = ?`, openid)
	return err
}

// ListUsers 实现 Store：全部用户按 openid 升序。
func (s *SQLiteStore) ListUsers() ([]*model.WechatUser, error) {
	rows, err := s.db.Query(`SELECT ` + userCols + ` FROM wechat_user ORDER BY openid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.WechatUser
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- RemindStore

// SaveRemind 实现 Store：normalize 补齐默认值后，事务内
// UPSERT 主表 + 全量替换 participants（对齐 PATCH 语义）。
func (s *SQLiteStore) SaveRemind(r *model.Remind) error {
	normalizeRemind(r, s._now())
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	nt := nullMs(r.NotifyTime)
	if nt == nil {
		nt = unixMs(r.Time)
	}
	_, err = tx.Exec(`INSERT INTO time_remind (`+remindCols+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			time=excluded.time, notify_time=excluded.notify_time,
			defer=excluded.defer, "desc"=excluded."desc", remark=excluded.remark,
			done=excluded.done, create_time=excluded.create_time,
			event=excluded.event, media_id=excluded.media_id,
			external_url=excluded.external_url, owner=excluded.owner,
			repeat=excluded.repeat`,
		r.ID, unixMs(r.Time), nt, r.Defer, r.Desc, r.Remark,
		boolInt(r.Done), unixMs(r.CreateTime), r.Event, r.MediaID,
		r.ExternalURL, r.Owner, marshalRepeat(r.Repeat))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM time_remind_participants WHERE remind_id = ?`, r.ID); err != nil {
		return err
	}
	for _, p := range r.Participants {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO time_remind_participants (remind_id, openid) VALUES (?, ?)`,
			r.ID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetRemind 实现 Store。
func (s *SQLiteStore) GetRemind(id string) (*model.Remind, error) {
	row := s.db.QueryRow(`SELECT `+remindCols+` FROM time_remind WHERE id = ?`, id)
	rm, err := scanRemind(row)
	if err != nil {
		return nil, scanRemindErr(err)
	}
	parts, err := s.loadParticipants(id)
	if err != nil {
		return nil, err
	}
	rm.Participants = parts
	return rm, nil
}

// DeleteRemind 实现 Store（连带清理参与者）。
func (s *SQLiteStore) DeleteRemind(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM time_remind WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM time_remind_participants WHERE remind_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteRemindsOfUser 实现 Store：删除该用户创建的全部提醒及参与者级联。
func (s *SQLiteStore) DeleteRemindsOfUser(openid string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM time_remind_participants
		WHERE remind_id IN (SELECT id FROM time_remind WHERE owner = ?)`, openid); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM time_remind WHERE owner = ?`, openid); err != nil {
		return err
	}
	return tx.Commit()
}

// CountCreatedReminds 实现 Store。
func (s *SQLiteStore) CountCreatedReminds(openid string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM time_remind WHERE owner = ?`, openid).Scan(&n)
	return n, err
}

// RemindsCreated 实现 Store：用户创建的提醒按 time 升序。
func (s *SQLiteStore) RemindsCreated(openid string) ([]*model.Remind, error) {
	rows, err := s.db.Query(`SELECT `+remindCols+` FROM time_remind
		WHERE owner = ? ORDER BY time`, openid)
	if err != nil {
		return nil, err
	}
	return s.collectReminds(rows)
}

// TimeReminds 实现 Store：用户创建 + 参与的提醒，按 time 升序（不重复）。
func (s *SQLiteStore) TimeReminds(openid string) ([]*model.Remind, error) {
	rows, err := s.db.Query(`SELECT `+remindCols+` FROM time_remind
		WHERE owner = ? OR id IN (
			SELECT remind_id FROM time_remind_participants WHERE openid = ?
		) ORDER BY time`, openid, openid)
	if err != nil {
		return nil, err
	}
	return s.collectReminds(rows)
}

// AddParticipant 实现 Store：提醒不存在 → ErrNotFound；创建者或已参与 → (false,nil)；
// 新增成功 → (true,nil)。
func (s *SQLiteStore) AddParticipant(id, uid string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var owner string
	err = tx.QueryRow(`SELECT owner FROM time_remind WHERE id = ?`, id).Scan(&owner)
	if err == sql.ErrNoRows {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if owner == uid {
		return false, tx.Commit()
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO time_remind_participants (remind_id, openid) VALUES (?, ?)`,
		id, uid)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, tx.Commit()
}

// FirstRemindIDGreaterThan 实现 Store。注：id 均为等长 hex，
// TEXT 字典序即数值序，可直接用比较。
func (s *SQLiteStore) FirstRemindIDGreaterThan(prefix string) (*model.Remind, error) {
	row := s.db.QueryRow(`SELECT `+remindCols+` FROM time_remind
		WHERE id > ? ORDER BY id LIMIT 1`, prefix)
	rm, err := scanRemind(row)
	if err != nil {
		return nil, scanRemindErr(err)
	}
	parts, err := s.loadParticipants(rm.ID)
	if err != nil {
		return nil, err
	}
	rm.Participants = parts
	return rm, nil
}

// SearchReminds 实现 Store：done=0 且 notify_time 在闭区间 [from,to]，
// 按 notify_time 升序。
func (s *SQLiteStore) SearchReminds(from, to time.Time) ([]*model.Remind, error) {
	rows, err := s.db.Query(`SELECT `+remindCols+` FROM time_remind
		WHERE done = 0 AND notify_time BETWEEN ? AND ?
		ORDER BY notify_time`, unixMs(from), unixMs(to))
	if err != nil {
		return nil, err
	}
	return s.collectReminds(rows)
}

// NextRemindAfter 实现 Store：done=0 且 notify_time > t 的最近一条；无 → ErrNotFound。
func (s *SQLiteStore) NextRemindAfter(t time.Time) (*model.Remind, error) {
	row := s.db.QueryRow(`SELECT `+remindCols+` FROM time_remind
		WHERE done = 0 AND notify_time > ?
		ORDER BY notify_time LIMIT 1`, unixMs(t))
	rm, err := scanRemind(row)
	if err != nil {
		return nil, scanRemindErr(err)
	}
	parts, err := s.loadParticipants(rm.ID)
	if err != nil {
		return nil, err
	}
	rm.Participants = parts
	return rm, nil
}

// ListReminds 实现 Store：全部提醒按 ID 升序。
func (s *SQLiteStore) ListReminds() ([]*model.Remind, error) {
	rows, err := s.db.Query(`SELECT ` + remindCols + ` FROM time_remind ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return s.collectReminds(rows)
}

// TransferReminds 实现 Store：`UPDATE time_remind SET owner=? WHERE owner=?`，
// 返回 RowsAffected（迁移条数），纯 owner 改写、无 normalize 副作用。
func (s *SQLiteStore) TransferReminds(from, to string) (int, error) {
	res, err := s.db.Exec(`UPDATE time_remind SET owner = ? WHERE owner = ?`, to, from)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// collectReminds 遍历查询结果并为每条补齐参与者（保持扫描顺序）。
// 先读完主表行并归还连接，再逐个查询参与者——避免在 :memory:
// 单连接（SetMaxOpenConns(1)）下嵌套查询导致死锁。
func (s *SQLiteStore) collectReminds(rows *sql.Rows) ([]*model.Remind, error) {
	var out []*model.Remind
	for rows.Next() {
		rm, err := scanRemind(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, rm)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close() // 显式归还连接
	for _, rm := range out {
		parts, err := s.loadParticipants(rm.ID)
		if err != nil {
			return nil, err
		}
		rm.Participants = parts
	}
	return out, nil
}

// ---------------------------------------------------------------- TokenStore

// SetToken 实现 TokenStore（重复 token 覆盖）。
func (s *SQLiteStore) SetToken(token, openid string) error {
	_, err := s.db.Exec(`INSERT INTO wechat_user_tokens (token, openid)
		VALUES (?, ?)
		ON CONFLICT(token) DO UPDATE SET openid = excluded.openid`, token, openid)
	return err
}

// GetOpenIDByToken 实现 TokenStore。
func (s *SQLiteStore) GetOpenIDByToken(token string) (string, error) {
	var openid string
	err := s.db.QueryRow(`SELECT openid FROM wechat_user_tokens WHERE token = ?`, token).Scan(&openid)
	if err == sql.ErrNoRows {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return openid, nil
}
