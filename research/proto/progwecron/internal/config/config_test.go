package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCachePathDefault 默认缓存路径落在系统临时目录下（Windows=%TEMP%\wecron_storage、
// Linux=/tmp/wecron_storage），目录可创建（原版盘根 /tmp 在非管理员 Windows 上不可用）。
func TestCachePathDefault(t *testing.T) {
	t.Setenv("WX_TOKEN_CACHE", "")
	got := cachePath()
	exp := filepath.Join(os.TempDir(), "wecron_storage")
	if got != exp {
		t.Errorf("cachePath()=%q want %q", got, exp)
	}
	if filepath.Dir(got) == "" {
		t.Errorf("cachePath() 不应落在空目录")
	}
}

// TestCachePathOverride WX_TOKEN_CACHE 可覆盖默认路径。
func TestCachePathOverride(t *testing.T) {
	t.Setenv("WX_TOKEN_CACHE", filepath.Join(t.TempDir(), "my", "cache"))
	got := cachePath()
	want := os.Getenv("WX_TOKEN_CACHE")
	if got != want {
		t.Errorf("cachePath()=%q want %q（覆盖）", got, want)
	}
}

// TestDefault 默认值：DB 路径、时区、占位 SecretKey。
func TestDefault(t *testing.T) {
	t.Setenv("WECRON_DB_PATH", "")
	t.Setenv("TZ", "")
	t.Setenv("DJ_SECRET_KEY", "")
	t.Setenv("HTTP_HOST", "")
	t.Setenv("DJ_DEBUG", "")
	c := Default()
	if c.DBPath != "wecron.db" {
		t.Errorf("DBPath=%q want wecron.db", c.DBPath)
	}
	if c.TimeZone != TimeZoneDefault {
		t.Errorf("TimeZone=%q want %q", c.TimeZone, TimeZoneDefault)
	}
	if c.SecretKey == "" {
		t.Error("SecretKey 不应为空")
	}
	if c.Debug {
		t.Error("Debug 应为 false")
	}
	if c.CachePath() != cachePath() {
		t.Errorf("CachePath() 应与 cachePath() 一致")
	}
}

// TestDefaultEnv 环境变量驱动 DB 路径与 Debug。
func TestDefaultEnv(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	t.Setenv("WECRON_DB_PATH", db)
	t.Setenv("DJ_DEBUG", "1")
	c := Default()
	if c.DBPath != db {
		t.Errorf("DBPath=%q want %q", c.DBPath, db)
	}
	if !c.Debug {
		t.Error("DJ_DEBUG=1 时 Debug 应为 true")
	}
}
