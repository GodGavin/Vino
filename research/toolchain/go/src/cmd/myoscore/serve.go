// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// serveState is the HTTP front-end over a ctlState. All access to the
// generation manager is serialized by st.mu so concurrent HTTP requests cannot
// race, and module invocations are serialized by InvokeModule.
type serveState struct {
	st   *ctlState
	host CtlHost
	quit chan struct{}
}

// RunHTTPServe runs the module-management HTTP service on addr (for example
// "127.0.0.1:8088") until the host decides to stop: POST /admin/quit, or the
// listener fails. initialPaths are loaded before serving starts, the first one
// activated. The host stays alive with no modules loaded too, so modules can be
// loaded and run at any time through the /admin endpoints and /api/run.
func RunHTTPServe(host CtlHost, addr string, initialPaths []string) error {
	if addr == "" {
		addr = "127.0.0.1:8088"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return serveOnListener(host, ln, initialPaths)
}

func serveOnListener(host CtlHost, ln net.Listener, initialPaths []string) error {
	st := &ctlState{host: host, mgr: NewGenerationManager(), gens: map[uint64]*ctlGen{}, routeHeld: map[string]uint64{}}
	sv := &serveState{st: st, host: host, quit: make(chan struct{})}
	for i, p := range initialPaths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		cg, err := st.loadGen(p, i == 0)
		if err != nil {
			ln.Close()
			return err
		}
		host.Out("loaded gen %d: %s\n", cg.id, cg.entryName)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", sv.handleIndex)
	mux.HandleFunc("/api/status", sv.handleStatus)
	mux.HandleFunc("/api/run", sv.handleRun)
	mux.HandleFunc("/admin/load", sv.handleLoad)
	mux.HandleFunc("/admin/update", sv.handleUpdate)
	mux.HandleFunc("/admin/activate", sv.handleActivate)
	mux.HandleFunc("/admin/rollback", sv.handleRollback)
	mux.HandleFunc("/admin/retire", sv.handleRetire)
	mux.HandleFunc("/admin/unload", sv.handleUnload)
	mux.HandleFunc("/admin/route/set", sv.handleRouteSet)
	mux.HandleFunc("/admin/route/rollback", sv.handleRouteRollback)
	mux.HandleFunc("/admin/quit", sv.handleQuit)
	srv := &http.Server{Handler: mux}
	host.Out("myos http serve listening on http://%s (GET /api/run /api/status; POST /admin/load /admin/update /admin/activate /admin/rollback /admin/retire /admin/unload /admin/route/set /admin/route/rollback /admin/quit)\n", ln.Addr().String())
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-sv.quit:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
		<-errc
		host.Out("http serve stopped: host exited by itself (quit)\n")
		return nil
	case err := <-errc:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func (sv *serveState) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
	sv.host.Out("[http] %s %s -> %d\n", r.Method, r.URL.RequestURI(), status)
}

func (sv *serveState) fail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	sv.writeJSON(w, r, status, map[string]any{"error": msg, "host_alive": true})
}

func (sv *serveState) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		sv.fail(w, r, http.StatusNotFound, "unknown endpoint")
		return
	}
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "myos module management HTTP demo\n")
	fmt.Fprintf(w, "GET  /api/status                          current/previous/routes/generations\n")
	fmt.Fprintf(w, "GET  /api/run[?gen=N|?route=name]         call the current (or selected) module generation; module output is captured\n")
	fmt.Fprintf(w, "POST /admin/load?path=<image.myx>         load a generation (Ready)\n")
	fmt.Fprintf(w, "POST /admin/update?path=<image.myx>       load a generation and make it current (hot update)\n")
	fmt.Fprintf(w, "POST /admin/activate?gen=N                make generation N current\n")
	fmt.Fprintf(w, "POST /admin/rollback                      roll the default route back\n")
	fmt.Fprintf(w, "POST /admin/retire?gen=N                  retire a drained generation\n")
	fmt.Fprintf(w, "POST /admin/unload?gen=N                  physically unload a retired generation\n")
	fmt.Fprintf(w, "POST /admin/route/set?name=X&gen=N        bind named route X to generation N\n")
	fmt.Fprintf(w, "POST /admin/route/rollback?name=X         roll named route X back\n")
	fmt.Fprintf(w, "POST /admin/quit                          host exits by itself\n")
	sv.host.Out("[http] %s %s -> 200\n", r.Method, r.URL.RequestURI())
}

func (sv *serveState) statusJSON() map[string]any {
	st := sv.st
	routes := st.mgr.Routes()
	gens := []map[string]any{}
	for _, id := range st.order {
		cg := st.gens[id]
		state, _ := st.mgr.State(id)
		flags := []string{}
		if id == st.mgr.Current() {
			flags = append(flags, "current")
		}
		for name, rid := range routes {
			if rid == id {
				flags = append(flags, "route:"+name)
			}
		}
		if cg.held {
			flags = append(flags, "held")
		}
		if cg.unmapped {
			flags = append(flags, "unmapped")
		}
		gens = append(gens, map[string]any{
			"id": id, "entry": cg.entryName, "state": stateString(state),
			"refs": cg.gen.Refs(), "flags": strings.Join(flags, " "), "unmapped": cg.unmapped,
		})
	}
	return map[string]any{"current": st.mgr.Current(), "previous": st.mgr.Previous(), "routes": routes, "gens": gens}
}

func (sv *serveState) handleStatus(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use GET /api/status")
		return
	}
	sv.writeJSON(w, r, http.StatusOK, sv.statusJSON())
}

func (sv *serveState) handleRun(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use GET /api/run")
		return
	}
	st := sv.st
	q := r.URL.Query()
	route := q.Get("route")
	genStr := q.Get("gen")
	var (
		id  uint64
		cg  *ctlGen
		g   *Generation
		err error
	)
	switch {
	case route != "":
		g, err = st.mgr.AcquireRoute(route)
		if err != nil {
			sv.fail(w, r, http.StatusNotFound, "route "+route+": "+err.Error())
			return
		}
		id = st.mgr.Routes()[route]
	case genStr != "":
		v, perr := strconv.ParseUint(genStr, 10, 64)
		if perr != nil {
			sv.fail(w, r, http.StatusBadRequest, "bad gen: "+genStr)
			return
		}
		id = v
		g, err = st.mgr.AcquireID(id)
		if err != nil {
			sv.fail(w, r, http.StatusConflict, err.Error())
			return
		}
	default:
		g, err = st.mgr.Acquire()
		if err != nil {
			sv.fail(w, r, http.StatusServiceUnavailable, "no module loaded: use POST /admin/update?path=<image.myx> to load one ("+err.Error()+")")
			return
		}
		id = g.ID
	}
	cg, err = st.gen(id)
	if err != nil {
		st.mgr.Release(g)
		sv.fail(w, r, http.StatusNotFound, err.Error())
		return
	}
	if cg.unmapped {
		st.mgr.Release(g)
		sv.fail(w, r, http.StatusConflict, fmt.Sprintf("generation %d is unmapped", id))
		return
	}
	start := time.Now()
	res, out, callErr := InvokeModule(st.host, cg.entryAddr, 0, 0)
	st.printModuleOutput(id, out)
	st.mgr.Release(g)
	resp := map[string]any{
		"gen": id, "entry": cg.entryName, "result": res, "output": out,
		"host_alive": true, "elapsed_ms": time.Since(start).Milliseconds(),
	}
	if callErr != nil {
		resp["error"] = callErr.Error()
		sv.writeJSON(w, r, http.StatusInternalServerError, resp)
		return
	}
	sv.writeJSON(w, r, http.StatusOK, resp)
}

// genArg parses the required "gen" query parameter under st.mu.
func (sv *serveState) genArg(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	s := strings.TrimSpace(r.URL.Query().Get("gen"))
	if s == "" {
		sv.fail(w, r, http.StatusBadRequest, "missing gen query parameter")
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		sv.fail(w, r, http.StatusBadRequest, "bad gen: "+s)
		return 0, false
	}
	return v, true
}

func (sv *serveState) handleLoad(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/load?path=<image.myx>")
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		sv.fail(w, r, http.StatusBadRequest, "missing path query parameter")
		return
	}
	cg, err := sv.st.loadGen(path, false)
	if err != nil {
		sv.fail(w, r, http.StatusBadRequest, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"gen": cg.id, "entry": cg.entryName, "loaded": true, "current": sv.st.mgr.Current()})
}

func (sv *serveState) handleUpdate(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/update?path=<image.myx>")
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		sv.fail(w, r, http.StatusBadRequest, "missing path query parameter")
		return
	}
	cg, err := sv.st.loadGen(path, true)
	if err != nil {
		sv.fail(w, r, http.StatusBadRequest, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"gen": cg.id, "entry": cg.entryName, "updated": true, "current": sv.st.mgr.Current()})
}

func (sv *serveState) handleActivate(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/activate?gen=N")
		return
	}
	id, ok := sv.genArg(w, r)
	if !ok {
		return
	}
	if err := sv.st.mgr.Activate(id); err != nil {
		sv.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"gen": id, "current": sv.st.mgr.Current()})
}

func (sv *serveState) handleRollback(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/rollback")
		return
	}
	if err := sv.st.mgr.Rollback(); err != nil {
		sv.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"current": sv.st.mgr.Current(), "rolled_back": true})
}

func (sv *serveState) handleRetire(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/retire?gen=N")
		return
	}
	id, ok := sv.genArg(w, r)
	if !ok {
		return
	}
	if _, err := sv.st.gen(id); err != nil {
		sv.fail(w, r, http.StatusNotFound, err.Error())
		return
	}
	if err := sv.st.mgr.Retire(id); err != nil {
		sv.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"gen": id, "retired": true})
}

func (sv *serveState) handleUnload(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/unload?gen=N")
		return
	}
	id, ok := sv.genArg(w, r)
	if !ok {
		return
	}
	cg, err := sv.st.gen(id)
	if err != nil {
		sv.fail(w, r, http.StatusNotFound, err.Error())
		return
	}
	if cg.unmapped {
		sv.fail(w, r, http.StatusConflict, fmt.Sprintf("generation %d is already unmapped", id))
		return
	}
	if state, ok := sv.st.mgr.State(id); !ok || state != GenRetired {
		sv.fail(w, r, http.StatusConflict, fmt.Sprintf("generation %d is not retired (state=%v); retire before physical unload", id, state))
		return
	}
	addr := cg.entryAddr
	cg.entryAddr = 0
	if err := sv.st.host.Unload(cg.token); err != nil {
		cg.entryAddr = addr
		sv.fail(w, r, http.StatusConflict, "unload refused: "+err.Error())
		return
	}
	cg.unmapped = true
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"gen": id, "unloaded": true, "mapping_released": true})
}

func (sv *serveState) handleRouteSet(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/route/set?name=X&gen=N")
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		sv.fail(w, r, http.StatusBadRequest, "missing name query parameter")
		return
	}
	id, ok := sv.genArg(w, r)
	if !ok {
		return
	}
	if err := sv.st.mgr.SetRoute(name, id); err != nil {
		sv.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"route": name, "gen": id, "routes": sv.st.mgr.Routes()})
}

func (sv *serveState) handleRouteRollback(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/route/rollback?name=X")
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		sv.fail(w, r, http.StatusBadRequest, "missing name query parameter")
		return
	}
	if err := sv.st.mgr.RollbackRoute(name); err != nil {
		sv.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"route": name, "gen": sv.st.mgr.Routes()[name], "routes": sv.st.mgr.Routes(), "rolled_back": true})
}

func (sv *serveState) handleQuit(w http.ResponseWriter, r *http.Request) {
	sv.st.mu.Lock()
	defer sv.st.mu.Unlock()
	if r.Method != http.MethodPost {
		sv.fail(w, r, http.StatusMethodNotAllowed, "use POST /admin/quit")
		return
	}
	sv.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "bye": true, "message": "host exits by itself"})
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(sv.quit)
	}()
}

// RunHTTPServeSelfTest starts the HTTP service on a loopback ephemeral port,
// drives the full management flow with real HTTP requests, and lets the host
// exit itself through /admin/quit. It covers: a host alive with zero modules,
// load/update/rollback, retire+unload, module output capture (in the JSON
// response and on the host console), a module calling os.Exit (the host stays
// alive and reports the request), and a module panic (contained by the host).
// It prints "module-http-serve-ok" on success.
func RunHTTPServeSelfTest(host CtlHost, pathA, pathB, pathOutput, pathExit, pathPanic string) error {
	if pathA == "" {
		pathA = "research/proto/build/mod79a-meta.myx"
	}
	if pathB == "" {
		pathB = "research/proto/build/mod79b-meta.myx"
	}
	if pathOutput == "" {
		pathOutput = "research/proto/build/mod95-meta.myx"
	}
	if pathExit == "" {
		pathExit = "research/proto/build/mod96-meta.myx"
	}
	if pathPanic == "" {
		pathPanic = "research/proto/build/mod97-meta.myx"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- serveOnListener(host, ln, nil) }()
	base := "http://" + ln.Addr().String()
	client := &http.Client{Timeout: 60 * time.Second}
	type httpResp struct {
		status int
		body   map[string]any
		raw    string
	}
	do := func(method, path string) (httpResp, error) {
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			return httpResp{}, err
		}
		r, err := client.Do(req)
		if err != nil {
			return httpResp{}, err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return httpResp{}, err
		}
		out := httpResp{status: r.StatusCode, raw: string(b)}
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			out.body = m
		}
		return out, nil
	}
	step := func(format string, args ...any) {
		host.Out("selftest: "+format+"\n", args...)
	}
	check := func(cond bool, format string, args ...any) error {
		if !cond {
			return fmt.Errorf(format, args...)
		}
		return nil
	}
	num := func(m map[string]any, key string) float64 {
		if m == nil {
			return -1
		}
		if v, ok := m[key].(float64); ok {
			return v
		}
		return -1
	}
	str := func(m map[string]any, key string) string {
		if m == nil {
			return ""
		}
		if v, ok := m[key].(string); ok {
			return v
		}
		return ""
	}
	expectStatus := func(r httpResp, err error, want int, what string) error {
		if err != nil {
			return fmt.Errorf("%s: %v", what, err)
		}
		if r.status != want {
			return fmt.Errorf("%s: status %d (want %d): %s", what, r.status, want, r.raw)
		}
		return nil
	}
	q := url.QueryEscape

	// 1. The host is alive with zero modules loaded.
	step("host alive with zero modules")
	r, err := do("GET", "/api/status")
	if err = expectStatus(r, err, 200, "status(empty)"); err != nil {
		return err
	}
	if err = check(num(r.body, "current") == 0, "status(empty): current=%v (want 0)", r.body["current"]); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 503, "run(no module)"); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "error"), "no module"), "run(no module): error=%q", str(r.body, "error")); err != nil {
		return err
	}

	// 2. Hot update: load A, then B; /api/run follows the current generation.
	step("update -> gen1 (Run=1), update -> gen2 (Run=2), rollback -> gen1")
	r, err = do("POST", "/admin/update?path="+q(pathA))
	if err = expectStatus(r, err, 200, "update A"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 1 && num(r.body, "current") == 1, "update A: %s", r.raw); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 200, "run gen1"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 1 && num(r.body, "result") == 1, "run gen1: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/update?path="+q(pathB))
	if err = expectStatus(r, err, 200, "update B"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 2 && num(r.body, "current") == 2, "update B: %s", r.raw); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 200, "run gen2"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 2 && num(r.body, "result") == 2, "run gen2: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/rollback")
	if err = expectStatus(r, err, 200, "rollback"); err != nil {
		return err
	}
	if err = check(num(r.body, "current") == 1, "rollback: %s", r.raw); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 200, "run after rollback"); err != nil {
		return err
	}
	if err = check(num(r.body, "result") == 1, "run after rollback: %s", r.raw); err != nil {
		return err
	}

	// 3. Retire and physically unload the drained previous generation.
	step("retire + unload gen2")
	r, err = do("POST", "/admin/retire?gen=2")
	if err = expectStatus(r, err, 200, "retire gen2"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/unload?gen=2")
	if err = expectStatus(r, err, 200, "unload gen2"); err != nil {
		return err
	}
	if err = check(r.body["unloaded"] == true, "unload gen2: %s", r.raw); err != nil {
		return err
	}
	r, err = do("GET", "/api/status")
	if err = expectStatus(r, err, 200, "status after unload"); err != nil {
		return err
	}
	if err = check(strings.Contains(r.raw, `"unmapped":true`), "status after unload: %s", r.raw); err != nil {
		return err
	}

	// 4. Module output capture: the module's own stdout/stderr/log output is
	// returned in the JSON response and shown on the host console.
	step("module output capture (gen3, mod95)")
	r, err = do("POST", "/admin/load?path="+q(pathOutput))
	if err = expectStatus(r, err, 200, "load output module"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 3, "load output module: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/activate?gen=3")
	if err = expectStatus(r, err, 200, "activate gen3"); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 200, "run gen3"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 3 && num(r.body, "result") == 42, "run gen3: %s", r.raw); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "output"), "module-output-line"), "run gen3: module output missing: %q", str(r.body, "output")); err != nil {
		return err
	}
	// A draining (previous) generation is still callable through ?gen=.
	r, err = do("GET", "/api/run?gen=1")
	if err = expectStatus(r, err, 200, "run draining gen1"); err != nil {
		return err
	}
	if err = check(num(r.body, "result") == 1, "run draining gen1: %s", r.raw); err != nil {
		return err
	}

	// 5. A module calling os.Exit cannot exit the host.
	step("module os.Exit(7) is ignored; host stays alive (gen4, mod96)")
	r, err = do("POST", "/admin/load?path="+q(pathExit))
	if err = expectStatus(r, err, 200, "load exit module"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 4, "load exit module: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/activate?gen=4")
	if err = expectStatus(r, err, 200, "activate gen4"); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 500, "run exit module"); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "error"), "requested exit (code 7)"), "run exit module: error=%q", str(r.body, "error")); err != nil {
		return err
	}
	if err = check(r.body["host_alive"] == true, "run exit module: host_alive missing: %s", r.raw); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "output"), "before-exit-line"), "run exit module: output=%q", str(r.body, "output")); err != nil {
		return err
	}
	if err = check(!strings.Contains(str(r.body, "output"), "after-exit-line"), "run exit module: module continued after os.Exit: %q", str(r.body, "output")); err != nil {
		return err
	}
	r, err = do("GET", "/api/status")
	if err = expectStatus(r, err, 200, "status after module exit request"); err != nil {
		return err
	}
	if err = check(num(r.body, "current") == 4, "status after module exit request: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/activate?gen=3")
	if err = expectStatus(r, err, 200, "activate gen3"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/retire?gen=4")
	if err = expectStatus(r, err, 200, "retire gen4"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/unload?gen=4")
	if err = expectStatus(r, err, 200, "unload gen4"); err != nil {
		return err
	}

	// 6. A module panic is contained by the host.
	step("module panic is contained; host stays alive (gen5, mod97)")
	r, err = do("POST", "/admin/load?path="+q(pathPanic))
	if err = expectStatus(r, err, 200, "load panic module"); err != nil {
		return err
	}
	if err = check(num(r.body, "gen") == 5, "load panic module: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/activate?gen=5")
	if err = expectStatus(r, err, 200, "activate gen5"); err != nil {
		return err
	}
	r, err = do("GET", "/api/run")
	if err = expectStatus(r, err, 500, "run panic module"); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "error"), "module panic"), "run panic module: error=%q", str(r.body, "error")); err != nil {
		return err
	}
	if err = check(strings.Contains(str(r.body, "output"), "before-panic-line"), "run panic module: output=%q", str(r.body, "output")); err != nil {
		return err
	}
	r, err = do("GET", "/api/status")
	if err = expectStatus(r, err, 200, "status after module panic"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/activate?gen=3")
	if err = expectStatus(r, err, 200, "activate gen3"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/retire?gen=5")
	if err = expectStatus(r, err, 200, "retire gen5"); err != nil {
		return err
	}
	r, err = do("POST", "/admin/unload?gen=5")
	if err = expectStatus(r, err, 200, "unload gen5"); err != nil {
		return err
	}

	// 7. Final state: gen3 is current; the host exits by itself on /admin/quit.
	step("final status, then host quits by itself")
	r, err = do("GET", "/api/status")
	if err = expectStatus(r, err, 200, "final status"); err != nil {
		return err
	}
	if err = check(num(r.body, "current") == 3, "final status: %s", r.raw); err != nil {
		return err
	}
	if err = check(strings.Contains(r.raw, `"entry":"myos/mod79.Run"`), "final status: gen1 entry missing: %s", r.raw); err != nil {
		return err
	}
	r, err = do("POST", "/admin/quit")
	if err = expectStatus(r, err, 200, "quit"); err != nil {
		return err
	}
	if err = check(r.body["bye"] == true, "quit: %s", r.raw); err != nil {
		return err
	}
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("http serve after quit: %v", err)
		}
	case <-time.After(10 * time.Second):
		return fmt.Errorf("http serve did not stop after /admin/quit")
	}
	host.Out("module-http-serve-ok\n")
	return nil
}
