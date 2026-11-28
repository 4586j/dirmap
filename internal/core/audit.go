package core

import (
	"database/sql"
	"os"
	"strings"
)

// MissingEntry 表示地图已记录但磁盘上已不存在的条目（死链）。
type MissingEntry struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Purpose  string `json:"purpose"`
}

// UntrackedEntry 表示磁盘扫描命中项目标志物但地图尚未收录的条目。
type UntrackedEntry struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Purpose   string `json:"purpose"`
	Markers   string `json:"markers,omitempty"`
	Sensitive bool   `json:"sensitive"`
}

// AuditResult 汇总语义地图与真实文件系统之间的差异。
type AuditResult struct {
	OK                bool             `json:"ok"`
	CheckedMapEntries int              `json:"checked_map_entries"`
	MissingCount      int              `json:"missing_count"`
	UntrackedCount    int              `json:"untracked_count"`
	Missing           []MissingEntry   `json:"missing"`
	Untracked         []UntrackedEntry `json:"untracked"`
}

// AuditMap 批量审计地图与磁盘状态：
//  1. 检查所有 source='map' 条目在磁盘是否存在（missing）；
//  2. 若指定 scanRoots，则限深扫描并找出尚未被地图收录的项目目录（untracked）。
func AuditMap(db *sql.DB, scanRoots []string, depth int) (*AuditResult, error) {
	if depth <= 0 {
		depth = 3
	}
	rows, err := db.Query(`SELECT path, name, category, purpose FROM entries WHERE source='map' ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := &AuditResult{
		OK:        true,
		Missing:   make([]MissingEntry, 0),
		Untracked: make([]UntrackedEntry, 0),
	}
	mapPathSet := make(map[string]bool)

	for rows.Next() {
		var p, name, cat, purpose string
		if err := rows.Scan(&p, &name, &cat, &purpose); err != nil {
			return nil, err
		}
		res.CheckedMapEntries++
		mapPathSet[norm(p)] = true
		if _, statErr := os.Stat(p); statErr != nil {
			res.Missing = append(res.Missing, MissingEntry{
				Path:     p,
				Name:     name,
				Category: cat,
				Purpose:  purpose,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	res.MissingCount = len(res.Missing)

	seenUntracked := make(map[string]bool)
	for _, root := range scanRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		es, err := Scan(root, depth)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			key := norm(e.Path)
			if mapPathSet[key] || seenUntracked[key] {
				continue
			}
			seenUntracked[key] = true
			res.Untracked = append(res.Untracked, UntrackedEntry{
				Path:      e.Path,
				Name:      e.Name,
				Purpose:   e.Purpose,
				Markers:   e.Markers,
				Sensitive: e.Sensitive,
			})
		}
	}
	res.UntrackedCount = len(res.Untracked)
	return res, nil
}
