package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndApplyConfig(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "dirmap.json")
	customSens := filepath.Join(dir, "my_secret.env")
	raw := `{
		"db_path": "E:\\custom\\dirmap.db",
		"sensitive_paths": ["` + filepath.ToSlash(customSens) + `"],
		"prune_dirs": ["custom_ignored"],
		"extra_tag_rules": [{"pattern": "(?i)flutter", "tag": "Flutter"}]
	}`
	if err := os.WriteFile(cfgFile, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRoots := append([]string(nil), WriteRoots...)
	oldSens := append([]string(nil), SensitivePaths...)
	oldPrune := DefaultPruneDirList()
	defer func() {
		WriteRoots = oldRoots
		SensitivePaths = oldSens
		SetPruneDirs(oldPrune)
		_ = SetExtraTagRules(nil)
	}()

	cfg, used, err := LoadConfig(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if used != cfgFile {
		t.Fatalf("应返回加载路径 %s，得 %s", cfgFile, used)
	}
	if cfg.DBPath != `E:\custom\dirmap.db` {
		t.Fatalf("db_path 覆盖失败: %q", cfg.DBPath)
	}
	// 未指定的字段应保持默认
	if len(cfg.MapDirs) != 2 {
		t.Fatalf("未指定的 map_dirs 应回退默认值，得 %v", cfg.MapDirs)
	}

	if err := ApplyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if !IsSensitive(customSens) {
		t.Fatalf("自定义敏感路径应生效: %s", customSens)
	}
	if !isPrunedDir("custom_ignored") {
		t.Fatal("自定义 prune_dirs 应生效")
	}
	tags := deriveTags("Dart/Flutter", "跨端应用")
	found := false
	for _, tg := range tags {
		if tg == "Flutter" {
			found = true
		}
	}
	if !found {
		t.Fatalf("自定义 extra_tag_rules 应提取 Flutter，得 %v", tags)
	}

	// 显式指定不存在的文件应报错
	if _, _, err := LoadConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("显式指定不存在的配置文件应返回错误")
	}
}
