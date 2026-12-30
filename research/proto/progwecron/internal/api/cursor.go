package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"myos/wecron/internal/model"
)

// 本文件复刻 remind/views.py 的 CursorPaginationStartsToday 与
// rest_framework.pagination.CursorPagination（DRF 3.6.4，见 fetch a779fa07-1）。
//
// 重点语义：
//   - ordering = ('time','create_time')，page_size = 10；
//   - 未传 cursor 时“从今天本地 0 点开始”分页（默认 cursor：offset=0, reverse=False,
//     position=本地时间 today 00:00）——平移自 URL 里拼的
//     {'p': localtime(now).replace(hour=0,...)}；
//   - cursor 是 base64(query-string)：o=offset(>0 才带)、r=1(反转)、p=position；
//     offset 上限 1000，非法 → 404 'Invalid cursor'；
//   - position 是 time 字段的 str(datetime)，即 "2006-01-02 15:04:05[.ffffff]+00:00"
//     （DB 时间 UTC）；筛选只针对 ordering[0]：反转 cursor 用 time__lt，否则 time__gt；
//   - 响应为 OrderedDict([('next',..),('previous',..),('results',..)])，无 count。

// cursor 对应 Cursor namedtuple。
type cursor struct {
	offset   int
	reverse  bool
	position string // '' 表示 None
}

// pageState 一次分页的中间态（对应 paginate_queryset 里的 self.*）。
type pageState struct {
	baseURL    *url.URL
	pageSize   int
	cur        cursor
	page       []*model.Remind
	hasNext    bool
	hasPrev    bool
	nextPos    string
	prevPos    string
	orderingID string // ordering[0]（lstrip '-'后），这里是 time
}

// errInvalidCursor 对应 raise NotFound('Invalid cursor')。
var errInvalidCursor = errors.New("Invalid cursor")

// positionString 对应 _get_position_from_instance：str(datetime)（UTC，微秒非零才带）。
func positionString(t time.Time) string {
	t = t.UTC()
	out := t.Format("2006-01-02 15:04:05")
	if t.Nanosecond() != 0 {
		out += "." + fmt.Sprintf("%06d", t.Nanosecond()/1000)
	}
	return out + "+00:00"
}

// parsePosition 把 position 字符串解析回绝对时刻（可带任意时区偏移和可选微秒）。
func parsePosition(p string) (time.Time, bool) {
	ts, err := time.Parse("2006-01-02 15:04:05.999999-07:00", p)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

// decodeCursor 对应 CursorPaginationStartsToday.decode_cursor：
// 未传 cursor 则注入“今天本地 0 点”的默认 cursor；传了则 base64 解码，
// offset 上限 1000，非法返回 errInvalidCursor（→ 404）。
// 返回值 added 为 true 表示本条 cursor 是“今天 0 点”的默认注入
// （而非请求里显式携带）——即第一页，此时不得返回 previous 链接。
func (s *Server) decodeCursor(r *http.Request) (cursor, bool, error) {
	encoded := r.URL.Query().Get("cursor")
	if encoded == "" {
		loc, err := time.LoadLocation(s.defaultTZ())
		if err != nil {
			loc = time.FixedZone(s.defaultTZ(), 8*3600)
		}
		now := s.now().In(loc)
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		return cursor{position: positionString(midnight)}, true, nil
	}

	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return cursor{}, false, errInvalidCursor
	}
	// parse_qs(querystring, keep_blank_values=True)
	q, err := url.ParseQuery(string(raw))
	if err != nil {
		return cursor{}, false, errInvalidCursor
	}
	var c cursor
	off := first(q, "o")
	n, err := strconv.Atoi(off)
	if err != nil || n < 0 {
		return cursor{}, false, errInvalidCursor
	}
	if n > 1000 {
		n = 1000
	}
	c.offset = n
	if rev := first(q, "r"); rev != "" {
		b, err := strconv.Atoi(rev)
		if err != nil {
			return cursor{}, false, errInvalidCursor
		}
		c.reverse = b != 0
	}
	if p, ok := q["p"]; ok {
		c.position = p[0]
	} else {
		c.position = ""
	}
	return c, false, nil
}

// first 取 query 第一个值，缺失返回 ""。
func first(q url.Values, k string) string {
	if vs, ok := q[k]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

// encode 对应 encode_cursor：token → urlencoded query → b64 → 替换 cursor 参数。
func (p *pageState) encode(c cursor) string {
	parts := []string{}
	if c.offset != 0 {
		parts = append(parts, "o="+strconv.Itoa(c.offset))
	}
	if c.reverse {
		parts = append(parts, "r=1")
	}
	if c.position != "" {
		parts = append(parts, "p="+c.position)
	}
	query := joinParts(parts)
	encoded := base64.StdEncoding.EncodeToString([]byte(query))
	return replaceQueryParam(p.baseURL, "cursor", encoded)
}

// joinParts 拼接 query 片段（Python urlencode 的各键顺序不保证，这里固定顺序）。
func joinParts(parts []string) string {
	out := ""
	for i, pa := range parts {
		if pa == "" {
			continue
		}
		if i > 0 {
			out += "&"
		}
		out += pa
	}
	return out
}

// replaceQueryParam 对应 Django utils.urls.replace_query_param。
func replaceQueryParam(u *url.URL, key, value string) string {
	q := u.Query()
	q.Set(key, value)
	u2 := *u
	u2.RawQuery = q.Encode()
	return u2.String()
}

// paginate 对应 CursorPagination.paginate_queryset：排序、按 position 过滤、
// 切片 0:size+1、计算 next/prev 与链接。qs 须已按 time 升序。
func (s *Server) paginate(qs []*model.Remind, r *http.Request) (*pageState, error) {
	cur, fromDefault, err := s.decodeCursor(r)
	if err != nil {
		return nil, err
	}
	p := &pageState{
		pageSize: 10,
		cur:      cur,
		baseURL:  mustURL(s.fullURL(r)),
	}
	// ordering ('time','create_time')；reverse 时符号翻转。
	byOrder := func(a, b *model.Remind) bool {
		if !a.Time.Equal(b.Time) {
			return a.Time.Before(b.Time)
		}
		return a.CreateTime.Before(b.CreateTime)
	}
	items := append([]*model.Remind(nil), qs...)
	sort.SliceStable(items, func(i, j int) bool {
		if cur.reverse {
			return byOrder(items[j], items[i])
		}
		return byOrder(items[i], items[j])
	})

	// 按 position 过滤：cursor.reverse XOR ordering 是否反转。
	if cur.position != "" {
		pos, ok := parsePosition(cur.position)
		if !ok {
			return nil, errInvalidCursor
		}
		// is_reversed=False（ordering[0]='time' 无 '-'）；cursor.reverse!=False → lt
		kept := items[:0]
		for _, it := range items {
			if cur.reverse {
				if it.Time.Before(pos) {
					kept = append(kept, it)
				}
			} else {
				if it.Time.After(pos) {
					kept = append(kept, it)
				}
			}
		}
		items = kept
	}

	// 偏移切片 + 多取一条判断是否还有下一页。
	lo := cur.offset
	if lo > len(items) {
		lo = len(items)
	}
	hi := lo + p.pageSize + 1
	if hi > len(items) {
		hi = len(items)
	}
	results := items[lo:hi]
	p.page = append([]*model.Remind(nil), results[:minInt(p.pageSize, len(results))]...)

	hasFollowing := len(results) > len(p.page)
	var followingPos string
	if hasFollowing {
		followingPos = positionString(results[len(results)-1].Time)
	}

	if cur.reverse {
		// 反转回显示顺序。
		for i, j := 0, len(p.page)-1; i < j; i, j = i+1, j-1 {
			p.page[i], p.page[j] = p.page[j], p.page[i]
		}
		p.hasNext = cur.position != "" || cur.offset > 0
		p.hasPrev = hasFollowing
		if p.hasNext {
			p.nextPos = cur.position
		}
		if p.hasPrev {
			p.prevPos = followingPos
		}
	} else {
		p.hasNext = hasFollowing
		// 第一页（默认注入 cursor）之前没有内容可回：previous 必为 null。
		p.hasPrev = !fromDefault && (cur.position != "" || cur.offset > 0)
		if p.hasNext {
			p.nextPos = followingPos
		}
		if p.hasPrev {
			p.prevPos = cur.position
		}
	}
	return p, nil
}

// nextLink / prevLink 对应 get_next_link / get_previous_link。
func (p *pageState) nextLink() *string {
	if !p.hasNext {
		return nil
	}
	compare := p.nextPos
	if p.cur.reverse && p.cur.offset != 0 {
		if len(p.page) > 0 {
			compare = positionString(p.page[len(p.page)-1].Time)
		}
	}
	offset := 0
	marker := ""
	notAllSame := false
	for i := len(p.page) - 1; i >= 0; i-- {
		pos := positionString(p.page[i].Time)
		marker = pos
		if pos != compare {
			notAllSame = true
			break
		}
		compare = pos
		offset++
	}
	var position string
	if !notAllSame {
		switch {
		case !p.hasPrev:
			offset = p.pageSize
			position = ""
		case p.cur.reverse:
			offset = 0
			position = p.prevPos
		default:
			offset = p.cur.offset + p.pageSize
			position = p.prevPos
		}
	} else {
		position = marker
	}
	link := p.encode(cursor{offset: offset, reverse: false, position: position})
	return &link
}

func (p *pageState) prevLink() *string {
	if !p.hasPrev {
		return nil
	}
	compare := p.prevPos
	if !p.cur.reverse && p.cur.offset != 0 {
		if len(p.page) > 0 {
			compare = positionString(p.page[0].Time)
		}
	}
	offset := 0
	marker := ""
	notAllSame := false
	for _, it := range p.page {
		pos := positionString(it.Time)
		marker = pos
		if pos != compare {
			notAllSame = true
			break
		}
		compare = pos
		offset++
	}
	var position string
	if !notAllSame {
		switch {
		case !p.hasNext:
			offset = p.pageSize
			position = ""
		case p.cur.reverse:
			offset = p.cur.offset + p.pageSize
			position = p.nextPos
		default:
			offset = 0
			position = p.nextPos
		}
	} else {
		position = marker
	}
	link := p.encode(cursor{offset: offset, reverse: true, position: position})
	return &link
}

// mustURL 解析绝对 URL（错误时退回根）。base_url 来自 build_absolute_uri，必然合法。
func mustURL(u string) *url.URL {
	parsed, err := url.Parse(u)
	if err != nil {
		parsed, _ = url.Parse("http://localhost/")
	}
	return parsed
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
