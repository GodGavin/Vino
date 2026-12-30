// Package store 定义数据访问接口（对应 Django ORM），并给出一个并发安全的内存实现。
// 消息处理器/wxhook 只面向该接口，后续任务可替换为 SQLite/PostgreSQL 实现。
package store

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"myos/wecron/internal/model"
)

// ErrNotFound 对象不存在，对应 Django 的 DoesNotExist。
var ErrNotFound = errors.New("not found")

// Store 数据访问总接口。命名对齐 Django 的 Manager API：
// GetXxx = Manager.get / filter(...).first()，SaveXxx = .save()，带 days 的列表查询便于 wxhook 使用。
type Store interface {
	UserStore
	RemindStore
	TokenStore
	EosramStore
}

// TokenStore 认证令牌 → openid 映射（REST API 的 TokenAuthentication 需要，
// 对应 Django rest_framework 的 Token model）。
type TokenStore interface {
	// SetToken 记录 token 对应的用户（重复 token 覆盖）。
	SetToken(token, openid string) error
	// GetOpenIDByToken 按 token 查询 openid，不存在返回 ErrNotFound。
	GetOpenIDByToken(token string) (string, error)
}

// UserStore 用户存储（对应 WechatUser.objects）……
// 注：get_or_fetch 的“fetch”需要调用微信接口，由 wxhook 层组合实现，
// 这里只提供纯持久化语义。
type UserStore interface {
	// GetUser 按 openid 查询，不存在返回 ErrNotFound。
	GetUser(openid string) (*model.WechatUser, error)
	// SaveUser 保存（存在则更新，不存在则创建）。
	SaveUser(u *model.WechatUser) error
	// DeleteUser 删除用户。
	DeleteUser(openid string) error
	// ListUsers 返回全部用户（按 OpenID 升序，保证确定性）。
	// 早安问候、update_user 等需要全量遍历的命令依赖它。
	ListUsers() ([]*model.WechatUser, error)
}

// RemindStore 提醒存储（对应 Remind.objects）。
type RemindStore interface {
	// SaveRemind 保存提醒（存在更删、不存在创建）。
	SaveRemind(r *model.Remind) error
	// GetRemind 按 UUID 查询。
	GetRemind(id string) (*model.Remind, error)
	// DeleteRemind 删除提醒。
	DeleteRemind(id string) error
	// DeleteRemindsOfUser 删除某用户创建的全部提醒（unsubscribe 用）。
	DeleteRemindsOfUser(openid string) error
	// CountCreatedReminds 统计某用户创建的提醒数（unsubscribe 用）。
	CountCreatedReminds(openid string) (int, error)
	// TimeReminds 返回用户创建 + 参与的全部提醒，按 time 升序（对应 get_time_reminds()）。
	TimeReminds(openid string) ([]*model.Remind, error)
	// RemindsCreated 返回用户创建的提醒（按 time 升序）。
	RemindsCreated(openid string) ([]*model.Remind, error)
	// AddParticipant 把 uid 追加到提醒的参与者（对应 Remind.add_participant，仅在
	// 非创建者且尚未参与时追加，成功返回 true）。
	AddParticipant(id, uid string) (bool, error)
	// FirstRemindIDGreaterThan 返回 id 字典序严格大于 prefix 的提醒里最小的一条，
	// 对应 Remind.objects.filter(id__gt=prefix).order_by('id').first()（旧版数字 scene id 兼容）。
	FirstRemindIDGreaterThan(prefix string) (*model.Remind, error)
	// SearchReminds 返回 done=False 且 notify_time 在 [from, to]（含两端）内的提醒，
	// 按 notify_time 升序，对应 scheduler 的 filter(done=False,
	// notify_time__range=(now-grace, now)).order_by('notify_time')。
	SearchReminds(from, to time.Time) ([]*model.Remind, error)
	// NextRemindAfter 返回 done=False 且 notify_time > t 的最近一条，
	// 对应 filter(done=False, notify_time__gt=now-grace).order_by('notify_time').first()；
	// 无匹配返回 ErrNotFound。
	NextRemindAfter(t time.Time) (*model.Remind, error)
	// ListReminds 返回全部提醒（按 ID 升序，保证确定性）。
	// reschedule / sync_history / update_user 全量遍历需要。
	ListReminds() ([]*model.Remind, error)
	// TransferReminds 把 from 用户 ownership 的全部提醒迁给 to，返回迁移条数。
	// 对应原版 sync_history 的 `update time_remind set owner_id=%s where owner_id=%s`：
	// 纯 owner 改写，不经过 normalizeRemind（避免重排重复项等副作用）。
	TransferReminds(from, to string) (int, error)
}

// NewID 生成提醒 UUID（hex 形式，对应 Remind.pk.hex：无连字符、32 个小写十六进制）。
func NewID() string {
	u := uuid.New()
	return strings.ReplaceAll(u.String(), "-", "")
}

// NewTime 构造 UTC 版本的时间（DB 统一存 UTC，对应 Django USE_TZ 存 UTC）。
func NewTime() time.Time { return time.Now().UTC() }

// normalizeRemind 在保存前补齐模型默认值，完整复刻 Django 字段 default 与
// pre_save 信号（update_notify_time）：id 默认新 UUID、create_time 默认 now；
// 然后 reschedule() —— 重复项到期则推进并置 done=False —— 最后无条件重算
// notify_time = time + defer。
func normalizeRemind(r *model.Remind, now time.Time) {
	if r.ID == "" {
		r.ID = NewID()
	}
	if r.CreateTime.IsZero() {
		r.CreateTime = now
	}
	if r.Reschedule(now) {
		r.Done = false
	}
	r.UpdateNotifyTime()
}

// SameDay 判断 t 在 loc 时区下是否属于 date 的那一天（对应 DB 的 time__date=… 语义）。
func SameDay(t, date time.Time, loc *time.Location) bool {
	a := t.In(loc)
	b := date.In(loc)
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}
