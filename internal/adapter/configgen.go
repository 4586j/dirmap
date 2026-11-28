package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// DefaultHTTPAddr 是 dirmap MCP/REST 的默认 loopback 地址（避开 diskwatch 的 8421）。
const DefaultHTTPAddr = "127.0.0.1:8423"

// ConfigResult 是一段可直接粘贴的客户端 MCP 注册配置 + 放置说明。
type ConfigResult struct {
	Client    string `json:"client"`
	Transport string `json:"transport"`
	Snippet   string `json:"snippet"`
	Target    string `json:"target"`
}

// Config 生成指定客户端/传输的 mcpServers 注册片段。
// exe 为空时用当前可执行文件绝对路径；addr 仅 http 传输用到。
func Config(client, transport, exe, addr string) (ConfigResult, error) {
	client = strings.ToLower(strings.TrimSpace(client))
	transport = strings.ToLower(strings.TrimSpace(transport))
	if client == "" {
		client = "generic"
	}
	if transport == "" {
		transport = "stdio"
	}
	switch transport {
	case "stdio", "http":
	default:
		return ConfigResult{}, fmt.Errorf("transport 只支持 stdio/http，收到 %q", transport)
	}
	if exe == "" {
		p, err := os.Executable()
		if err != nil {
			return ConfigResult{}, err
		}
		exe = p
	}
	if addr == "" {
		addr = DefaultHTTPAddr
	}

	entry := map[string]any{}
	if transport == "stdio" {
		if client == "vscode" {
			entry["type"] = "stdio"
		}
		entry["command"] = exe
		entry["args"] = []string{"serve", "--transport", "stdio"}
	} else {
		switch client {
		case "vscode":
			entry["type"] = "http"
		case "antigravity", "agy":
			// Antigravity Streamable HTTP 仅需 url 字段
		default:
			entry["type"] = "streamable-http"
		}
		entry["url"] = "http://" + addr + "/mcp"
	}
	if client == "cline" {
		entry["disabled"] = false
		entry["autoApprove"] = []string{}
	}

	rootKey := "mcpServers"
	if client == "vscode" {
		rootKey = "servers"
	}
	snippet := map[string]any{rootKey: map[string]any{"dirmap": entry}}
	b, err := json.MarshalIndent(snippet, "", "  ")
	if err != nil {
		return ConfigResult{}, err
	}
	return ConfigResult{
		Client:    client,
		Transport: transport,
		Snippet:   string(b),
		Target:    targetHint(client),
	}, nil
}

func targetHint(client string) string {
	switch client {
	case "qoder":
		return "Qoder 设置 → MCP 服务器，或客户端 mcp.json 的 mcpServers 段"
	case "claude", "claude-desktop", "claude-code":
		return "Claude Desktop: %APPDATA%\\Claude\\claude_desktop_config.json；Claude Code: 项目 .mcp.json（或 claude mcp add dirmap -- <exe> serve --transport stdio）"
	case "cursor":
		return "~/.cursor/mcp.json 或项目 .cursor/mcp.json 的 mcpServers 段"
	case "cline":
		return "VSCode Cline 扩展: cline_mcp_settings.json 的 mcpServers 段"
	case "windsurf":
		return "~/.codeium/windsurf/mcp_config.json 的 mcpServers 段"
	case "vscode":
		return "VS Code (Copilot): 项目 .vscode/mcp.json 或用户 mcp.json 的 servers 段"
	case "antigravity", "agy":
		return "Google Antigravity: ~/.gemini/config/mcp_config.json 的 mcpServers 段"
	default:
		return "任意支持 MCP 的客户端：把 snippet 合并进其 mcpServers 配置"
	}
}