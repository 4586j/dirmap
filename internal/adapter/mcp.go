// Package adapter 把 core/backend 的能力暴露成各接入面。本文件是 MCP 面：
// 一次注册工具，stdio 与 streamable-http 两种传输共用同一 *mcp.Server。
package adapter

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dirmap/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const ServiceVersion = "0.7.0-phase7"

// Deps 是工具共享依赖。DB 由 serve 启动时打开一次，database/sql 并发安全，
// 多 agent 共享一个服务进程时复用同一连接池。
type Deps struct {
	DB      *sql.DB
	MapDirs []string
}

// NewServer 构建并注册全部工具与地图 Resources 的 MCP server。
func NewServer(d Deps) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "dirmap", Version: ServiceVersion}, nil)
	register(s, d)
	registerResources(s, d)
	return s
}

func boolPtr(b bool) *bool { return &b }

func readOnlyAnnot(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  true,
		OpenWorldHint:   boolPtr(false),
	}
}

func writeAnnot(title string, idempotent bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    false,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  idempotent,
		OpenWorldHint:   boolPtr(false),
	}
}

// addJSON 注册一个工具：输入 schema 由 In 结构体自动推断，附带标准 ToolAnnotations，
// 输出统一为 JSON 文本内容。工具内部错误走 IsError+文本（让模型看得见），不抛 MCP 协议级错误。
func addJSON[In any](s *mcp.Server, name, desc string, annot *mcp.ToolAnnotations, fn func(ctx context.Context, in In) (any, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: annot},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, err := fn(ctx, in)
			if err != nil {
				return errResult(err), nil, nil
			}
			b, merr := json.Marshal(out)
			if merr != nil {
				return errResult(merr), nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
}

func errResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "error: " + err.Error()}},
		IsError: true,
	}
}

// ---------- 注册工具（薄封装，逻辑都在 tools.go） ----------

func register(s *mcp.Server, d Deps) {
	addJSON(s, "search_projects", "语义搜索目录/项目（是什么）：关键词 + 盘符/分类/类型过滤，BM25 权重排序，可选 os.Stat 存在性校验。",
		readOnlyAnnot("语义搜索目录/项目"),
		func(_ context.Context, in searchIn) (any, error) { return searchProjects(d, in) })

	addJSON(s, "locate_tool", "定位工具/软件（在哪）：按名字搜索并由 SQL 过滤只保留 tool/software 类型。",
		readOnlyAnnot("定位工具/软件"),
		func(_ context.Context, in locateIn) (any, error) { return locateTool(d, in) })

	addJSON(s, "get_map", "读取地图原文（只读）：返回指定盘/分类的 Markdown 全文。",
		readOnlyAnnot("读取地图原文"),
		func(_ context.Context, in getMapIn) (any, error) { return getMap(d, in) })

	addJSON(s, "audit_map", "语义与磁盘联动审计（只读）：检测地图死链（硬盘已删）及可选目录的未收录项目。",
		readOnlyAnnot("审计地图死链与未收录项目"),
		func(_ context.Context, in auditIn) (any, error) { return auditMap(d, in) })

	addJSON(s, "project_extensions", "查询项目级 Skills 与 MCP 配置（只读脱敏）：传 path 实时探测单项目，不传则按条件汇总索引库中所有带扩展的项目。",
		readOnlyAnnot("查询项目级 Skills 与 MCP"),
		func(_ context.Context, in extensionsIn) (any, error) { return projectExtensions(d, in) })

	addJSON(s, "update_map_entry", "修订地图条目用途（白名单写工具）：写回仅限白名单 map 目录，真实目录只读。",
		writeAnnot("修订地图条目用途", true),
		func(_ context.Context, in updateMapIn) (any, error) { return updateMapEntry(d, in) })

	addJSON(s, "add_map_entry", "向地图分类文档新增一条目录记录（白名单写工具）：自适应表格列数，拒绝重复与越界写入。",
		writeAnnot("新增地图条目", false),
		func(_ context.Context, in addMapIn) (any, error) { return addMapEntry(d, in) })

	addJSON(s, "rescan", "限深扫描目录并写回索引（仅更新索引库，不覆盖地图人工语义、不改真实文件）。",
		writeAnnot("限深重扫并更新索引", true),
		func(_ context.Context, in rescanIn) (any, error) { return rescan(d, in) })

	addJSON(s, "everything_search", "Everything 实时文件名搜索（在不在）：需本机用户会话运行 Everything 托盘实例。",
		readOnlyAnnot("Everything 实时文件名搜索"),
		func(_ context.Context, in everythingIn) (any, error) { return everythingSearch(d, in) })

	addJSON(s, "disk_top", "diskwatch 写入量排行（谁在写）：按 file/dir/process 汇总时间段内写入。",
		readOnlyAnnot("diskwatch 写入排行"),
		func(_ context.Context, in diskTopIn) (any, error) { return diskTop(d, in) })

	addJSON(s, "disk_alerts", "diskwatch 大写入告警（只读）：时间段内超阈值的单文件写入。",
		readOnlyAnnot("diskwatch 大写入告警"),
		func(_ context.Context, in diskAlertsIn) (any, error) { return diskAlerts(d, in) })

	addJSON(s, "project_activity", "融合查询：某项目的语义条目（来自地图）+ 写入活动（来自 diskwatch）。",
		readOnlyAnnot("项目语义与写入活动融合查询"),
		func(_ context.Context, in activityIn) (any, error) { return projectActivity(d, in) })

	addJSON(s, "manifest", "能力发现：工具目录 + 资源模板 + 安全约束（写白名单/只读/敏感/loopback）。",
		readOnlyAnnot("服务能力发现"),
		func(_ context.Context, _ struct{}) (any, error) { return Manifest(), nil })

	addJSON(s, "health", "服务健康检查（只读）：返回 SQLite 索引统计、最近重载时间、Everything IPC 与 diskwatch 状态。",
		readOnlyAnnot("服务健康检查"),
		func(_ context.Context, _ struct{}) (any, error) { return HealthStatus(d), nil })
}

// ---------- 注册地图 Resources ----------

func mapDirDrive(dir string) string {
	if len(dir) >= 2 && dir[1] == ':' {
		return strings.ToUpper(dir[:1])
	}
	return "MAP"
}

func registerResources(s *mcp.Server, d Deps) {
	// 1. 静态列出所有现存地图 .md 文件，方便客户端直接发现与 @ 引用
	for _, dir := range d.MapDirs {
		des, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		drv := mapDirDrive(dir)
		for _, de := range des {
			name := de.Name()
			if de.IsDir() || !strings.EqualFold(filepath.Ext(name), ".md") {
				continue
			}
			full := filepath.Join(dir, name)
			uri := fmt.Sprintf("dirmap://map/%s/%s", drv, url.PathEscape(name))
			filePath := full
			s.AddResource(&mcp.Resource{
				URI:         uri,
				Name:        drv + "/" + name,
				Title:       fmt.Sprintf("%s 盘地图：%s", drv, strings.TrimSuffix(name, filepath.Ext(name))),
				Description: fmt.Sprintf("本地语义地图文档（只读）：%s", full),
				MIMEType:    "text/markdown",
			}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				if !core.CanWrite(filePath) {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				data, err := os.ReadFile(filePath)
				if err != nil {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				return &mcp.ReadResourceResult{
					Contents: []*mcp.ResourceContents{{
						URI:      req.Params.URI,
						MIMEType: "text/markdown",
						Text:     string(data),
					}},
				}, nil
			})
		}
	}

	// 2. 动态模板：按 dirmap://map/{drive}/{file} 按需读取（支持精确文件名或分类关键词）
	s.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "dirmap://map/{drive}/{file}",
		Name:        "dirmap-map-file",
		Title:       "本地语义地图模板",
		Description: "按盘符（如 D/E）和文件名或分类关键词（如 README.md / 代码项目）读取只读地图文档",
		MIMEType:    "text/markdown",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		rawURI := req.Params.URI
		const prefix = "dirmap://map/"
		if !strings.HasPrefix(rawURI, prefix) {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
		rest := strings.TrimPrefix(rawURI, prefix)
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
		drive := parts[0]
		file, err := url.PathUnescape(parts[1])
		if err != nil || strings.ContainsAny(file, `/\`) || strings.Contains(file, "..") {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
		_, content, err := core.ReadMapFile(d.MapDirs, drive, file)
		if err != nil {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      rawURI,
				MIMEType: "text/markdown",
				Text:     content,
			}},
		}, nil
	})
}

// Manifest 是 CLI / MCP / REST 共用的唯一能力目录。
func Manifest() map[string]any {
	allTools := []string{
		"search_projects", "locate_tool", "get_map", "audit_map", "project_extensions",
		"update_map_entry", "add_map_entry", "rescan",
		"everything_search", "disk_top", "disk_alerts", "project_activity",
		"manifest", "health",
	}
	return map[string]any{
		"ok":          true,
		"service":     "dirmap",
		"version":     ServiceVersion,
		"tools":       allTools,
		"implemented": allTools,
		"planned":     []string{},
		"resources": []string{
			"dirmap://map/{drive}/{file}",
		},
		"security": map[string]any{
			"write_roots": core.WriteRoots,
			"real_files":  "read-only",
			"sensitive":   "indexed-only, no content output",
			"network":     "loopback-only",
		},
	}
}

// ---------- 传输 ----------

// ServeStdio 阻塞运行 stdio 传输（JSON-RPC over stdin/stdout）。
// 注意：此模式下任何业务代码都不得向 stdout 打印，只能走 MCP 帧。
func ServeStdio(ctx context.Context, d Deps) error {
	return NewServer(d).Run(ctx, &mcp.StdioTransport{})
}

// ValidateLoopbackAddr 强制校验监听地址必须是回环地址（127.0.0.1 / ::1 / localhost），
// 防止误绑定到 0.0.0.0 或局域网网卡暴露无鉴权本机服务。
func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("无效监听地址 %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("监听地址 %q 缺少端口", addr)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("拒绝监听非回环地址 %q：仅允许 127.0.0.1 / ::1 / localhost", addr)
	}
	return nil
}

// ServeHTTP 在 addr（仅回环地址）同时提供两种面：
//   - /mcp：streamable-http MCP 传输（Stateless+JSONResponse，多 agent 共享、每请求独立）
//   - /api/*：REST 镜像（见 rest.go），普通 HTTP 客户端/脚本直接消费
func ServeHTTP(ctx context.Context, d Deps, addr string) error {
	if err := ValidateLoopbackAddr(addr); err != nil {
		return err
	}
	s := NewServer(d)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux := http.NewServeMux()
	mux.Handle("/mcp", h)
	RegisterREST(mux, d)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}