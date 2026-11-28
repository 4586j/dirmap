package adapter

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"dirmap/internal/core"
)

func testServer(t *testing.T) (*httptest.Server, Deps, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := core.OpenDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.InitSchema(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	mapDir := filepath.Join(dir, "map")
	if err := os.MkdirAll(mapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	md := "| 路径 | 技术栈 | 用途 | 依据 | 备注 |\n|---|---|---|---|---|\n" +
		"| `D:\\agent\\agent` | Python | 旧用途 | README | |\n"
	if err := os.WriteFile(filepath.Join(mapDir, "01-代码项目.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	old := core.WriteRoots
	core.WriteRoots = []string{mapDir}
	t.Cleanup(func() { core.WriteRoots = old })

	core.Upsert(db, core.Entry{Path: `D:\agent\agent`, Drive: "D", Kind: "project", Name: "agent", Purpose: "旧用途", Source: "map"})

	d := Deps{DB: db, MapDirs: []string{mapDir}}
	mux := http.NewServeMux()
	RegisterREST(mux, d)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, d, mapDir
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestRESTManifest(t *testing.T) {
	srv, _, _ := testServer(t)
	code, m := getJSON(t, srv.URL+"/api/manifest")
	if code != 200 || m["ok"] != true {
		t.Fatalf("manifest 应 200/ok，得 %d %#v", code, m)
	}
	impl, _ := m["implemented"].([]any)
	if len(impl) != 14 {
		t.Fatalf("implemented 应为 14 个工具，得 %d", len(impl))
	}
}

func TestRESTSearchValidation(t *testing.T) {
	srv, _, _ := testServer(t)
	if code, _ := getJSON(t, srv.URL+"/api/search"); code != 400 {
		t.Fatalf("缺少 q 应 400，得 %d", code)
	}
	code, m := getJSON(t, srv.URL+"/api/search?q=agent")
	if code != 200 || m["count"].(float64) != 1 {
		t.Fatalf("搜索应命中 1 条，得 %d %#v", code, m)
	}
}

func TestRESTMethodGuard(t *testing.T) {
	srv, _, _ := testServer(t)
	resp, err := http.Post(srv.URL+"/api/search", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("GET-only 端点收到 POST 应 405，得 %d", resp.StatusCode)
	}
	if resp.Header.Get("Allow") != http.MethodGet {
		t.Fatalf("405 应带 Allow: GET，得 %q", resp.Header.Get("Allow"))
	}
}

func TestRESTMapUpdate(t *testing.T) {
	srv, _, mapDir := testServer(t)
	body, _ := json.Marshal(map[string]string{"path": `D:\agent\agent`, "purpose": "统一 Agent 内核"})
	resp, err := http.Post(srv.URL+"/api/map/update", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("写回合法路径应 200，得 %d", resp.StatusCode)
	}
	data, _ := os.ReadFile(filepath.Join(mapDir, "01-代码项目.md"))
	if !bytes.Contains(data, []byte("统一 Agent 内核")) {
		t.Fatalf("REST 写回未落盘:\n%s", data)
	}

	// 缺 purpose → 400
	bad, _ := json.Marshal(map[string]string{"path": `D:\agent\agent`})
	r2, err := http.Post(srv.URL+"/api/map/update", "application/json", bytes.NewReader(bad))
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	if r2.StatusCode != 400 {
		t.Fatalf("缺 purpose 应 400，得 %d", r2.StatusCode)
	}
}

func TestRESTHealthAuditAndMapAdd(t *testing.T) {
	srv, _, mapDir := testServer(t)

	// /api/health
	code, h := getJSON(t, srv.URL+"/api/health")
	if code != 200 || h["ok"] != true {
		t.Fatalf("health 应返回 200/ok，得 %d %#v", code, h)
	}

	// /api/audit
	code, a := getJSON(t, srv.URL+"/api/audit")
	if code != 200 || a["ok"] != true {
		t.Fatalf("audit 应返回 200/ok，得 %d %#v", code, a)
	}

	// /api/extensions
	code, ex := getJSON(t, srv.URL+"/api/extensions")
	if code != 200 || ex["ok"] != true {
		t.Fatalf("extensions 应返回 200/ok，得 %d %#v", code, ex)
	}

	// /api/search?verify_exists=true
	code, s := getJSON(t, srv.URL+"/api/search?q=agent&verify_exists=true")
	if code != 200 || s["count"].(float64) != 1 {
		t.Fatalf("verify_exists 搜索应命中 1 条，得 %d %#v", code, s)
	}

	// POST /api/map/add
	body, _ := json.Marshal(map[string]string{
		"path":     `D:\agent\rest_new`,
		"category": "代码项目",
		"tech":     "Go",
		"purpose":  "REST 新增项目",
	})
	resp, err := http.Post(srv.URL+"/api/map/add", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/map/add 应 200，得 %d", resp.StatusCode)
	}
	data, _ := os.ReadFile(filepath.Join(mapDir, "01-代码项目.md"))
	if !bytes.Contains(data, []byte("REST 新增项目")) {
		t.Fatalf("REST 新增条目未落盘:\n%s", data)
	}
}