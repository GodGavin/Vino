package cli

import (
	"context"
	"errors"
)

// defaultMenuJSON 逐字复刻原版 menu.py 的 new_menu：固定文案（含 http:// 前缀的
// 子菜单 URL 与每个按钮的 "sub_button" 键），不随代码调整。
var defaultMenuJSON = map[string]interface{}{
	"button": []interface{}{
		map[string]interface{}{
			"name": "我的提醒",
			"sub_button": []interface{}{
				map[string]interface{}{"url": "http://wecron.betacat.io/reminds/#/settings", "type": "view", "name": "设置", "sub_button": []interface{}{}},
				map[string]interface{}{"url": "http://wecron.betacat.io/reminds/", "type": "view", "name": "所有提醒", "sub_button": []interface{}{}},
				map[string]interface{}{"type": "click", "name": "明天", "key": "time_remind_tomorrow", "sub_button": []interface{}{}},
				map[string]interface{}{"type": "click", "name": "今天", "key": "time_remind_today", "sub_button": []interface{}{}},
			},
		},
		map[string]interface{}{"type": "click", "name": "使用方法", "key": "time_remind_create", "sub_button": []interface{}{}},
		map[string]interface{}{
			"name": "亲友团",
			"sub_button": []interface{}{
				map[string]interface{}{"type": "view", "name": "\U0001F60A意见反馈", "url": "https://www.wjx.top/jq/15914889.aspx"},
				map[string]interface{}{"type": "view", "name": "©源代码", "url": "https://github.com/polyrabbit/WeCron"},
				map[string]interface{}{"type": "view", "name": "📰 Hacker News", "url": "https://hackernews.betacat.io/zh.html?utm_source=wecron"},
				map[string]interface{}{"type": "view", "name": "RaaS", "url": "https://github.com/polyrabbit/WeCron/blob/master/WeCron/remind/static/docs/raas.md"},
				map[string]interface{}{"type": "click", "name": "赞赏", "key": "donate"},
			},
		},
	},
}

// Menu 复刻 menu.py：向公众号提交默认自定义菜单，打印微信回执 JSON
// （json.dumps(..., indent=2, ensure_ascii=False)）。
func (c *CLI) Menu(ctx context.Context) error {
	if c.Client == nil {
		return errors.New("menu 需要配置微信 appid/secret 的 client")
	}
	resp, err := c.Client.CreateMenu(ctx, defaultMenuJSON)
	if err != nil {
		return err
	}
	s, err := jsonPretty(resp)
	if err != nil {
		return err
	}
	c.printfln(c.Stdout, "%s", s)
	return nil
}
