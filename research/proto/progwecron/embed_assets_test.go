// 验证 go:embed 内嵌的前端资源存在且可读——保证把二进制单独拷到没有
// WeCron/WeCron 目录的机器上也能渲染页面（回归"访问 / 返回 404"的 bug）。
package wecron

import "testing"

func TestEmbeddedAssets(t *testing.T) {
	a := embeddedAssets()
	if a == nil {
		t.Fatal("embeddedAssets() 返回 nil，go:embed 未生效")
	}
	// 前端路由引用的全部模板路径（见 internal/api/index.go / eosram.go）。
	for _, rel := range []string{
		"common/templates/common_index.html",
		"common/templates/under_construction.html",
		"remind/templates/index.html",
		"eosram/templates/eosram/index.html",
	} {
		if !a.Exists(rel) {
			t.Errorf("内嵌模板缺失: %s", rel)
		}
	}
	// 静态资源（remind/static、common/static、eosram/static 各取代表性文件）
	// 与海报素材。注：只读 fs 对带尾斜杠的目录路径按非法路径拒绝，
	// 故用目录内的实际文件断言目录存在。
	for _, rel := range []string{
		"remind/static/css/remind.css",
		"remind/static/js/remind.js",
		"remind/static/tpls/remind_list.html",
		"common/static/css/common_home.css",
		"common/static/img/favicon.jpeg",
		"eosram/static/css/eosram/style.css",
		"eosram/static/js/eosram/app.js",
		"remind/asserts/STHEITI.ttf",
		"remind/asserts/share_post_template.jpg",
		"remind/asserts/ugulu_logo.jpg",
	} {
		if !a.Exists(rel) {
			t.Errorf("内嵌资源缺失: %s", rel)
		}
	}
	body, err := a.Read("common/templates/common_index.html")
	if err != nil || len(body) == 0 {
		t.Fatalf("读取 common_index.html 失败: %v", err)
	}
}
