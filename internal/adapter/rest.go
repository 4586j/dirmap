package adapter

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// REST 面：把工具镜像成普通 HTTP 端点，任何脚本/agent 无需 MCP 协议即可消费。
// 只读工具用 GET（query 参数），rescan 用 POST（JSON body）。逻辑全部复用 tools.go，
// 与 MCP 口径一致。仅由 ServeHTTP 挂在 loopback 上。

// RegisterREST 在 mux 上注册 /api/* 路由。
func RegisterREST(mux *http.ServeMux, d Deps) {
	route(mux, http.MethodGet, "/api/manifest", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, Manifest())
	})

	route(mux, http.MethodGet, "/api/health", func(w http.ResponseWriter, _ *http.Request) {
		st := HealthStatus(d)
		code := http.StatusOK
		if ok, _ := st["ok"].(bool); !ok {
			code = http.StatusServiceUnavailable
		}
		writeJSON(w, code, st)
	})

	route(mux, http.MethodGet, "/api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		hasSkills := qBool(q.Get("has_skills"))
		hasMCPs := qBool(q.Get("has_mcps"))
		if q.Get("q") == "" && !hasSkills && !hasMCPs {
			badRequest(w, "缺少必填参数 q（或指定 has_skills / has_mcps）")
			return
		}
		out, err := searchProjects(d, searchIn{
			Query: q.Get("q"), Drive: q.Get("drive"), Category: q.Get("category"),
			Kind: q.Get("kind"), Limit: qInt(q.Get("limit"), 20),
			VerifyExists: qBool(q.Get("verify_exists")),
			HasSkills:    hasSkills,
			HasMCPs:      hasMCPs,
		})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/locate", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		if name == "" {
			badRequest(w, "缺少必填参数 name")
			return
		}
		out, err := locateTool(d, locateIn{Name: name})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/map", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := getMap(d, getMapIn{Drive: q.Get("drive"), Category: q.Get("category")})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/audit", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := auditMap(d, auditIn{ScanPath: q.Get("scan_path"), Depth: qInt(q.Get("depth"), 3)})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/extensions", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := projectExtensions(d, extensionsIn{
			Path:  q.Get("path"),
			Query: q.Get("q"),
			Drive: q.Get("drive"),
			Type:  q.Get("type"),
			Limit: qInt(q.Get("limit"), 50),
		})
		respond(w, out, err)
	})

	route(mux, http.MethodPost, "/api/map/update", func(w http.ResponseWriter, r *http.Request) {
		var in updateMapIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			badRequest(w, "JSON body 解析失败: "+err.Error())
			return
		}
		if in.Path == "" || in.Purpose == "" {
			badRequest(w, "缺少必填字段 path/purpose")
			return
		}
		out, err := updateMapEntry(d, in)
		respond(w, out, err)
	})

	route(mux, http.MethodPost, "/api/map/add", func(w http.ResponseWriter, r *http.Request) {
		var in addMapIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			badRequest(w, "JSON body 解析失败: "+err.Error())
			return
		}
		if in.Path == "" || in.Category == "" || in.Purpose == "" {
			badRequest(w, "缺少必填字段 path/category/purpose")
			return
		}
		out, err := addMapEntry(d, in)
		respond(w, out, err)
	})

	route(mux, http.MethodPost, "/api/rescan", func(w http.ResponseWriter, r *http.Request) {
		var in rescanIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			badRequest(w, "JSON body 解析失败: "+err.Error())
			return
		}
		if in.Path == "" {
			badRequest(w, "缺少必填字段 path")
			return
		}
		out, err := rescan(d, in)
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/everything", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("q") == "" {
			badRequest(w, "缺少必填参数 q")
			return
		}
		out, err := everythingSearch(d, everythingIn{Query: q.Get("q"), Limit: qInt(q.Get("limit"), 50)})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/disk/top", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := diskTop(d, diskTopIn{
			By: q.Get("by"), Last: q.Get("last"), Contains: q.Get("contains"),
			Limit: qInt(q.Get("limit"), 20), Usage: qBool(q.Get("usage")),
		})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/disk/alerts", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := diskAlerts(d, diskAlertsIn{Last: q.Get("last"), Limit: qInt(q.Get("limit"), 50)})
		respond(w, out, err)
	})

	route(mux, http.MethodGet, "/api/activity", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("path") == "" {
			badRequest(w, "缺少必填参数 path")
			return
		}
		out, err := projectActivity(d, activityIn{Path: q.Get("path"), Last: q.Get("last")})
		respond(w, out, err)
	})
}

// ----------  helpers ----------

func route(mux *http.ServeMux, method, path string, h http.HandlerFunc) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "请用 " + method})
			return
		}
		h(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func respond(w http.ResponseWriter, out any, err error) {
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": msg})
}

func qInt(s string, def int) int {
	if s == "" {
		return def
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

func qBool(s string) bool {
	return s == "true" || s == "1"
}