package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSplitRowAndExtractPath(t *testing.T) {
	cells := splitRow("| `D:\\agent\\agent` | Python | 多智能体内核 | README | 备注 |")
	if len(cells) != 5 {
		t.Fatalf("期望 5 列，得 %d: %#v", len(cells), cells)
	}
	if got := extractPath(cells[0]); got != `D:\agent\agent` {
		t.Fatalf("路径解析错误: %q", got)
	}
	if cells[2] != "多智能体内核" {
		t.Fatalf("用途列应为第 3 列，得 %q", cells[2])
	}
}

func TestIsSeparator(t *testing.T) {
	if !isSeparator(splitRow("|---|---|---|")) {
		t.Fatal("分隔行应被识别")
	}
	if isSeparator(splitRow("| a | b | c |")) {
		t.Fatal("数据行不应被当作分隔行")
	}
}

func TestCategoryFromFile(t *testing.T) {
	cases := map[string]string{
		"01-代码项目.md":    "project",
		"02-开发工具与SDK.md": "tool",
		"03-应用软件.md":    "software",
		"05-缓存与临时.md":   "cache",
		"07-媒体素材.md":    "media",
		"06-文档作业与学习资料.md": "doc",
	}
	for name, wantKind := range cases {
		if _, kind := categoryFromFile(name); kind != wantKind {
			t.Errorf("%s: 期望 kind=%s，得 %s", name, wantKind, kind)
		}
	}
}

func TestDeriveTags(t *testing.T) {
	tags := deriveTags("Python（Flask + MySQL）", "后端服务")
	want := map[string]bool{"Python": true, "Flask": true, "MySQL": true}
	for _, w := range []string{"Python", "Flask", "MySQL"} {
		found := false
		for _, g := range tags {
			if g == w {
				found = true
			}
		}
		if !found {
			t.Errorf("缺少标签 %s（得到 %v）", w, tags)
		}
	}
	_ = want
}

func TestParseMapDir(t *testing.T) {
	old := SensitivePaths
	defer func() { SensitivePaths = old }()
	SensitivePaths = []string{`D:\secrets\api_key.py`}

	dir := t.TempDir()
	md := "# 测试\n\n| 路径 | 技术栈 | 用途 | 依据 | 备注 |\n|---|---|---|---|---|\n" +
		"| `D:\\agent\\agent` | Python | 多智能体内核 | README | |\n" +
		"| `D:\\secrets\\api_key.py` | Python | 敏感脚本 | | |\n"
	if err := os.WriteFile(filepath.Join(dir, "01-代码项目.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	// README 应被跳过
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("| `D:\\x` | a | b |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	es, err := ParseMapDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("期望 2 条（跳过 README），得 %d", len(es))
	}
	var sawSensitive bool
	for _, e := range es {
		if e.Path == `D:\secrets\api_key.py` {
			sawSensitive = e.Sensitive
		}
	}
	if !sawSensitive {
		t.Fatal("api_key.py 应被标记 sensitive")
	}
}