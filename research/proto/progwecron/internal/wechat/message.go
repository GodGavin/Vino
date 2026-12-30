package wechat

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Message 对应 wechatpy.parse_message 解析出的消息对象。
// 字段与 wechatpy 常用属性对齐（source/target/type/id/media_id/event 等）。
type Message struct {
	Type        string // 微信 MsgType 的小写形式：text/voice/event/...
	Source      string // FromUserName
	Target      string // ToUserName
	CreateTime  int64
	MsgID       string
	Content     string
	MediaID     string
	Format      string
	Recognition string // 语音识别文本（开启后微信附带）
	PicURL      string
	ThumbMediaID string
	LocationX   string
	LocationY   string
	Scale       string
	Label       string
	Title       string
	Description string
	URL         string
	Event       string // SUBSCRIBE/SCAN/UNSUBSCRIBE/LOCATION/CLICK/...
	EventKey    string // 事件 KEY（CLICK 菜单 key / 二维码事件 qrscene_XXX）
	Ticket      string
	Latitude    string
	Longitude   string
	Precision   string
	// Raw 完整的第一层 XML 字段（对应 wechatpy message._data，便于调试输出）。
	Raw map[string]string
}

// parseMessage 解析微信推送的 XML（对应 wechatpy.parse_message）。
func ParseMessage(xmlStr string) (*Message, error) {
	data := map[string]string{}
	dec := xml.NewDecoder(strings.NewReader(xmlStr))
	var cur string
	for {
		tok, err := dec.Token()
		if err != nil {
			break // io.EOF 或其它错误都结束（wechatpy 对不合法 XML 抛异常）
		}
		switch t := tok.(type) {
		case xml.StartElement:
			cur = t.Name.Local
		case xml.CharData:
			if cur != "" {
				data[cur] += string(t)
			}
		case xml.EndElement:
			if t.Name.Local == cur {
				cur = ""
			}
		}
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("empty wechat message")
	}
	m := &Message{
		Type:        strings.ToLower(strings.TrimSpace(data["MsgType"])),
		Source:      data["FromUserName"],
		Target:      data["ToUserName"],
		CreateTime:  atoi(data["CreateTime"]),
		MsgID:       data["MsgId"],
		Content:     strings.TrimSpace(data["Content"]),
		MediaID:     data["MediaId"],
		Format:      data["Format"],
		Recognition: strings.TrimSpace(data["Recognition"]),
		PicURL:      data["PicUrl"],
		ThumbMediaID: data["ThumbMediaId"],
		LocationX:   data["Location_X"],
		LocationY:   data["Location_Y"],
		Scale:       data["Scale"],
		Label:       data["Label"],
		Title:       data["Title"],
		Description: data["Description"],
		URL:         data["Url"],
		Event:       data["Event"],
		EventKey:    data["EventKey"],
		Ticket:      data["Ticket"],
		Latitude:    data["Latitude"],
		Longitude:   data["Longitude"],
		Precision:   data["Precision"],
		Raw:         data,
	}
	return m, nil
}

// SceneID 对应 wechatpy EventMessage.scene_id：
// 二维码事件的 EventKey 形如 qrscene_XXX，去掉前缀返回场景值，否则原样返回。
func (m *Message) SceneID() string {
	key := m.EventKey
	if strings.HasPrefix(key, "qrscene_") {
		return key[len("qrscene_"):]
	}
	return key
}

// TextReply 渲染客服回复 XML（对应 wechatpy TextReply.render()）。
func (m *Message) TextReply(content string) string {
	return renderReply(m.Source, m.Target, "text",
		"<Content><![CDATA["+content+"]]></Content>")
}

// TransferCustomerServiceReply 转人工客服（transfer_customer_service 类型，无内容节点）。
func (m *Message) TransferCustomerServiceReply() string {
	return renderReply(m.Source, m.Target, "transfer_customer_service", "")
}

// ImageReply 图片回复（固定 media_id 用于菜单二维码）。
func (m *Message) ImageReply(mediaID string) string {
	return renderReply(m.Source, m.Target, "image",
		"<Image><MediaId><![CDATA["+mediaID+"]]></MediaId></Image>")
}

// renderReply 与 wechatpy replies.BaseReply.render() 的模板一致。
func renderReply(toUser, fromUser, msgType, content string) string {
	return fmt.Sprintf(`<xml>
<ToUserName><![CDATA[%s]]></ToUserName>
<FromUserName><![CDATA[%s]]></FromUserName>
<CreateTime>%d</CreateTime>
<MsgType><![CDATA[%s]]></MsgType>
%s</xml>
`, toUser, fromUser, time.Now().Unix(), msgType, content)
}

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
