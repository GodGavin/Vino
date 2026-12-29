package wechat

// FileTokenStore 实现 TokenStore：把 access_token 缓存到单文件 JSON，
// 进程重启/多次运行间一致（对应 wechatpy 的 ShoveStorage 文件存储语义）。
//
// 磁盘格式：{"token":"..","expires_at":<unix 秒>}。expires_at 用绝对时间，
// 与 Django 会话/Shove 的文件缓存一致：本机单实例场景下，写入用“临时文件 +
// os.Rename 原子替换”，读取方永远看到完整旧值或完整新值；跨进程仅容忍最后写者胜，
// 不引入文件锁（测试与单实例部署足够）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type fileTokenData struct {
	Token     string `json:"token"`
	// ExpiresAt 为 unix 秒（截去纳秒）。AccessToken 的 5 秒缓冲远大于亚秒误差，
	// 接 nil 秒不影响过期判断；整数秒避免浮点往返精度问题。
	ExpiresAt int64 `json:"expires_at"`
}

// FileTokenStore 文件版 TokenStore。
type FileTokenStore struct {
	path string
	mu   sync.Mutex // 序列化本进程内的写入（临时文件 + rename）
}

// NewFileTokenStore 构造文件缓存。path 为空时读写均无副作用（退化内存行为）。
func NewFileTokenStore(path string) *FileTokenStore {
	return &FileTokenStore{path: path}
}

// Get 实现 TokenStore：文件缺失/损坏/空 token 返回 (token="", expiresAt=零值, ok=false)，
// 不 panic；有效期判断交给 AccessToken（client.go:125 的 5 秒缓冲）。
func (s *FileTokenStore) Get() (string, time.Time, bool) {
	if s.path == "" {
		return "", time.Time{}, false
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return "", time.Time{}, false
	}
	var d fileTokenData
	if json.Unmarshal(data, &d) != nil || d.Token == "" {
		return "", time.Time{}, false
	}
	return d.Token, time.Unix(d.ExpiresAt, 0), true
}

// Set 实现 TokenStore：先写临时文件再原子替换，避免写一半被读。
func (s *FileTokenStore) Set(token string, expiresAt time.Time) {
	if s.path == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(fileTokenData{Token: token, ExpiresAt: expiresAt.Unix()})
	if err != nil {
		return
	}
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return
		}
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}
