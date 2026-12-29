package api

import (
	"context"
	"sync"
	"time"

	"myos/wecron/internal/wechat"
)

// 复刻 remind/views.py 的 get_qrcode_url()（utils/cache 里的 LRU + 过期装饰器）：
//
//	@lru_cache(maxsize=100, expires=2 天)
//	def get_qrcode_url(scene):
//	    return wechat_client.qrcode.get_url(
//	        wechat_client.qrcode.create({'expire_seconds': 2592000,
//	                                     'action_name': 'QR_STR_SCENE', ...})['ticket'])
// 创建的是 30 天临时二维码；缓存 100 条、有效期 2 天；LRU 淘汰。

const (
	qrCacheMax       = 100
	qrCacheExpire    = 2 * 24 * time.Hour
	qrExpireSeconds  = 2592000 // 30 天临时二维码
)

type qrcodeEntry struct {
	url string
	exp time.Time
}

// qrcodeCache 线程安全的 LRU + 过期缓存。
type qrcodeCache struct {
	client *wechat.Client
	now    func() time.Time
	mu     sync.Mutex
	m      map[string]*qrcodeEntry
	order  []string // LRU 顺序：队首最旧
}

func newQrcodeCache(c *wechat.Client, now func() time.Time) *qrcodeCache {
	if now == nil {
		now = time.Now
	}
	return &qrcodeCache{client: c, now: now, m: make(map[string]*qrcodeEntry)}
}

// url 返回 scene 对应的二维码图片地址；缓存未命中则调用微信接口创建并缓存。
func (q *qrcodeCache) url(ctx context.Context, scene string) (string, error) {
	q.mu.Lock()
	if e, ok := q.m[scene]; ok && !q.now().After(e.exp) {
		q.touch(scene)
		q.mu.Unlock()
		return e.url, nil
	}
	q.mu.Unlock()

	ticket, err := q.client.CreateQrcode(ctx, scene, qrExpireSeconds)
	if err != nil {
		return "", err
	}
	u := wechat.QrcodeURL(ticket.Ticket)

	q.mu.Lock()
	q.set(scene, u)
	q.mu.Unlock()
	return u, nil
}

// 以下方法需在持锁下调用。

// touch 把 scene 移到“最近使用”端。
func (q *qrcodeCache) touch(scene string) {
	for i, k := range q.order {
		if k == scene {
			q.order = append(q.order[:i], q.order[i+1:]...)
			break
		}
	}
	q.order = append(q.order, scene)
}

// set 写入/更新一条，并淘汰过期与 LRU 队首多余条目。
func (q *qrcodeCache) set(scene, u string) {
	if e, ok := q.m[scene]; ok {
		e.url = u
		e.exp = q.now().Add(qrCacheExpire)
		q.touch(scene)
		return
	}
	q.m[scene] = &qrcodeEntry{url: u, exp: q.now().Add(qrCacheExpire)}
	q.order = append(q.order, scene)

	// 先剔除已过期条目，再按 LRU 淘汰到 maxsize。
	fresh := q.order[:0]
	for _, k := range q.order {
		if e, ok := q.m[k]; ok && !q.now().After(e.exp) {
			fresh = append(fresh, k)
		} else {
			delete(q.m, k)
		}
	}
	q.order = fresh
	for len(q.order) > qrCacheMax {
		old := q.order[0]
		q.order = q.order[1:]
		delete(q.m, old)
	}
}
