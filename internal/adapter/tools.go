package adapter

import (
	"fmt"
	"strings"

	"dirmap/internal/backend"
	"dirmap/internal/core"
)

// 本文件是工具的唯一实现层：输入结构 + 纯函数。MCP 面（mcp.go）与 REST 面（rest.go）
// 都调这里，保证两种接入口径一致、不重复逻辑。

// ---------- 输入结构（jsonschema 自动推断；无 omitempty 的字段为必填） ----------
// 注意：jsonschema tag 描述里首个空格前不能出现 '='（如 >=3 会被库拒绝）。

type searchIn struct {
	Query        string `json:"query,omitempty" jsonschema:"关键词，按空白分词（支持搜项目名/用途/项目级 Skill 或 MCP 名）；指定 has_skills 或 has_mcps 时可留空"`
	Drive        string `json:"drive,omitempty" jsonschema:"按盘符过滤 D/E"`
	Category     string `json:"category,omitempty" jsonschema:"按分类过滤，如 代码项目/缓存/工具"`
	Kind         string `json:"kind,omitempty" jsonschema:"按类型过滤 project/tool/software/cache/doc/media/other"`
	Limit        int    `json:"limit,omitempty" jsonschema:"返回条数，默认 20"`
	VerifyExists bool   `json:"verify_exists,omitempty" jsonschema:"是否逐条 os.Stat 校验路径仍存在于磁盘，默认 false"`
	HasSkills    bool   `json:"has_skills,omitempty" jsonschema:"仅返回包含项目级 Skills 的条目，默认 false"`
	HasMCPs      bool   `json:"has_mcps,omitempty" jsonschema:"仅返回包含项目级 MCP 配置的条目，默认 false"`
}

type locateIn struct {
	Name string `json:"name" jsonschema:"工具/软件名，如 rclone、IntelliJ"`
}

type getMapIn struct {
	Drive    string `json:"drive,omitempty" jsonschema:"盘符 D/E，默认 D"`
	Category string `json:"category,omitempty" jsonschema:"分类关键词或文件名，命中对应分类文档；空则读 README"`
}

type rescanIn struct {
	Path  string `json:"path" jsonschema:"扫描根目录，如 D:\\al\\tools"`
	Depth int    `json:"depth,omitempty" jsonschema:"最大深度，默认 3"`
}

type everythingIn struct {
	Query string `json:"query" jsonschema:"Everything 原生查询，支持路径限定与中文，如 'D:\\al\\tools Cargo.toml'"`
	Limit int    `json:"limit,omitempty" jsonschema:"条数，默认 50"`
}

type diskTopIn struct {
	By       string `json:"by,omitempty" jsonschema:"file/dir/process，默认 dir"`
	Last     string `json:"last,omitempty" jsonschema:"时间段 30m/1h/2d，默认 24h"`
	Contains string `json:"contains,omitempty" jsonschema:"路径子串过滤"`
	Limit    int    `json:"limit,omitempty" jsonschema:"条数，默认 20"`
	Usage    bool   `json:"usage,omitempty" jsonschema:"是否扫盘测当前占用，默认 false"`
}

type diskAlertsIn struct {
	Last  string `json:"last,omitempty" jsonschema:"时间段，默认 24h"`
	Limit int    `json:"limit,omitempty" jsonschema:"条数，默认 50"`
}

type activityIn struct {
	Path string `json:"path" jsonschema:"项目路径前缀，如 D:\\al\\tools\\diskwatch"`
	Last string `json:"last,omitempty" jsonschema:"时间段，默认 7d"`
}

type updateMapIn struct {
	Path    string `json:"path" jsonschema:"要修订的真实目录路径，如 D:\\agent\\agent"`
	Purpose string `json:"purpose" jsonschema:"新的用途/说明文本，写回地图文档对应单元格"`
}

type addMapIn struct {
	Path     string `json:"path" jsonschema:"要新增的真实目录绝对路径，如 D:\\al\\newproj"`
	Category string `json:"category" jsonschema:"目标分类关键词或文件名，如 代码项目、01-代码项目.md"`
	Purpose  string `json:"purpose" jsonschema:"用途/说明文本"`
	Tech     string `json:"tech,omitempty" jsonschema:"技术栈，如 Go、Python"`
	Evidence string `json:"evidence,omitempty" jsonschema:"依据/入口，如 README.md"`
	Note     string `json:"note,omitempty" jsonschema:"备注信息"`
}

type auditIn struct {
	ScanPath string `json:"scan_path,omitempty" jsonschema:"可选：要额外扫描对比未收录项目的根目录，如 D:\\al"`
	Depth    int    `json:"depth,omitempty" jsonschema:"扫描最大深度，默认 3"`
}

type extensionsIn struct {
	Path  string `json:"path,omitempty" jsonschema:"可选：实时探测单个项目目录内的项目级 Skills 与 MCP（只读脱敏）；留空则从索引库汇总"`
	Query string `json:"query,omitempty" jsonschema:"按关键词过滤（仅索引汇总模式有效，如某 skill 或 MCP 名称）"`
	Drive string `json:"drive,omitempty" jsonschema:"按盘符过滤 D/E（仅索引汇总模式有效）"`
	Type  string `json:"type,omitempty" jsonschema:"all/skills/mcps，默认 all（仅索引汇总模式有效）"`
	Limit int    `json:"limit,omitempty" jsonschema:"返回条数，默认 50"`
}

// ---------- 工具实现 ----------

func searchProjects(d Deps, in searchIn) (any, error) {
	if strings.TrimSpace(in.Query) == "" && !in.HasSkills && !in.HasMCPs {
		return nil, fmt.Errorf("query 不能为空（除非指定 has_skills 或 has_mcps）")
	}
	rows, err := core.SearchWithOptions(d.DB, core.SearchOptions{
		Query:        in.Query,
		Drive:        in.Drive,
		Category:     in.Category,
		Kind:         in.Kind,
		Limit:        in.Limit,
		VerifyExists: in.VerifyExists,
		HasSkills:    in.HasSkills,
		HasMCPs:      in.HasMCPs,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "count": len(rows), "rows": rows}, nil
}

func locateTool(d Deps, in locateIn) (any, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, fmt.Errorf("name 不能为空")
	}
	rows, err := core.SearchWithOptions(d.DB, core.SearchOptions{
		Query: in.Name,
		Kinds: []string{"tool", "software"},
		Limit: 50,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "count": len(rows), "rows": rows}, nil
}

func getMap(d Deps, in getMapIn) (any, error) {
	drive := in.Drive
	if drive == "" {
		drive = "D"
	}
	_, content, err := core.ReadMapFile(d.MapDirs, drive, in.Category)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "drive": strings.ToUpper(drive), "content": content}, nil
}

func rescan(d Deps, in rescanIn) (any, error) {
	if strings.TrimSpace(in.Path) == "" {
		return nil, fmt.Errorf("path 不能为空")
	}
	depth := in.Depth
	if depth <= 0 {
		depth = 3
	}
	es, err := core.Scan(in.Path, depth)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, e := range es {
		if err := core.UpsertScan(d.DB, e); err != nil {
			return nil, err
		}
		n++
	}
	return map[string]any{"ok": true, "scanned": n}, nil
}

func everythingSearch(_ Deps, in everythingIn) (any, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, fmt.Errorf("query 不能为空")
	}
	hits, err := backend.EverythingSearch(in.Query, in.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "count": len(hits), "rows": hits}, nil
}

func diskTop(_ Deps, in diskTopIn) (any, error) {
	by := in.By
	if by == "" {
		by = "dir"
	}
	last := in.Last
	if last == "" {
		last = "24h"
	}
	return backend.DiskTop(by, last, in.Contains, in.Limit, in.Usage)
}

func diskAlerts(_ Deps, in diskAlertsIn) (any, error) {
	last := in.Last
	if last == "" {
		last = "24h"
	}
	rows, err := backend.DiskAlerts(last, in.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "count": len(rows), "rows": rows}, nil
}

func projectActivity(d Deps, in activityIn) (any, error) {
	if strings.TrimSpace(in.Path) == "" {
		return nil, fmt.Errorf("path 不能为空")
	}
	last := in.Last
	if last == "" {
		last = "7d"
	}
	semantic, err := core.ByPathPrefix(d.DB, in.Path, 10)
	if err != nil {
		return nil, err
	}
	activity, err := backend.ProjectWrites(in.Path, last)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "path": in.Path, "semantic": semantic, "activity": activity}, nil
}

func updateMapEntry(d Deps, in updateMapIn) (any, error) {
	return core.UpdateMapEntry(d.DB, d.MapDirs, in.Path, in.Purpose)
}

func addMapEntry(d Deps, in addMapIn) (any, error) {
	return core.AddMapEntry(d.DB, d.MapDirs, core.AddMapEntryInput{
		Path:     in.Path,
		Category: in.Category,
		Tech:     in.Tech,
		Purpose:  in.Purpose,
		Evidence: in.Evidence,
		Note:     in.Note,
	})
}

func auditMap(d Deps, in auditIn) (any, error) {
	var roots []string
	if p := strings.TrimSpace(in.ScanPath); p != "" {
		roots = []string{p}
	}
	return core.AuditMap(d.DB, roots, in.Depth)
}

func projectExtensions(d Deps, in extensionsIn) (any, error) {
	if p := strings.TrimSpace(in.Path); p != "" {
		sens := core.IsSensitive(p)
		skills, mcps := core.DetectProjectExtensions(p)
		return map[string]any{
			"ok":          true,
			"mode":        "live",
			"path":        p,
			"sensitive":   sens,
			"skill_count": len(skills),
			"mcp_count":   len(mcps),
			"skills":      skills,
			"mcps":        mcps,
		}, nil
	}

	opt := core.SearchOptions{
		Query: in.Query,
		Drive: in.Drive,
		Limit: in.Limit,
	}
	if opt.Limit <= 0 {
		opt.Limit = 50
	}
	switch strings.ToLower(strings.TrimSpace(in.Type)) {
	case "", "all":
		opt.HasAnyExt = true
	case "skills", "skill":
		opt.HasSkills = true
	case "mcps", "mcp":
		opt.HasMCPs = true
	default:
		return nil, fmt.Errorf("type 只支持 all/skills/mcps，收到 %q", in.Type)
	}
	rows, err := core.SearchWithOptions(d.DB, opt)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":    true,
		"mode":  "indexed",
		"count": len(rows),
		"rows":  rows,
	}, nil
}

// HealthStatus 汇总 SQLite 索引库、Everything IPC 与 diskwatch 活动后端的健康状态。
func HealthStatus(d Deps) map[string]any {
	total, mapN, scanN, dbErr := core.IndexStats(d.DB)
	sqliteOK := dbErr == nil
	sqliteInfo := map[string]any{
		"ok":               sqliteOK,
		"entries":          total,
		"map_entries":      mapN,
		"scan_entries":     scanN,
		"last_reload_unix": core.LastMapReloadUnix(),
	}
	if dbErr != nil {
		sqliteInfo["error"] = dbErr.Error()
	}

	ev := backend.EverythingHealth()
	dw := backend.DiskwatchHealth()

	status := "ok"
	if !sqliteOK {
		status = "error"
	} else if !ev.OK || !dw.OK {
		status = "degraded"
	}

	return map[string]any{
		"ok":         sqliteOK,
		"status":     status,
		"service":    "dirmap",
		"version":    ServiceVersion,
		"sqlite":     sqliteInfo,
		"everything": ev,
		"diskwatch":  dw,
	}
}