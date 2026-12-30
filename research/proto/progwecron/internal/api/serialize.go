package api

import (
	"context"
	"strings"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// 本文件复刻 remind/serializers.py 与 wechat_user/serializers.py：
//
//	TimestampField:      to_repr = int(value) * 1000（epoch 毫秒）；
//	                      to_internal = UTC(value/1000.0)，非法 → 'Invalid format'。
//	TitleField(source='event'): 空则默认 '闹钟'。
//	UserSerializer:        ('nickname','headimgurl','id')，id=openid 只读。
//	ParticipantSerializer: 输出为 UserSerializer 对象列表，保持存储顺序、按首次出现
//	                      去重、过滤“存在且 subscribe”的用户。
//	RemindSerializer:      ('title','time','owner','id','defer','desc','repeat',
//	                       'participants','participate_qrcode','media_id','post_url',
//	                       'external_url')；只读 ('owner','id','media_id')。
//	wechat_user.UserSerializer: ('nickname','headimgurl','id','morning_greeting',
//	                       'notify_subscription','timezone')；只读 ('nickname','headimgurl','id')。

// ptrString 把 *string 序列化为原值或 null。
func ptrString(p *string) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

// serializeUserBrief 对应 remind/serializers.py 的 UserSerializer（remind 内的 owner /
// participants 输出）。
func serializeUserBrief(u *model.WechatUser) jsonv {
	return jsonv{
		{"nickname", ptrString(u.Nickname)},
		{"headimgurl", ptrString(u.HeadImgURL)},
		{"id", u.OpenID},
	}
}

// serializeUser 对应 wechat_user/serializers.py 的 UserSerializer.to_representation。
func serializeUser(u *model.WechatUser) jsonv {
	return jsonv{
		{"nickname", ptrString(u.Nickname)},
		{"headimgurl", ptrString(u.HeadImgURL)},
		{"id", u.OpenID},
		{"morning_greeting", u.MorningGreeting},
		{"notify_subscription", u.NotifySubscription},
		{"timezone", u.Timezone},
	}
}

// serializedParticipants 对应 ParticipantSerializer.to_representation：
// 参与者中“已存在且已订阅”的 openid 排序保持存储顺序、按首次出现去重
// （Python 输入端的 set 已保证输入无重复；这里去重是防御性的）。
func (s *Server) serializedParticipants(r *model.Remind) ([]interface{}, error) {
	seen := make(map[string]bool)
	out := make([]interface{}, 0, len(r.Participants))
	for _, uid := range r.Participants {
		if seen[uid] {
			continue
		}
		seen[uid] = true
		u, err := s.Store.GetUser(uid)
		if err != nil {
			if err == store.ErrNotFound {
				continue
			}
			return nil, err
		}
		if !u.Subscribe {
			continue
		}
		out = append(out, serializeUserBrief(u))
	}
	return out, nil
}

// serializeRemind 对应 RemindSerializer.to_representation。
// created 对应 serializer._created（创建时为 true → participate_qrcode 恒取二维码，
// 即使创建者已订阅）。
func (s *Server) serializeRemind(ctx context.Context, r *model.Remind, user *model.WechatUser, created bool, baseURL string) (jsonv, error) {
	owner, err := s.userOrGuest(r.Owner)
	if err != nil {
		return nil, err
	}
	participants, err := s.serializedParticipants(r)
	if err != nil {
		return nil, err
	}
	// participate_qrcode：已订阅用户且非创建场景 → null；否则取缓存二维码 URL。
	var qr interface{}
	if user.Subscribe && !created {
		qr = nil
	} else {
		u, err := s.qrcodes().url(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		qr = u
	}
	var repeat interface{}
	if r.Repeat == nil {
		repeat = map[string]int{}
	} else {
		repeat = r.Repeat
	}
	return jsonv{
		{"title", r.Title()},
		{"time", r.Time.UnixMilli()},
		{"owner", serializeUserBrief(owner)},
		{"id", r.ID},
		{"defer", r.Defer},
		{"desc", r.Desc},
		{"repeat", repeat},
		{"participants", participants},
		{"participate_qrcode", qr},
		{"media_id", r.MediaID},
		{"post_url", strings.TrimRight(baseURL, "/") + "/reminds/api/" + r.ID + "/share_post/"},
		{"external_url", r.ExternalURL},
	}, nil
}

// userOrGuest 按 openid 取 DB 用户（不存在的视为 guest），用于序列化 owner/participants 判断。
func (s *Server) userOrGuest(openid string) (*model.WechatUser, error) {
	u, err := s.Store.GetUser(openid)
	if err != nil {
		if err == store.ErrNotFound {
			return makeGuest(openid), nil
		}
		return nil, err
	}
	return u, nil
}
