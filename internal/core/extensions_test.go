package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectProjectExtensionsAndSanitization(t *testing.T) {
	proj := t.TempDir()

	// 1. 项目级 Skill（多行 folded description + 单行）
	s1Dir := filepath.Join(proj, ".agents", "skills", "deploy-helper")
	if err := os.MkdirAll(s1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s1 := "---\nname: deploy-helper\ndescription: >-\n  Automates staging deploy\n  and rollback verification.\n---\n# Body\n"
	_ = os.WriteFile(filepath.Join(s1Dir, "SKILL.md"), []byte(s1), 0o644)

	s2Dir := filepath.Join(proj, ".claude", "skills", "sql-check")
	if err := os.MkdirAll(s2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s2 := "---\ndescription: \"Check SQL migrations\"\n---\n"
	_ = os.WriteFile(filepath.Join(s2Dir, "SKILL.md"), []byte(s2), 0o644)

	// 2. 项目级 MCP（包含敏感 env / args / headers / URL query & userinfo，验证必须被脱敏丢弃）
	mcpJSON := `{
		"mcpServers": {
			"local-db": {
				"command": "C:\\tools\\postgres-mcp.exe",
				"args": ["--password", "SUPER_SECRET_ARG"],
				"env": {"DB_PASSWORD": "SUPER_SECRET_ENV"}
			},
			"remote-docs": {
				"url": "https://user:SUPER_SECRET_PASS@mcp.example.com/v1/mcp?API_KEY=SUPER_SECRET_KEY#frag",
				"headers": {"Authorization": "Bearer SUPER_SECRET_HEADER"}
			}
		}
	}`
	_ = os.WriteFile(filepath.Join(proj, ".mcp.json"), []byte(mcpJSON), 0o644)

	// 3. VS Code servers 键兼容
	vsDir := filepath.Join(proj, ".vscode")
	_ = os.MkdirAll(vsDir, 0o755)
	_ = os.WriteFile(filepath.Join(vsDir, "mcp.json"), []byte(`{"servers":{"playwright":{"type":"stdio","command":"npx"}}}`), 0o644)

	skills, mcps := DetectProjectExtensions(proj)
	if len(skills) != 2 {
		t.Fatalf("应探测到 2 个项目级 skill，得 %#v", skills)
	}
	if skills[0].Name != "deploy-helper" || !strings.Contains(skills[0].Description, "Automates staging deploy") {
		t.Fatalf("folded YAML description 解析异常: %#v", skills[0])
	}
	if skills[1].Name != "sql-check" || skills[1].Description != "Check SQL migrations" {
		t.Fatalf("默认目录名 skill 解析异常: %#v", skills[1])
	}

	if len(mcps) != 3 {
		t.Fatalf("应探测到 3 个项目级 MCP，得 %#v", mcps)
	}
	byName := map[string]ProjectMCP{}
	for _, m := range mcps {
		byName[m.Name] = m
		joined := m.Name + " " + m.Transport + " " + m.Target + " " + m.Source
		if strings.Contains(joined, "SUPER_SECRET") {
			t.Fatalf("脱敏失败！结果泄漏了敏感内容: %#v", m)
		}
	}
	if byName["local-db"].Transport != "stdio" || byName["local-db"].Target != "postgres-mcp.exe" {
		t.Fatalf("stdio MCP 应仅保留命令基名，得 %#v", byName["local-db"])
	}
	if byName["remote-docs"].Transport != "http" || byName["remote-docs"].Target != "https://mcp.example.com/v1/mcp" {
		t.Fatalf("http MCP URL 未正确脱敏，得 %#v", byName["remote-docs"])
	}
	if byName["playwright"].Target != "npx" {
		t.Fatalf("VS Code servers 键解析失败: %#v", byName["playwright"])
	}

	// 4. 敏感目录必须返回空
	oldSens := SensitivePaths
	SensitivePaths = append([]string{proj}, oldSens...)
	defer func() { SensitivePaths = oldSens }()
	sSens, mSens := DetectProjectExtensions(proj)
	if len(sSens) != 0 || len(mSens) != 0 {
		t.Fatalf("敏感项目不应读取任何 skill/mcp，得 skills=%#v mcps=%#v", sSens, mSens)
	}
}

func TestSchemaMigrationAndExtensionSearch(t *testing.T) {
	// 1. 构造旧版 5 列 FTS5 schema 数据库，验证 InitSchema 平滑迁移不丢数据
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := OpenDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	legacySQL := `
	CREATE TABLE entries (
		id INTEGER PRIMARY KEY, path TEXT UNIQUE NOT NULL, drive TEXT NOT NULL, kind TEXT NOT NULL,
		name TEXT, purpose TEXT, category TEXT, tags TEXT, tech TEXT, markers TEXT, mtime INTEGER,
		source TEXT, sensitive INTEGER NOT NULL DEFAULT 0, updated INTEGER
	);
	CREATE VIRTUAL TABLE entries_fts USING fts5(path, name, purpose, tags, tech, content='entries', content_rowid='id', tokenize='trigram');
	INSERT INTO entries(path,drive,kind,name,purpose,category,tags,tech,source)
	VALUES('D:\legacy\app','D','project','app','旧版保留项目','代码项目','[]','Go','map');
	`
	if _, err := db.Exec(legacySQL); err != nil {
		t.Fatal(err)
	}

	// 执行迁移
	if err := InitSchema(db); err != nil {
		t.Fatalf("旧库平滑迁移失败: %v", err)
	}

	// 验证旧记录仍在且可搜
	rows, err := Search(db, "旧版保留", "", "", "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("迁移后旧数据丢失或 FTS 失效: err=%v rows=%#v", err, rows)
	}

	// 2. 通过 UpsertScan 给地图项目补充 skills/mcps，验证保留人工语义且可搜到 skill/mcp
	if err := UpsertScan(db, Entry{
		Path: `D:\legacy\app`, Drive: "D", Kind: "project", Name: "app",
		Purpose: "扫描覆盖测试", Category: "扫描", Source: "scan",
		Skills: []ProjectSkill{{Name: "k8s-debug", Description: "诊断集群 Pod 故障", Source: ".agents/skills/k8s-debug/SKILL.md"}},
		MCPs:   []ProjectMCP{{Name: "grafana-mcp", Transport: "http", Target: "https://grafana.local/mcp", Source: ".mcp.json"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 搜 Skill 名命中
	rows, err = Search(db, "k8s-debug", "", "", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Purpose != "旧版保留项目" || len(rows[0].Skills) != 1 {
		t.Fatalf("应通过 skill 名命中并保留人工用途，得 err=%v rows=%#v", err, rows)
	}
	// 搜 MCP 名命中 + HasMCPs 过滤
	rows, err = SearchWithOptions(db, SearchOptions{Query: "grafana-mcp", HasMCPs: true})
	if err != nil || len(rows) != 1 || len(rows[0].MCPs) != 1 {
		t.Fatalf("应通过 MCP 名 + HasMCPs 命中，得 err=%v rows=%#v", err, rows)
	}

	// 3. 模拟 LoadMaps 再次 Upsert 同一地图条目（不带 skills/mcps），验证已扫出的扩展元数据不会被清空
	if err := Upsert(db, Entry{
		Path: `D:\legacy\app`, Drive: "D", Kind: "project", Name: "app",
		Purpose: "旧版保留项目（地图重载）", Category: "代码项目", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = SearchWithOptions(db, SearchOptions{HasSkills: true, HasMCPs: true})
	if err != nil || len(rows) != 1 || len(rows[0].Skills) != 1 || len(rows[0].MCPs) != 1 {
		t.Fatalf("地图重载不应抹掉已扫出的 skills/mcps，得 err=%v rows=%#v", err, rows)
	}
}
