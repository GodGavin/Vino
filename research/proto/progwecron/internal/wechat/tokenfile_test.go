package wechat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestFileTokenStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens", "wecron_storage")
	s := NewFileTokenStore(path)

	// 未写入时 Get 返回 ok=false。
	if tok, exp, ok := s.Get(); ok || tok != "" || !exp.IsZero() {
		t.Errorf("未写入时 Get=(%q,%v,%v) want (\"\",零值,false)", tok, exp, ok)
	}

	exp := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	s.Set("abc123", exp)

	tok, gotExp, ok := s.Get()
	if !ok || tok != "abc123" || !gotExp.Equal(exp) {
		t.Fatalf("Set 后 Get=(%q,%v,%v), want (abc123,%v,true)", tok, gotExp, ok, exp)
	}

	// 新实例（模拟重启）从同一文件回读一致。
	s2 := NewFileTokenStore(path)
	tok2, exp2, ok2 := s2.Get()
	if !ok2 || tok2 != "abc123" || !exp2.Equal(exp) {
		t.Errorf("重启后 Get=(%q,%v,%v) 应一致", tok2, exp2, ok2)
	}
	// 文件内容为可解析 JSON。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取缓存文件: %v", err)
	}
	var d map[string]interface{}
	if json.Unmarshal(raw, &d) != nil {
		t.Errorf("缓存文件不是合法 JSON: %s", raw)
	}
}

func TestFileTokenStoreCorrupt(t *testing.T) {
	dir := t.TempDir()
	// 损坏内容。
	path := filepath.Join(dir, "bad")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewFileTokenStore(path)
	tok, _, ok := s.Get()
	if ok || tok != "" {
		t.Errorf("损坏文件 Get 应 (\"\",false), got (%q,%v)", tok, ok)
	}

	// 空 token。
	path2 := filepath.Join(dir, "empty")
	if err := os.WriteFile(path2, []byte(`{"token":"","expires_at":999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := NewFileTokenStore(path2)
	if tok, _, ok := s2.Get(); ok || tok != "" {
		t.Errorf("空 token 文件 Get 应 (\"\",false), got (%q,%v)", tok, ok)
	}

	// 空路径：读写无副作用。
	s3 := NewFileTokenStore("")
	s3.Set("x", time.Now())
	if tok, _, ok := s3.Get(); ok || tok != "" {
		t.Errorf("空路径 Get 应 ok=false, got (%q,%v)", tok, ok)
	}
}

func TestFileTokenStoreConcurrentSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conc")
	s := NewFileTokenStore(path)

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.Set("token-"+string(rune('a'+i)), time.Unix(int64(2000000000+i), 0))
		}(i)
	}
	wg.Wait()

	// 并发写后文件仍是合法 JSON。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读缓存文件: %v", err)
	}
	var d fileTokenData
	if json.Unmarshal(raw, &d) != nil || d.Token == "" || d.ExpiresAt == 0 {
		t.Fatalf("并发写后文件损坏: %s", raw)
	}
	// Get 返回其中一个完整快照。
	tok, exp, ok := s.Get()
	if !ok || tok == "" || exp.IsZero() {
		t.Errorf("并发写后 Get 应返回完整值, got (%q,%v,%v)", tok, exp, ok)
	}
}
