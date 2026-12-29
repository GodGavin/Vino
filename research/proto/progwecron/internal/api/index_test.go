package api

// 任务 #6 前端资源与分享海报的端到端测试：
//
//   - TestHomeIndex / TestUnderConstruction / TestRemindsIndexSpa /
//     TestStaticServe：模板渲染（renderDjangoTemplate）与静态资源服务
//   - TestMediaProxy：微信临时素材代理
//   - TestSharePost：分享海报 PNG 管线（绘制不含崩溃，尺寸与模板一致）
//
// 素材用 mapAssets 注入内存版（模板/字体/logo 全部自作的小图或内嵌
// goregular 字体），远端图片（头像/二维码）经 Server.FetchURL 注入返回
// 小 PNG，全程无真实网络。

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"myos/wecron/internal/model"
	"myos/wecron/internal/wechat"
)

// testImageBytes 生成 w×h 的测试图片（tmp 内 mimeType: jpeg/png）。
func testImageBytes(t *testing.T, w, h int, mimeType string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 13), uint8(y * 17), 120, 255})
		}
	}
	var b bytes.Buffer
	if mimeType == "png" {
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

// testAssets 组装后端渲染所需的最小资源集（海报模板 620×800）。
func testAssets(t *testing.T) mapAssets {
	t.Helper()
	a := mapAssets{}
	a["common/templates/common_index.html"] = []byte(
		"{% load staticfiles %}\n" +
			"<html><link rel=\"stylesheet\" href=\"{% static \"css/home.css\" %}\"><h1>WeCron 首页</h1></html>")
	a["common/templates/under_construction.html"] = []byte("<h1>建设中</h1>")
	a["remind/templates/index.html"] = []byte(`<script>
var userID = "{{ request.user.pk }}";
wx.config({ appId: '{{ appId }}', timestamp: {{ timestamp }},
  nonceStr: '{{ nonce_str }}', signature: '{{ signature }}' });
</script>`)
	a["remind/static/js/site.js"] = []byte("console.log('site');")
	a["remind/asserts/share_post_template.jpg"] = testImageBytes(t, 620, 800, "jpeg")
	a["remind/asserts/STHEITI.ttf"] = goregular.TTF
	a["common/static/img/favicon.jpeg"] = testImageBytes(t, 64, 64, "jpeg")
	a["remind/asserts/ugulu_logo.jpg"] = testImageBytes(t, 64, 64, "jpeg")
	return a
}

// testFetcher 返回一个统计调用 URL 的 FetchURL 注入函数（必返回 PNG）。
func testFetcher(t *testing.T) (func(context.Context, string, int64) ([]byte, error), *[]string) {
	var urls []string
	f := func(ctx context.Context, u string, maxBytes int64) ([]byte, error) {
		urls = append(urls, u)
		if strings.Contains(u, "broken") {
			return nil, errors.New("fetch boom")
		}
		return testImageBytes(t, 64, 64, "png"), nil
	}
	return f, &urls
}

func TestHomeIndex(t *testing.T) {
	s, _, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	code, _, body := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if !strings.Contains(body, "/static/css/home.css") {
		t.Errorf("static 标签应渲染成 /static 路径，实际 %s", body)
	}
	if !strings.Contains(body, "WeCron 首页") {
		t.Errorf("模板内容缺失：%s", body)
	}
	if strings.Contains(body, "{%") {
		t.Errorf("模板标签未渲染：%s", body)
	}
}

func TestUnderConstruction(t *testing.T) {
	s, _, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	// Django 正则 ^under_construction$ 无结尾斜杠，两种写法都要可用。
	for _, path := range []string{"/under_construction", "/under_construction/"} {
		code, _, body := do(t, s.Handler(), http.MethodGet, "http://wecron.betacat.io"+path, "", nil)
		if code != http.StatusOK {
			t.Errorf("%s 期望 200，实际 %d", path, code)
		}
		if !strings.Contains(body, "建设中") {
			t.Errorf("%s 内容缺失：%s", path, body)
		}
	}
}

func TestRemindsIndexSpa(t *testing.T) {
	s, st, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	h := s.Handler()
	code, _, body := do(t, h, http.MethodGet, "http://wecron.betacat.io/reminds/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if !strings.Contains(body, "appId: 'wxb000'") {
		t.Errorf("appId 未渲染：%s", body)
	}
	m := regexp.MustCompile(`nonceStr: '([^']+)'`).FindStringSubmatch(body)
	if len(m) != 2 || len(m[1]) != 32 {
		t.Fatalf("nonceStr 应为 32 位随机串，实际 %v", m)
	}
	ts := strconv.FormatInt(fixedNow().Unix(), 10)
	if !strings.Contains(body, "timestamp: "+ts) {
		t.Errorf("timestamp 期望 %s，实际 %s", ts, body)
	}
	// 签名：ticket=JSAPI_TICKET + nonce + ts + fullURL（Host 来自 Server.Host）。
	sig := wechat.JsapiSignature("JSAPI_TICKET", m[1], ts, "http://wecron.betacat.io/reminds/")
	if !strings.Contains(body, "signature: '"+sig+"'") {
		t.Errorf("signature 期望 %s，实际 %s", sig, body)
	}
	if !strings.Contains(body, `var userID = "";`) {
		t.Errorf("匿名用户 userID 应为空串：%s", body)
	}
	// 已登录会话 → {{ request.user.pk }} = openid。
	seedUser(st, "user-openid", nil)
	ck := s.authedCookie("user-openid")
	code, _, body = do(t, h, http.MethodGet, "http://wecron.betacat.io/reminds/", "", ck)
	if code != http.StatusOK {
		t.Fatalf("带 cookie 期望 200，实际 %d", code)
	}
	if !strings.Contains(body, `var userID = "user-openid";`) {
		t.Errorf("已登录 userID 应渲染 openid：%s", body)
	}
}

func TestStaticServe(t *testing.T) {
	s, _, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	code, _, body := do(t, s.Handler(), http.MethodGet,
		"http://wecron.betacat.io/static/js/site.js", "", nil)
	if code != http.StatusOK {
		t.Fatalf("静态资源期望 200，实际 %d", code)
	}
	if !strings.Contains(body, "console.log") {
		t.Errorf("静态内容缺失：%s", body)
	}
	code, _, _ = do(t, s.Handler(), http.MethodGet,
		"http://wecron.betacat.io/static/no-such-file.js", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("缺失静态资源期望 404，实际 %d", code)
	}
}

func TestMediaProxy(t *testing.T) {
	s, _, _, _ := newAPI(t)
	code, hdr, body := do(t, s.Handler(), http.MethodGet,
		"http://wecron.betacat.io/reminds/media/media_id_123", "", nil)
	if code != http.StatusOK {
		t.Fatalf("media 转发期望 200，实际 %d", code)
	}
	if !strings.Contains(body, "fake-media-bytes") {
		t.Errorf("media body 未转发：%q", body)
	}
	if ct := hdr.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q，期望 image/jpeg", ct)
	}
	// 微信返回 JSON 错误 → 404（对应 WeChatClientException→Http404）。
	code, _, _ = do(t, s.Handler(), http.MethodGet,
		"http://wecron.betacat.io/reminds/media/missing", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("缺失 media 期望 404，实际 %d", code)
	}
}

func TestSharePost(t *testing.T) {
	s, st, _, _ := newAPI(t,
		func(s *Server) { s.Assets = testAssets(t) },
	)
	fetch, urls := testFetcher(t)
	s.FetchURL = fetch
	h := s.Handler()

	seedUser(st, "user-openid", func(u *model.WechatUser) {
		u.HeadImgURL = strPtr("http://cdn.example.com/avatar.jpg")
	})
	r := seedRemind(st, func(r *model.Remind) {
		r.Owner = "user-openid"
		r.Desc = strings.Repeat("记得买牛奶和鸡蛋，还有水果 ", 20)
	})

	code, hdr, body := do(t, h, http.MethodGet,
		"http://wecron.betacat.io/reminds/api/"+r.ID+"/share_post/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("share_post 期望 200，实际 %d", code)
	}
	if ct := hdr.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q，期望 image/png", ct)
	}
	if !strings.HasPrefix(body, "\x89PNG\r\n\x1a\n") {
		t.Fatalf("响应不是 PNG：%q", body[:8])
	}
	img, format, err := image.Decode(bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("PNG 解码失败：%v", err)
	}
	if format != "png" {
		t.Errorf("格式 = %s，期望 png", format)
	}
	if w, hh := img.Bounds().Dx(), img.Bounds().Dy(); w != 620 || hh != 800 {
		t.Errorf("海报尺寸 = %dx%d，期望 620x800（模板尺寸）", w, hh)
	}

	// 头像与二维码应各被下载一次以上。
	var sawAvatar, sawQR bool
	for _, u := range *urls {
		if strings.Contains(u, "cdn.example.com") {
			sawAvatar = true
		}
		if strings.Contains(u, "mp.weixin.qq.com") {
			sawQR = true
		}
	}
	if !sawAvatar {
		t.Errorf("未下载头像，实际 URL：%v", *urls)
	}
	if !sawQR {
		t.Errorf("未下载二维码，实际 URL：%v", *urls)
	}
}

func TestSharePostAssortedOwners(t *testing.T) {
	s, st, _, _ := newAPI(t, func(s *Server) { s.Assets = testAssets(t) })
	fetch, _ := testFetcher(t)
	s.FetchURL = fetch
	h := s.Handler()

	// 专属号触发 ugulu logo 分支，仍应正常出图。
	r := seedRemind(st, func(r *model.Remind) {
		r.Owner = shareOwnerSpecial
		r.Desc = "专属测试"
	})
	code, _, body := do(t, h, http.MethodGet,
		"http://wecron.betacat.io/reminds/api/"+r.ID+"/share_post/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("专属号 share_post 期望 200，实际 %d：%s", code, body)
	}

	// 不存在 → 404。
	missing := strings.Repeat("a", 32)
	code, _, _ = do(t, h, http.MethodGet,
		"http://wecron.betacat.io/reminds/api/"+missing+"/share_post/", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("未知提醒 share_post 期望 404，实际 %d", code)
	}
}
