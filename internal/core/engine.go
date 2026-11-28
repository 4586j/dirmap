package core

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

var lastMapReload atomic.Int64

// LastMapReloadUnix 返回最近一次成功重载地图的 Unix 秒（尚未重载则为 0）。
func LastMapReloadUnix() int64 {
	return lastMapReload.Load()
}

// Entry 是一条目录语义记录。输出 JSON 干净、原始整数。
type Entry struct {
	ID        int64          `json:"id"`
	Path      string         `json:"path"`
	Drive     string         `json:"drive"`
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	Purpose   string         `json:"purpose"`
	Category  string         `json:"category"`
	Tags      []string       `json:"tags"`
	Tech      string         `json:"tech"`
	Markers   string         `json:"markers,omitempty"`
	Mtime     int64          `json:"mtime,omitempty"`
	Source    string         `json:"source"`
	Sensitive bool           `json:"sensitive"`
	Updated   int64          `json:"updated,omitempty"`
	Exists    *bool          `json:"exists,omitempty"`
	Skills    []ProjectSkill `json:"skills,omitempty"`
	MCPs      []ProjectMCP   `json:"mcps,omitempty"`
}

// SearchOptions 定义统一搜索过滤与实时校验参数。
type SearchOptions struct {
	Query        string
	Drive        string
	Category     string
	Kind         string
	Kinds        []string
	Limit        int
	VerifyExists bool
	HasSkills    bool
	HasMCPs      bool
	HasAnyExt    bool
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type sqlExecutor interface {
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func marshalSkills(s []ProjectSkill) (string, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(s)
	return string(b), err
}

func marshalMCPs(m []ProjectMCP) (string, error) {
	if len(m) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(m)
	return string(b), err
}

func upsertEntry(ex sqlExecutor, e Entry, preserveMap bool) error {
	tagsJSON, err := json.Marshal(e.Tags)
	if err != nil {
		return err
	}
	skillsJSON, err := marshalSkills(e.Skills)
	if err != nil {
		return err
	}
	mcpsJSON, err := marshalMCPs(e.MCPs)
	if err != nil {
		return err
	}

	var existingID int64
	var existingSource string
	err = ex.QueryRow(`SELECT id, source FROM entries WHERE path = ? COLLATE NOCASE LIMIT 1`, e.Path).
		Scan(&existingID, &existingSource)
	if err == nil {
		if preserveMap && existingSource == "map" {
			_, err = ex.Exec(`
				UPDATE entries SET
					markers   = CASE WHEN ? <> '' THEN ? ELSE markers END,
					mtime     = CASE WHEN ? > 0 THEN ? ELSE mtime END,
					sensitive = CASE WHEN sensitive = 1 OR ? = 1 THEN 1 ELSE 0 END,
					skills    = ?,
					mcps      = ?,
					updated   = ?
				WHERE id = ?`,
				e.Markers, e.Markers, e.Mtime, e.Mtime, boolInt(e.Sensitive), skillsJSON, mcpsJSON, e.Updated, existingID)
			return err
		}
		// 地图重载（preserveMap=false）时，若新条目未携带 skills/mcps，则保留库里已扫出的扩展元数据。
		keepSkills := !preserveMap && len(e.Skills) == 0
		keepMCPs := !preserveMap && len(e.MCPs) == 0
		_, err = ex.Exec(`
			UPDATE entries SET
				path=?, drive=?, kind=?, name=?, purpose=?, category=?, tags=?,
				tech=?, markers=?, mtime=?, source=?, sensitive=?, updated=?,
				skills = CASE WHEN ? = 1 AND skills <> '[]' AND skills <> '' THEN skills ELSE ? END,
				mcps   = CASE WHEN ? = 1 AND mcps <> '[]' AND mcps <> '' THEN mcps ELSE ? END
			WHERE id=?`,
			e.Path, e.Drive, e.Kind, e.Name, e.Purpose, e.Category, string(tagsJSON),
			e.Tech, e.Markers, e.Mtime, e.Source, boolInt(e.Sensitive), e.Updated,
			boolInt(keepSkills), skillsJSON, boolInt(keepMCPs), mcpsJSON, existingID)
		return err
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = ex.Exec(`
		INSERT INTO entries(path,drive,kind,name,purpose,category,tags,tech,markers,mtime,source,sensitive,updated,skills,mcps)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET
			drive=excluded.drive, kind=excluded.kind, name=excluded.name,
			purpose=excluded.purpose, category=excluded.category, tags=excluded.tags,
			tech=excluded.tech, markers=excluded.markers, mtime=excluded.mtime,
			source=excluded.source, sensitive=excluded.sensitive, updated=excluded.updated,
			skills=excluded.skills, mcps=excluded.mcps`,
		e.Path, e.Drive, e.Kind, e.Name, e.Purpose, e.Category, string(tagsJSON),
		e.Tech, e.Markers, e.Mtime, e.Source, boolInt(e.Sensitive), e.Updated, skillsJSON, mcpsJSON)
	return err
}

// Upsert 插入或按路径（大小写不敏感）更新；触发器自动同步 FTS。
func Upsert(db *sql.DB, e Entry) error {
	return upsertEntry(db, e, false)
}

// UpsertScan 用于目录重扫写回：若目标路径已有地图权威条目（source='map'），
// 保留其人工语义，仅补充 markers/mtime/sensitive/skills/mcps/updated。
func UpsertScan(db *sql.DB, e Entry) error {
	return upsertEntry(db, e, true)
}

func scanEntries(rows *sql.Rows) ([]Entry, error) {
	out := make([]Entry, 0)
	for rows.Next() {
		var e Entry
		var tagsJSON, skillsJSON, mcpsJSON string
		var sens int
		if err := rows.Scan(&e.ID, &e.Path, &e.Drive, &e.Kind, &e.Name, &e.Purpose,
			&e.Category, &tagsJSON, &e.Tech, &e.Markers, &e.Mtime, &e.Source, &sens, &e.Updated,
			&skillsJSON, &mcpsJSON); err != nil {
			return nil, err
		}
		e.Sensitive = sens == 1
		_ = json.Unmarshal([]byte(tagsJSON), &e.Tags)
		if skillsJSON != "" && skillsJSON != "[]" {
			_ = json.Unmarshal([]byte(skillsJSON), &e.Skills)
		}
		if mcpsJSON != "" && mcpsJSON != "[]" {
			_ = json.Unmarshal([]byte(mcpsJSON), &e.MCPs)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const selectCols = `e.id,e.path,e.drive,e.kind,COALESCE(e.name,''),COALESCE(e.purpose,''),COALESCE(e.category,''),COALESCE(e.tags,'[]'),COALESCE(e.tech,''),COALESCE(e.markers,''),COALESCE(e.mtime,0),COALESCE(e.source,''),e.sensitive,COALESCE(e.updated,0),COALESCE(e.skills,'[]'),COALESCE(e.mcps,'[]')`

// Search 关键词优先、确定性排序（兼容旧签名）。
func Search(db *sql.DB, q, drive, category, kind string, limit int) ([]Entry, error) {
	return SearchWithOptions(db, SearchOptions{
		Query:    q,
		Drive:    drive,
		Category: category,
		Kind:     kind,
		Limit:    limit,
	})
}

// SearchWithOptions 支持按空白分词、BM25 列权重（name 权重最高）、多 kind 下推 SQL 及可选 os.Stat 存在性校验。
func SearchWithOptions(db *sql.DB, opt SearchOptions) ([]Entry, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = 20
	}
	q := strings.TrimSpace(opt.Query)
	tokens := strings.Fields(q)
	var ftsTokens, shortTokens []string
	for _, tok := range tokens {
		if len([]rune(tok)) >= 3 {
			ftsTokens = append(ftsTokens, tok)
		} else {
			shortTokens = append(shortTokens, tok)
		}
	}

	var sb strings.Builder
	var args []any

	if len(ftsTokens) > 0 {
		quoted := make([]string, 0, len(ftsTokens))
		for _, tok := range ftsTokens {
			quoted = append(quoted, `"`+strings.ReplaceAll(tok, `"`, `""`)+`"`)
		}
		fmt.Fprintf(&sb, `SELECT %s FROM entries_fts f JOIN entries e ON e.id=f.rowid WHERE entries_fts MATCH ?`, selectCols)
		args = append(args, strings.Join(quoted, " "))
	} else {
		fmt.Fprintf(&sb, `SELECT %s FROM entries e WHERE 1=1`, selectCols)
	}

	for _, tok := range shortTokens {
		sb.WriteString(` AND (e.purpose LIKE ? ESCAPE '\' OR e.name LIKE ? ESCAPE '\' OR e.path LIKE ? ESCAPE '\' OR e.tags LIKE ? ESCAPE '\' OR e.tech LIKE ? ESCAPE '\' OR e.skills LIKE ? ESCAPE '\' OR e.mcps LIKE ? ESCAPE '\')`)
		like := "%" + escapeLike(tok) + "%"
		args = append(args, like, like, like, like, like, like, like)
	}

	if opt.Drive != "" {
		sb.WriteString(" AND e.drive=?")
		args = append(args, strings.ToUpper(opt.Drive))
	}
	if opt.Category != "" {
		sb.WriteString(` AND e.category LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(opt.Category)+"%")
	}
	if len(opt.Kinds) > 0 {
		holders := make([]string, len(opt.Kinds))
		for i, k := range opt.Kinds {
			holders[i] = "?"
			args = append(args, k)
		}
		sb.WriteString(" AND e.kind IN (" + strings.Join(holders, ",") + ")")
	} else if opt.Kind != "" {
		sb.WriteString(" AND e.kind=?")
		args = append(args, opt.Kind)
	}
	if opt.HasSkills {
		sb.WriteString(" AND e.skills <> '[]' AND e.skills <> ''")
	}
	if opt.HasMCPs {
		sb.WriteString(" AND e.mcps <> '[]' AND e.mcps <> ''")
	}
	if opt.HasAnyExt {
		sb.WriteString(" AND ((e.skills <> '[]' AND e.skills <> '') OR (e.mcps <> '[]' AND e.mcps <> ''))")
	}

	if len(ftsTokens) > 0 {
		// entries_fts 列序: path(2.0), name(10.0), purpose(5.0), tags(3.0), tech(3.0), skills(6.0), mcps(6.0)
		// SQLite bm25 返回负值，越小越相关，故默认 ASC 排序即可让高分排前。
		sb.WriteString(" ORDER BY bm25(entries_fts, 2.0, 10.0, 5.0, 3.0, 3.0, 6.0, 6.0), e.path LIMIT ?")
	} else {
		sb.WriteString(" ORDER BY e.path LIMIT ?")
	}
	args = append(args, limit)

	rows, err := db.Query(sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanEntries(rows)
	if err != nil {
		return nil, err
	}
	if opt.VerifyExists {
		for i := range out {
			_, statErr := os.Stat(out[i].Path)
			ex := statErr == nil
			out[i].Exists = &ex
		}
	}
	return out, nil
}

// IndexStats 返回索引库总条数、地图来源条数与扫描来源条数。
func IndexStats(db *sql.DB) (total, mapCount, scanCount int, err error) {
	err = db.QueryRow(`
		SELECT count(*),
		       COALESCE(sum(CASE WHEN source='map' THEN 1 ELSE 0 END), 0),
		       COALESCE(sum(CASE WHEN source='scan' THEN 1 ELSE 0 END), 0)
		FROM entries`).Scan(&total, &mapCount, &scanCount)
	return
}

// LoadMaps 解析多个 map 目录并批量 upsert（单事务），并清理已从地图移除的过期条目。
func LoadMaps(db *sql.DB, dirs []string) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	n := 0
	okDirs := 0
	seenPaths := make(map[string]bool)
	loadedDrives := make(map[string]bool)

	for _, dir := range dirs {
		es, err := ParseMapDir(dir)
		if err != nil {
			continue
		}
		okDirs++
		if len(dir) >= 2 && dir[1] == ':' {
			loadedDrives[strings.ToUpper(dir[:1])] = true
		}
		for _, e := range es {
			if err := upsertEntry(tx, e, false); err != nil {
				return 0, err
			}
			seenPaths[strings.ToLower(e.Path)] = true
			if e.Drive != "" {
				loadedDrives[strings.ToUpper(e.Drive)] = true
			}
			n++
		}
	}

	// 至少成功解析了一个地图目录时，清理已从地图删除的旧 source='map' 记录。
	if okDirs > 0 {
		allOK := okDirs == len(dirs)
		rows, err := tx.Query(`SELECT id, path, drive FROM entries WHERE source='map'`)
		if err != nil {
			return 0, err
		}
		var staleIDs []int64
		for rows.Next() {
			var id int64
			var p, drv string
			if err := rows.Scan(&id, &p, &drv); err != nil {
				rows.Close()
				return 0, err
			}
			if !allOK && !loadedDrives[strings.ToUpper(drv)] {
				continue
			}
			if !seenPaths[strings.ToLower(p)] {
				staleIDs = append(staleIDs, id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, err
		}
		rows.Close()
		for _, id := range staleIDs {
			if _, err := tx.Exec(`DELETE FROM entries WHERE id=?`, id); err != nil {
				return 0, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if okDirs > 0 {
		lastMapReload.Store(time.Now().Unix())
	}
	return n, nil
}

func MapRoot(drive string) string {
	return strings.ToUpper(drive) + `:\map`
}

// ByPathPrefix 按路径前缀取条目（精确 LIKE ESCAPE），用于融合查询的语义侧。
func ByPathPrefix(db *sql.DB, prefix string, limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 10
	}
	esc := escapeLike(prefix)
	rows, err := db.Query(`SELECT `+selectCols+` FROM entries e WHERE e.path LIKE ? ESCAPE '\' ORDER BY e.path LIMIT ?`, esc+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEntries(rows)
}

// ReadMapFile 从 mapDirs 定位指定盘符与文件名/分类关键词对应的地图文档并读取。
// 严格受 CanWrite 白名单约束，供 GetMap 与 MCP Resources 共用。
func ReadMapFile(mapDirs []string, drive, fileOrCategory string) (string, string, error) {
	d := strings.ToUpper(strings.TrimSpace(drive))
	if len(d) != 1 || d[0] < 'A' || d[0] > 'Z' {
		return "", "", fmt.Errorf("无效盘符 %q", drive)
	}
	root := ""
	for _, dir := range mapDirs {
		if len(dir) >= 2 && dir[1] == ':' && strings.EqualFold(dir[:1], d) {
			root = dir
			break
		}
	}
	if root == "" {
		root = MapRoot(d)
	}
	if !CanWrite(root) {
		return "", "", fmt.Errorf("拒绝读取：盘符 %s 不在允许的地图目录 %v 内", d, WriteRoots)
	}

	q := strings.TrimSpace(fileOrCategory)
	target := "README.md"
	if q != "" {
		des, err := os.ReadDir(root)
		if err != nil {
			return "", "", err
		}
		found := ""
		// 精确文件名匹配优先
		for _, de := range des {
			if de.IsDir() {
				continue
			}
			if strings.EqualFold(de.Name(), q) || strings.EqualFold(strings.TrimSuffix(de.Name(), filepath.Ext(de.Name())), q) {
				found = de.Name()
				break
			}
		}
		// 其次按分类关键词子串匹配
		if found == "" {
			for _, de := range des {
				if !de.IsDir() && strings.Contains(de.Name(), q) {
					found = de.Name()
					break
				}
			}
		}
		if found == "" {
			return "", "", fmt.Errorf("在 %s 下未找到匹配 %q 的地图文档", root, q)
		}
		target = found
	}

	full := filepath.Join(root, target)
	if !CanWrite(full) {
		return "", "", fmt.Errorf("拒绝读取：%s 超出地图目录范围", full)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", "", err
	}
	return full, string(data), nil
}

// GetMap 返回地图原文（指定 category 找对应分类文档，否则 README）。只读，仅限白名单 map 根目录。
func GetMap(drive, category string) (string, error) {
	_, content, err := ReadMapFile(nil, drive, category)
	return content, err
}

// Bootstrap 打开库、建表、空库则自动加载地图。
func Bootstrap(dbPath string, mapDirs []string) (*sql.DB, error) {
	db, err := OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	if err := InitSchema(db); err != nil {
		return nil, err
	}
	n, err := CountEntries(db)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		if _, err := LoadMaps(db, mapDirs); err != nil {
			return nil, err
		}
	}
	return db, nil
}