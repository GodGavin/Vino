// 任务 #7：eosram 价格提醒子系统的领域模型，对应 Django 应用
// WeCron/WeCron/eosram/models 的 Profile / PriceThresholdChange /
// PricePercentageChange / PriceHistory。
package model

import (
	"math/rand/v2"
	"time"
)

// eosram 模型常量（对应 eosram/models/profile.py 的 RATIO / INVITE_REWARD）。
const (
	EosRATIO        = 1.0 / 500.0
	EosInviteReward = 10
)

// Profile 默认 reward（对应 CharField 之后的 IntegerField(default=20)）。
const EosProfileDefaultReward = 20

// eosramMemoAlphabet 对应 checkPrice.py 复用的 random_string(16)（字母表同 API 侧）。
var eosramMemoAlphabet = []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")

// generateEosMemo 对应 Profile 的 generate_memo()：随机 16 位字符串主键。
func generateEosMemo() string {
	b := make([]rune, 16)
	for i := range b {
		b[i] = eosramMemoAlphabet[rand.IntN(len(eosramMemoAlphabet))]
	}
	return string(b)
}

// EosramProfile 对应 eosram/models/profile.py 的 Profile，表 eosram_price_profile。
// Memo 为主键（default=generate_memo），其它字段均可为空/默认值。
type EosramProfile struct {
	Memo       string
	OwnerID    string     // owner_id（CharField null=True）
	Ref        *string    // ref（null=True）
	Reward     int        // 默认 20
	Recharge   float64    // 默认 0（EOS）
	Used       int        // 默认 0（已用提醒次数）
	LastUpdate time.Time  // 默认 now
	EosAccount *string    // eos_account（null=True，用于充值对账）
}

// GenerateMemo 用默认生成器填充主键（与 Python default=generate_memo 一致）。
func (p *EosramProfile) GenerateMemo() {
	p.Memo = generateEosMemo()
}

// HasQuota 复刻 Profile.has_quota()：used - reward < recharge / RATIO。
// recharge/RATIO = recharge*500，即每充 0.1 EOS 得 50 次提醒额度。
func (p *EosramProfile) HasQuota() bool {
	return float64(p.Used)-float64(p.Reward) < p.Recharge/EosRATIO
}

// AvailableQuota 复刻 Profile.available_quota()：剩余可用提醒次数（浮点）。
func (p *EosramProfile) AvailableQuota() float64 {
	return p.Recharge/EosRATIO + float64(p.Reward) - float64(p.Used)
}

// PriceThresholdChange 对应 eosram/models/threshold.py 的 PriceThresholdChange，
// 表 eosram_price_threshold_change。id 主键 UUID hex；ordering=["-threshold"]。
type PriceThresholdChange struct {
	ID        string
	Done      bool
	Threshold *float64 // threshold__isnull=False 的告警查询依赖该指针
	Increase  bool
	Owner     string // FK → openid，related_name='threshold_change'
}

// PricePercentageChange 对应 eosram/models/percent.py，
// 表 eosram_price_percent_change；比 threshold 多一个 period（分钟，默认 60）。
type PricePercentageChange struct {
	ID        string
	Done      bool
	Threshold *float64
	Increase  bool
	Owner     string
	Period    int // 默认 60（秒级窗口，checkPrice 里以分钟计）
}

// PriceHistory 对应 eosram/models/price_history.py 的 PriceHistory，
// 表 eosram_price_history；ordering=["time"]，只保留最近 2 小时。
type PriceHistory struct {
	Time  time.Time
	Price float64
}
