// 前端资源内嵌：构建期用 go:embed 把 WeCron/WeCron（Django 前端模板/静态/
// 海报素材）整体打进二进制，实现"单文件即运行"。
//
// 之前只依靠磁盘探测：从当前工作目录向上找 WeCron/WeCron，找不到时任何页面
// （/、/reminds/、/eosram/、/static/、海报）都读文件 ENOENT → 404 page not
// found。把 exe 单独拷到别的 Windows 机器上就是这个症状。
//
// 现在：磁盘上的 WeCron/WeCron（相对 cwd）仍优先，便于开发期改模板即时生效；
// 探测不到时回退到这里的 embed FS。注意：构建必须在该目录存在的前提下进行
// （它是本仓库随源码分发的资源树）。
package wecron

import (
	"embed"
	"io/fs"

	"myos/wecron/internal/api"
)

//go:embed all:WeCron/WeCron
var wecronAssets embed.FS

// embeddedAssets 把内嵌资源暴露为 api.AssetSource；fs.Sub 去掉 WeCron/WeCron
// 前缀，使 rel 路径与磁盘版一致（common/templates/common_index.html 等）。
func embeddedAssets() api.AssetSource {
	sub, err := fs.Sub(wecronAssets, "WeCron/WeCron")
	if err != nil {
		return nil
	}
	return api.FSAssetSource(sub)
}
