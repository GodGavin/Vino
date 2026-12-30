package api

// 前端资源层（任务 #6）：读取 WeCron Django 项目根下的模板、静态资源与
// 海报素材。Django 模板（common_index.html / index.html / under_construction.html）
// 里的 {% static %}/{{ }} 标签在此渲染为 /static/ 路径与运行时变量；
// WeCron 部署时这些文件随项目分发，运行时从磁盘读取（不走 go:embed，
// 便于直接复用官方仓库的资源且二进制保持精简）。

import (
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// AssetSource 读取 Django 项目根（WeCron/WeCron）下的资源，
// rel 为相对该根的正斜杠路径（如 "remind/asserts/STHEITI.ttf"）。
type AssetSource interface {
	Read(rel string) ([]byte, error)
	Exists(rel string) bool
}

// fsAssets 基于 fs.FS 的 AssetSource 实现：embed FS 与 os.DirFS 磁盘目录共用
// 同一逻辑（read-only 文件系统视图，路径始终是正斜杠）。
type fsAssets struct {
	fs fs.FS
}

func (a fsAssets) Read(rel string) ([]byte, error) {
	return fs.ReadFile(a.fs, rel)
}

func (a fsAssets) Exists(rel string) bool {
	_, err := fs.Stat(a.fs, rel)
	return err == nil
}

// FSAssetSource 把任意只读 fs.FS 包装为 AssetSource（给内嵌资源的 go:embed FS 用）。
func FSAssetSource(fsys fs.FS) AssetSource { return fsAssets{fs: fsys} }

// diskAssets 磁盘目录版 AssetSource；root 为空时任何 Read 都会 ENOENT。
func diskAssets(root string) AssetSource {
	return FSAssetSource(os.DirFS(root))
}

// mapAssets 测试用内存版 AssetSource。
type mapAssets map[string][]byte

func (m mapAssets) Read(rel string) ([]byte, error) {
	if b, ok := m[rel]; ok {
		return b, nil
	}
	return nil, os.ErrNotExist
}

func (m mapAssets) Exists(rel string) bool {
	_, ok := m[rel]
	return ok
}

// resolveAssetRoot 从当前工作目录向上探测 WeCron Django 项目根
// （含 remind/、common/、eosram/ 的目录）。找不到返回空串。
func resolveAssetRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		for _, cand := range []string{"WeCron/WeCron", "wecron/WeCron"} {
			p := filepath.Join(dir, filepath.FromSlash(cand))
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				if _, err := os.Stat(filepath.Join(p, "remind")); err == nil {
					return p
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// embeddedDefault 内嵌前端资源（构建期 go:embed，见仓库根 embed_assets.go）。
// 当磁盘探测不到 WeCron/WeCron 时兜底，使单二进制拷到任意机器也能渲染页面，
// 修复了"只拷 wecrongo.exe 到新机器访问 / 返回 404"的问题。
var embeddedDefault AssetSource

// SetEmbeddedAssets 注册构建期内嵌资源兜底；main 启动装配时调用一次。
func SetEmbeddedAssets(a AssetSource) { embeddedDefault = a }

// asset 返回 AssetSource，优先级：Server.Assets（注入/测试）→ 磁盘上的
// WeCron/WeCron（开发期改模板即时生效）→ 内嵌资源（发布单文件）→ 空磁盘源。
// 模板/静态/素材都从统一源读取，路径与 Python 版一致。
func (s *Server) asset() AssetSource {
	if s.Assets != nil {
		return s.Assets
	}
	if root := resolveAssetRoot(); root != "" {
		return diskAssets(root)
	}
	if embeddedDefault != nil {
		return embeddedDefault
	}
	return diskAssets("")
}

// istatic 把 Django 静态 URL 前缀映射为相对项目根的两个搜索前缀
// （与 Django 的 staticfiles app 的 finders 顺序一致：remind 在前）。
var istaticBases = []string{"remind/static/", "common/static/", "eosram/static/"}

// serveStatic 处理 /static/：Django 静态文件服务（DEBUG 时的 runserver 行为）。
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/static/")
	if rel == "" || strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	a := s.asset()
	for _, base := range istaticBases {
		if !a.Exists(base + rel) {
			continue
		}
		data, err := a.Read(base + rel)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		ct := mime.TypeByExtension(filepath.Ext(rel))
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	http.NotFound(w, r)
}

// renderDjangoTemplate 渲染本项目用到的 Django 模板子集：
//
//	{% load staticfiles %} / {% load static %} → 空
//	{% static "path" %}（或单引号）            → /static/path
//	{% if name != None %}…{% endif %}         → vars[name] 存在且非空时渲染内层
//	{{ var }}                                  → vars[var]（缺失 → 空串，Django 静默）
//	{{ var|lower }}                            → 变量值经 lower 过滤
//	{# ... #}                                  → 空（注释，单行）
//
// 点分变量（如 eosram_profile.available_quota）由调用方预先算好放进 vars，
// 这里按原名字面量查询。用来自营销首页 / SPA 页 / under_construction / eosram。
func renderDjangoTemplate(src string, vars map[string]string) string {
	var b strings.Builder
	renderDjangoSegment(&b, src, vars)
	return b.String()
}

// renderDjangoSegment 渲染 src 的模板子集；{% if %} 的内层会递归调用本函数。
func renderDjangoSegment(b *strings.Builder, src string, vars map[string]string) {
	i := 0
	for i < len(src) {
		jTpl := strings.Index(src[i:], "{%")
		jVar := strings.Index(src[i:], "{{")
		jCom := strings.Index(src[i:], "{#")
		j := len(src)
		kind := 0
		if jTpl >= 0 && i+jTpl < j {
			j, kind = i+jTpl, 1
		}
		if jVar >= 0 && i+jVar < j {
			j, kind = i+jVar, 2
		}
		if jCom >= 0 && i+jCom < j {
			j, kind = i+jCom, 3
		}
		if kind == 0 {
			b.WriteString(src[i:])
			return
		}
		b.WriteString(src[i:j])
		switch kind {
		case 1: // {% ... %}
			end := strings.Index(src[j+2:], "%}")
			if end < 0 {
				b.WriteString(src[j:])
				return
			}
			inner := src[j+2 : j+2+end]
			trimmed := strings.TrimSpace(inner)
			if strings.HasPrefix(trimmed, "if ") {
				// {% if name != None %}…{% endif %}
				after := j + 2 + end + 2
				eTpl := strings.Index(src[after:], "{%")
				if eTpl < 0 {
					b.WriteString(src[j:])
					return
				}
				eEnd := strings.Index(src[after+eTpl+2:], "%}")
				if eEnd < 0 {
					b.WriteString(src[j:])
					return
				}
				if strings.TrimSpace(src[after+eTpl+2:after+eTpl+2+eEnd]) == "endif" {
					cond := strings.TrimSpace(strings.TrimPrefix(trimmed, "if"))
					name := strings.TrimSpace(strings.SplitN(cond, "!=", 2)[0])
					// Django：变量缺失或为 None → 整块不输出；存在且非空 → 递归渲染内层。
					if v, ok := vars[name]; ok && v != "" {
						renderDjangoSegment(b, src[after:after+eTpl], vars)
					}
					i = after + eTpl + 2 + eEnd + 2
					continue
				}
			}
			b.WriteString(tagStatic(inner))
			i = j + 2 + end + 2
		case 2: // {{ ... }}
			end := strings.Index(src[j+2:], "}}")
			if end < 0 {
				b.WriteString(src[j:])
				return
			}
			raw := strings.TrimSpace(src[j+2 : j+2+end])
			name := raw
			if k := strings.Index(raw, "|"); k >= 0 {
				name = strings.TrimSpace(raw[:k])
			}
			if v, ok := vars[name]; ok {
				out := v
				for _, f := range strings.Split(raw, "|")[1:] {
					f = strings.TrimSpace(f)
					if f == "lower" {
						out = strings.ToLower(out)
					}
				}
				b.WriteString(out)
			}
			i = j + 2 + end + 2
		case 3: // {# ... #}
			end := strings.Index(src[j+2:], "#}")
			if end < 0 {
				return
			}
			i = j + 2 + end + 2
		}
	}
}

// tagStatic 处理 {{ static }} 块的内容（不含定界符）：
// load → 空；static "p" → 静态 URL；其它原样输出。
func tagStatic(inner string) string {
	inner = strings.TrimSpace(inner)
	if strings.HasPrefix(inner, "load") {
		return ""
	}
	if strings.HasPrefix(inner, "static") {
		rest := strings.TrimSpace(strings.TrimPrefix(inner, "static"))
		if len(rest) >= 2 {
			q := rest[0]
			if (q == '"' || q == '\'') && len(rest) >= 3 {
				if end := strings.IndexRune(rest[1:], rune(q)); end >= 0 {
					return "/static/" + rest[1 : 1+end]
				}
			}
		}
	}
	return "{% " + inner + " %}"
}
