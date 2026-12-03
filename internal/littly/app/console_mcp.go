package app

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type consoleMCPServer struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Enabled   bool              `json:"enabled"`
}

func consoleMCPView(s consoleMCPServer) map[string]any {
	env := []string{}
	headers := []string{}
	for k := range s.Env {
		env = append(env, k)
	}
	for k := range s.Headers {
		headers = append(headers, k)
	}
	sort.Strings(env)
	sort.Strings(headers)
	return map[string]any{"name": s.Name, "transport": s.Transport, "command": s.Command, "args": s.Args, "url": s.URL, "enabled": s.Enabled, "envKeys": env, "headerKeys": headers, "connected": false, "toolCount": 0}
}
func validConsoleMCP(s consoleMCPServer) bool {
	if strings.TrimSpace(s.Name) == "" || strings.ContainsAny(s.Name, "/\\\x00\r\n") {
		return false
	}
	if s.Transport == "stdio" {
		if s.Command == "" || strings.ContainsAny(s.Command, "\x00\r\n") {
			return false
		}
	} else if s.Transport == "streamable-http" {
		u, err := url.Parse(s.URL)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return false
		}
	} else {
		return false
	}
	for k := range s.Env {
		if strings.ContainsAny(k, "=\x00") || k == "" {
			return false
		}
	}
	for k, v := range s.Headers {
		if strings.ContainsAny(k+v, "\r\n\x00") {
			return false
		}
	}
	return true
}

type consoleMCPHeaders struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t consoleMCPHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	copy := r.Clone(r.Context())
	copy.Header = r.Header.Clone()
	for k, v := range t.headers {
		copy.Header.Set(k, v)
	}
	return t.base.RoundTrip(copy)
}
func consoleMCPConnect(ctx context.Context, s consoleMCPServer) (*sdkmcp.ClientSession, error) {
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "littly-console", Version: "2"}, nil)
	var transport sdkmcp.Transport
	if s.Transport == "stdio" {
		cmd := exec.CommandContext(ctx, s.Command, s.Args...)
		cmd.Env = os.Environ()
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		transport = &sdkmcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	} else {
		transport = &sdkmcp.StreamableClientTransport{Endpoint: s.URL, HTTPClient: &http.Client{Transport: consoleMCPHeaders{http.DefaultTransport, s.Headers}, Timeout: 20 * time.Second}, MaxRetries: -1, DisableStandaloneSSE: true}
	}
	return client.Connect(ctx, transport, nil)
}
func consoleMCPTools(ctx context.Context, s consoleMCPServer) ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	session, err := consoleMCPConnect(ctx, s)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	tools := []map[string]any{}
	cursor := ""
	for {
		res, err := session.ListTools(ctx, &sdkmcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, t := range res.Tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema, "server": s.Name, "serverName": s.Name, "enabled": s.Enabled})
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return tools, nil
}
func (h *Handler) consoleMCP(c echo.Context, path string) error {
	if h.svc.hostTools != nil {
		return c.JSON(409, map[string]any{"error": map[string]any{"code": "host_mcp_managed", "message": "此实例使用 Memoh 原生 MCP 连接。请在对话中让小璃使用 mcp_manage，并在工作台处理审批；本地 MCP 配置不会用于服务器执行。"}})
	}

	method := c.Request().Method
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	if path == "mcp/servers" && method == "GET" {
		out := []any{}
		for _, s := range d.MCP {
			out = append(out, consoleMCPView(s))
		}
		return consoleOK(c, map[string]any{"servers": out})
	}
	if path == "mcp/export" && method == "GET" {
		servers := map[string]any{}
		for _, s := range d.MCP {
			servers[s.Name] = s
		}
		return consoleOK(c, map[string]any{"mcpServers": servers})
	}
	if path == "mcp/tools" && method == "GET" {
		out := []map[string]any{}
		for _, s := range d.MCP {
			if !s.Enabled {
				continue
			}
			tools, err := consoleMCPTools(c.Request().Context(), s)
			if err != nil {
				return consoleInternal(err)
			}
			out = append(out, tools...)
		}
		return consoleOK(c, map[string]any{"tools": out})
	}
	if path == "mcp/import" && method == "POST" {
		var body map[string]any
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if inner, ok := body["mcpServers"].(map[string]any); ok {
			body = inner
		}
		configs := []consoleMCPServer{}
		for name, value := range body {
			patch, ok := value.(map[string]any)
			if !ok {
				return consoleError(400)
			}
			s := consoleMCPServer{Name: name, Enabled: true}
			if err := mergeConsole(&s, patch); err != nil {
				return consoleError(400)
			}
			s.Name = name
			if s.Command != "" {
				s.Transport = "stdio"
			} else {
				s.Transport = "streamable-http"
			}
			if !validConsoleMCP(s) {
				return consoleError(400)
			}
			configs = append(configs, s)
		}
		added := []string{}
		updated := []string{}
		err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			for _, s := range configs {
				found := false
				for i, old := range d.MCP {
					if old.Name == s.Name {
						d.MCP[i] = s
						found = true
						updated = append(updated, s.Name)
						break
					}
				}
				if !found {
					d.MCP = append(d.MCP, s)
					added = append(added, s.Name)
				}
			}
			h.svc.st.AppendEvent(st, "mcp_import", "MCP configuration imported", "", "owner", "")
			return nil
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"added": added, "updated": updated, "errors": []any{}})
	}
	parts := strings.Split(path, "/")
	if len(parts) == 4 && parts[3] == "test" && method == "POST" {
		for _, s := range d.MCP {
			if s.Name == parts[2] {
				tools, err := consoleMCPTools(c.Request().Context(), s)
				if err != nil {
					return consoleInternal(err)
				}
				return consoleOK(c, map[string]any{"ok": true, "tools": tools, "toolCount": len(tools)})
			}
		}
		return consoleError(404)
	}
	if (path == "mcp/servers" && method == "POST") || (len(parts) == 3 && method == "PATCH") {
		s := consoleMCPServer{Enabled: true, Transport: "stdio"}
		if len(parts) == 3 {
			found := false
			for _, old := range d.MCP {
				if old.Name == parts[2] {
					s = old
					found = true
					break
				}
			}
			if !found {
				return consoleError(404)
			}
		}
		var patch map[string]any
		if err := consoleBody(c, &patch); err != nil {
			return err
		}
		if err := mergeConsole(&s, patch); err != nil {
			return consoleError(400)
		}
		if len(parts) == 3 {
			s.Name = parts[2]
		}
		if !validConsoleMCP(s) {
			return consoleError(400)
		}
		err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			for i, old := range d.MCP {
				if old.Name == s.Name {
					d.MCP[i] = s
					h.svc.st.AppendEvent(st, "mcp_update", s.Name, "", "owner", "")
					return nil
				}
			}
			d.MCP = append(d.MCP, s)
			h.svc.st.AppendEvent(st, "mcp_create", s.Name, "", "owner", "")
			return nil
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "server": consoleMCPView(s)})
	}
	if len(parts) == 3 && method == "DELETE" {
		name := parts[2]
		err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			for i, s := range d.MCP {
				if s.Name == name {
					d.MCP = append(d.MCP[:i], d.MCP[i+1:]...)
					h.svc.st.AppendEvent(st, "mcp_remove", name, "", "owner", "")
					return nil
				}
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"ok": true, "removed": name})
	}
	return consoleError(501)
}
