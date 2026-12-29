// Package config 提供运行时配置，对应 Python 侧 wecron/settings.py 的配置项。
package config

import (
	"os"
	"path/filepath"
)

// Config 聚合 WeCronGo 全部运行配置。
type Config struct {
	// WX 公众号三件套（与 settings.py 一致，均来自环境变量，缺省时用占位值）。
	AppID      string
	AppSecret  string
	SignToken  string
	// HOST_NAME 用于拼接绝对链接（settings.py: os.environ.get('HTTP_HOST', 'http://wecron.betacat.io')）。
	HostName   string
	// TimeZone 默认时区，settings.py: TIME_ZONE = 'Asia/Shanghai'。
	TimeZone   string
	// SecretKey Django SECRET_KEY 的占位；保留用于签名/会话等（对应 DJ_SECRET_KEY 环境变量）。
	SecretKey  string
	// Debug 对应 settings.DEBUG（存在 DJ_DEBUG 环境变量即开启）。
	Debug      bool
	// DBPath SQLite 数据库文件路径（WeCron 用 PostgreSQL；Go 版走 SQLite/内存）。
	DBPath     string
	// WXTokenCachePath access_token 的持久化缓存文件（复刻 wechatpy 的 ShoveStorage 文件存储语义，默认 '/tmp/wecron_storage'）。
	WXTokenCachePath string
}

// TimeZoneDefault Asia/Shanghai，与 settings.TIME_ZONE 一致。
const TimeZoneDefault = "Asia/Shanghai"

// Default 读取环境变量构造默认配置。
func Default() *Config {
	secret := os.Getenv("DJ_SECRET_KEY")
	if secret == "" {
		secret = "wb7dh*#f!x1y_=0d8$i_rgafhy9gpv9jf3^=jasewr^vmmd7)n"
	}
	host := os.Getenv("HTTP_HOST")
	if host == "" {
		host = "http://wecron.betacat.io"
	}
	tz := os.Getenv("TZ")
	if tz == "" {
		tz = TimeZoneDefault
	}
	db := os.Getenv("WECRON_DB_PATH")
	if db == "" {
		db = "wecron.db"
	}
	return &Config{
		AppID:            os.Getenv("WX_APPID"),
		AppSecret:        os.Getenv("WX_APPSECRET"),
		SignToken:        os.Getenv("WX_SIGN_TOKEN"),
		HostName:         host,
		TimeZone:         tz,
		SecretKey:        secret,
		Debug:            os.Getenv("DJ_DEBUG") != "",
		DBPath:           db,
		WXTokenCachePath: cachePath(),
	}
}

// cachePath 复刻 wechat_client.py 的 Shove('file:///tmp/wecron_storage') 文件路径。
// 默认落在系统临时目录下（Windows=%TEMP%\wecron_storage、Linux=/tmp/wecron_storage），
// 语义与 '/tmp/wecron_storage' 一致；映射到非管理员 Windows 用户无法创建的盘根 C:\tmp 之外。
// WX_TOKEN_CACHE 环境变量仍可覆盖。
func cachePath() string {
	p := os.Getenv("WX_TOKEN_CACHE")
	if p == "" {
		p = filepath.Join(os.TempDir(), "wecron_storage")
	}
	return p
}

// CachePath 返回 access_token 缓存路径（可为空以禁用持久化，走内存缓存）。
func (c *Config) CachePath() string {
	return c.WXTokenCachePath
}
