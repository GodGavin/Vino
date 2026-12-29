// eosram 价格提醒子系统的 REST API 与页面（任务 #7）。
// 复刻 WeCron/WeCron/eosram/views.py 的 IndexView 与 EosRamAlertView，
// 以及 eosram/serializers.py 的 ThresholdSerializer / PercentageSerializer：
//
//	/eosram/                    IndexView（JS-SDK 签名 + 用户 profile 额度）
//	/eosram/api/                GET get_alerts / PATCH 增删改阈值提醒，回显 request.data
//
// DRF 用 json.loads(object_pairs_hook=OrderedDict) 解析请求、Decimal 存数字，
// echo 时 DjangoJSONEncoder 按 float 输出（整数值恒带 .0）。这里用保留键序的
// decodeOrdered 解码，配合 jsonv.MarshalJSON 对 json.Number 做 pyFloat 归一化，
// 使回显（含 PATCH 中写回/删除的 id）与 Django 逐字段一致。
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"myos/wecron/internal/checker"
	"myos/wecron/internal/model"
	"myos/wecron/internal/wechat"
)

// eosramAPIPath 处理 /eosram/api/ 前缀（对应 urls.py 的 r'^api/?$'）。
func (s *Server) eosramAPIPath() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/eosram/api/")
		if rest != "" && rest != "/" {
			http.NotFound(w, r)
			return
		}
		s.eosramAlertView(w, r)
	})
}

// eosramAlertView 复刻 EosRamAlertView：认证 + UserRateThrottle（与
// profileView 相同），只实现 GET/PATCH；其余方法 405。
func (s *Server) eosramAlertView(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	allowed, wait := s.throttleManager().check("", getIdent(r), "", s.throttleUserRate())
	if !allowed {
		s.writeThrottled(w, r, wait)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.eosramGet(user))
	case http.MethodPatch:
		s.eosramPatch(w, r, user)
	default:
		s.methodNotAllowed(w, r, "GET, PATCH")
	}
}

// eosramGet 复刻 get_alerts()：threshold 在前、percent 在后，均按 owner 过滤
// （Meta.ordering=["-threshold"]）。
func (s *Server) eosramGet(user *model.WechatUser) jsonv {
	ts, _ := s.Store.ListEosThresholdsByOwner(user.OpenID)
	ps, _ := s.Store.ListEosPercentsByOwner(user.OpenID)
	thrArr := make([]interface{}, 0, len(ts))
	for _, t := range ts {
		thrArr = append(thrArr, serializeThreshold(t))
	}
	pctArr := make([]interface{}, 0, len(ps))
	for _, p := range ps {
		pctArr = append(pctArr, serializePercent(p))
	}
	return jsonv{{"threshold", thrArr}, {"percent", pctArr}}
}

// serializeThreshold 复刻 ThresholdSerializer（fields=(id,threshold,increase,done,owner)）。
// threshold 以 pyFloat 文本输出 JSON 数字：DRF 收 float 后 json.dumps 输出 "1.0"。
func serializeThreshold(t *model.PriceThresholdChange) jsonv {
	return jsonv{
		{"id", t.ID},
		{"threshold", pyFloatJSON(t.Threshold)},
		{"increase", t.Increase},
		{"done", t.Done},
		{"owner", t.Owner},
	}
}

// serializePercent 复刻 PercentageSerializer（__all__，字段序 = 模型定义序）。
func serializePercent(p *model.PricePercentageChange) jsonv {
	return jsonv{
		{"id", p.ID},
		{"done", p.Done},
		{"threshold", pyFloatJSON(p.Threshold)},
		{"increase", p.Increase},
		{"owner", p.Owner},
		{"period", p.Period},
	}
}

// pyFloatJSON 序列化可空浮点：nil → null，否则 pyFloat 风格的 JSON 数字。
func pyFloatJSON(v *float64) interface{} {
	if v == nil {
		return nil
	}
	return json.RawMessage(model.PyFloat(*v))
}

// eosramPatch 复刻 EosRamAlertView.patch：遍历 threshold / percent 数组，
// 按“有无 id × 有无真值 threshold”决定 改 / 删 / 增（新 id 写回、删除 id 移除，
// 保证回显与 Django 一致）；随后确保该用户 Profile 存在并处理 ?ref= 邀请奖励；
// 最后回显 request.data。
func (s *Server) eosramPatch(w http.ResponseWriter, r *http.Request, user *model.WechatUser) {
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	root, err := decodeOrdered(body)
	if err != nil {
		s.apiError(w, r, http.StatusBadRequest, "JSON parse error")
		return
	}
	if ts, ok := ojGet(root, "threshold"); ok {
		if arr, ok := ts.([]interface{}); ok && s.applyEosThresholdPatches(user, arr) {
			writeJSON(w, http.StatusOK, jsonv{{"errMsg", "保存失败，你的提醒数超过100啦~"}})
			return
		}
	}
	if ps, ok := ojGet(root, "percent"); ok {
		if arr, ok := ps.([]interface{}); ok && s.applyEosPercentPatches(user, arr) {
			writeJSON(w, http.StatusOK, jsonv{{"errMsg", "保存失败，你的提醒数超过100啦~"}})
			return
		}
	}
	s.ensureEosProfile(r, user)
	writeJSON(w, http.StatusOK, root)
}

// applyEosThresholdPatches 复刻 patch() 的 threshold 循环；原地改写数组元素
// （id 写回/删除）。返回 true 表示“提醒数超过 100”需立即回显 errMsg
// （Python 的 return，同时跳过 Profile 创建）。
func (s *Server) applyEosThresholdPatches(user *model.WechatUser, arr []interface{}) bool {
	for i, el := range arr {
		alert, ok := el.(jsonv)
		if !ok {
			continue
		}
		idVal, hasID := ojGet(alert, "id")
		if hasID && pyTruthy(idVal) {
			id, isStr := idVal.(string)
			if !isStr {
				s.logf("Cannot find id(%v) from database", idVal)
				continue
			}
			existing, err := s.Store.GetEosThreshold(id, user.OpenID)
			if err != nil {
				s.logf("Cannot find id(%s) from database", id)
				continue
			}
			thr, state := ojThreshold(alert)
			if state < 0 {
				continue // DRF 校验失败（threshold 无法转 float）→ 跳过
			}
			if state == 0 {
				// 有 id 无阈值 → 删除
				increase := ojBool(alert, "increase", false)
				s.logf("User(%s) deletes a %s threshold remind(%s)",
					user.FullName(), incVerb(increase), provyFloat(existing.Threshold))
				_ = s.Store.DeleteEosThreshold(id)
				arr[i] = ojDel(alert, "id")
				continue
			}
			incVal, hasInc := ojGet(alert, "increase")
			if !hasInc {
				continue // DRF 必填字段缺失 → 不保存
			}
			increase := boolV(incVal, false)
			// 有 id 有阈值 → 更新
			s.logf("User(%s) updates a %s threshold remind(from %s to %s)",
				user.FullName(), incVerb(increase), provyFloat(existing.Threshold), model.PyFloat(thr))
			existing.Threshold = &thr
			existing.Increase = increase
			existing.Done = ojBool(alert, "done", existing.Done)
			existing.Owner = user.OpenID
			if err := s.Store.SaveEosThreshold(existing); err != nil {
				s.logf("SaveEosThreshold: %v", err)
			}
			continue
		}
		thr, state := ojThreshold(alert)
		if state < 0 {
			continue
		}
		if state == 1 {
			count, err := s.Store.CountEosThresholdsByOwner(user.OpenID)
			if err != nil {
				s.logf("CountEosThresholdsByOwner: %v", err)
				continue
			}
			if count > 100 {
				return true
			}
			incVal, hasInc := ojGet(alert, "increase")
			if !hasInc {
				continue
			}
			increase := boolV(incVal, true)
			s.logf("User(%s) adds a %s threshold remind(%s)",
				user.FullName(), incVerb(increase), model.PyFloat(thr))
			nt := &model.PriceThresholdChange{
				Threshold: &thr,
				Increase:  increase,
				Done:      ojBool(alert, "done", false),
				Owner:     user.OpenID,
			}
			if err := s.Store.SaveEosThreshold(nt); err != nil {
				s.logf("SaveEosThreshold: %v", err)
				continue
			}
			arr[i] = ojSet(alert, "id", nt.ID)
		}
		// 无 id 无阈值 → 无操作
	}
	return false
}

// applyEosPercentPatches 复刻 patch() 的 percent 循环（逻辑同 threshold，
// 对象换为 PricePercentageChange + PercentageSerializer）。
func (s *Server) applyEosPercentPatches(user *model.WechatUser, arr []interface{}) bool {
	for i, el := range arr {
		alert, ok := el.(jsonv)
		if !ok {
			continue
		}
		idVal, hasID := ojGet(alert, "id")
		if hasID && pyTruthy(idVal) {
			id, isStr := idVal.(string)
			if !isStr {
				s.logf("Cannot find id(%v) from database", idVal)
				continue
			}
			existing, err := s.Store.GetEosPercent(id, user.OpenID)
			if err != nil {
				s.logf("Cannot find id(%s) from database", id)
				continue
			}
			thr, state := ojThreshold(alert)
			if state < 0 {
				continue
			}
			if state == 0 {
				increase := ojBool(alert, "increase", false)
				s.logf("User(%s) deletes a %s percent remind(%s)",
					user.FullName(), incVerb(increase), provyFloat(existing.Threshold))
				_ = s.Store.DeleteEosPercent(id)
				arr[i] = ojDel(alert, "id")
				continue
			}
			incVal, hasInc := ojGet(alert, "increase")
			if !hasInc {
				continue
			}
			increase := boolV(incVal, false)
			s.logf("User(%s) updates a %s percent remind(from %s to %s)",
				user.FullName(), incVerb(increase), provyFloat(existing.Threshold), model.PyFloat(thr))
			existing.Threshold = &thr
			existing.Increase = increase
			existing.Done = ojBool(alert, "done", existing.Done)
			existing.Owner = user.OpenID
			if v, has := ojGet(alert, "period"); has {
				if p, ok := ojInt(v); ok {
					existing.Period = p
				}
			}
			if err := s.Store.SaveEosPercent(existing); err != nil {
				s.logf("SaveEosPercent: %v", err)
			}
			continue
		}
		thr, state := ojThreshold(alert)
		if state < 0 {
			continue
		}
		if state == 1 {
			count, err := s.Store.CountEosPercentsByOwner(user.OpenID)
			if err != nil {
				s.logf("CountEosPercentsByOwner: %v", err)
				continue
			}
			if count > 100 {
				return true
			}
			incVal, hasInc := ojGet(alert, "increase")
			if !hasInc {
				continue
			}
			increase := boolV(incVal, true)
			s.logf("User(%s) adds a %s percent remind(%s)",
				user.FullName(), incVerb(increase), model.PyFloat(thr))
			np := &model.PricePercentageChange{
				Threshold: &thr,
				Increase:  increase,
				Done:      ojBool(alert, "done", false),
				Owner:     user.OpenID,
				Period:    ojBoolInt(alert, "period", 60),
			}
			if err := s.Store.SaveEosPercent(np); err != nil {
				s.logf("SaveEosPercent: %v", err)
				continue
			}
			arr[i] = ojSet(alert, "id", np.ID)
		}
	}
	return false
}

// ensureEosProfile 复刻 patch 末尾的 try/except 块：无 Profile 时创建
// （ref 来自 query string），若 ref 命中他人 memo 则由 checker.AddReward
// 发放邀请奖励；任何失败仅记日志。
func (s *Server) ensureEosProfile(r *http.Request, user *model.WechatUser) {
	if _, err := s.Store.GetEosProfileByOwner(user.OpenID); err == nil {
		return
	}
	ref := r.URL.Query().Get("ref")
	var refPtr *string
	if ref != "" {
		refPtr = &ref
	}
	p := &model.EosramProfile{OwnerID: user.OpenID, Ref: refPtr}
	if err := s.Store.SaveEosProfile(p); err != nil {
		s.logf("Failed to set user reference: %v", err)
		return
	}
	if refPtr == nil {
		return
	}
	invitor, err := s.Store.GetEosProfileByMemo(ref)
	if err != nil {
		return
	}
	s.ramChecker().AddReward(r.Context(), invitor, p)
}

// ramChecker 即时构造价格检查器（无状态、便宜）；PATCH 创建 Profile 的
// 邀请奖励（add_reward）也经由 checker 发出，避免 api↔checker 循环依赖。
func (s *Server) ramChecker() *checker.Checker {
	return checker.New(s.Store, s.Client, s.Host)
}

// ---------------------------------------------------------------------------
// 有序 JSON 解码与 Python 语义辅助（DRF 的 OrderedDict / Decimal 等价物）。

// decodeOrdered 把 JSON 顶层对象解码为 jsonv：键序保留、数字存 json.Number
// （原始文本），对象递归为 jsonv、数组为 []interface{}。
func decodeOrdered(data []byte) (jsonv, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("top-level value is not an object")
	}
	obj, err := decodeObject(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after object")
	}
	return obj, nil
}

// decodeObject 消费一个 JSON 对象直至 '}'。
func decodeObject(dec *json.Decoder) (jsonv, error) {
	obj := jsonv{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := keyTok.(string)
		val, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		obj = append(obj, [2]interface{}{key, val})
	}
	if _, err := dec.Token(); err != nil { // }
		return nil, err
	}
	return obj, nil
}

// decodeArray 消费一个 JSON 数组直至 ']'。
func decodeArray(dec *json.Decoder) ([]interface{}, error) {
	arr := []interface{}{}
	for dec.More() {
		val, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	if _, err := dec.Token(); err != nil { // ]
		return nil, err
	}
	return arr, nil
}

// decodeValue 解码任意 JSON 值：Delim '{'/'[' 递归对象/数组。
func decodeValue(dec *json.Decoder) (interface{}, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return decodeObject(dec)
		case '[':
			return decodeArray(dec)
		}
		return nil, errors.New("unexpected delimiter")
	default:
		return t, nil // json.Number / string / bool / nil
	}
}

// ojGet 取有序对象的键（按插入顺序线性查找）。
func ojGet(o jsonv, key string) (interface{}, bool) {
	for _, kv := range o {
		if kv[0] == key {
			return kv[1], true
		}
	}
	return nil, false
}

// ojSet 写入键：存在则原地更新，否则追加（新 id 写回用；返回值需赋回）。
func ojSet(o jsonv, key string, v interface{}) jsonv {
	for i, kv := range o {
		if kv[0] == key {
			o[i][1] = v
			return o
		}
	}
	return append(o, [2]interface{}{key, v})
}

// ojDel 删除键（删除分支 echo 移除 id 用；返回值需赋回）。
func ojDel(o jsonv, key string) jsonv {
	out := o[:0]
	for _, kv := range o {
		if kv[0] != key {
			out = append(out, kv)
		}
	}
	return out
}

// pyTruthy 复刻 Python 的 bool()：nil、False、""、0 均为假。
func pyTruthy(v interface{}) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f != 0
		}
		return t.String() != ""
	case float64:
		return t != 0
	}
	return true
}

// ojFloat 把数字值转 float64（json.Number 保留原文可解析）。
func ojFloat(v interface{}) (float64, bool) {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case float64:
		return t, true
	}
	return 0, false
}

// ojInt 把数字值转 int（percent 的 period 用）。
func ojInt(v interface{}) (int, bool) {
	f, ok := ojFloat(v)
	return int(f), ok
}

// ojThreshold 求 alert_json.get('threshold') 的 Python 语义：
//
//	state=1  键存在且真值且可转 float → 更新/插入
//	state=0  键缺失或假值（None/0/""）→ 删除/无操作
//	state=-1 真值但无法转 float → DRF 校验失败，跳过（不保存也不 echo 改动）
func ojThreshold(alert jsonv) (thr float64, state int) {
	v, ok := ojGet(alert, "threshold")
	if !ok || !pyTruthy(v) {
		return 0, 0
	}
	f, okf := ojFloat(v)
	if !okf {
		return 0, -1
	}
	return f, 1
}

// boolV 复刻 DRF BooleanField.to_internal_value 的布尔值集合：
// True 侧 ("true","t","1",1,True)、False 侧 ("false","f","0",0,False)，
// 其余保持 def（DRF 对未知值报校验错误，这里取默认以不丢弃整条记录）。
func boolV(v interface{}, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f != 0
		}
		return def
	case float64:
		return t != 0
	case string:
		switch t {
		case "true", "t", "True", "1":
			return true
		case "false", "f", "False", "0":
			return false
		}
		return def
	}
	return def
}

// ojBool 读取布尔键，缺失时返回 def。
func ojBool(o jsonv, key string, def bool) bool {
	v, ok := ojGet(o, key)
	if !ok {
		return def
	}
	return boolV(v, def)
}

// ojBoolInt 读取整数键（percent 的 period），缺失或不可转时返回 def。
func ojBoolInt(o jsonv, key string, def int) int {
	v, ok := ojGet(o, key)
	if !ok {
		return def
	}
	if n, ok := ojInt(v); ok {
		return n
	}
	return def
}

// incVerb 复刻日志里的 'increasing' if increase else 'decreasing'。
func incVerb(increase bool) string {
	if increase {
		return "increasing"
	}
	return "decreasing"
}

// provyFloat 求 *float64 的展示文本（日志用）：nil → "None"（Django 视图会
// 打 str(None)，即 'None'），否则 pyFloat。
func provyFloat(v *float64) string {
	if v == nil {
		return "None"
	}
	return model.PyFloat(*v)
}

// handleEosramPrefix 处理 /eosram 与 /eosram/ → IndexView。
func (s *Server) handleEosramPrefix(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/eosram" && r.URL.Path != "/eosram/" {
		http.NotFound(w, r)
		return
	}
	s.handleEosramIndex(w, r)
}

// handleEosramIndex 复刻 IndexView.get_context_data：JS-SDK 签名、EOS 收款
// 账户，以及当前会话用户的 headimgurl / subscribe / 可用额度 / memo。
// 模板变量（点分）由调用方预计算，renderDjangoTemplate 按原名字面量替换。
func (s *Server) handleEosramIndex(w http.ResponseWriter, r *http.Request) {
	ticket, err := s.Client.GetJsapiTicket(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	nonce := randNonce(32)
	// Python: timestamp = time.time()（float），模板 {{ timestamp }} 输出
	// str(float)——整秒时形如 "1720000000.0"；签名也用同一字符串。
	ts := strconv.FormatInt(s.now().Unix(), 10) + ".0"
	fullURL := s.fullURL(r)
	vars := map[string]string{
		"appId":                  s.Client.AppID,
		"nonce_str":              nonce,
		"timestamp":              ts,
		"signature":              wechat.JsapiSignature(ticket, nonce, ts, fullURL),
		"EOS_ACCOUNT":            checker.EOSAccount,
		"request.user.subscribe":  "false",
		"request.user.headimgurl": "",
	}
	if openid, ok := s.sessionOpenid(r); ok {
		if u, err := s.Store.GetUser(openid); err == nil {
			if u.HeadImgURL != nil {
				vars["request.user.headimgurl"] = *u.HeadImgURL
			}
			if u.Subscribe {
				vars["request.user.subscribe"] = "true"
			}
			// Django 传 Profile 对象（可能为 None，模板里取属性静默为 ''）。
			if p, err := s.Store.GetEosProfileByOwner(openid); err == nil {
				vars["eosram_profile.available_quota"] = model.PyFloat(p.AvailableQuota())
				vars["eosram_profile.memo"] = p.Memo
			}
		}
	}
	s.renderTemplate(w, r, "eosram/templates/eosram/index.html", vars)
}
