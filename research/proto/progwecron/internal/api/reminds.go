package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"

	"myos/wecron/internal/model"
	"myos/wecron/internal/store"
)

// 本文件复刻 remind/views.py 的 RemindViewSet：
//
//	http_method_names = ['post', 'get', 'patch', 'delete']
//	list   (GET    /reminds/api/)     → request.user.get_time_reminds()，游标分页（CursorPaginationStartsToday）
//	create (POST   /reminds/api/)     → 仅 create 走节流（remind.create 20/hour + user 1000/day）
//	retrieve (GET  /reminds/api/<pk>/)→ GetRemind(pk)，无归属校验
//	partial_update（PATCH）            → owner 或“仅改 participants”可更新；update() 置 done=False
//	destroy（DELETE）                  → owner 删整条；participant 从参与者移除自己；否则 403
//
// 序列化字段与校验见 serialize.go / parse.go。

// remindCollection 分发集合路由（list/create）。
func (s *Server) remindCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.remindList(w, r)
	case http.MethodPost:
		s.remindCreate(w, r)
	default:
		s.methodNotAllowed(w, r, "GET, POST")
	}
}

// remindDetail 分发单条路由（retrieve/partial_update/destroy）。
func (s *Server) remindDetail(w http.ResponseWriter, r *http.Request, pk string) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.remindRetrieve(w, r, pk, user)
	case http.MethodPatch:
		s.remindPatch(w, r, pk, user)
	case http.MethodDelete:
		s.remindDestroy(w, r, pk, user)
	default:
		s.methodNotAllowed(w, r, "GET, PATCH, DELETE")
	}
}

// remindList GET /reminds/api/：用户创建+参与的提醒，游标分页。
func (s *Server) remindList(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	qs, err := s.Store.TimeReminds(user.OpenID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	pg, err := s.paginate(qs, r)
	if err != nil {
		if err == errInvalidCursor {
			s.apiError(w, r, http.StatusNotFound, "Invalid cursor")
			return
		}
		s.serverError(w, r, err)
		return
	}
	results := make([]interface{}, 0, len(pg.page))
	for _, rm := range pg.page {
		out, err := s.serializeRemind(r.Context(), rm, user, false, s.baseURL(r))
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		results = append(results, out)
	}
	writeJSON(w, http.StatusOK, jsonv{
		{"next", pg.nextLink()},
		{"previous", pg.prevLink()},
		{"results", results},
	})
}

// remindCreate POST /reminds/api/：创建提醒。仅此动作走节流。
func (s *Server) remindCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	// Throttle：ScopedRateThrottle('remind.create') + UserRateThrottle('1000/day')。
	ident := getIdent(r)
	allowed, wait := s.throttleManager().check(
		"remind.create", ident, s.ThrottleRates["remind.create"], s.throttleUserRate())
	if !allowed {
		s.writeThrottled(w, r, wait)
		return
	}

	body, err := readObject(r)
	if err != nil {
		s.apiError(w, r, http.StatusBadRequest, "JSON parse error")
		return
	}
	in, fe := s.parseRemindInput(body, true)
	if len(fe) > 0 {
		s.fieldError(w, r, fe)
		return
	}
	rm := &model.Remind{
		Time:         *in.time,
		Defer:        in.deferOr(0),
		Desc:         in.descOr(""),
		Event:        in.titleOr(""),
		Repeat:       in.repeatOr(nil),
		Participants: in.participantsOr(nil),
		Owner:        user.OpenID,
		ExternalURL:  in.externalOr(""),
	}
	// RemindSerializer.create：过去的提醒 → ValidationError → 400（detail 为数组）。
	if !rm.Time.After(s.now()) {
		msg := "不能设一个过去的提醒: " + rm.Time.UTC().Format("2006-01-02 15:04")
		writeJSON(w, http.StatusBadRequest, []string{msg})
		return
	}
	if err := s.Store.SaveRemind(rm); err != nil {
		s.serverError(w, r, err)
		return
	}
	if s.OnRemindSaved != nil {
		s.OnRemindSaved(rm)
	}
	out, err := s.serializeRemind(r.Context(), rm, user, true, s.baseURL(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// remindRetrieve GET /reminds/api/<pk>/。
func (s *Server) remindRetrieve(w http.ResponseWriter, r *http.Request, pk string, user *model.WechatUser) {
	rm, ok := s.getRemind(w, r, pk)
	if !ok {
		return
	}
	out, err := s.serializeRemind(r.Context(), rm, user, false, s.baseURL(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// remindPatch PATCH /reminds/api/<pk>/（partial_update）。
// 非 owner 只允许把 body 限定为 {"participants"}（参与者自行增删）。任何更新都置 done=False。
func (s *Server) remindPatch(w http.ResponseWriter, r *http.Request, pk string, user *model.WechatUser) {
	rm, ok := s.getRemind(w, r, pk)
	if !ok {
		return
	}
	body, err := readObject(r)
	if err != nil {
		s.apiError(w, r, http.StatusBadRequest, "JSON parse error")
		return
	}
	in, fe := s.parseRemindInput(body, false)
	if len(fe) > 0 {
		s.fieldError(w, r, fe)
		return
	}
	// 非 owner 仅当 body 恰好是 {"participants": ...} 时可更新：
	// Python 是 serializer.initial_data.keys() == ['participants']（空 body 也会
	// 判为不等 → 403）。
	onlyParticipants := len(body) == 1
	if onlyParticipants {
		_, onlyParticipants = body["participants"]
	}
	if user.OpenID != rm.Owner && !onlyParticipants {
		// PermissionDenied('Unauthorized!') → 403，不带 WWW-Authenticate。
		s.apiError(w, r, http.StatusForbidden, "Unauthorized!")
		return
	}

	rm.Done = false
	if in.time != nil {
		rm.Time = *in.time
	}
	if in.deferV != nil {
		rm.Defer = *in.deferV
	}
	if in.desc != nil {
		rm.Desc = *in.desc
	}
	if in.title != nil {
		rm.Event = *in.title
	}
	if in.repeatSet {
		rm.Repeat = in.repeat
	}
	if in.participantsSet {
		rm.Participants = in.participants
	}
	if in.externalURL != nil {
		rm.ExternalURL = *in.externalURL
	}
	if err := s.Store.SaveRemind(rm); err != nil {
		s.serverError(w, r, err)
		return
	}
	if s.OnRemindSaved != nil {
		s.OnRemindSaved(rm)
	}
	out, err := s.serializeRemind(r.Context(), rm, user, false, s.baseURL(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// remindDestroy DELETE /reminds/api/<pk>/：owner 删除整条；participant 把自己从
// participants 移除；否则 403。成功返回 204。
func (s *Server) remindDestroy(w http.ResponseWriter, r *http.Request, pk string, user *model.WechatUser) {
	rm, ok := s.getRemind(w, r, pk)
	if !ok {
		return
	}
	switch {
	case rm.Owner == user.OpenID:
		if err := s.Store.DeleteRemind(pk); err != nil {
			s.serverError(w, r, err)
			return
		}
	case rm.HasParticipant(user.OpenID):
		keep := rm.Participants[:0]
		for _, p := range rm.Participants {
			if p != user.OpenID {
				keep = append(keep, p)
			}
		}
		rm.Participants = keep
		if err := s.Store.SaveRemind(rm); err != nil {
			s.serverError(w, r, err)
			return
		}
	default:
		s.apiError(w, r, http.StatusForbidden, "Unauthorized!")
		return
	}
	if s.OnRemindSaved != nil {
		s.OnRemindSaved(rm)
	}
	w.WriteHeader(http.StatusNoContent)
}

// getRemind 取提醒；不存在 → 404 {"detail":"Not found."}。
func (s *Server) getRemind(w http.ResponseWriter, r *http.Request, pk string) (*model.Remind, bool) {
	rm, err := s.Store.GetRemind(pk)
	if err != nil {
		if err == store.ErrNotFound {
			s.apiError(w, r, http.StatusNotFound, "Not found.")
			return nil, false
		}
		s.serverError(w, r, err)
		return nil, false
	}
	return rm, true
}

// methodNotAllowed 对应 DRF 的 405 + Allow 头。
func (s *Server) methodNotAllowed(w http.ResponseWriter, r *http.Request, allowed string) {
	w.Header().Set("Allow", allowed)
	s.apiError(w, r, http.StatusMethodNotAllowed,
		fmt.Sprintf("Method %q not allowed.", r.Method))
}

// serverError 对应 DRF 默认 500。
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.logf("api: %v", err)
	s.apiError(w, r, http.StatusInternalServerError, "Internal server error")
}

// fieldError 输出序列化字段校验错误：{"field": ["msg", ...]}。
func (s *Server) fieldError(w http.ResponseWriter, r *http.Request, fe map[string]string) {
	keys := make([]string, 0, len(fe))
	for k := range fe {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(jsonv, 0, len(keys))
	for _, k := range keys {
		out = append(out, [2]interface{}{k, []string{fe[k]}})
	}
	writeJSON(w, http.StatusBadRequest, out)
}

// writeThrottled 对应 DRF Throttled 异常（429）：
// detail = 'Request was throttled.'，wait>0 时加 ' Expected available in N second(s).'，
// N=int(ceil(wait))，单复数按 N==1；Retry-After 仅在 wait>0 时设置（wait 为 None 时
// DRF 不设 Retry-After）。
func (s *Server) writeThrottled(w http.ResponseWriter, r *http.Request, wait float64) {
	detail := "Request was throttled."
	if wait > 0 {
		n := int(math.Ceil(wait))
		suffix := " seconds."
		if n == 1 {
			suffix = " second."
		}
		w.Header().Set("Retry-After", strconv.Itoa(n))
		detail += " Expected available in " + strconv.Itoa(n) + suffix
	}
	s.apiError(w, r, http.StatusTooManyRequests, detail)
}

// readObject 读取请求体并解析为 JSON 对象。
func readObject(r *http.Request) (map[string]interface{}, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}
