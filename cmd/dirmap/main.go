package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"dirmap/internal/adapter"
	"dirmap/internal/backend"
	"dirmap/internal/core"

	"github.com/spf13/cobra"
)

var (
	cfgPath string
	dbPath  string
	mapDirs = []string{`D:\map`, `E:\map`}
)

func defaultDBPath() string {
	if p := strings.TrimSpace(os.Getenv("DIRMAP_DB")); p != "" {
		return p
	}
	return `E:\tools\dirmap\data\dirmap.db`
}

func main() {
	root := &cobra.Command{
		Use:   "dirmap",
		Short: "本地目录语义服务：是什么 / 在不在 / 谁在写",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := core.LoadConfig(cfgPath)
			if err != nil {
				return err
			}
			if err := core.ApplyConfig(cfg); err != nil {
				return err
			}
			if len(cfg.MapDirs) > 0 {
				mapDirs = cfg.MapDirs
			}
			// 优先级：显式 --db > 环境变量 DIRMAP_DB > 外部配置 db_path > 默认值
			if !cmd.Flags().Changed("db") && strings.TrimSpace(os.Getenv("DIRMAP_DB")) == "" && cfg.DBPath != "" {
				dbPath = cfg.DBPath
			}
			backend.SetEverythingDLLPath(cfg.EverythingDLL)
			backend.SetDiskwatchPaths(cfg.DiskwatchExe, cfg.DiskwatchDB)
			return nil
		},
	}
	root.PersistentFlags().StringVar(&cfgPath, "config", "", "可选外部 JSON 配置文件路径（默认自动查找 dirmap.json）")
	root.PersistentFlags().StringVar(&dbPath, "db", defaultDBPath(), "索引库路径（也可用 DIRMAP_DB 覆盖）")

	root.AddCommand(searchCmd(), locateCmd(), getMapCmd(), updateMapCmd(), addMapCmd(), auditCmd(), extensionsCmd(),
		rescanCmd(), loadCmd(), manifestCmd(), healthCmd(),
		diskTopCmd(), diskAlertsCmd(), projectActivityCmd(), everythingSearchCmd(),
		serveCmd(), configCmd())
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func searchCmd() *cobra.Command {
	var drive, category, kind string
	var limit int
	var asJSON, verifyExists, hasSkills, hasMCPs bool
	c := &cobra.Command{
		Use:   "search [query]",
		Short: "语义搜索目录/项目（支持搜项目级 Skill/MCP）",
		RunE: func(cmd *cobra.Command, args []string) error {
			q := strings.TrimSpace(strings.Join(args, " "))
			if q == "" && !hasSkills && !hasMCPs {
				return fmt.Errorf("请提供关键词，或指定 --has-skills / --has-mcps")
			}
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			rows, err := core.SearchWithOptions(db, core.SearchOptions{
				Query:        q,
				Drive:        drive,
				Category:     category,
				Kind:         kind,
				Limit:        limit,
				VerifyExists: verifyExists,
				HasSkills:    hasSkills,
				HasMCPs:      hasMCPs,
			})
			if err != nil {
				return err
			}
			printEntries(rows, asJSON)
			return nil
		},
	}
	c.Flags().StringVar(&drive, "drive", "", "按盘符过滤 D/E")
	c.Flags().StringVar(&category, "category", "", "按分类过滤")
	c.Flags().StringVar(&kind, "kind", "", "按类型过滤 project/tool/software/cache/doc/media/other")
	c.Flags().IntVar(&limit, "limit", 20, "返回条数")
	c.Flags().BoolVar(&verifyExists, "verify-exists", false, "逐条校验路径是否仍存在于磁盘")
	c.Flags().BoolVar(&hasSkills, "has-skills", false, "仅返回含项目级 Skills 的项目")
	c.Flags().BoolVar(&hasMCPs, "has-mcps", false, "仅返回含项目级 MCP 配置的项目")
	c.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return c
}

func locateCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "locate <name>",
		Short: "定位工具/软件",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			rows, err := core.SearchWithOptions(db, core.SearchOptions{
				Query: strings.Join(args, " "),
				Kinds: []string{"tool", "software"},
				Limit: 50,
			})
			if err != nil {
				return err
			}
			printEntries(rows, asJSON)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return c
}

func getMapCmd() *cobra.Command {
	var drive, category string
	c := &cobra.Command{
		Use:   "get-map",
		Short: "读取地图原文（只读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if drive == "" {
				drive = "D"
			}
			_, s, err := core.ReadMapFile(mapDirs, drive, category)
			if err != nil {
				return err
			}
			fmt.Println(s)
			return nil
		},
	}
	c.Flags().StringVar(&drive, "drive", "D", "盘符 D/E")
	c.Flags().StringVar(&category, "category", "", "分类关键词或文件名")
	return c
}

func updateMapCmd() *cobra.Command {
	var path, purpose string
	c := &cobra.Command{
		Use:   "update-map",
		Short: "修订地图条目用途（白名单写工具，仅限 map 目录）",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			out, err := core.UpdateMapEntry(db, mapDirs, path, purpose)
			if err != nil {
				return err
			}
			return emitJSON(out)
		},
	}
	c.Flags().StringVar(&path, "path", "", "要修订的真实目录路径")
	c.Flags().StringVar(&purpose, "purpose", "", "新的用途/说明文本")
	return c
}

func addMapCmd() *cobra.Command {
	var path, category, purpose, tech, evidence, note string
	c := &cobra.Command{
		Use:   "add-map",
		Short: "向地图分类文档追加一条目录记录（白名单写工具，仅限 map 目录）",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			out, err := core.AddMapEntry(db, mapDirs, core.AddMapEntryInput{
				Path:     path,
				Category: category,
				Tech:     tech,
				Purpose:  purpose,
				Evidence: evidence,
				Note:     note,
			})
			if err != nil {
				return err
			}
			return emitJSON(out)
		},
	}
	c.Flags().StringVar(&path, "path", "", "真实目录绝对路径")
	c.Flags().StringVar(&category, "category", "", "分类关键词或文件名，如 代码项目")
	c.Flags().StringVar(&purpose, "purpose", "", "用途/说明")
	c.Flags().StringVar(&tech, "tech", "", "技术栈")
	c.Flags().StringVar(&evidence, "evidence", "", "依据/入口")
	c.Flags().StringVar(&note, "note", "", "备注")
	return c
}

func auditCmd() *cobra.Command {
	var scanPath string
	var depth int
	c := &cobra.Command{
		Use:   "audit",
		Short: "语义与磁盘联动审计：检测地图死链与未收录项目",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			var roots []string
			if strings.TrimSpace(scanPath) != "" {
				roots = []string{scanPath}
			}
			res, err := core.AuditMap(db, roots, depth)
			if err != nil {
				return err
			}
			return emitJSON(res)
		},
	}
	c.Flags().StringVar(&scanPath, "scan-path", "", "可选：扫描比对未收录项目的根目录")
	c.Flags().IntVar(&depth, "depth", 3, "扫描最大深度")
	return c
}

func extensionsCmd() *cobra.Command {
	var path, query, drive, extType string
	var limit int
	c := &cobra.Command{
		Use:   "extensions",
		Short: "查询项目级 Skills 与 MCP 配置（传 --path 实时探测，否则汇总索引）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if p := strings.TrimSpace(path); p != "" {
				sens := core.IsSensitive(p)
				skills, mcps := core.DetectProjectExtensions(p)
				return emitJSON(map[string]any{
					"ok":          true,
					"mode":        "live",
					"path":        p,
					"sensitive":   sens,
					"skill_count": len(skills),
					"mcp_count":   len(mcps),
					"skills":      skills,
					"mcps":        mcps,
				})
			}
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			opt := core.SearchOptions{Query: query, Drive: drive, Limit: limit}
			if opt.Limit <= 0 {
				opt.Limit = 50
			}
			switch strings.ToLower(strings.TrimSpace(extType)) {
			case "", "all":
				opt.HasAnyExt = true
			case "skills", "skill":
				opt.HasSkills = true
			case "mcps", "mcp":
				opt.HasMCPs = true
			default:
				return fmt.Errorf("type 只支持 all/skills/mcps，收到 %q", extType)
			}
			rows, err := core.SearchWithOptions(db, opt)
			if err != nil {
				return err
			}
			return emitJSON(map[string]any{"ok": true, "mode": "indexed", "count": len(rows), "rows": rows})
		},
	}
	c.Flags().StringVar(&path, "path", "", "实时探测单个项目目录")
	c.Flags().StringVar(&query, "query", "", "关键词过滤（索引汇总模式）")
	c.Flags().StringVar(&drive, "drive", "", "盘符过滤 D/E（索引汇总模式）")
	c.Flags().StringVar(&extType, "type", "all", "all/skills/mcps（索引汇总模式）")
	c.Flags().IntVar(&limit, "limit", 50, "返回条数")
	return c
}

func healthCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "服务健康诊断：SQLite 索引 / Everything IPC / diskwatch 状态",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			return emitJSON(adapter.HealthStatus(adapter.Deps{DB: db, MapDirs: mapDirs}))
		},
	}
}

func rescanCmd() *cobra.Command {
	var path string
	var depth int
	c := &cobra.Command{
		Use:   "rescan",
		Short: "限深扫描目录并写回索引",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			es, err := core.Scan(path, depth)
			if err != nil {
				return err
			}
			n := 0
			for _, e := range es {
				if err := core.UpsertScan(db, e); err != nil {
					return err
				}
				n++
			}
			fmt.Printf("{\"ok\":true,\"scanned\":%d}\n", n)
			return nil
		},
	}
	c.Flags().StringVar(&path, "path", `D:\`, "扫描根目录")
	c.Flags().IntVar(&depth, "depth", 3, "最大深度")
	return c
}

func loadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "load",
		Short: "强制重新加载地图到索引",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			n, err := core.LoadMaps(db, mapDirs)
			if err != nil {
				return err
			}
			fmt.Printf("{\"ok\":true,\"loaded\":%d}\n", n)
			return nil
		},
	}
}

func manifestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "manifest",
		Short: "能力发现：工具目录 + 安全约束",
		RunE: func(cmd *cobra.Command, args []string) error {
			return emitJSON(adapter.Manifest())
		},
	}
}

func serveCmd() *cobra.Command {
	var transport, addr string
	c := &cobra.Command{
		Use:   "serve",
		Short: "启动 MCP 服务（stdio 或 streamable-http）",
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			d := adapter.Deps{DB: db, MapDirs: mapDirs}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			go func() {
				if err := core.WatchMaps(ctx, db, mapDirs); err != nil {
					fmt.Fprintf(os.Stderr, "dirmap: 新鲜度监听未启动: %v\n", err)
				}
			}()
			switch transport {
			case "stdio":
				return adapter.ServeStdio(ctx, d)
			case "http":
				fmt.Fprintf(os.Stderr, "dirmap MCP streamable-http 监听 http://%s/mcp（仅本机）\n", addr)
				return adapter.ServeHTTP(ctx, d, addr)
			default:
				return fmt.Errorf("transport 只支持 stdio/http，收到 %q", transport)
			}
		},
	}
	c.Flags().StringVar(&transport, "transport", "stdio", "stdio|http")
	c.Flags().StringVar(&addr, "addr", adapter.DefaultHTTPAddr, "http 监听地址（仅 127.0.0.1）")
	return c
}

func configCmd() *cobra.Command {
	var client, transport, addr, exe string
	c := &cobra.Command{
		Use:   "config",
		Short: "生成各客户端 MCP 注册配置",
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := adapter.Config(client, transport, exe, addr)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "目标: "+res.Target)
			fmt.Println(res.Snippet)
			return nil
		},
	}
	c.Flags().StringVar(&client, "client", "generic", "antigravity|qoder|claude|claude-desktop|claude-code|cursor|cline|windsurf|vscode|generic")
	c.Flags().StringVar(&transport, "transport", "stdio", "stdio|http")
	c.Flags().StringVar(&addr, "addr", adapter.DefaultHTTPAddr, "http 地址")
	c.Flags().StringVar(&exe, "exe", "", "dirmap.exe 绝对路径（默认当前可执行文件）")
	return c
}

func printEntries(rows []core.Entry, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"ok": true, "count": len(rows), "rows": rows})
		return
	}
	if len(rows) == 0 {
		fmt.Println("（无匹配）")
		return
	}
	for _, e := range rows {
		flag := ""
		if e.Sensitive {
			flag = " [敏感]"
		}
		fmt.Printf("%s  (%s/%s)%s\n    %s\n", e.Path, e.Drive, e.Kind, flag, e.Purpose)
	}
}

func emitJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func diskTopCmd() *cobra.Command {
	var by, last, contains string
	var limit int
	var usage bool
	c := &cobra.Command{
		Use:   "disk-top",
		Short: "diskwatch 写入量排行（活动后端，只读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := backend.DiskTop(by, last, contains, limit, usage)
			if err != nil {
				return err
			}
			return emitJSON(res)
		},
	}
	c.Flags().StringVar(&by, "by", "dir", "file/dir/process")
	c.Flags().StringVar(&last, "last", "24h", "时间段 30m/1h/2d")
	c.Flags().StringVar(&contains, "contains", "", "路径子串过滤")
	c.Flags().IntVar(&limit, "limit", 20, "条数")
	c.Flags().BoolVar(&usage, "usage", false, "测量当前磁盘占用（扫盘）")
	return c
}

func diskAlertsCmd() *cobra.Command {
	var last string
	var limit int
	c := &cobra.Command{
		Use:   "disk-alerts",
		Short: "diskwatch 大写入告警（只读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rows, err := backend.DiskAlerts(last, limit)
			if err != nil {
				return err
			}
			return emitJSON(map[string]any{"ok": true, "count": len(rows), "rows": rows})
		},
	}
	c.Flags().StringVar(&last, "last", "24h", "时间段")
	c.Flags().IntVar(&limit, "limit", 50, "条数")
	return c
}

func projectActivityCmd() *cobra.Command {
	var last string
	c := &cobra.Command{
		Use:   "project-activity <path>",
		Short: "融合：语义条目 + 该项目写入活动",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := args[0]
			db, err := core.Bootstrap(dbPath, mapDirs)
			if err != nil {
				return err
			}
			defer db.Close()
			semantic, err := core.ByPathPrefix(db, path, 10)
			if err != nil {
				return err
			}
			activity, err := backend.ProjectWrites(path, last)
			if err != nil {
				return err
			}
			return emitJSON(map[string]any{
				"ok": true, "path": path, "semantic": semantic, "activity": activity,
			})
		},
	}
	c.Flags().StringVar(&last, "last", "7d", "时间段")
	return c
}

func everythingSearchCmd() *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:   "everything-search <query>",
		Short: "Everything 实时文件名搜索（存在后端）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hits, err := backend.EverythingSearch(strings.Join(args, " "), limit)
			if err != nil {
				return err
			}
			return emitJSON(map[string]any{"ok": true, "count": len(hits), "rows": hits})
		},
	}
	c.Flags().IntVar(&limit, "limit", 50, "条数")
	return c
}