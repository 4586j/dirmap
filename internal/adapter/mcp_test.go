package adapter

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dirmap/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func setupMCPClient(t *testing.T) (*mcp.ClientSession, Deps, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := core.OpenDB(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.InitSchema(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	mapDir := filepath.Join(dir, "map")
	if err := os.MkdirAll(mapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	md := "| 路径 | 技术栈 | 用途 |\n|---|---|---|\n" +
		"| `D:\\agent\\agent` | Python | 多智能体编排内核 |\n" +
		"| `D:\\tools\\rclone` | Go | 云盘同步工具 |\n"
	if err := os.WriteFile(filepath.Join(mapDir, "01-代码项目.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, "README.md"), []byte("# 测试地图总览\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := core.WriteRoots
	core.WriteRoots = []string{mapDir}
	t.Cleanup(func() { core.WriteRoots = old })

	if _, err := core.LoadMaps(db, []string{mapDir}); err != nil {
		t.Fatal(err)
	}

	d := Deps{DB: db, MapDirs: []string{mapDir}}
	srv := NewServer(d)
	ct, st := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	srvSession, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srvSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, d, mapDir
}

func TestMCPListAndCallTools(t *testing.T) {
	cs, _, mapDir := setupMCPClient(t)
	ctx := context.Background()

	lt, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lt.Tools) != 14 {
		t.Fatalf("应注册 14 个 MCP 工具，得 %d", len(lt.Tools))
	}

	// 验证 ToolAnnotations
	annots := map[string]*mcp.ToolAnnotations{}
	for _, tool := range lt.Tools {
		if tool.Annotations == nil {
			t.Fatalf("工具 %s 缺少 Annotations", tool.Name)
		}
		annots[tool.Name] = tool.Annotations
	}
	for _, ro := range []string{"search_projects", "locate_tool", "get_map", "audit_map", "project_extensions", "everything_search", "disk_top", "disk_alerts", "project_activity", "manifest", "health"} {
		if !annots[ro].ReadOnlyHint {
			t.Errorf("只读工具 %s 的 ReadOnlyHint 应为 true", ro)
		}
	}
	for _, rw := range []string{"update_map_entry", "add_map_entry", "rescan"} {
		if annots[rw].ReadOnlyHint {
			t.Errorf("写工具 %s 的 ReadOnlyHint 应为 false", rw)
		}
		if annots[rw].DestructiveHint == nil || *annots[rw].DestructiveHint {
			t.Errorf("写工具 %s 的 DestructiveHint 应为 false", rw)
		}
	}
	if annots["add_map_entry"].IdempotentHint {
		t.Errorf("add_map_entry 的 IdempotentHint 应为 false")
	}

	// 1. manifest
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "manifest"})
	if err != nil || res.IsError {
		t.Fatalf("manifest 调用失败: err=%v res=%#v", err, res)
	}

	// 2. health
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "health"})
	if err != nil || res.IsError {
		t.Fatalf("health 调用失败: err=%v res=%#v", err, res)
	}
	var hParsed map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &hParsed); err != nil {
		t.Fatal(err)
	}
	if hParsed["ok"] != true {
		t.Fatalf("SQLite 正常时 health.ok 应为 true，得 %#v", hParsed)
	}

	// 3. search_projects 正常命中 + verify_exists
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "search_projects",
		Arguments: map[string]any{"query": "多智能体", "verify_exists": true},
	})
	if err != nil || res.IsError {
		t.Fatalf("search_projects 调用失败: err=%v res=%#v", err, res)
	}
	txt := res.Content[0].(*mcp.TextContent).Text
	var parsed map[string]any
	if err := json.Unmarshal([]byte(txt), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["count"].(float64) != 1 || !strings.Contains(txt, `"exists":`) {
		t.Fatalf("应命中 1 条并包含 exists 字段，得 %s", txt)
	}

	// 4. search_projects 空结果应输出 [] 而非 null
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "search_projects",
		Arguments: map[string]any{"query": "无匹配关键词xyz"},
	})
	if err != nil || res.IsError {
		t.Fatalf("无匹配查询不应报错: err=%v res=%#v", err, res)
	}
	txt = res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(txt, `"rows":[]`) {
		t.Fatalf("空结果 rows 应为 [] 而非 null，得 %s", txt)
	}

	// 5. search_projects 空白 query 应返回 IsError
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "search_projects",
		Arguments: map[string]any{"query": "   "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("空白 query 应返回 IsError=true，得 %#v", res)
	}

	// 6. update_map_entry 写回并同步
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "update_map_entry",
		Arguments: map[string]any{"path": `D:\agent\agent`, "purpose": "新用途描述"},
	})
	if err != nil || res.IsError {
		t.Fatalf("update_map_entry 调用失败: err=%v res=%#v", err, res)
	}
	data, _ := os.ReadFile(filepath.Join(mapDir, "01-代码项目.md"))
	if !strings.Contains(string(data), "新用途描述") {
		t.Fatalf("地图未写回新用途:\n%s", data)
	}

	// 7. add_map_entry 新增条目
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "add_map_entry",
		Arguments: map[string]any{
			"path":     `D:\agent\mcp_added`,
			"category": "代码项目",
			"tech":     "Go",
			"purpose":  "MCP 新增测试项目",
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("add_map_entry 调用失败: err=%v res=%#v", err, res)
	}
	data, _ = os.ReadFile(filepath.Join(mapDir, "01-代码项目.md"))
	if !strings.Contains(string(data), "MCP 新增测试项目") {
		t.Fatalf("add_map_entry 未写入地图:\n%s", data)
	}

	// 8. audit_map 审计
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "audit_map"})
	if err != nil || res.IsError {
		t.Fatalf("audit_map 调用失败: err=%v res=%#v", err, res)
	}
	if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, `"checked_map_entries":3`) {
		t.Fatalf("audit_map 应校验 3 条地图记录，得 %s", res.Content[0].(*mcp.TextContent).Text)
	}

	// 9. project_extensions（live 实时探测模式）
	proj := t.TempDir()
	_ = os.MkdirAll(filepath.Join(proj, ".agents", "skills", "demo-skill"), 0o755)
	_ = os.WriteFile(filepath.Join(proj, ".agents", "skills", "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: 示例技能\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proj, ".mcp.json"), []byte(`{"mcpServers":{"demo-mcp":{"command":"node"}}}`), 0o644)
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "project_extensions",
		Arguments: map[string]any{"path": proj},
	})
	if err != nil || res.IsError {
		t.Fatalf("project_extensions 调用失败: err=%v res=%#v", err, res)
	}
	extTxt := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(extTxt, `"demo-skill"`) || !strings.Contains(extTxt, `"demo-mcp"`) {
		t.Fatalf("project_extensions 应返回探测到的 skill 和 mcp，得 %s", extTxt)
	}
}

func TestMCPResources(t *testing.T) {
	cs, _, _ := setupMCPClient(t)
	ctx := context.Background()

	lr, err := cs.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lr.Resources) < 2 {
		t.Fatalf("应暴露至少 2 个静态地图资源，得 %d", len(lr.Resources))
	}

	// 读取第一个静态资源
	rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: lr.Resources[0].URI})
	if err != nil || len(rr.Contents) != 1 || rr.Contents[0].Text == "" {
		t.Fatalf("读取地图资源失败: err=%v rr=%#v", err, rr)
	}

	// 检查模板注册
	lt, err := cs.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{})
	if err != nil || len(lt.ResourceTemplates) != 1 {
		t.Fatalf("应注册 1 个资源模板，得 err=%v n=%d", err, len(lt.ResourceTemplates))
	}

	// 越界/非法 URI 应报错
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "dirmap://map/C/../../Windows/win.ini"}); err == nil {
		t.Fatal("非法越界资源 URI 应被拒绝")
	}
}

func TestConfigGenClients(t *testing.T) {
	res, err := Config("vscode", "stdio", `E:\tools\dirmap\dirmap.exe`, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Snippet, `"servers"`) || !strings.Contains(res.Snippet, `"type": "stdio"`) {
		t.Fatalf("vscode 配置应使用 servers 键与 stdio 类型，得:\n%s", res.Snippet)
	}

	res2, err := Config("windsurf", "http", "", "127.0.0.1:8423")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res2.Snippet, `"mcpServers"`) || !strings.Contains(res2.Target, "windsurf") {
		t.Fatalf("windsurf 配置生成异常: %#v", res2)
	}

	res3, err := Config("antigravity", "stdio", `E:\tools\dirmap\dirmap.exe`, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res3.Snippet, `"mcpServers"`) || !strings.Contains(res3.Target, "mcp_config.json") {
		t.Fatalf("antigravity 配置生成异常: %#v", res3)
	}
}

func TestValidateLoopbackAddr(t *testing.T) {
	allow := []string{"127.0.0.1:8423", "localhost:8423", "[::1]:8423", "127.0.0.2:9000"}
	for _, a := range allow {
		if err := ValidateLoopbackAddr(a); err != nil {
			t.Errorf("回环地址 %q 应允许，却报错: %v", a, err)
		}
	}
	deny := []string{"0.0.0.0:8423", ":8423", "192.168.1.10:8423", "[::]:8423", "example.com:8423", "invalid"}
	for _, a := range deny {
		if err := ValidateLoopbackAddr(a); err == nil {
			t.Errorf("非回环/非法地址 %q 应被拒绝", a)
		}
	}
}
