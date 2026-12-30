// Package cli 实现全部运维子命令，复刻原版 Django management commands：
// menu（菜单）、materials（素材）、sync_history（老账号迁移）、update_user（订阅对账）、
// reschedule（补调度）。全部依赖（store/client/stdio/时钟/随机源）通过 CLI 结构注入，可测。
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"time"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
	"myos/wecron/internal/wechat"
)

// defaultTimezone 与 WeCron settings.TIME_ZONE 一致。
const defaultTimezone = "Asia/Shanghai"

// CLI 携带各子命令的依赖注入。字段可直接改；Now/Rand 为 nil 时用运行时默认值。
type CLI struct {
	Store  store.Store
	Client *wechat.Client
	Stdout io.Writer
	Stderr io.Writer

	// Now 注入“当前时刻”（默认 time.Now().UTC()）。
	Now func() time.Time
	// Rand 注入随机源（update_user 抽样用；nil 时以时间种一个）。
	Rand *rand.Rand
	// DefaultTZ 业务默认时区（与 handler/scheduler 保持一致）。
	DefaultTZ string
	// LoadLocation 时区解析钩子（失败回退 UTC）。
	LoadLocation func(string) (*time.Location, error)
}

// now 返回注入的“当前时刻”（UTC），无注入则真实时间。
func (c *CLI) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// rng 返回可注入的随机源；nil 时以当前时间种一个（每次调用不重用，保证确定性兜底）。
func (c *CLI) rng() *rand.Rand {
	if c.Rand == nil {
		c.Rand = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return c.Rand
}

// loadLoc 解析时区，失败回退 UTC。
func (c *CLI) loadLoc(name string) *time.Location {
	if name == "" {
		name = c.DefaultTZ
	}
	if name == "" {
		name = defaultTimezone
	}
	if c.LoadLocation != nil {
		if loc, err := c.LoadLocation(name); err == nil {
			return loc
		}
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

func (c *CLI) printf(w io.Writer, format string, args ...interface{}) {
	if w == nil {
		return
	}
	fmt.Fprintf(w, format, args...)
}

func (c *CLI) printfln(w io.Writer, format string, args ...interface{}) {
	c.printf(w, format+"\n", args...)
}

// jsonPretty 复刻 json.dumps(..., indent=2, ensure_ascii=False)：缩进 2、
// 不转义非 ASCII、也不转义 HTML（SetEscapeHTML(false)）。
func jsonPretty(v interface{}) (string, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// Reschedule 复刻 missing_reschedule.py：对 notify_time 属于 judgeDay
// （默认今天，可传 YYYY-MM-DD）的提醒调用 Reschedule；推进成功则置
// done=False 并保存，最终打印 "Reschedule done"。
func (c *CLI) Reschedule(ctx context.Context, args []string) error {
	judgeDay := c.now()
	if len(args) > 0 {
		d, err := time.Parse("2006-01-02", args[0])
		if err != nil {
			return fmt.Errorf("invalid date %q, want YYYY-MM-DD", args[0])
		}
		judgeDay = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	}
	reminds, err := c.Store.ListReminds()
	if err != nil {
		return err
	}
	lc := c.loadLoc(c.DefaultTZ)
	for _, r := range reminds {
		if r.NotifyTime == nil || !store.SameDay(*r.NotifyTime, judgeDay, lc) {
			continue
		}
		if r.Reschedule(c.now()) {
			r.Done = false
			c.printfln(c.Stdout, "%s", c.describeRemind(r, lc))
			if err := c.Store.SaveRemind(r); err != nil {
				return err
			}
		}
	}
	c.printfln(c.Stdout, "Reschedule done")
	return nil
}

// describeRemind 复刻 Remind.__unicode__ 的 “%s: %s (%s)” 摘要行
// （owner.get_full_name, desc or event, local_time_string）。格式串逐字复刻
// 原版 `'Y\n\j G:i:s'`（含字面反斜杠 j，Python/Django 原样透传，这里同样透传）。
func (c *CLI) describeRemind(r *model.Remind, loc *time.Location) string {
	name := r.Owner
	if u, err := c.Store.GetUser(r.Owner); err == nil {
		name = u.FullName()
	}
	title := r.Desc
	if title == "" {
		title = r.Event
	}
	if title == "" {
		title = "提醒"
	}
	return fmt.Sprintf("%s: %s (%s)", name, title, r.LocalTimeString(loc, c.now(), "Y\n\\j G:i:s"))
}
