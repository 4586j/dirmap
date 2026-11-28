package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tempDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := InitSchema(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestUpsertAndSearch(t *testing.T) {
	db := tempDB(t)
	e := Entry{
		Path: `D:\agent\agent`, Drive: "D", Kind: "project", Name: "agent",
		Purpose: "多智能体编排内核", Category: "代码项目", Tags: []string{"Python"},
		Tech: "Python", Source: "map", Updated: time.Now().Unix(),
	}
	if err := Upsert(db, e); err != nil {
		t.Fatal(err)
	}
	// FTS trigram：>=3 字中文子串
	rows, err := Search(db, "多智能体", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Path != e.Path {
		t.Fatalf("FTS 中文子串应命中 1 条，得 %#v", rows)
	}
	// 短词 LIKE 兜底
	rows, err = Search(db, "Py", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("短词 LIKE 应命中 1 条，得 %d", len(rows))
	}
	// Upsert 幂等更新
	e.Purpose = "统一 Agent 内核"
	if err := Upsert(db, e); err != nil {
		t.Fatal(err)
	}
	n, _ := CountEntries(db)
	if n != 1 {
		t.Fatalf("同 path Upsert 不应新增行，count=%d", n)
	}
	rows, _ = Search(db, "统一 Agent", "", "", "", 10)
	if len(rows) != 1 || rows[0].Purpose != "统一 Agent 内核" {
		t.Fatalf("更新后 FTS 应反映新用途，得 %#v", rows)
	}
}

func TestByPathPrefix(t *testing.T) {
	db := tempDB(t)
	for _, p := range []string{`D:\agent\agent`, `D:\agent\coder`, `D:\other\x`} {
		if err := Upsert(db, Entry{Path: p, Drive: "D", Kind: "project", Name: filepath.Base(p), Source: "map"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ByPathPrefix(db, `D:\agent`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("前缀 D:\\agent 应命中 2 条，得 %d", len(rows))
	}
}

func TestSearchFilters(t *testing.T) {
	db := tempDB(t)
	Upsert(db, Entry{Path: `D:\a`, Drive: "D", Kind: "tool", Name: "a", Purpose: "rust 工具", Source: "map"})
	Upsert(db, Entry{Path: `E:\b`, Drive: "E", Kind: "project", Name: "b", Purpose: "rust 项目", Source: "map"})
	rows, _ := Search(db, "rust", "D", "", "", 10)
	if len(rows) != 1 || rows[0].Drive != "D" {
		t.Fatalf("盘符过滤失败: %#v", rows)
	}
	rows, _ = Search(db, "rust", "", "", "tool", 10)
	if len(rows) != 1 || rows[0].Kind != "tool" {
		t.Fatalf("类型过滤失败: %#v", rows)
	}
}

func TestSearchMultiTokenAndEmptySlice(t *testing.T) {
	db := tempDB(t)
	if err := Upsert(db, Entry{
		Path: `D:\al\tools\diskwatch`, Drive: "D", Kind: "project", Name: "diskwatch",
		Purpose: "Rust 开发的磁盘活动监控项目", Category: "代码项目", Tags: []string{"Rust"},
		Tech: "Rust", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	// 长词(rust) + 非连续短词(项目) 混合查询
	rows, err := Search(db, "rust 项目", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Name != "diskwatch" {
		t.Fatalf("多词混合搜索应命中 diskwatch，得 %#v", rows)
	}
	// 多长词非连续查询
	rows, err = Search(db, "Rust 活动监控", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("多长词非连续搜索应命中 1 条，得 %#v", rows)
	}
	// 无命中时返回非 nil 空切片，保证 JSON 序列化为 []
	rows, err = Search(db, "完全不存在的关键词xyz", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if rows == nil || len(rows) != 0 {
		t.Fatalf("无命中应返回非 nil 空切片，得 %#v", rows)
	}
}

func TestUpsertScanPreservesMapAndCaseInsensitive(t *testing.T) {
	db := tempDB(t)
	if err := Upsert(db, Entry{
		Path: `D:\Agent\Core`, Drive: "D", Kind: "project", Name: "Core",
		Purpose: "人工维护的权威用途", Category: "代码项目", Tags: []string{"Go"},
		Tech: "Go", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	// 大小写不同路径的扫描写回，不应覆盖人工语义也不应产生重复行
	if err := UpsertScan(db, Entry{
		Path: `d:\agent\core`, Drive: "D", Kind: "project", Name: "core",
		Purpose: "README 自动抽取的粗糙说明", Category: "扫描", Markers: "go.mod,README.md",
		Mtime: 1700000000, Source: "scan",
	}); err != nil {
		t.Fatal(err)
	}
	n, _ := CountEntries(db)
	if n != 1 {
		t.Fatalf("大小写路径不应产生重复行，count=%d", n)
	}
	rows, err := Search(db, "人工维护", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Purpose != "人工维护的权威用途" || rows[0].Category != "代码项目" || rows[0].Source != "map" {
		t.Fatalf("rescan 不应覆盖 map 语义，得 %#v", rows)
	}
	if rows[0].Markers != "go.mod,README.md" || rows[0].Mtime != 1700000000 {
		t.Fatalf("rescan 应补充 markers/mtime，得 %#v", rows[0])
	}
}

func TestLoadMapsRemovesStaleEntries(t *testing.T) {
	db := tempDB(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "01-代码项目.md")
	md1 := "| 路径 | 技术栈 | 用途 |\n|---|---|---|\n" +
		"| `D:\\p1` | Go | 项目一 |\n" +
		"| `D:\\p2` | Rust | 项目二 |\n"
	if err := os.WriteFile(file, []byte(md1), 0o644); err != nil {
		t.Fatal(err)
	}
	// 另插入一条 scan 来源条目，验证重载地图时不会被误删
	if err := Upsert(db, Entry{Path: `D:\scanned`, Drive: "D", Kind: "project", Name: "scanned", Purpose: "扫描项目", Source: "scan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMaps(db, []string{dir}); err != nil {
		t.Fatal(err)
	}
	// 从地图删除 D:\p2 后重新加载
	md2 := "| 路径 | 技术栈 | 用途 |\n|---|---|---|\n" +
		"| `D:\\p1` | Go | 项目一更新 |\n"
	if err := os.WriteFile(file, []byte(md2), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMaps(db, []string{dir}); err != nil {
		t.Fatal(err)
	}
	rows, _ := Search(db, "项目二", "", "", "", 10)
	if len(rows) != 0 {
		t.Fatalf("地图删除的条目应从索引清除，得 %#v", rows)
	}
	rows, _ = Search(db, "扫描项目", "", "", "", 10)
	if len(rows) != 1 {
		t.Fatalf("scan 来源条目不应被 LoadMaps 删除，得 %#v", rows)
	}
}

func TestGetMapValidation(t *testing.T) {
	if _, err := GetMap("C", ""); err == nil {
		t.Fatal("非白名单盘符 C 应被拒绝")
	}
	if _, err := GetMap(`D:\..\Windows`, ""); err == nil {
		t.Fatal("非法盘符字符串应被拒绝")
	}
}

func TestScanSkipsSensitiveREADME(t *testing.T) {
	dir := t.TempDir()
	sensDir := filepath.Join(dir, "secret_proj")
	if err := os.MkdirAll(sensDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sensDir, "README.md"), []byte("TOP_SECRET_API_KEY=123456\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := SensitivePaths
	SensitivePaths = append([]string{sensDir}, old...)
	defer func() { SensitivePaths = old }()

	es, err := Scan(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 {
		t.Fatalf("应扫描到 1 个项目，得 %d", len(es))
	}
	if !es[0].Sensitive || es[0].Purpose != "" {
		t.Fatalf("敏感目录不应读取 README 内容，得 %#v", es[0])
	}
}

func TestSearchBM25NamePriority(t *testing.T) {
	db := tempDB(t)
	// 条目 1：仅在 purpose 里顺带提到 diskwatch
	if err := Upsert(db, Entry{
		Path: `D:\notes\overview`, Drive: "D", Kind: "doc", Name: "overview",
		Purpose: "对比记录 diskwatch 与其他磁盘监控工具的调研笔记", Category: "文档", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	// 条目 2：目录名精确叫 diskwatch
	if err := Upsert(db, Entry{
		Path: `D:\al\tools\diskwatch`, Drive: "D", Kind: "project", Name: "diskwatch",
		Purpose: "Rust 磁盘活动监控服务", Category: "代码项目", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := Search(db, "diskwatch", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Name != "diskwatch" {
		t.Fatalf("BM25 name 权重应让 diskwatch 本体排第 1，得 %#v", rows)
	}
}

func TestSearchKindsPushdown(t *testing.T) {
	db := tempDB(t)
	// 插入 60 个含 golang 的 project，确保超过旧逻辑的 50 条内存截断阈值
	for i := 0; i < 60; i++ {
		p := fmt.Sprintf(`D:\proj\p%02d`, i)
		if err := Upsert(db, Entry{
			Path: p, Drive: "D", Kind: "project", Name: fmt.Sprintf("p%02d", i),
			Purpose: "golang 业务项目", Tech: "Go", Source: "map",
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 插入 1 个 tool，路径排在最后
	if err := Upsert(db, Entry{
		Path: `Z:\tools\mytool`, Drive: "Z", Kind: "tool", Name: "mytool",
		Purpose: "golang 辅助工具", Tech: "Go", Source: "map",
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := SearchWithOptions(db, SearchOptions{
		Query: "golang",
		Kinds: []string{"tool", "software"},
		Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Name != "mytool" {
		t.Fatalf("多 kind 下推 SQL 应准确召回 mytool，得 %#v", rows)
	}
}

func TestSearchVerifyExists(t *testing.T) {
	db := tempDB(t)
	existDir := t.TempDir()
	missingDir := filepath.Join(existDir, "does_not_exist_xyz")

	if err := Upsert(db, Entry{Path: existDir, Drive: "C", Kind: "project", Name: "realproj", Purpose: "测试验证项目存在", Source: "map"}); err != nil {
		t.Fatal(err)
	}
	if err := Upsert(db, Entry{Path: missingDir, Drive: "C", Kind: "project", Name: "ghostproj", Purpose: "测试验证项目不存在", Source: "map"}); err != nil {
		t.Fatal(err)
	}

	// 不开启校验时 Exists 应为 nil
	rowsNoCheck, err := SearchWithOptions(db, SearchOptions{Query: "测试验证项目", VerifyExists: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsNoCheck) != 2 || rowsNoCheck[0].Exists != nil {
		t.Fatalf("未开启 verify_exists 时 Exists 应为 nil，得 %#v", rowsNoCheck)
	}

	// 开启校验时应准确区分存在与不存在
	rows, err := SearchWithOptions(db, SearchOptions{Query: "测试验证项目", VerifyExists: true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		if r.Exists == nil {
			t.Fatalf("开启 verify_exists 后 Exists 不应为 nil: %#v", r)
		}
		got[r.Name] = *r.Exists
	}
	if !got["realproj"] || got["ghostproj"] {
		t.Fatalf("存在性校验结果错误: %#v", got)
	}
}

func TestAuditMapMissingAndUntracked(t *testing.T) {
	db := tempDB(t)
	root := t.TempDir()

	// 1. 地图已收录且真实存在的项目
	tracked := filepath.Join(root, "tracked_app")
	if err := os.MkdirAll(tracked, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(tracked, "go.mod"), []byte("module x\n"), 0o644)

	// 2. 地图未收录但真实存在的项目
	untracked := filepath.Join(root, "new_app")
	if err := os.MkdirAll(untracked, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(untracked, "Cargo.toml"), []byte("[package]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(untracked, "README.md"), []byte("# New\n\n未收录的 Rust 新项目\n"), 0o644)

	// 3. 地图记录了但磁盘已删除的死链
	ghost := filepath.Join(root, "deleted_app")

	_ = Upsert(db, Entry{Path: tracked, Drive: "C", Kind: "project", Name: "tracked_app", Category: "代码项目", Purpose: "已收录", Source: "map"})
	_ = Upsert(db, Entry{Path: ghost, Drive: "C", Kind: "project", Name: "deleted_app", Category: "代码项目", Purpose: "已删除死链", Source: "map"})

	res, err := AuditMap(db, []string{root}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if res.CheckedMapEntries != 2 || res.MissingCount != 1 || res.UntrackedCount != 1 {
		t.Fatalf("审计计数异常: %#v", res)
	}
	if res.Missing[0].Path != ghost {
		t.Fatalf("应检出死链 %s，得 %#v", ghost, res.Missing)
	}
	if res.Untracked[0].Path != untracked {
		t.Fatalf("应检出未收录项目 %s，得 %#v", untracked, res.Untracked)
	}
}