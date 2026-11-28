package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	pruneMu   sync.RWMutex
	pruneDirs = map[string]bool{
		"node_modules": true, ".git": true, "target": true, "__pycache__": true,
		"$RECYCLE.BIN": true, "System Volume Information": true, "WindowsApps": true,
		"Steam": true, "SteamLibrary": true, "WeGameApps": true, ".venv": true,
		"venv": true, "dist": true, "build": true, ".idea": true, ".vscode": true,
		"WinSxS": true, "Installer": true, "Package Cache": true,
	}
)

// DefaultPruneDirList 返回内置默认忽略目录列表。
func DefaultPruneDirList() []string {
	return []string{
		"node_modules", ".git", "target", "__pycache__",
		"$RECYCLE.BIN", "System Volume Information", "WindowsApps",
		"Steam", "SteamLibrary", "WeGameApps", ".venv",
		"venv", "dist", "build", ".idea", ".vscode",
		"WinSxS", "Installer", "Package Cache",
	}
}

// SetPruneDirs 替换扫描时的剪枝忽略目录集合。
func SetPruneDirs(names []string) {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		if t := strings.TrimSpace(n); t != "" {
			m[t] = true
		}
	}
	pruneMu.Lock()
	pruneDirs = m
	pruneMu.Unlock()
}

func isPrunedDir(name string) bool {
	pruneMu.RLock()
	ok := pruneDirs[name]
	pruneMu.RUnlock()
	return ok
}

var markerFiles = []string{
	"README.md", "package.json", "Cargo.toml", "pom.xml",
	"pyproject.toml", "go.mod", "main.py", "build.gradle",
	".mcp.json", "mcp_config.json",
}

func detectMarkers(dir string) []string {
	var found []string
	for _, m := range markerFiles {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			found = append(found, m)
		}
	}
	for _, d := range []string{".git", ".agents", ".claude"} {
		if _, err := os.Stat(filepath.Join(dir, d)); err == nil {
			found = append(found, d)
		}
	}
	if slns, _ := filepath.Glob(filepath.Join(dir, "*.sln")); len(slns) > 0 {
		found = append(found, filepath.Base(slns[0]))
	}
	return found
}

func readREADMEFirstPara(dir string) string {
	for _, name := range []string{"README.md", "README.txt", "README"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if !utf8.Valid(data) {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ">") {
				continue
			}
			r := []rune(t)
			if len(r) > 200 {
				r = r[:200]
			}
			return string(r)
		}
	}
	return ""
}

// Scan 限深剪枝扫描，命中项目标志物即记一条并停止下钻。
func Scan(root string, maxDepth int) ([]Entry, error) {
	root = filepath.Clean(root)
	sep := string(filepath.Separator)
	baseDepth := strings.Count(root, sep)
	now := time.Now().Unix()
	var out []Entry
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != root && isPrunedDir(d.Name()) {
			return filepath.SkipDir
		}
		if strings.Count(path, sep)-baseDepth > maxDepth {
			return filepath.SkipDir
		}
		found := detectMarkers(path)
		if len(found) == 0 {
			return nil
		}
		sens := IsSensitive(path)
		purpose := ""
		var skills []ProjectSkill
		var mcps []ProjectMCP
		if !sens {
			purpose = readREADMEFirstPara(path)
			skills, mcps = DetectProjectExtensions(path)
		}
		var mt int64
		if info, e := d.Info(); e == nil {
			mt = info.ModTime().Unix()
		}
		out = append(out, Entry{
			Path: path, Drive: strings.ToUpper(path[:1]), Kind: "project",
			Name: filepath.Base(path), Purpose: purpose, Category: "扫描",
			Tags: deriveTags("", purpose), Markers: strings.Join(found, ","),
			Mtime: mt, Source: "scan", Sensitive: sens, Updated: now,
			Skills: skills, MCPs: mcps,
		})
		return filepath.SkipDir
	})
	return out, err
}