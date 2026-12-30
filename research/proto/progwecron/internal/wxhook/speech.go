package wxhook

import (
	"net/url"
	"regexp"
	"strings"

	"myos/wecronplat"
)

// contentDispositionFilename 提取 Content-Disposition 里的 filename=…。
var contentDispositionFilename = regexp.MustCompile(`filename=(.+)`)

// speechToText 对应 speech_to_text()：下载语音媒体 → ffmpeg 转 mp3 →
// 提交微信语音识别 → 拉结果。失败一律返回空串（调用方按识别失败处理）。
func (m *msgHandler) speechToText(mediaID string) string {
	if mediaID == "" {
		return ""
	}
	mediaURL, err := m.h.Client.MediaDownloadURL(m.ctx, mediaID)
	if err != nil {
		m.h.logf("Failed to get media url for %s: %v", mediaID, err)
		return ""
	}
	resp, err := m.h.Client.Get(m.ctx, mediaURL)
	if err != nil {
		m.h.logf("Failed to download media %s: %v", mediaID, err)
		return ""
	}
	if len(resp.Body) == 0 {
		m.h.logf("Failed to download media id %s", mediaID)
		return ""
	}

	fname := "audio.amr"
	if d := resp.Header.Get("Content-Disposition"); d != "" {
		if matches := contentDispositionFilename.FindStringSubmatch(d); len(matches) > 0 {
			fname = strings.Trim(matches[1], `"`)
		}
	}

	// pydub 底层就是 ffmpeg；转失败时退回原始内容。
	mp3Content := resp.Body
	if out := wecronplat.ToMP3(resp.Body); out != nil {
		mp3Content = out
	}

	token, err := m.h.Client.AccessToken(m.ctx)
	if err != nil {
		m.h.logf("Failed to get access token for speech recognition: %v", err)
		return ""
	}
	submitURL := "https://api.weixin.qq.com/cgi-bin/media/voice/addvoicetorecofortext?access_token=" +
		url.QueryEscape(token) + "&format=mp3&voice_id=" + url.QueryEscape(mediaID)
	if _, err := m.h.Client.PostMultipart(m.ctx, submitURL, map[string][]byte{fname: mp3Content}, nil); err != nil {
		m.h.logf("Failed to submit media id %s: %v", mediaID, err)
		return ""
	}
	textURL := "https://api.weixin.qq.com/cgi-bin/media/voice/queryrecoresultfortext?access_token=" +
		url.QueryEscape(token) + "&voice_id=" + url.QueryEscape(mediaID) + "&lang=zh_CN"
	result, err := m.h.Client.Post(m.ctx, textURL)
	if err != nil {
		m.h.logf("Failed to query reco result for %s: %v", mediaID, err)
		return ""
	}
	m.h.logf("Speech to text result: %q", result["result"])
	if s, ok := result["result"].(string); ok {
		return s
	}
	return ""
}
