package core

import (
	"path/filepath"
	"testing"
)

func TestCanWrite(t *testing.T) {
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{`D:\map`, `E:\map`}

	allow := []string{
		`D:\map\01-代码项目.md`,
		`E:\map\README.md`,
		`d:\MAP\sub\x.md`, // 大小写不敏感
		`D:\map`,          // 根本身
	}
	for _, p := range allow {
		if !CanWrite(p) {
			t.Errorf("应允许写 %q", p)
		}
	}

	deny := []string{
		`D:\secrets\api_key.py`,        // 真实文件，只读
		`D:\mapx\evil.md`,              // 前缀伪装，非边界
		`D:\map\..\secrets\api_key.py`, // traversal 逃出白名单
		`C:\Windows\system32`,          // 非白名单盘
		`E:\private\tokens.json`,       // 敏感真实文件
	}
	for _, p := range deny {
		if CanWrite(p) {
			t.Errorf("应拒绝写 %q", p)
		}
	}
}

func TestIsSensitive(t *testing.T) {
	old := SensitivePaths
	defer func() { SensitivePaths = old }()
	SensitivePaths = []string{
		`D:\secrets\api_key.py`,
		`E:\private\api_secrets.md`,
		`D:\private\vault`,
		`E:\private\tokens.json`,
	}

	sens := []string{
		`D:\secrets\api_key.py`,
		`E:\private\api_secrets.md`,
		`D:\private\vault\key.txt`, // 前缀命中
		`D:\whatever\cookies.txt`,  // 任意 cookies.txt
	}
	for _, p := range sens {
		if !IsSensitive(p) {
			t.Errorf("应判敏感 %q", p)
		}
	}
	if IsSensitive(`D:\agent\agent\README.md`) {
		t.Errorf("普通项目不应判敏感")
	}
	if IsSensitive(`D:\private\vault2\readme.md`) {
		t.Errorf("前缀相似但非子路径不应误判敏感")
	}
}

func TestCanWriteTempRoot(t *testing.T) {
	dir := t.TempDir()
	old := WriteRoots
	defer func() { WriteRoots = old }()
	WriteRoots = []string{dir}
	if !CanWrite(filepath.Join(dir, "x.md")) {
		t.Fatalf("临时白名单根内应允许写")
	}
	if CanWrite(filepath.Join(dir, "..", "outside.md")) {
		t.Fatalf("逃出临时根应拒绝")
	}
}