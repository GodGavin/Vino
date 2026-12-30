package api

// 本文件复刻 remind/views.py 的 share_post_view 与 remind/share_post.py 的
// 海报绘制管线（draw_post / draw_header / draw_body / draw_footer）：用模板
// 背景 + 圆形头像 + 描述文字 + 公众号二维码（中央贴 logo）合成 PNG 分享图。
//
// PIL 的 ImageDraw.text / textsize / getsize 语义用 golang.org/x/image 的
// font.Drawer（26.6 定点、按基线定位、手动逐行换行）近似：
//   - 单行文本宽度   = 各字形推进和（≈ ImageFont.getsize()[0]）
//   - 行高           = Metrics().Height（≈ getsize 的高度）
//   - 多行 textsize  = max(行宽) 与 n*行高+(n-1)*spacing
// 缩放用 x/image/draw 的 CatmullRom（≈ PIL Image.ANTIALIAS）.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// 海报常量，对应 share_post.py。
const (
	shareFontSize      = 60
	shareLineSpacing   = 20
	shareAvatarSize    = 120
	shareQRSize        = 200
	shareHeaderCenterY = 360 // draw_header 里文本+头像区域的竖直对齐基线
)

// 海报素材相对项目根（WeCron/WeCron）的路径。
const (
	assetShareTemplate = "remind/asserts/share_post_template.jpg"
	assetShareFont     = "remind/asserts/STHEITI.ttf"
	assetFavicon       = "common/static/img/favicon.jpeg"
	assetUguluLogo     = "remind/asserts/ugulu_logo.jpg"
)

// shareOwnerSpecial 触发 ugulu 专属 logo 的专属号 openid。
const shareOwnerSpecial = "owQF1vwl4GxUD8nTsiC0tVBla2H8"

var (
	shareBodyFill  = color.RGBA{0x54, 0x52, 0x55, 0xff} // '#545255'
	shareQuoteFill = color.RGBA{0x37, 0x84, 0xf8, 0xff} // '#3784f8'
	shareWhite     = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

// sharePost 处理 /reminds/api/<pk>/share_post/（函数视图，DRF 不对方法作限制）：
// get_object_or_404 → draw_post → PNG 响应。
func (s *Server) sharePost(w http.ResponseWriter, r *http.Request, pk string) {
	remind, err := s.Store.GetRemind(pk)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, r, err)
		return
	}
	img, err := s.drawPost(r.Context(), remind, s.shareUser(r, remind))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_ = png.Encode(w, img)
}

// shareUser 对应 share_post_view 的 user 取值：会话已认证 → 该用户，
// 否则回退到 remind.owner（用户查不到时用空白用户兜底，避免 500）。
func (s *Server) shareUser(r *http.Request, remind *model.Remind) *model.WechatUser {
	if openid, ok := s.sessionOpenid(r); ok {
		if u, err := s.Store.GetUser(openid); err == nil {
			return u
		}
	}
	u, err := s.Store.GetUser(remind.Owner)
	if err != nil {
		return &model.WechatUser{OpenID: remind.Owner}
	}
	return u
}

// drawPost 复刻 draw_post：模板 + 头像横幅 + 正文 + 二维码页脚。
// 头像下载失败仅告警并兜底（Python 的 try/except），二维码/素材失败即出错。
func (s *Server) drawPost(ctx context.Context, remind *model.Remind, user *model.WechatUser) (image.Image, error) {
	a := s.asset()

	// 模板背景。
	tplSrc, err := func() (image.Image, error) {
		tplBytes, err := a.Read(assetShareTemplate)
		if err != nil {
			return nil, fmt.Errorf("share_post: template: %w", err)
		}
		img, err := jpeg.Decode(bytes.NewReader(tplBytes))
		if err != nil {
			return nil, fmt.Errorf("share_post: template decode: %w", err)
		}
		return img, nil
	}()
	if err != nil {
		return nil, err
	}
	tpl := image.NewRGBA(tplSrc.Bounds())
	draw.Draw(tpl, tpl.Bounds(), tplSrc, image.Point{}, draw.Src)

	face, err := shareFontFace(a)
	if err != nil {
		return nil, err
	}
	defer face.Close()

	// 头像：失败 → 128×128 白底。
	avatar := shareWhiteAvatar()
	if user.HeadImgURL != nil && *user.HeadImgURL != "" {
		if av, err := s.fetchImage(ctx, *user.HeadImgURL); err == nil {
			avatar = av
		} else {
			s.logf("share_post: avatar fallback for %s: %v", user.FullName(), err)
		}
	}

	qrURL, err := s.qrcodes().url(ctx, remind.ID)
	if err != nil {
		return nil, fmt.Errorf("share_post: qrcode: %w", err)
	}
	qr, err := s.fetchImage(ctx, qrURL)
	if err != nil {
		return nil, fmt.Errorf("share_post: qrcode image: %w", err)
	}

	drawHeader(tpl, avatar, user.FullName(), face)
	drawBody(tpl, strings.TrimSpace(remind.Desc), face)
	logoRel := assetFavicon
	if remind.Owner == shareOwnerSpecial {
		logoRel = assetUguluLogo
	}
	if err := drawFooter(tpl, qr, logoRel, a); err != nil {
		return nil, err
	}
	return tpl, nil
}

// shareWhiteAvatar 构造 128×128 白底头像（下载失败时兜底）。
func shareWhiteAvatar() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	draw.Draw(img, img.Bounds(), image.NewUniform(shareWhite), image.Point{}, draw.Src)
	return img
}

// shareFontFace 从素材读取 STHEITI.ttf 并构造 60px 字体（dpi 72 对应点大小）。
func shareFontFace(a AssetSource) (font.Face, error) {
	fontBytes, err := a.Read(assetShareFont)
	if err != nil {
		return nil, fmt.Errorf("share_post: font: %w", err)
	}
	parsed, err := opentype.Parse(fontBytes)
	if err != nil {
		return nil, fmt.Errorf("share_post: font parse: %w", err)
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
		Size:    shareFontSize,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, fmt.Errorf("share_post: font face: %w", err)
	}
	return face, nil
}

// faceTextSize 近似 PIL ImageFont.getsize（单行）：宽度 = 各字形推进和，
// 高度 = 行高（Metrics().Height）。
func faceTextSize(face font.Face, s string) (int, int) {
	w := 0
	for _, r := range s {
		if a, ok := face.GlyphAdvance(r); ok {
			w += a.Ceil()
		}
	}
	return w, face.Metrics().Height.Ceil()
}

// multilineTextSize 近似 PIL ImageDraw.textsize(text, font, spacing)：
// 宽度 = 所有行的最大推进和；高度 = n*行高 + (n-1)*spacing。
func multilineTextSize(face font.Face, text string, spacing int) (int, int) {
	maxW, cur := 0, 0
	lines := 1
	for _, r := range text {
		if r == '\n' {
			if cur > maxW {
				maxW = cur
			}
			cur = 0
			lines++
			continue
		}
		if a, ok := face.GlyphAdvance(r); ok {
			cur += a.Ceil()
		}
	}
	if cur > maxW {
		maxW = cur
	}
	lineH := face.Metrics().Height.Ceil()
	return maxW, lines*lineH + (lines-1)*spacing
}

// drawHeader 复刻 draw_header：头像裁圆形、与 "%s分享的提醒" 白字并排，
// 整体竖直居中对齐 y=360。
func drawHeader(tpl draw.Image, avatar image.Image, uname string, face font.Face) {
	avatar = scaleTo(avatar, shareAvatarSize, shareAvatarSize)
	txt := " " + uname + "分享的提醒"
	txtW, txtH := faceTextSize(face, txt)
	regionW := txtW + shareAvatarSize
	regionH := txtH + shareAvatarSize
	x := (tpl.Bounds().Dx() - regionW) / 2
	y := (shareHeaderCenterY - regionH) / 2

	rect := image.Rect(x, y, x+shareAvatarSize, y+shareAvatarSize)
	pasteMasked(tpl, rect, avatar, circularMask(shareAvatarSize, shareAvatarSize))

	// (avatar_height-txt_height)/2.5（Python3 里的浮点除，Drawer 需基线）。
	textY := y + int(float64(shareAvatarSize-txtH)/2.5)
	textDrawAt(tpl, face, x+shareAvatarSize, textY, txt, color.White)
}

// drawBody 复刻 draw_body：文本限定在容器（宽 0.8*im 宽，高 0.4*im 高）内
// 强换行，超限把末字替换为 '...' 截断；全幅居中后左右补中文引号。
func drawBody(tpl draw.Image, text string, face font.Face) {
	imW, imH := tpl.Bounds().Dx(), tpl.Bounds().Dy()
	fontW, fontH := multilineTextSize(face, text, shareLineSpacing)
	containerW := float64(imW) * 0.8

	// 供收尾引号定位的"最后一行"信息（Python 的作用域跨越 if/else；
	// 非换行分支保留首个字符的高度，换行分支保留循环末值）。
	var lineWidth int
	lineMaxH := 0
	if r := []rune(text); len(r) > 0 {
		_, lineMaxH = faceTextSize(face, string(r[0]))
	}
	var textHeight float64

	if float64(fontW) >= containerW {
		var b strings.Builder
		lineW := 0
		lmh := 0
		if r := []rune(text); len(r) > 0 {
			_, lmh = faceTextSize(face, string(r[0]))
		}
		th := 0.0
		truncated := false
		for _, ch := range text {
			chW, chH := faceTextSize(face, string(ch))
			if chH > lmh {
				lmh = chH
			}
			if float64(lineW+chW) >= containerW || ch == '\n' {
				th += float64(lmh) + shareLineSpacing - 4.5
				if th > float64(imH)*0.4 {
					// text_buf[-1] = '...'：把已追加的最后一字换成三个点。
					rs := []rune(b.String())
					b.Reset()
					b.WriteString(string(rs[:len(rs)-1]) + "...")
					th -= shareLineSpacing
					truncated = true
					break
				}
				if float64(lineW+chW) >= containerW {
					b.WriteRune('\n')
				} else if ch == '\n' {
					chW = 0
				}
				lineW = 0
				lmh = 0
			}
			b.WriteRune(ch)
			lineW += chW
		}
		if !truncated {
			th += float64(lmh)
		}
		text = b.String()
		lineWidth = lineW
		lineMaxH = lmh
		textHeight = th
		fontW, fontH = multilineTextSize(face, text, shareLineSpacing)
	} else {
		lineWidth = fontW
		textHeight = float64(fontH)
	}

	// 居中绘制。
	offX := int((float64(imW) - float64(fontW)) / 2)
	offY := int((float64(imH) - textHeight) / 2)
	drawMultiline(tpl, face, offX, offY, text, shareBodyFill)

	// 装饰引号。
	qW, _ := faceTextSize(face, "“")
	textDrawAt(tpl, face, offX-qW, offY, "“", shareQuoteFill)
	textDrawAt(tpl, face, offX+lineWidth, offY+int(textHeight)-lineMaxH, "”", shareQuoteFill)
}

// drawMultiline 绘制多行文本：第 i 行行顶 y+i*(lineH+spacing)，基准线 =
// 行顶 + Ascent（PIL text 以左上为锚，Drawer 以基线为锚）。
func drawMultiline(dst draw.Image, face font.Face, x, y int, text string, c color.Color) {
	lineH := face.Metrics().Height.Ceil()
	ascent := face.Metrics().Ascent.Ceil()
	d := &font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face}
	curY := y
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			curY += lineH + shareLineSpacing
		}
		d.Dot = fixed.P(x, curY+ascent)
		d.DrawString(line)
	}
}

// textDrawAt 用基线定位画单行文本（x 为左缘，y 为顶缘）。
func textDrawAt(dst draw.Image, face font.Face, x, y int, txt string, c color.Color) {
	d := &font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face}
	d.Dot = fixed.P(x, y+face.Metrics().Ascent.Ceil())
	d.DrawString(txt)
}

// drawFooter 复刻 draw_footer：二维码缩到 200×200、中央贴 50×50 logo、
// 再贴到模板右下（距右 70、距下 40）。
func drawFooter(tpl draw.Image, qr image.Image, logoRel string, a AssetSource) error {
	qrRGBA := scaleTo(qr, shareQRSize, shareQRSize)

	logoBytes, err := a.Read(logoRel)
	if err != nil {
		return fmt.Errorf("share_post: logo %s: %w", logoRel, err)
	}
	logo, _, err := image.Decode(bytes.NewReader(logoBytes))
	if err != nil {
		return fmt.Errorf("share_post: logo decode: %w", err)
	}
	logoSize := shareQRSize / 4
	logo = scaleTo(logo, logoSize, logoSize)
	logoRect := image.Rect(
		(shareQRSize-logoSize)/2, (shareQRSize-logoSize)/2,
		(shareQRSize+logoSize)/2, (shareQRSize+logoSize)/2,
	)
	draw.Draw(qrRGBA, logoRect, logo, image.Point{}, draw.Over)

	imW, imH := tpl.Bounds().Dx(), tpl.Bounds().Dy()
	boxX := imW - shareQRSize - 70
	boxY := imH - shareQRSize - 40
	draw.Draw(tpl, image.Rect(boxX, boxY, boxX+shareQRSize, boxY+shareQRSize), qrRGBA, image.Point{}, draw.Over)
	return nil
}

// scaleTo 用 CatmullRom（≈PIL Image.ANTIALIAS）缩放到 w×h。
func scaleTo(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

// pasteMasked 复刻 PIL Image.paste(im, box, mask)：用遮罩把 src 盖到 dst。
func pasteMasked(dst draw.Image, rect image.Rectangle, src, mask image.Image) {
	draw.DrawMask(dst, rect, src, image.Point{}, mask, image.Point{}, draw.Over)
}

// circularMask 复刻 get_circular_mask：3 倍大的椭圆（全 255）再 CatmullRom
// 缩回目标尺寸，得到抗锯齿的圆形 alpha 遮罩。
func circularMask(w, h int) *image.Alpha {
	bigW, bigH := w*3, h*3
	big := image.NewAlpha(image.Rect(0, 0, bigW, bigH))
	cx, cy := float64(bigW)/2, float64(bigH)/2
	rx, ry := float64(bigW)/2, float64(bigH)/2
	for y := 0; y < bigH; y++ {
		for x := 0; x < bigW; x++ {
			dx := (float64(x) + 0.5 - cx) / rx
			dy := (float64(y) + 0.5 - cy) / ry
			if dx*dx+dy*dy <= 1 {
				big.SetAlpha(x, y, color.Alpha{255})
			}
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(mask, mask.Bounds(), big, big.Bounds(), draw.Src, nil)
	return mask
}

// fetchImage 下载并解码一张图片（头像/二维码）。
func (s *Server) fetchImage(ctx context.Context, u string) (image.Image, error) {
	if u == "" {
		return nil, errors.New("empty image url")
	}
	b, err := s.fetchURL(ctx, u, 0)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return img, nil
}

// fetchURL 下载远端内容：未注入 FetchURL 时用默认客户端，
// maxBytes<=0 时取默认上限（4MiB）。
func (s *Server) fetchURL(ctx context.Context, u string, maxBytes int64) ([]byte, error) {
	if s.FetchURL != nil {
		return s.FetchURL(ctx, u, maxBytes)
	}
	return defaultFetchURL(ctx, u, maxBytes)
}

// defaultFetchURL 带超时与大小上限的 net/http 下载。
func defaultFetchURL(ctx context.Context, u string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 4 << 20 // 4MiB
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c := &http.Client{Timeout: 15 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", u, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}
