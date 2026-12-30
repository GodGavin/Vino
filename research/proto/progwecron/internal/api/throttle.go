package api

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// 本文件复刻 rest_framework.throttling（DRF 3.6.4）的
// SimpleRateThrottle / ScopedRateThrottle / UserRateThrottle / get_ident，
// 逐行对齐语义：
//
//	缓存键：throttle_%(scope)s_%(ident)s；history 时间戳数组“最新在前”
//	  （insert(0)），数组末尾即最旧记录。
//	allow_request：
//	  while self.history and self.history[-1] <= now - duration: pop()
//	  if len(history) >= num_requests: return False   # 拒绝，本次不写入
//	  history.insert(0, now); cache.set(...); return True
//	wait()：remaining = duration-(now-history[-1])（无记录则为 duration）；
//	  available = num_requests-len(history)+1；available<=0 返回 None（不设
//	  Retry-After）；否则 remaining/available。
//	ScopedRateThrottle：初始化只 pass；请求时若 view.throttle_scope 为空则直接
//	  放行，否则用 scope 对应的 rate 构造再走 super().allow_request。
//	UserRateThrottle：scope='user'，rate 初始化即定死（'1000/day'），每请求生效。
//	APIView.check_throttles 是 first-denial-wins：依次执行各 throttle，第一个拒绝
//	  即抛出 Throttled（不聚合、不取 max(waits)）。

// throttleCache 节流命中记录缓存（键 → 时间戳列表，最新在前）。
type throttleCache interface {
	Get(key string) []float64
	Set(key string, history []float64)
}

// memoryThrottleCache 进程内缓存，对应默认的 LocMemCache。
type memoryThrottleCache struct {
	mu sync.Mutex
	m  map[string][]float64
}

func newMemoryThrottleCache() *memoryThrottleCache {
	return &memoryThrottleCache{m: make(map[string][]float64)}
}

func (c *memoryThrottleCache) Get(key string) []float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]float64(nil), c.m[key]...)
}

func (c *memoryThrottleCache) Set(key string, history []float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key] = append([]float64(nil), history...)
}

// rateThrottle 对应 SimpleRateThrottle。
type rateThrottle struct {
	scope        string
	rate         string
	settings     string // rate 解析结果：num_requests / duration(秒)
	numRequests  int
	duration     int // 秒

	key     string
	history []float64
	now     float64
}

// newRateThrottle 对应 SimpleRateThrottle.__init__（含 parse_rate）。
// rate 为空或无法解析时 numRequests=0、duration=0 → 恒放行。
func newRateThrottle(scope, rate string) *rateThrottle {
	t := &rateThrottle{scope: scope, rate: rate}
	t.numRequests, t.duration = parseRate(rate)
	return t
}

// parseRate 对应 parse_rate：'num/period'；period 取首字符映射 s/m/h/d → 秒。
func parseRate(rate string) (int, int) {
	if rate == "" {
		return 0, 0
	}
	parts := strings.Split(rate, "/")
	if len(parts) != 2 {
		return 0, 0
	}
	num, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || num <= 0 {
		return 0, 0
	}
	unit := strings.TrimSpace(parts[1])
	if unit == "" {
		return 0, 0
	}
	durations := map[byte]int{'s': 1, 'm': 60, 'h': 3600, 'd': 86400}
	d, ok := durations[unit[0]]
	if !ok {
		return 0, 0
	}
	return num, d
}

// allow 对应 SimpleRateThrottle.allow_request(request, view) 的实际逻辑；
// key 由调用方拼好（'' 表示无迹可查，恒放行）。返回 (是否放行, 建议 Retry-After 秒)。
func (t *rateThrottle) allow(cache throttleCache, timer func() float64, key string) (bool, float64) {
	if key == "" || t.numRequests <= 0 {
		return true, 0
	}
	t.key = key
	history := cache.Get(key)
	t.now = timer()
	// while self.history and self.history[-1] <= self.now - self.duration: pop()
	for len(history) > 0 && history[len(history)-1] <= t.now-float64(t.duration) {
		history = history[:len(history)-1]
	}
	t.history = history
	if len(history) >= t.numRequests {
		return false, t.wait()
	}
	// history.insert(0, now); cache.set(key, history, duration)
	cache.Set(key, append([]float64{t.now}, history...))
	return true, 0
}

// wait 对应 SimpleRateThrottle.wait()；返回 -1 表示 None（不设置 Retry-After）。
func (t *rateThrottle) wait() float64 {
	remaining := float64(t.duration)
	if len(t.history) > 0 {
		remaining = float64(t.duration) - (t.now - t.history[len(t.history)-1])
	}
	available := t.numRequests - len(t.history) + 1
	if available <= 0 {
		return -1
	}
	return remaining / float64(available)
}

// throttleManager 持有共享缓存与时钟，并实现 APIView.check_throttles 的顺序与聚合。
type throttleManager struct {
	cache throttleCache
	timer func() float64
}

func newThrottleManager(now func() time.Time) *throttleManager {
	m := &throttleManager{cache: newMemoryThrottleCache()}
	m.timer = func() float64 {
		n := time.Now
		if now != nil {
			n = now
		}
		return float64(n().UnixNano()) / 1e9
	}
	return m
}

// check 对应 APIView.initial 里的 check_throttles（first-denial-wins）：
// 依次执行 ScopedRateThrottle（scope 非空时）与 UserRateThrottle，第一个拒绝即
// 返回 (false, wait)，不再执行后续 throttle、也不聚合。
// 返回 (放行?, wait)；wait 为 -1 表示 None（调用方不设 Retry-After）。
func (m *throttleManager) check(scope, ident, scopedRate, userRate string) (bool, float64) {
	// ScopedRateThrottle：scope 未设直接放行。
	if scope != "" {
		rate := scopedRate
		if rate == "" {
			rate = "20/hour"
		}
		th := newRateThrottle(scope, rate)
		if ok, wait := th.allow(m.cache, m.timer, "throttle_"+scope+"_"+ident); !ok {
			return false, wait
		}
	}
	// UserRateThrottle 作用于每个请求。
	if userRate != "" {
		th := newRateThrottle("user", userRate)
		if ok, wait := th.allow(m.cache, m.timer, "throttle_user_"+ident); !ok {
			return false, wait
		}
	}
	return true, 0
}
