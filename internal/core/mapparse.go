package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var pathRe = regexp.MustCompile("`([A-Za-z]:\\\\[^`]+)`")
var barePathRe = regexp.MustCompile(`^([A-Za-z]:\\[^|]+)`)

// categoryFromFile 由分类文件名推 category 与 kind。
func categoryFromFile(name string) (category, kind string) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if i := strings.Index(base, "-"); i >= 0 {
		base = base[i+1:]
	}
	category = base
	switch {
	case strings.Contains(base, "代码项目") || strings.Contains(base, "项目"):
		kind = "project"
	case strings.Contains(base, "缓存") || strings.Contains(base, "临时"):
		kind = "cache"
	case strings.Contains(base, "媒体") || strings.Contains(base, "素材") || strings.Contains(base, "数据"):
		kind = "media"
	case strings.Contains(base, "工具") || strings.Contains(base, "SDK"):
		kind = "tool"
	case strings.Contains(base, "软件") || strings.Contains(base, "游戏") || strings.Contains(base, "IDE"):
		kind = "software"
	case strings.Contains(base, "文档") || strings.Contains(base, "资料") || strings.Contains(base, "作业") || strings.Contains(base, "学习"):
		kind = "doc"
	default:
		kind = "other"
	}
	return category, kind
}

func splitRow(line string) []string {
	parts := strings.Split(line, "|")
	if len(parts) >= 2 {
		parts = parts[1 : len(parts)-1]
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isSeparator(cells []string) bool {
	for _, c := range cells {
		t := strings.Trim(c, ": ")
		if t == "" {
			continue
		}
		if strings.Trim(t, "-") != "" {
			return false
		}
	}
	return true
}

func extractPath(cell string) string {
	if m := pathRe.FindStringSubmatch(cell); m != nil {
		return strings.TrimSpace(m[1])
	}
	if m := barePathRe.FindStringSubmatch(cell); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func stripMD(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "★", "")
	return strings.TrimSpace(s)
}

type compiledTagRule struct {
	re  *regexp.Regexp
	tag string
}

var (
	tagRulesMu    sync.RWMutex
	extraTagRules []compiledTagRule
)

var tagRules = []compiledTagRule{
	{regexp.MustCompile(`(?i)rust`), "Rust"},
	{regexp.MustCompile(`(?i)\bgo\b|golang`), "Go"},
	{regexp.MustCompile(`(?i)python`), "Python"},
	{regexp.MustCompile(`(?i)\bjava\b`), "Java"},
	{regexp.MustCompile(`(?i)typescript`), "TypeScript"},
	{regexp.MustCompile(`(?i)javascript`), "JavaScript"},
	{regexp.MustCompile(`(?i)node\.js|nodejs|\bnode\b`), "Node.js"},
	{regexp.MustCompile(`(?i)react`), "React"},
	{regexp.MustCompile(`(?i)\bvue\b`), "Vue"},
	{regexp.MustCompile(`(?i)remotion`), "Remotion"},
	{regexp.MustCompile(`(?i)blender`), "Blender"},
	{regexp.MustCompile(`(?i)flask`), "Flask"},
	{regexp.MustCompile(`(?i)spring`), "Spring"},
	{regexp.MustCompile(`(?i)mybatis`), "MyBatis"},
	{regexp.MustCompile(`(?i)mysql`), "MySQL"},
	{regexp.MustCompile(`(?i)redis`), "Redis"},
	{regexp.MustCompile(`(?i)docker`), "Docker"},
	{regexp.MustCompile(`(?i)pytorch`), "PyTorch"},
	{regexp.MustCompile(`(?i)hadoop`), "Hadoop"},
	{regexp.MustCompile(`(?i)maven`), "Maven"},
	{regexp.MustCompile(`(?i)gradle`), "Gradle"},
	{regexp.MustCompile(`(?i)tauri`), "Tauri"},
	{regexp.MustCompile(`(?i)selenium`), "Selenium"},
	{regexp.MustCompile(`(?i)opencv`), "OpenCV"},
	{regexp.MustCompile(`(?i)langchain`), "LangChain"},
	{regexp.MustCompile(`(?i)sqlite`), "SQLite"},
	{regexp.MustCompile(`(?i)chrome\s*扩展`), "Chrome扩展"},
	{regexp.MustCompile(`(?i)c\+\+`), "C++"},
}

// SetExtraTagRules 编译并替换来自外部配置的扩展标签规则。
func SetExtraTagRules(rules []TagRuleConfig) error {
	compiled := make([]compiledTagRule, 0, len(rules))
	for _, r := range rules {
		pat := strings.TrimSpace(r.Pattern)
		tag := strings.TrimSpace(r.Tag)
		if pat == "" || tag == "" {
			continue
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return fmt.Errorf("标签正则 %q 编译失败: %w", pat, err)
		}
		compiled = append(compiled, compiledTagRule{re: re, tag: tag})
	}
	tagRulesMu.Lock()
	extraTagRules = compiled
	tagRulesMu.Unlock()
	return nil
}

func deriveTags(tech, purpose string) []string {
	s := tech + " " + purpose
	seen := map[string]bool{}
	var tags []string
	for _, r := range tagRules {
		if r.re.MatchString(s) && !seen[r.tag] {
			seen[r.tag] = true
			tags = append(tags, r.tag)
		}
	}
	tagRulesMu.RLock()
	extras := extraTagRules
	tagRulesMu.RUnlock()
	for _, r := range extras {
		if r.re.MatchString(s) && !seen[r.tag] {
			seen[r.tag] = true
			tags = append(tags, r.tag)
		}
	}
	return tags
}

// ParseMapDir 解析一个 map 目录下所有分类文档（跳过 README）的路径表格。
func ParseMapDir(dir string) ([]Entry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Entry
	now := time.Now().Unix()
	for _, de := range des {
		name := de.Name()
		if de.IsDir() || !strings.EqualFold(filepath.Ext(name), ".md") {
			continue
		}
		if strings.EqualFold(name, "README.md") {
			continue
		}
		category, kind := categoryFromFile(name)
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "|") {
				continue
			}
			cells := splitRow(line)
			if len(cells) < 3 || isSeparator(cells) {
				continue
			}
			path := extractPath(cells[0])
			if path == "" {
				continue
			}
			tech := stripMD(cells[1])
			purpose := stripMD(cells[2])
			drive := strings.ToUpper(path[:1])
			out = append(out, Entry{
				Path:      path,
				Drive:     drive,
				Kind:      kind,
				Name:      filepath.Base(path),
				Purpose:   purpose,
				Category:  category,
				Tags:      deriveTags(tech, purpose),
				Tech:      tech,
				Source:    "map",
				Sensitive: IsSensitive(path),
				Updated:   now,
			})
		}
	}
	return out, nil
}