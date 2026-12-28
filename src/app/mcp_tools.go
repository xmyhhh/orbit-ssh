package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type mcpToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// mcpToolResult keeps the plain content block as the only payload: every MCP
// client understands it, while a parallel structuredContent copy only doubles
// the token cost of each tools/call response.
type mcpToolResult struct {
	Content []mcpToolContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

type mcpReadTerminalArgs struct {
	SessionID string `json:"session_id"`
	MaxChars  int    `json:"max_chars"`
	IfDigest  string `json:"if_digest"`
}

type mcpHostSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Group      string `json:"group,omitempty"`
	AuthType   string `json:"authType"`
	KeyPath    string `json:"keyPath,omitempty"`
	JumpHostID string `json:"jumpHostId,omitempty"`
	// AIDisabled marks a host the user blocked for AI. The entry stays in the
	// list so the client can explain why connect_host will be refused.
	AIDisabled bool `json:"aiDisabled,omitempty"`
}

func mcpHostSummaries(hosts []Host) []mcpHostSummary {
	summaries := make([]mcpHostSummary, 0, len(hosts))
	for _, host := range hosts {
		summaries = append(summaries, mcpHostSummary{
			ID: host.ID, Name: host.Name, Address: host.Address, Port: host.Port,
			Username: host.Username, Group: host.Group, AuthType: host.AuthType,
			KeyPath: host.KeyPath, JumpHostID: host.JumpHostID, AIDisabled: host.AIDisabled,
		})
	}
	return summaries
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{"name": "list_hosts", "description": "列出已保存的 SSH 主机摘要，返回的 id 可传给 connect_host。不返回密码、私钥内容或口令。aiDisabled=true 的主机已被用户禁用 AI 访问：不能连接，也不能读写其终端、文件或历史。", "inputSchema": objectSchema(nil, nil), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "create_host", "description": "保存新的 SSH 主机，之后可 connect_host。需启用“允许 AI 创建连接”。不覆盖已有主机，不保存登录密码或私钥口令。已禁用 AI 访问的服务器不能重复添加。", "inputSchema": objectSchema(map[string]any{
			"name": stringSchema("主机名称；省略时为 用户名@地址"), "address": stringSchema("IP 或域名，不含 ssh:// 和端口"),
			"port": integerSchema("SSH 端口；默认 22", 65535), "username": stringSchema("SSH 登录用户名"),
			"auth_type":    map[string]any{"type": "string", "enum": []string{"password", "key", "agent"}, "description": "认证方式；默认：有 key_path 用 key，否则 password"},
			"key_path":     stringSchema("本机私钥路径，不是私钥内容；key 认证必填"),
			"jump_host_id": stringSchema("已保存的跳板机主机 id；省略时直连目标"),
			"group":        stringSchema("主机分组；可省略"),
		}, []string{"address", "username"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false}},
		{"name": "connect_host", "description": "为已保存主机新建 SSH 终端并在窗口显示，返回 sessionId 后可读写该终端。需启用“允许 AI 创建连接”且应用保持运行。默认只使用本次传入的 password 或 passphrase，不会静默使用用户保存的密码；用户明确开启“允许 AI 使用已保存密码”后才可复用。启用加密保管库后，保管库锁定时会直接拒绝使用已保存凭据。首次连接返回 HOST_KEY_UNKNOWN 时，核对指纹后传 accepted_fingerprint 重试；指纹变化始终拒绝。已被用户禁用 AI 访问的主机（包括其跳板机）会直接拒绝。", "inputSchema": objectSchema(map[string]any{
			"host_id": stringSchema("主机 id，来自 list_hosts 或 create_host"), "name": stringSchema("终端名称，最多 80 字符；省略时用主机名称"),
			"password":   stringSchema("仅本次连接使用的登录密码；省略时默认拒绝使用已保存密码"),
			"passphrase": stringSchema("仅本次连接使用的私钥口令；省略时默认不使用已保存口令"), "accepted_fingerprint": stringSchema("已核对的首次连接 SHA256 指纹；已信任主机可省略"),
		}, []string{"host_id"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false}},
		{"name": "list_sessions", "description": "列出当前 SSH、本地 Shell 和 WSL 终端会话及名称。unrestricted=true 表示该窗口完全放行、MCP 输入不再确认；无特殊需求时优先使用这类会话。已禁用 AI 访问的主机的会话不会列出。", "inputSchema": objectSchema(nil, nil), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "request_vault_unlock", "description": "凭据保管库锁定时，请求用户在 Orbit SSH 界面输入主密码解锁。主密码只能由用户亲自输入，AI 不能读取或提交；用户批准后解锁，并与手动解锁一样在闲置 24 小时后自动锁定。仅在开启「允许 AI 使用已保存密码」、使用已保存凭据的操作返回 VAULT_LOCKED 时调用；保管库未启用时返回错误，已解锁时直接返回状态。可选 reason 说明为什么需要解锁，显示在解锁对话框中。", "inputSchema": objectSchema(map[string]any{"reason": mcpReasonSchema()}, nil), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false}},
		{"name": "rename_session", "description": "重命名活动终端，同步到标签、分屏标题和终端历史。名称最多 80 字符，留空恢复默认名称。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "name": stringSchema("新名称，最多 80 字符；留空恢复默认")}, []string{"session_id", "name"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true}},
		{"name": "read_terminal", "description": fmt.Sprintf("读取活动终端最近的输出，去除 ANSI 控制序列；默认返回 %d 个字符，最多 %d 个字符。传入上次返回的 if_digest 且内容未变化时不重复返回输出。", mcpTerminalDefaultChars, mcpTerminalMaxChars), "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "max_chars": integerSchemaDefault(fmt.Sprintf("返回的字符数；默认 %d，最多 %d", mcpTerminalDefaultChars, mcpTerminalMaxChars), mcpTerminalMaxChars, mcpTerminalDefaultChars), "if_digest": stringSchema("上次返回的 digest；相同内容时跳过 output")}, []string{"session_id"}), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "search_terminal_history", "description": "搜索已保存的终端历史；省略 query 时返回最近记录。已禁用 AI 访问的主机的历史记录不会返回。", "inputSchema": objectSchema(map[string]any{"query": stringSchema("要查找的文字；省略时返回最近记录"), "session_id": stringSchema("仅搜索指定会话；可省略"), "limit": integerSchemaDefault(fmt.Sprintf("最多返回的记录数；默认 %d，最多 %d", mcpHistoryDefaultLimit, mcpHistoryMaxLimit), mcpHistoryMaxLimit, mcpHistoryDefaultLimit)}, nil), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "send_terminal_input", "description": "向活动终端发送原样文本。需启用“允许 AI 输入终端”。含换行或回车等同于执行命令，需在 Orbit SSH 界面确认；完全放行的窗口直接发送。无换行的文本直接输入。可选 reason 说明执行原因，显示在审批弹窗中。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "text": stringSchema("要发送的终端文本；执行命令需自带换行"), "reason": mcpReasonSchema()}, []string{"session_id", "text"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false}},
		{"name": "list_directory", "description": fmt.Sprintf("分页列出远程目录内容，默认每页 %d 项，最多 %d 项。用 next_offset 请求下一页。需启用“允许 AI 访问文件”。", mcpDirectoryDefaultEntries, mcpDirectoryMaxEntries), "inputSchema": objectSchema(map[string]any{
			"session_id": stringSchema("Orbit SSH 会话 ID"),
			"path":       stringSchema("远程绝对路径；省略时用登录目录"),
			"offset":     integerSchemaDefault("起始偏移；默认 0", 2147483647, 0),
			"limit":      integerSchemaDefault(fmt.Sprintf("每页项目数；默认 %d，最多 %d", mcpDirectoryDefaultEntries, mcpDirectoryMaxEntries), mcpDirectoryMaxEntries, mcpDirectoryDefaultEntries),
		}, []string{"session_id"}), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "read_file", "description": fmt.Sprintf("读取远程文本文件，最多 %d KB；二进制内容以 base64 返回。需启用“允许 AI 访问文件”。", mcpFileReadLimit/1024), "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "path": stringSchema("远程绝对路径")}, []string{"session_id", "path"}), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "write_file", "description": "用 UTF-8 内容覆盖远程文本文件。需同时启用“允许 AI 访问文件”和“允许 AI 输入终端”。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "path": stringSchema("远程绝对路径"), "content": stringSchema("完整的新文件内容，最多 2 MB")}, []string{"session_id", "path", "content"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": true}},
		{"name": "upload_file", "description": "上传本机单个文件到远程主机，最大 100 MB。本机路径须位于 MCP 文件传输目录内。需启用“允许 AI 访问文件”和“允许 AI 传输文件”；overwrite=true 时直接覆盖已有文件（不弹窗确认）。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "local_path": stringSchema("本机绝对路径，须位于 MCP 文件传输目录内"), "remote_path": stringSchema("远程绝对路径，含文件名"), "overwrite": boolSchema("是否允许覆盖已有文件；默认 false（目标存在时拒绝），true 时直接覆盖")}, []string{"session_id", "local_path", "remote_path"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false}},
		{"name": "download_file", "description": "下载远程主机的单个文件到本机，最大 100 MB。本机路径须位于 MCP 文件传输目录内。需启用“允许 AI 访问文件”和“允许 AI 传输文件”；overwrite=true 时直接覆盖已有文件（不弹窗确认）。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "remote_path": stringSchema("远程绝对路径"), "local_path": stringSchema("本机绝对路径，须位于 MCP 文件传输目录内"), "overwrite": boolSchema("是否允许覆盖已有文件；默认 false（目标存在时拒绝），true 时直接覆盖")}, []string{"session_id", "remote_path", "local_path"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false}},
		{"name": "get_metrics", "description": fmt.Sprintf("读取紧凑的 CPU、内存、磁盘和进程摘要，默认最多 %d 个进程，最多 %d 个；只读。", mcpMetricsDefaultProcessLimit, mcpMetricsMaxProcessLimit), "inputSchema": objectSchema(map[string]any{
			"session_id":    stringSchema("Orbit SSH 会话 ID"),
			"process_limit": integerSchemaDefault(fmt.Sprintf("返回的进程数；默认 %d，最多 %d", mcpMetricsDefaultProcessLimit, mcpMetricsMaxProcessLimit), mcpMetricsMaxProcessLimit, mcpMetricsDefaultProcessLimit),
		}, []string{"session_id"}), "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false}},
		{"name": "kill_process", "description": "向远程进程发送 TERM、KILL、HUP 等信号。需启用“允许 AI 输入终端”。", "inputSchema": objectSchema(map[string]any{"session_id": stringSchema("Orbit SSH 会话 ID"), "pid": integerSchema("目标进程 ID", 4194304), "signal": map[string]any{"type": "string", "enum": []string{"TERM", "KILL", "HUP", "INT", "QUIT", "STOP", "CONT", "USR1", "USR2"}, "description": "信号；默认 TERM"}}, []string{"session_id", "pid"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false}},
		{"name": "run_command", "description": "提议一条命令，在 Orbit SSH 界面确认后发送到终端；完全放行的窗口直接发送。需启用“允许 AI 输入终端”。可选 reason 用一句话说明执行原因，显示在审批弹窗中。发送后默认等待 1.5 秒并直接返回终端输出，省去一次 read_terminal；传 wait_ms=0 时只返回发送状态。", "inputSchema": objectSchema(map[string]any{
			"session_id": stringSchema("Orbit SSH 会话 ID"), "command": stringSchema("要执行的命令，不含结尾换行"), "reason": mcpReasonSchema(),
			"wait_ms":   map[string]any{"type": "integer", "description": fmt.Sprintf("发送后等待多少毫秒再返回终端输出；省略时默认 %d，0 表示不等待、只返回发送状态。最多 %d。终端没有命令结束信号，长时间无输出的命令可能只返回部分结果，可继续用 read_terminal 轮询。", mcpCommandDefaultWaitMS, mcpCommandWaitMaxMS), "minimum": 0, "maximum": mcpCommandWaitMaxMS, "default": mcpCommandDefaultWaitMS},
			"max_chars": integerSchemaDefault(fmt.Sprintf("wait_ms > 0 时返回的字符数；默认 %d，最多 %d", mcpTerminalDefaultChars, mcpTerminalMaxChars), mcpTerminalMaxChars, mcpTerminalDefaultChars),
		}, []string{"session_id", "command"}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false}},
	}
}

func mcpToolDefinitionsForPreferences(preferences Preferences) []map[string]any {
	all := mcpToolDefinitions()
	tools := make([]map[string]any, 0, len(all))
	for _, tool := range all {
		name, _ := tool["name"].(string)
		if mcpToolAvailableForPreferences(name, preferences) {
			tools = append(tools, tool)
		}
	}
	return tools
}

func mcpToolAvailableForPreferences(name string, preferences Preferences) bool {
	switch name {
	case "create_host", "connect_host":
		return preferences.MCPAllowConnections
	case "send_terminal_input", "kill_process", "run_command":
		return preferences.MCPAllowTerminalInput
	case "list_directory", "read_file":
		return preferences.MCPAllowFileAccess
	case "write_file":
		return preferences.MCPAllowFileAccess && preferences.MCPAllowTerminalInput
	case "upload_file", "download_file":
		return preferences.MCPAllowFileAccess && preferences.MCPAllowFileTransfer
	default:
		return true
	}
}

func objectSchema(properties map[string]any, required []string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringSchema(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// mcpReasonSchema documents the optional approval explanation. Clients see the
// limit in the description, while the server also enforces it so an overlong
// reason fails with a hint instead of reaching the dialog.
func mcpReasonSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "可选：向用户说明执行原因，显示在审批弹窗中；留空则不显示。中文不超过 35 个字符，英文不超过 35 个单词，超出会被拒绝，请写得更简短。",
	}
}

func integerSchema(description string, maximum int) map[string]any {
	return map[string]any{"type": "integer", "description": description, "minimum": 1, "maximum": maximum}
}

func integerSchemaDefault(description string, maximum, defaultValue int) map[string]any {
	schema := integerSchema(description, maximum)
	schema["default"] = defaultValue
	return schema
}

func boolSchema(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description, "default": false}
}

func knownMCPTool(name string) bool {
	switch name {
	case "list_hosts", "create_host", "connect_host", "list_sessions", "request_vault_unlock", "rename_session", "read_terminal", "search_terminal_history", "send_terminal_input",
		"list_directory", "read_file", "write_file", "upload_file", "download_file", "get_metrics", "kill_process", "run_command":
		return true
	default:
		return false
	}
}

func (a *App) callMCPTool(name string, arguments map[string]json.RawMessage) mcpToolResult {
	return a.callMCPToolContext(context.Background(), name, arguments)
}

func (a *App) callMCPToolContext(ctx context.Context, name string, arguments map[string]json.RawMessage) mcpToolResult {
	var value any
	var err error
	switch name {
	case "list_hosts":
		if err = a.ready(); err == nil {
			value = map[string]any{"hosts": mcpHostSummaries(a.store.snapshot().Hosts)}
		}
	case "create_host":
		var args mcpCreateHostArgs
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var host Host
			host, err = a.createMCPHost(args)
			value = map[string]any{"host": host}
		}
	case "connect_host":
		var args mcpConnectHostArgs
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var id string
			id, err = a.connectMCPHost(ctx, args)
			name, defaultName := a.sessionNames(id)
			value = map[string]any{"sessionId": id, "hostId": args.HostID, "name": name, "defaultName": defaultName, "status": "connected"}
		}
	case "list_sessions":
		value = map[string]any{"sessions": a.mcpSessions()}
	case "request_vault_unlock":
		var args struct {
			Reason string `json:"reason"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var reason string
			if reason, err = normalizeMCPReason(args.Reason); err == nil {
				value, err = a.requestMCPVaultUnlock(ctx, reason)
			}
		}
	case "rename_session":
		var args struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.mcpSessionAccess(args.SessionID); err == nil {
				if err = a.RenameSession(args.SessionID, args.Name); err == nil {
					name, defaultName := a.sessionNames(args.SessionID)
					value = map[string]any{"sessionId": args.SessionID, "name": name, "defaultName": defaultName}
				}
			}
		}
	case "read_terminal":
		var args mcpReadTerminalArgs
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var output string
			var truncated bool
			var digest string
			var changed bool
			output, truncated, digest, changed, err = a.readMCPTerminalSnapshot(args.SessionID, args.MaxChars, args.IfDigest)
			value = map[string]any{"sessionId": args.SessionID, "output": output, "truncated": truncated, "digest": digest, "changed": changed}
		}
	case "search_terminal_history":
		var args struct {
			Query     string `json:"query"`
			SessionID string `json:"session_id"`
			Limit     int    `json:"limit"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var matches []mcpHistoryMatch
			matches, err = a.searchMCPTerminalHistory(args.Query, args.SessionID, args.Limit)
			value = map[string]any{"results": matches}
		}
	case "send_terminal_input":
		var args struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
			Reason    string `json:"reason"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if len(args.Text) == 0 || len(args.Text) > 16*1024 {
				err = errors.New("输入文本应为 1–16384 字节")
			} else if !a.store.snapshot().Preferences.MCPAllowTerminalInput {
				err = errors.New("请先在偏好设置中启用“允许 AI 输入终端”")
			} else if strings.ContainsAny(args.Text, "\r\n") {
				// Text with a newline is executed, so it goes through the
				// same approval dialog (or full consent) as run_command. The
				// text is sent verbatim; no newline is appended. Only this
				// path uses the reason, so validate it here.
				var reason string
				if reason, err = normalizeMCPReason(args.Reason); err == nil {
					var message string
					message, err = a.requestMCPCommand(ctx, args.SessionID, args.Text, reason)
					value = map[string]any{"sent": err == nil, "sessionId": args.SessionID, "message": message}
				}
			} else {
				var auth mcpTerminalAuthorization
				auth, err = a.authorizeMCPInput(ctx, args.SessionID)
				if err == nil {
					err = a.writeMCPTerminal(ctx, args.SessionID, args.Text, auth, false)
				}
				value = map[string]any{"sent": err == nil, "sessionId": args.SessionID}
			}
		}
	case "list_directory":
		var args struct {
			SessionID string `json:"session_id"`
			Path      string `json:"path"`
			Offset    int    `json:"offset"`
			Limit     int    `json:"limit"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.allowMCPFiles(); err == nil {
				value, err = a.mcpListDirectoryPage(args.SessionID, args.Path, args.Offset, args.Limit)
			}
		}
	case "read_file":
		var args struct {
			SessionID string `json:"session_id"`
			Path      string `json:"path"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.allowMCPFiles(); err == nil {
				value, err = a.mcpReadFile(args.SessionID, args.Path)
			}
		}
	case "write_file":
		var args struct {
			SessionID string `json:"session_id"`
			Path      string `json:"path"`
			Content   string `json:"content"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.allowMCPFiles(); err == nil {
				value, err = a.mcpWriteFile(args.SessionID, args.Path, args.Content)
			}
		}
	case "upload_file":
		var args struct {
			SessionID  string `json:"session_id"`
			LocalPath  string `json:"local_path"`
			RemotePath string `json:"remote_path"`
			Overwrite  bool   `json:"overwrite"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.allowMCPFiles(); err == nil {
				value, err = a.mcpUploadFile(ctx, args.SessionID, args.LocalPath, args.RemotePath, args.Overwrite)
			}
		}
	case "download_file":
		var args struct {
			SessionID  string `json:"session_id"`
			RemotePath string `json:"remote_path"`
			LocalPath  string `json:"local_path"`
			Overwrite  bool   `json:"overwrite"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			if err = a.allowMCPFiles(); err == nil {
				value, err = a.mcpDownloadFile(ctx, args.SessionID, args.RemotePath, args.LocalPath, args.Overwrite)
			}
		}
	case "get_metrics":
		var args struct {
			SessionID    string `json:"session_id"`
			ProcessLimit int    `json:"process_limit"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			value, err = a.mcpMetricsSummary(args.SessionID, args.ProcessLimit)
		}
	case "kill_process":
		var args struct {
			SessionID string `json:"session_id"`
			PID       int    `json:"pid"`
			Signal    string `json:"signal"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			value, err = a.mcpKillProcess(args.SessionID, args.PID, args.Signal)
		}
	case "run_command":
		var args struct {
			SessionID string `json:"session_id"`
			Command   string `json:"command"`
			Reason    string `json:"reason"`
			WaitMS    *int   `json:"wait_ms"`
			MaxChars  int    `json:"max_chars"`
		}
		if err = decodeMCPArguments(arguments, &args); err == nil {
			var reason string
			waitMS := mcpCommandDefaultWaitMS
			if args.WaitMS != nil {
				waitMS = *args.WaitMS
			}
			if reason, err = normalizeMCPReason(args.Reason); err == nil {
				if waitMS < 0 {
					err = errors.New("wait_ms 不能为负数")
				} else if len(args.Command) == 0 || len(args.Command) > mcpCommandMaxBytes {
					err = errors.New("命令长度应为 1–4096 字节")
				} else if !a.store.snapshot().Preferences.MCPAllowTerminalInput {
					err = errors.New("请先在偏好设置中启用“允许 AI 输入终端”")
				} else {
					var message string
					// The trailing newline is added here, while the approval
					// payload shows the plain command.
					message, err = a.requestMCPCommand(ctx, args.SessionID, args.Command+"\n", reason)
					if err == nil {
						result := map[string]any{"approved": true, "message": message, "sessionId": args.SessionID}
						// The short default wait makes a quick command and its
						// output share one tool call instead of requiring a
						// second read_terminal; wait_ms=0 keeps send-only.
						if waitMS > 0 {
							var extra map[string]any
							var read bool
							extra, read = a.waitMCPTerminalOutput(ctx, args.SessionID, waitMS, args.MaxChars)
							for key, item := range extra {
								result[key] = item
							}
							if read {
								result["message"] = mcpCommandRead
							}
						}
						value = result
					}
				}
			}
		}
	}
	if err != nil {
		return mcpToolResult{Content: []mcpToolContent{{Type: "text", Text: err.Error()}}, IsError: true}
	}
	data, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return mcpToolResult{Content: []mcpToolContent{{Type: "text", Text: marshalErr.Error()}}, IsError: true}
	}
	return mcpToolResult{Content: []mcpToolContent{{Type: "text", Text: string(data)}}}
}

func decodeMCPArguments(arguments map[string]json.RawMessage, target any) error {
	if arguments == nil {
		arguments = map[string]json.RawMessage{}
	}
	data, err := json.Marshal(arguments)
	if err != nil {
		return errors.New("参数格式无效")
	}
	if err = json.Unmarshal(data, target); err != nil {
		return errors.New("参数格式无效")
	}
	return nil
}
