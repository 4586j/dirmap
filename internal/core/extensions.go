package core

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// ProjectSkill 描述项目内部挂载的一个项目级 Skill 元数据（不含正文）。
type ProjectSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
}

// ProjectMCP 描述项目内部配置的一个项目级 MCP Server 元数据（严格脱敏，不含 env/headers/args/query）。
type ProjectMCP struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	Target    string `json:"target,omitempty"`
	Source    string `json:"source"`
}

var projectSkillDirs = []string{
	filepath.Join(".agents", "skills"),
	filepath.Join(".agent", "skills"),
	filepath.Join(".claude", "skills"),
	filepath.Join(".cursor", "skills"),
	"skills",
}

var projectMCPFiles = []string{
	".mcp.json",
	filepath.Join(".cursor", "mcp.json"),
	filepath.Join(".vscode", "mcp.json"),
	filepath.Join(".agents", "mcp_config.json"),
	filepath.Join(".agent", "mcp_config.json"),
	"mcp_config.json",
}

// DetectProjectExtensions 只读探测单个项目目录内的项目级 Skills 与 MCP Servers。
// 命中敏感路径时直接返回空切片；所有 MCP 配置严格剥离 env、headers、args 与 URL query/userinfo。
func DetectProjectExtensions(projectDir string) ([]ProjectSkill, []ProjectMCP) {
	skills := make([]ProjectSkill, 0)
	mcps := make([]ProjectMCP, 0)
	if strings.TrimSpace(projectDir) == "" || IsSensitive(projectDir) {
		return skills, mcps
	}

	seenSkill := make(map[string]bool)
	for _, relDir := range projectSkillDirs {
		base := filepath.Join(projectDir, relDir)
		des, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, de := range des {
			if !de.IsDir() {
				continue
			}
			skillFile := filepath.Join(base, de.Name(), "SKILL.md")
			if IsSensitive(skillFile) {
				continue
			}
			data, err := os.ReadFile(skillFile)
			if err != nil || !utf8.Valid(data) {
				continue
			}
			name, desc := parseSkillFrontmatter(string(data), de.Name())
			key := strings.ToLower(name)
			if key == "" || seenSkill[key] {
				continue
			}
			seenSkill[key] = true
			relSrc := filepath.ToSlash(filepath.Join(relDir, de.Name(), "SKILL.md"))
			skills = append(skills, ProjectSkill{
				Name:        name,
				Description: desc,
				Source:      relSrc,
			})
		}
	}

	seenMCP := make(map[string]bool)
	for _, relFile := range projectMCPFiles {
		full := filepath.Join(projectDir, relFile)
		if IsSensitive(full) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		found := parseMCPConfigSanitized(data, filepath.ToSlash(relFile))
		for _, m := range found {
			key := strings.ToLower(m.Name)
			if key == "" || seenMCP[key] {
				continue
			}
			seenMCP[key] = true
			mcps = append(mcps, m)
		}
	}

	sort.Slice(skills, func(i, j int) bool { return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name) })
	sort.Slice(mcps, func(i, j int) bool { return strings.ToLower(mcps[i].Name) < strings.ToLower(mcps[j].Name) })
	return skills, mcps
}

// parseSkillFrontmatter 轻量解析 SKILL.md 顶部的 YAML frontmatter（仅提取 name 与 description）。
func parseSkillFrontmatter(content, fallbackName string) (name, desc string) {
	name = strings.TrimSpace(fallbackName)
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return name, ""
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return name, ""
	}

	var descLines []string
	inDescBlock := false
	for i := 1; i < end; i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if inDescBlock {
			if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
				if trimmed != "" {
					descLines = append(descLines, trimmed)
				}
				continue
			}
			inDescBlock = false
		}
		colon := strings.Index(raw, ":")
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(raw[:colon]))
		val := strings.TrimSpace(raw[colon+1:])
		switch key {
		case "name":
			v := trimYAMLQuotes(val)
			if v != "" {
				name = v
			}
		case "description":
			if val == ">" || val == ">-" || val == "|" || val == "|-" {
				inDescBlock = true
				continue
			}
			v := trimYAMLQuotes(val)
			if v != "" {
				descLines = append(descLines, v)
			}
		}
	}
	desc = strings.TrimSpace(strings.Join(descLines, " "))
	if r := []rune(desc); len(r) > 160 {
		desc = string(r[:160])
	}
	return name, desc
}

func trimYAMLQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

type rawMCPServer struct {
	Type      string `json:"type"`
	Command   string `json:"command"`
	URL       string `json:"url"`
	ServerURL string `json:"serverUrl"`
}

// parseMCPConfigSanitized 解析 mcpServers / servers，只保留名称、传输方式与脱敏 target。
func parseMCPConfigSanitized(data []byte, source string) []ProjectMCP {
	var doc struct {
		MCPServers map[string]rawMCPServer `json:"mcpServers"`
		Servers    map[string]rawMCPServer `json:"servers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}
	merged := make(map[string]rawMCPServer)
	for k, v := range doc.MCPServers {
		merged[k] = v
	}
	for k, v := range doc.Servers {
		if _, ok := merged[k]; !ok {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return nil
	}

	out := make([]ProjectMCP, 0, len(merged))
	for name, srv := range merged {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		rawURL := strings.TrimSpace(srv.URL)
		if rawURL == "" {
			rawURL = strings.TrimSpace(srv.ServerURL)
		}
		cmd := strings.TrimSpace(srv.Command)

		transport := "unknown"
		target := ""
		if rawURL != "" {
			transport = "http"
			target = sanitizeURLTarget(rawURL)
		} else if cmd != "" {
			transport = "stdio"
			target = filepath.Base(cmd)
		} else if t := strings.ToLower(strings.TrimSpace(srv.Type)); t != "" {
			transport = t
		}
		out = append(out, ProjectMCP{
			Name:      name,
			Transport: transport,
			Target:    target,
			Source:    source,
		})
	}
	return out
}

// sanitizeURLTarget 仅保留 scheme://host/path，彻底移除 userinfo、query 参数和 fragment，避免 API Key 泄漏。
func sanitizeURLTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
