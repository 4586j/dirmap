package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TagRuleConfig 是外部配置文件中的自定义标签正则规则。
type TagRuleConfig struct {
	Pattern string `json:"pattern"`
	Tag     string `json:"tag"`
}

// Config 是 dirmap 的可选外部配置（JSON），字段省略时回退默认值。
type Config struct {
	DBPath         string          `json:"db_path,omitempty"`
	MapDirs        []string        `json:"map_dirs,omitempty"`
	WriteRoots     []string        `json:"write_roots,omitempty"`
	SensitivePaths []string        `json:"sensitive_paths,omitempty"`
	PruneDirs      []string        `json:"prune_dirs,omitempty"`
	ExtraTagRules  []TagRuleConfig `json:"extra_tag_rules,omitempty"`
	EverythingDLL  string          `json:"everything_dll,omitempty"`
	DiskwatchExe   string          `json:"diskwatch_exe,omitempty"`
	DiskwatchDB    string          `json:"diskwatch_db,omitempty"`
}

// DefaultConfig 返回与内置常量一致的默认配置。
func DefaultConfig() Config {
	return Config{
		DBPath:         `E:\tools\dirmap\data\dirmap.db`,
		MapDirs:        []string{`D:\map`, `E:\map`},
		WriteRoots:     []string{`D:\map`, `E:\map`},
		SensitivePaths: []string{},
		PruneDirs:      DefaultPruneDirList(),
		EverythingDLL:  `E:\tools\dirmap\lib\Everything64.dll`,
		DiskwatchExe:   `D:\al\tools\diskwatch\bin\diskwatch.exe`,
		DiskwatchDB:    `D:\al\tools\diskwatch\bin\data\diskwatch.db`,
	}
}

// LoadConfig 按优先级加载可选外部配置：
//  1. explicitPath（如 --config）
//  2. 环境变量 DIRMAP_CONFIG
//  3. 可执行文件同目录 dirmap.json
//  4. 当前工作目录 dirmap.json
//
// 若显式指定了路径但读取失败，则返回错误；若自动探测均不存在，则静默返回默认配置。
func LoadConfig(explicitPath string) (*Config, string, error) {
	cfg := DefaultConfig()
	explicit := strings.TrimSpace(explicitPath)
	if explicit == "" {
		explicit = strings.TrimSpace(os.Getenv("DIRMAP_CONFIG"))
	}

	var candidates []string
	if explicit != "" {
		candidates = []string{explicit}
	} else {
		if exe, err := os.Executable(); err == nil {
			candidates = append(candidates, filepath.Join(filepath.Dir(exe), "dirmap.json"))
		}
		candidates = append(candidates, "dirmap.json")
	}

	var chosen string
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			chosen = p
			break
		}
	}
	if chosen == "" {
		if explicit != "" {
			return nil, "", fmt.Errorf("配置文件不存在: %s", explicit)
		}
		return &cfg, "", nil
	}

	data, err := os.ReadFile(chosen)
	if err != nil {
		return nil, chosen, fmt.Errorf("读取配置文件 %s 失败: %w", chosen, err)
	}
	var raw Config
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, chosen, fmt.Errorf("解析配置文件 %s 失败: %w", chosen, err)
	}
	mergeConfig(&cfg, &raw)
	return &cfg, chosen, nil
}

func mergeConfig(dst, src *Config) {
	if strings.TrimSpace(src.DBPath) != "" {
		dst.DBPath = strings.TrimSpace(src.DBPath)
	}
	if len(src.MapDirs) > 0 {
		dst.MapDirs = append([]string(nil), src.MapDirs...)
	}
	if len(src.WriteRoots) > 0 {
		dst.WriteRoots = append([]string(nil), src.WriteRoots...)
	}
	if len(src.SensitivePaths) > 0 {
		dst.SensitivePaths = append([]string(nil), src.SensitivePaths...)
	}
	if len(src.PruneDirs) > 0 {
		dst.PruneDirs = append([]string(nil), src.PruneDirs...)
	}
	if len(src.ExtraTagRules) > 0 {
		dst.ExtraTagRules = append([]TagRuleConfig(nil), src.ExtraTagRules...)
	}
	if strings.TrimSpace(src.EverythingDLL) != "" {
		dst.EverythingDLL = strings.TrimSpace(src.EverythingDLL)
	}
	if strings.TrimSpace(src.DiskwatchExe) != "" {
		dst.DiskwatchExe = strings.TrimSpace(src.DiskwatchExe)
	}
	if strings.TrimSpace(src.DiskwatchDB) != "" {
		dst.DiskwatchDB = strings.TrimSpace(src.DiskwatchDB)
	}
}

// ApplyConfig 把配置同步到 core 层的安全白名单、敏感路径、剪枝列表和扩展标签规则。
func ApplyConfig(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	if err := SetExtraTagRules(cfg.ExtraTagRules); err != nil {
		return err
	}
	if len(cfg.WriteRoots) > 0 {
		WriteRoots = append([]string(nil), cfg.WriteRoots...)
	}
	if len(cfg.SensitivePaths) > 0 {
		SensitivePaths = append([]string(nil), cfg.SensitivePaths...)
	}
	if len(cfg.PruneDirs) > 0 {
		SetPruneDirs(cfg.PruneDirs)
	}
	return nil
}
