package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var mapWriteMu sync.Mutex

// sanitizeTableCell 清洗 Markdown 表格单元格内容，防止换行符或 '|' 破坏表结构。
func sanitizeTableCell(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "|", "｜").Replace(s)
	return strings.TrimSpace(s)
}

// UpdateMapEntry 改写某条目在地图文档里的“用途/说明”单元格，并同步索引。
// 写入目标只可能是 map 目录下的 .md（受 CanWrite 白名单强制）；path 指向的真实目录只读。
// 用途列固定为第 3 列（cells[2]），与 ParseMapDir 读取口径一致，保证写回后索引能反映改动。
func UpdateMapEntry(db *sql.DB, mapDirs []string, path, purpose string) (map[string]any, error) {
	path = strings.TrimSpace(path)
	purpose = sanitizeTableCell(purpose)
	if path == "" {
		return nil, fmt.Errorf("path 不能为空")
	}
	if purpose == "" {
		return nil, fmt.Errorf("purpose 不能为空")
	}
	target := norm(path)

	mapWriteMu.Lock()
	defer mapWriteMu.Unlock()

	for _, dir := range mapDirs {
		des, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range des {
			name := de.Name()
			if de.IsDir() || !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "README.md") {
				continue
			}
			file := filepath.Join(dir, name)
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			lines := strings.Split(string(data), "\n")
			for i, raw := range lines {
				cr := strings.HasSuffix(raw, "\r")
				trimmed := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
				if !strings.HasPrefix(trimmed, "|") {
					continue
				}
				cells := splitRow(trimmed)
				if len(cells) < 3 || isSeparator(cells) {
					continue
				}
				rowPath := extractPath(cells[0])
				if rowPath == "" || norm(rowPath) != target {
					continue
				}

				// 安全闸：写入目标是 map 文档，必须落在写白名单内。
				if !CanWrite(file) {
					return nil, fmt.Errorf("拒绝写入：%s 不在写白名单 %v 内", file, WriteRoots)
				}

				cells[2] = purpose
				newLine := "| " + strings.Join(cells, " | ") + " |"
				if cr {
					newLine += "\r"
				}
				lines[i] = newLine
				if err := atomicWrite(file, []byte(strings.Join(lines, "\n"))); err != nil {
					return nil, err
				}

				category, kind := categoryFromFile(name)
				tech := stripMD(cells[1])
				e := Entry{
					Path:      rowPath,
					Drive:     strings.ToUpper(rowPath[:1]),
					Kind:      kind,
					Name:      filepath.Base(rowPath),
					Purpose:   purpose,
					Category:  category,
					Tags:      deriveTags(tech, purpose),
					Tech:      tech,
					Source:    "map",
					Sensitive: IsSensitive(rowPath),
					Updated:   time.Now().Unix(),
				}
				if err := Upsert(db, e); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "path": rowPath, "file": file, "purpose": purpose}, nil
			}
		}
	}
	return nil, fmt.Errorf("地图中未找到路径 %q，无法写回", path)
}

// AddMapEntryInput 是向地图分类文档新增条目的输入参数。
type AddMapEntryInput struct {
	Path     string
	Category string
	Tech     string
	Purpose  string
	Evidence string
	Note     string
}

// AddMapEntry 向指定分类地图文档追加一条新记录，并同步索引。
// 严格受 CanWrite 白名单保护；若路径已存在于地图中则拒绝重复追加。
func AddMapEntry(db *sql.DB, mapDirs []string, in AddMapEntryInput) (map[string]any, error) {
	path := strings.TrimSpace(in.Path)
	category := strings.TrimSpace(in.Category)
	purpose := sanitizeTableCell(in.Purpose)
	tech := sanitizeTableCell(in.Tech)
	evidence := sanitizeTableCell(in.Evidence)
	note := sanitizeTableCell(in.Note)

	if path == "" {
		return nil, fmt.Errorf("path 不能为空")
	}
	if len(path) < 3 || path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		return nil, fmt.Errorf("path 必须是带盘符的 Windows 绝对路径（如 D:\\al\\proj），收到 %q", path)
	}
	if category == "" {
		return nil, fmt.Errorf("category 不能为空（如 代码项目、01-代码项目.md）")
	}
	if purpose == "" {
		return nil, fmt.Errorf("purpose 不能为空")
	}
	cleanPath := filepath.Clean(path)
	drive := strings.ToUpper(cleanPath[:1])
	target := norm(cleanPath)

	mapWriteMu.Lock()
	defer mapWriteMu.Unlock()

	// 1. 全地图查重，避免重复写入同一路径
	for _, dir := range mapDirs {
		es, err := ParseMapDir(dir)
		if err != nil {
			continue
		}
		for _, e := range es {
			if norm(e.Path) == target {
				return nil, fmt.Errorf("路径 %q 已存在于地图中（分类：%s），请改用 update_map_entry 修改", e.Path, e.Category)
			}
		}
	}

	// 2. 定位对应盘符的 map 目录（单目录测试场景下回退至唯一 mapDir）
	targetDir := ""
	for _, dir := range mapDirs {
		if len(dir) >= 2 && dir[1] == ':' && strings.EqualFold(dir[:1], drive) {
			targetDir = dir
			break
		}
	}
	if targetDir == "" && len(mapDirs) == 1 {
		targetDir = mapDirs[0]
	}
	if targetDir == "" {
		return nil, fmt.Errorf("未配置盘符 %s 对应的地图目录（当前 map_dirs=%v）", drive, mapDirs)
	}

	// 3. 在目标 map 目录中按 category 查找分类 .md 文档
	des, err := os.ReadDir(targetDir)
	if err != nil {
		return nil, fmt.Errorf("读取地图目录 %s 失败: %w", targetDir, err)
	}
	var targetName string
	var candidates []string
	for _, de := range des {
		name := de.Name()
		if de.IsDir() || !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "README.md") {
			continue
		}
		candidates = append(candidates, name)
		if strings.EqualFold(name, category) || strings.EqualFold(strings.TrimSuffix(name, filepath.Ext(name)), category) {
			targetName = name
			break
		}
	}
	if targetName == "" {
		for _, name := range candidates {
			if strings.Contains(name, category) {
				targetName = name
				break
			}
		}
	}
	if targetName == "" {
		return nil, fmt.Errorf("在 %s 下未找到分类 %q 对应的地图文档（可选：%v）", targetDir, category, candidates)
	}

	file := filepath.Join(targetDir, targetName)
	if !CanWrite(file) {
		return nil, fmt.Errorf("拒绝写入：%s 不在写白名单 %v 内", file, WriteRoots)
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	rawStr := string(data)
	eol := "\n"
	if strings.Contains(rawStr, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(rawStr, "\r\n", "\n"), "\n")

	// 检测最后一个表格的位置与列数（默认 5 列）
	lastTableIdx := -1
	colCount := 5
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := splitRow(trimmed)
		if len(cells) >= 3 {
			lastTableIdx = i
			colCount = len(cells)
		}
	}

	rowCells := []string{"`" + cleanPath + "`", tech, purpose}
	if colCount >= 4 {
		rowCells = append(rowCells, evidence)
	}
	if colCount >= 5 {
		rowCells = append(rowCells, note)
	}
	for len(rowCells) < colCount {
		rowCells = append(rowCells, "")
	}
	newLine := "| " + strings.Join(rowCells, " | ") + " |"

	if lastTableIdx >= 0 {
		outLines := make([]string, 0, len(lines)+1)
		outLines = append(outLines, lines[:lastTableIdx+1]...)
		outLines = append(outLines, newLine)
		outLines = append(outLines, lines[lastTableIdx+1:]...)
		lines = outLines
	} else {
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = append(lines[:len(lines)-1], newLine, "")
		} else {
			lines = append(lines, newLine)
		}
	}

	if err := atomicWrite(file, []byte(strings.Join(lines, eol))); err != nil {
		return nil, err
	}

	catName, kind := categoryFromFile(targetName)
	e := Entry{
		Path:      cleanPath,
		Drive:     drive,
		Kind:      kind,
		Name:      filepath.Base(cleanPath),
		Purpose:   purpose,
		Category:  catName,
		Tags:      deriveTags(tech, purpose),
		Tech:      tech,
		Source:    "map",
		Sensitive: IsSensitive(cleanPath),
		Updated:   time.Now().Unix(),
	}
	if err := Upsert(db, e); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"path":     cleanPath,
		"file":     file,
		"category": catName,
		"purpose":  purpose,
	}, nil
}

// atomicWrite 先写同目录临时文件再 rename，避免半截写入损坏地图文档。
func atomicWrite(file string, data []byte) error {
	dir := filepath.Dir(file)
	tmp, err := os.CreateTemp(dir, ".dirmap-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, file)
}