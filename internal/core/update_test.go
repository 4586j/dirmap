package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeMap(t *testing.T, dir string) string {
	t.Helper()
	md := "# 测试地图\n\n| 路径 | 技术栈 | 用途 | 依据 | 备注 |\n|---|---|---|---|---|\n" +
		"| `D:\\agent\\agent` | Python | 旧用途 | README | 主力 |\n" +
		"| `D:\\agent\\coder` | Python | 精简入口 | | |\n"
	file := filepath.Join(dir, "01-代码项目.md")
	if err := os.WriteFile(file, []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestUpdateMapEntryWritesBackAndIndexes(t *testing.T) {
	dir := t.TempDir()
	file := writeMap(t, dir)
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{dir}

	db := tempDB(t)
	out, err := UpdateMapEntry(db, []string{dir}, `D:\agent\agent`, "统一 Agent 内核")
	if err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true {
		t.Fatalf("期望 ok=true，得 %#v", out)
	}

	// 文件已写回，且其它行保留
	data, _ := os.ReadFile(file)
	s := string(data)
	if !strings.Contains(s, "统一 Agent 内核") {
		t.Fatalf("地图文件未写回新用途:\n%s", s)
	}
	if strings.Contains(s, "旧用途") {
		t.Fatalf("旧用途应被替换:\n%s", s)
	}
	if !strings.Contains(s, "精简入口") {
		t.Fatalf("其它行不应被动:\n%s", s)
	}

	// 索引已同步
	rows, err := Search(db, "统一 Agent", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Path != `D:\agent\agent` {
		t.Fatalf("索引未反映写回，得 %#v", rows)
	}
}

func TestUpdateMapEntryRejectsOutOfWhitelist(t *testing.T) {
	dir := t.TempDir()
	writeMap(t, dir)
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{`D:\map`, `E:\map`} // 不含临时目录

	db := tempDB(t)
	_, err := UpdateMapEntry(db, []string{dir}, `D:\agent\agent`, "尝试写入")
	if err == nil {
		t.Fatal("白名单外的地图文件应被拒绝")
	}
	if !strings.Contains(err.Error(), "白名单") {
		t.Fatalf("错误应说明白名单拒绝，得 %v", err)
	}
}

func TestUpdateMapEntryPathNotFound(t *testing.T) {
	dir := t.TempDir()
	writeMap(t, dir)
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{dir}

	db := tempDB(t)
	_, err := UpdateMapEntry(db, []string{dir}, `D:\nonexistent\xyz`, "无中生有")
	if err == nil || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("不存在的路径应报未找到，得 %v", err)
	}
}

func TestUpdateMapEntryEmptyArgs(t *testing.T) {
	db := tempDB(t)
	if _, err := UpdateMapEntry(db, nil, "", "x"); err == nil {
		t.Fatal("空 path 应报错")
	}
	if _, err := UpdateMapEntry(db, nil, `D:\a`, ""); err == nil {
		t.Fatal("空 purpose 应报错")
	}
}

func TestUpdateMapEntrySanitizesMarkdown(t *testing.T) {
	dir := t.TempDir()
	writeMap(t, dir)
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{dir}

	db := tempDB(t)
	out, err := UpdateMapEntry(db, []string{dir}, `D:\agent\agent`, "第一行\n第二行 | 含管道符")
	if err != nil {
		t.Fatal(err)
	}
	gotPurpose, _ := out["purpose"].(string)
	if strings.ContainsAny(gotPurpose, "\r\n|") {
		t.Fatalf("清洗后不应包含换行或半角管道符，得 %q", gotPurpose)
	}
	// 验证写回后文件仍可被 ParseMapDir 正确解析
	es, err := ParseMapDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || es[0].Purpose != gotPurpose {
		t.Fatalf("写回后表格解析异常: %#v", es)
	}
}

func TestAddMapEntryAndDuplicateReject(t *testing.T) {
	dir := t.TempDir()
	file := writeMap(t, dir)
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{dir}

	db := tempDB(t)
	out, err := AddMapEntry(db, []string{dir}, AddMapEntryInput{
		Path:     `D:\al\brandnew`,
		Category: "代码项目",
		Tech:     "Go",
		Purpose:  "全新工具 | 支持审计\n第二行",
		Evidence: "README.md",
		Note:     "v0.6",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["file"] != file {
		t.Fatalf("追加返回异常: %#v", out)
	}

	// 验证落盘后可被 ParseMapDir 完整解析出 3 条
	es, err := ParseMapDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 3 {
		t.Fatalf("追加后应有 3 条，得 %d", len(es))
	}
	// 验证已同步到 FTS 索引
	rows, err := Search(db, "brandnew", "", "", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Tech != "Go" {
		t.Fatalf("新增条目未同步索引: err=%v rows=%#v", err, rows)
	}

	// 重复追加同一路径（大小写不同）应被拒绝
	if _, err := AddMapEntry(db, []string{dir}, AddMapEntryInput{
		Path: `d:\al\brandnew`, Category: "代码项目", Purpose: "重复",
	}); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("重复路径应被拒绝，得 %v", err)
	}

	// 白名单外应被拒绝
	WriteRoots = []string{`D:\map`, `E:\map`}
	if _, err := AddMapEntry(db, []string{dir}, AddMapEntryInput{
		Path: `D:\al\another`, Category: "代码项目", Purpose: "越界测试",
	}); err == nil || !strings.Contains(err.Error(), "白名单") {
		t.Fatalf("白名单外写入应被拒绝，得 %v", err)
	}
}