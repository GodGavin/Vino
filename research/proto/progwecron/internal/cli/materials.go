package cli

import (
	"context"
	"errors"
)

// Materials 复刻 wx_material.py：拉取公众号 image 类永久素材清单并打印
// {"total_count","item_count","item":[...]} JSON（indent=2, ensure_ascii=False）。
// 原版单页 batchget 只返回一页；这里复用自动分页的 BatchGetMaterial，
// item_count 取实际累计条数。
func (c *CLI) Materials(ctx context.Context) error {
	if c.Client == nil {
		return errors.New("materials 需要配置微信 appid/secret 的 client")
	}
	res, err := c.Client.BatchGetMaterial(ctx, "image")
	if err != nil {
		return err
	}
	out := map[string]interface{}{
		"total_count": res.TotalCount,
		"item_count":  len(res.Items),
		"item":        res.Items,
	}
	s, err := jsonPretty(out)
	if err != nil {
		return err
	}
	c.printfln(c.Stdout, "%s", s)
	return nil
}
