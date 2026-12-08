// Package mcp provides host tool and host command MCP handlers.
// These handlers enable AI assistants to discover and execute tools on the host OS,
// and to run whitelisted CLI commands on the host.
//
// mcpパッケージはホストツールおよびホストコマンドのMCPハンドラーを提供します。
// これらのハンドラーにより、AIアシスタントがホストOS上のツールを検出・実行し、
// ホワイトリストに登録されたCLIコマンドをホスト上で実行できるようになります。
package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YujiSuzuki/hostmcp/internal/hosttools"
)

// GetHostTools returns the MCP tool definitions for host tool operations.
// These are appended to the main tool list when host tools are enabled.
//
// GetHostToolsはホストツール操作のMCPツール定義を返します。
// ホストツールが有効な場合、メインのツールリストに追加されます。
func GetHostTools() []Tool {
	return []Tool{
		{
			Name:        "list_host_tools",
			Description: "List available tools in .sandbox/host-tools/ with descriptions and execution environment info",
			InputSchema: ToolInputSchema{
				Type:       "object",
				Properties: map[string]ToolProperty{},
			},
		},
		{
			Name:        "get_host_tool_info",
			Description: "Get detailed information about a specific host tool including usage, options, and execution environment",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]ToolProperty{
					"name": {
						Type:        "string",
						Description: "Tool filename (e.g. my-tool.sh)",
					},
				},
				Required: []string{"name"},
			},
		},
		// This schema's arguments are independently reconstructed by
		// internal/cli's HTTPBackend.RunHostTool (backend.go) for the
		// `hostmcp client host-tools run` CLI path. Adding or renaming an
		// argument here does not update that other implementation — grep
		// internal/cli for the argument name and update it too, or a CLI
		// caller will silently omit it (as client_timeout_seconds did before
		// it was forwarded; see CheckClientTimeoutArgs and
		// TestHTTPBackend_RunHostTool_SatisfiesServerClientTimeoutCheck).
		//
		// このスキーマの引数は、`hostmcp client host-tools run`というCLI経路
		// 用に、internal/cliのHTTPBackend.RunHostTool（backend.go）が独立に
		// 再構築しています。ここで引数を追加・変更しても、もう一方の実装は
		// 追従しません——internal/cliをその引数名でgrepして更新してください。
		// さもないとCLI側の呼び出し元が無言でその引数を送らなくなります
		// （client_timeout_secondsが転送されるようになる前がまさにそうでした。
		// CheckClientTimeoutArgsとTestHTTPBackend_RunHostTool_
		// SatisfiesServerClientTimeoutCheckを参照）。
		{
			Name:        "run_host_tool",
			Description: "Execute a host tool. Host tools are scripts/programs in configured directories on the host OS.",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]ToolProperty{
					"name": {
						Type:        "string",
						Description: "Tool filename (e.g. my-tool.sh)",
					},
					"args": {
						Type:        "array",
						Description: "Arguments to pass to the tool",
						Items:       &ToolPropertyItems{Type: "string"},
					},
					"client_timeout_seconds": {
						Type:        "number",
						Description: "Seconds you (the calling MCP client) will wait for this call's response. HostMCP sends progress notifications while the tool runs, so if your client restarts its timeout on them (e.g. Claude Code with neither MCP_TOOL_TIMEOUT nor a per-server timeout configured), pass this tool's own execution timeout. Otherwise pass your actual limit, e.g. MCP_TOOL_TIMEOUT (ms, divide by 1000) or the hostmcp client --timeout value. Required only when this tool's own execution timeout exceeds the server's global default (host_access.host_tools.timeout); omit it for ordinary, fast tools. When required and too low, the server refuses to run the tool rather than executing it on the host only for you to give up waiting before the result arrives.",
					},
				},
				Required: []string{"name"},
			},
		},
	}
}

// toolListHostTools implements the list_host_tools MCP tool.
// toolListHostToolsはlist_host_tools MCPツールを実装します。
func (s *Server) toolListHostTools(ctx context.Context, args map[string]any) (any, error) {
	if s.hostToolsManager == nil {
		return nil, fmt.Errorf("host tools are not configured")
	}

	slog.Debug("Listing host tools")
	tools, err := s.hostToolsManager.ListTools()
	if err != nil {
		return nil, err
	}

	result := map[string]any{
		"tools": tools,
		"count": len(tools),
	}
	return jsonTextResponse(result)
}

// toolGetHostToolInfo implements the get_host_tool_info MCP tool.
// toolGetHostToolInfoはget_host_tool_info MCPツールを実装します。
func (s *Server) toolGetHostToolInfo(ctx context.Context, args map[string]any) (any, error) {
	if s.hostToolsManager == nil {
		return nil, fmt.Errorf("host tools are not configured")
	}

	name, ok := args["name"].(string)
	if !ok {
		return nil, fmt.Errorf("missing or invalid name parameter")
	}

	slog.Debug("Getting host tool info", "name", name)
	info, err := s.hostToolsManager.GetToolInfo(name)
	if err != nil {
		return nil, err
	}

	return jsonTextResponse(info)
}

// toolRunHostTool implements the run_host_tool MCP tool.
// toolRunHostToolはrun_host_tool MCPツールを実装します。
func (s *Server) toolRunHostTool(ctx context.Context, args map[string]any) (any, error) {
	if s.hostToolsManager == nil {
		return nil, fmt.Errorf("host tools are not configured")
	}

	name, ok := args["name"].(string)
	if !ok {
		return nil, fmt.Errorf("missing or invalid name parameter")
	}

	if err := s.checkClientTimeout(name, args); err != nil {
		return nil, err
	}

	// Extract optional args parameter
	// オプションのargsパラメータを抽出
	var toolArgs []string
	if argsRaw, ok := args["args"].([]any); ok {
		for _, a := range argsRaw {
			if s, ok := a.(string); ok {
				toolArgs = append(toolArgs, s)
			}
		}
	}

	slog.Info("Running host tool", "name", name, "args", toolArgs, "highlight", true)
	result, passedValues, err := s.hostToolsManager.RunTool(name, toolArgs)
	if err != nil {
		if strings.Contains(err.Error(), "execution timed out") {
			return nil, fmt.Errorf("%w\n\n%s", err, s.timeoutHint(name))
		}
		return nil, err
	}

	// Mask env file values first, then apply output masking and host path masking
	// まず環境変数ファイルの値をマスクし、次に出力マスキングとホストパスマスキングを適用
	output := result.String()
	output = s.maskEnvFileValues(output, passedValues)
	output = s.docker.GetPolicy().MaskExec(output)
	output = s.docker.GetPolicy().MaskHostPaths(output)

	// Check if output exceeds the large output threshold
	// 出力が大きな出力閾値を超えるかチェック
	cfg := s.hostToolsManager.Config()
	if cfg != nil && cfg.MaxOutputBytes > 0 && int64(len(output)) > cfg.MaxOutputBytes {
		content, saveErr := s.saveLargeToolOutput(name, output, result.ExitCode, cfg.LargeOutputDir)
		if saveErr != nil {
			slog.Warn("Failed to save large tool output to file, returning full output",
				"name", name, "error", saveErr)
			// Fall through to normal response with full (untruncated) output
			// ファイル保存失敗時はそのまま返す（切り詰めなし）
		} else {
			return textResponse(content), nil
		}
	}

	content := fmt.Sprintf("Tool: %s\nExit Code: %d\n\nOutput:\n%s", name, result.ExitCode, output)
	return textResponse(content), nil
}

// envMaskDir returns the env directory whose files are used for masking: the
// override from WithEnvDir, else the host tools manager's directory, else the
// default ~/.hostmcp/env. Host commands can be enabled without host tools,
// hence the fallback to the default.
// envMaskDirは、マスクに使うファイルのあるenvフォルダを返します。WithEnvDirの上書きが
// あればそれ、なければホストツールマネージャーのフォルダ、それもなければ既定の
// ~/.hostmcp/env です。ホストツールなしでホストコマンドだけを有効にできるので、既定の
// フォルダにも戻れるようにしています。
func (s *Server) envMaskDir() string {
	if s.envDir != "" {
		return s.envDir
	}
	if s.hostToolsManager != nil {
		return s.hostToolsManager.EnvDir()
	}
	dir, err := hosttools.DefaultEnvDir()
	if err != nil {
		return ""
	}
	return dir
}

// maskEnvFileValues hides env file values in host tool or host command
// output. The candidates are the values passed to this run (so a value is
// still hidden if the file changes while the tool runs) plus every value in
// every env file, read leniently (code running on the host can read any of
// them directly). It uses the same replacement string as output masking and
// is applied even when output masking is disabled. See hosttools.MaskEnvValues.
// maskEnvFileValuesは、ホストツールやホストコマンドの出力で、環境変数ファイルの値を
// 伏せます。候補は、この実行で渡した値（ツールの実行中にファイルが変わっても伏せられる
// ように）と、すべての環境変数ファイルのすべての値（緩い読み込み。ホストで動くコードは、
// どのファイルも直接読めるため）です。出力マスキングと同じ置き換え文字列を使い、出力
// マスキングが無効でもかけます。hosttools.MaskEnvValuesを参照してください。
func (s *Server) maskEnvFileValues(output string, passedValues []string) string {
	candidates := append(append([]string{}, passedValues...), hosttools.EnvMaskCandidates(s.envMaskDir())...)
	return hosttools.MaskEnvValues(output, candidates, s.docker.GetPolicy().MaskReplacement())
}

// checkClientTimeout refuses to run a host tool whose own execution timeout
// exceeds the server's global default (host_access.host_tools.timeout)
// unless the caller has declared a client_timeout_seconds at least that
// large. Ordinary tools whose effective timeout stays within the global
// default are unaffected and need not declare it at all.
//
// Without this check, a client whose own wait budget (e.g. MCP_TOOL_TIMEOUT)
// is shorter than the tool's actual timeout would give up before the result
// arrives — the host-side execution still runs to completion, but the
// result is never delivered, wasting the run for nothing. This check
// catches that mismatch before the tool ever starts.
//
// A missing tool is not an error here: it's left for RunTool to report the
// same "tool not found" error it always has.
//
// checkClientTimeoutは、実効タイムアウトがサーバーのグローバル既定値
// （host_access.host_tools.timeout）を超えるホストツールについて、
// 呼び出し元がその値以上のclient_timeout_secondsを宣言していない限り
// 実行を拒否します。実効タイムアウトがグローバル既定値以内に収まる
// 通常のツールは影響を受けず、この宣言は一切不要です。
//
// このチェックが無いと、自身の待ち時間予算（例: MCP_TOOL_TIMEOUT）が
// ツールの実際のタイムアウトより短いクライアントは、結果が届く前に
// 諦めてしまいます——ホスト側の実行は最後まで完走しますが、結果が
// 届くことはなく、その実行が無駄になります。このチェックはツールが
// 実行される前にそのミスマッチを検知します。
//
// ツールが存在しない場合はここではエラーにせず、従来通りRunToolが
// 同じ「tool not found」エラーを返すようにします。
func (s *Server) checkClientTimeout(name string, args map[string]any) error {
	effective, err := s.hostToolsManager.EffectiveTimeout(name)
	if err != nil {
		return nil
	}

	cfg := s.hostToolsManager.Config()
	globalDefault := time.Duration(cfg.Timeout) * time.Second
	return CheckClientTimeoutArgs(effective, globalDefault, args)
}

// CheckClientTimeoutArgs holds the pure client_timeout_seconds validation
// used by checkClientTimeout, split out from it (and exported) so that other
// implementations of the run_host_tool wire contract — chiefly the CLI
// backend's argument construction in internal/cli — can assert against this
// same, real validation logic in their own tests instead of a hand-rolled
// substitute that can silently drift from what the server actually enforces.
//
// CheckClientTimeoutArgsは、checkClientTimeoutで使われるclient_timeout_seconds
// の純粋な検証ロジックを切り出し、exportしたものです。run_host_toolという
// ワイヤ契約の別実装（主にinternal/cliのCLIバックエンドの引数構築）が、
// サーバーの実際の検証と乖離しうる自前の代用品ではなく、この本物の検証
// ロジックそのものに対して自身のテストを書けるようにするためです。
func CheckClientTimeoutArgs(effective, globalDefault time.Duration, args map[string]any) error {
	if effective <= globalDefault {
		return nil
	}

	effSec := int(effective.Seconds())
	globalSec := int(globalDefault.Seconds())

	// Both messages below end with this note. client_timeout_seconds is a
	// self-reported value only: a caller that just adds the parameter without
	// actually being able to wait that long will pass this check and then still
	// lose the result to its own real timeout, wasting the run anyway. The note
	// therefore says which callers can wait, and what the others should do.
	//
	// 以下の両メッセージは、この注記で終わります。client_timeout_secondsは自己申告の値に
	// 過ぎません。実際にはそこまで待てないのに、ただこのパラメータを足しただけの呼び出し元は、
	// このチェックは通過しても、結局自分自身の本当のタイムアウトで結果を失い、実行を無駄に
	// します。そのため、待てるのはどの呼び出し元か、それ以外はどうすべきかを注記で伝えます。
	note := fmt.Sprintf(
		"Note: client_timeout_seconds is a self-reported value only, it does not itself make your client wait longer. HostMCP sends progress notifications while the tool runs, so a client that restarts its timeout on them (e.g. Claude Code with neither MCP_TOOL_TIMEOUT nor a per-server timeout configured) can call run_host_tool directly with client_timeout_seconds=%d. If your client won't actually wait %d seconds, call the tool via `hostmcp client --timeout %d` instead (e.g. in a backgrounded shell call)",
		effSec, effSec, effSec)

	raw, present := args["client_timeout_seconds"]
	clientTimeout, validNumber := raw.(float64)
	if !present || !validNumber || clientTimeout <= 0 {
		return fmt.Errorf(
			"this tool's execution timeout (%ds) exceeds the server default (%ds); pass client_timeout_seconds (>= %ds) so the server can confirm your MCP client will wait long enough — otherwise the tool would run on the host only for your client to give up before the result arrives. %s",
			effSec, globalSec, effSec, note)
	}

	if int(clientTimeout) < effSec {
		return fmt.Errorf(
			"declared client_timeout_seconds (%ds) is shorter than this tool's actual execution timeout (%ds); refusing to run it on the host to avoid wasting the run. %s",
			int(clientTimeout), effSec, note)
	}

	return nil
}

// timeoutHint builds the guidance text appended to a timeout error, tailored
// to why the timeout happened: no per-tool declaration, a declaration that
// was honored as-is, or a declaration that was clamped by max_tool_timeout.
// The three cases need different advice — re-declaring a larger value only
// helps in the first two; in the clamped case it does nothing until an
// administrator raises max_tool_timeout in hostmcp.yaml.
//
// timeoutHintは、タイムアウトが発生した理由（ツール別宣言が無い・宣言どおり
// 使われた・max_tool_timeoutでクランプされた）に応じて、タイムアウトエラーに
// 添えるガイダンス文言を組み立てます。この3パターンでは有効な対処法が異なり、
// より大きい値を再宣言することは最初の2パターンでしか効果がありません
// — クランプされたケースでは、管理者がhostmcp.yamlのmax_tool_timeoutを
// 引き上げるまで無効です。
func (s *Server) timeoutHint(name string) string {
	cfg := s.hostToolsManager.Config()
	timeoutSec := 60
	maxToolTimeoutSec := 0
	if cfg != nil {
		timeoutSec = cfg.Timeout
		maxToolTimeoutSec = cfg.MaxToolTimeout
	}

	info, infoErr := s.hostToolsManager.GetToolInfo(name)
	declared := infoErr == nil && info.Timeout > 0

	base := fmt.Sprintf("To increase the timeout, update host_access.host_tools.timeout in hostmcp.yaml (current: %ds)", timeoutSec)

	switch {
	case declared && maxToolTimeoutSec > 0 && info.Timeout > maxToolTimeoutSec:
		return fmt.Sprintf(
			"%s\n\nThis tool declares \"@timeout: %d\" in its header, but that is capped by the max_tool_timeout ceiling (%ds) — the actual run was cut off at %ds, not %ds. Increasing the tool's own @timeout value will not help; an administrator must raise host_access.host_tools.max_tool_timeout in hostmcp.yaml.",
			base, info.Timeout, maxToolTimeoutSec, maxToolTimeoutSec, info.Timeout)
	case declared:
		ceiling := "no ceiling configured"
		if maxToolTimeoutSec > 0 {
			ceiling = fmt.Sprintf("max_tool_timeout: %ds", maxToolTimeoutSec)
		}
		return fmt.Sprintf(
			"%s\n\nThis tool already declares \"@timeout: %d\" in its header. Increase that value and get it re-approved with `hostmcp tools sync` (current ceiling, %s).",
			base, info.Timeout, ceiling)
	default:
		return fmt.Sprintf(
			"%s\n\nAlternatively, to extend the timeout for just this tool, add \"# @timeout: <seconds>\" to its header comment and get it approved with `hostmcp tools sync`.",
			base)
	}
}

// saveLargeToolOutput saves large tool output to a file and returns a summary message.
// The file is saved to <workspaceRoot>/<largeOutputDir>/hostmcp-<toolname>-last.log.
//
// saveLargeToolOutputは大きなツール出力をファイルに保存し、サマリーメッセージを返します。
// ファイルは <workspaceRoot>/<largeOutputDir>/hostmcp-<toolname>-last.log に保存されます。
func (s *Server) saveLargeToolOutput(name, output string, exitCode int, largeOutputDir string) (string, error) {
	// Derive a safe filename from the tool name (strip extension)
	// ツール名からファイル名を生成（拡張子を除去）
	base := name
	if idx := strings.LastIndex(base, "."); idx >= 0 {
		base = base[:idx]
	}
	filename := fmt.Sprintf("hostmcp-%s-last.log", base)

	// Build the output directory path
	// 出力ディレクトリパスを構築
	dir := largeOutputDir
	if !filepath.IsAbs(dir) {
		// Use the host tools manager's workspace root. s.workspaceRoot is set only
		// when host commands are enabled, so it is empty by default.
		// ホストツールマネージャーのワークスペースルートを使います。s.workspaceRootは
		// ホストコマンドが有効な場合にしか設定されず、既定では空です。
		dir = filepath.Join(s.hostToolsManager.WorkspaceRoot(), dir)
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create large output directory %s: %w", dir, err)
	}

	logPath := filepath.Join(dir, filename)
	if err := os.WriteFile(logPath, []byte(output), 0644); err != nil {
		return "", fmt.Errorf("failed to write large output to %s: %w", logPath, err)
	}

	slog.Info("Large tool output saved to file", "name", name, "path", logPath, "bytes", len(output))

	// Mask host paths in the log path shown to AI
	// AIに表示するログパスのホストパスをマスク
	maskedPath := s.docker.GetPolicy().MaskHostPaths(logPath)

	content := fmt.Sprintf(
		"Tool: %s\nExit Code: %d\n\n"+
			"⚠️  Output was large (%d bytes) and has been saved to a file.\n"+
			"File: %s\n"+
			"Use the Read or Grep tool to inspect the full output.\n\n"+
			"--- Preview (first/last %d lines, up to %d bytes each) ---\n%s",
		name, exitCode, len(output), maskedPath, previewLines, previewMaxBytes, buildOutputPreview(output))

	return content, nil
}

const (
	// previewLines is the maximum number of lines shown from each end of a large output.
	// previewLinesは、大きな出力の先頭と末尾からそれぞれ表示する最大行数です。
	previewLines = 20

	// previewMaxBytes is the maximum number of bytes shown from each end of a
	// large output. A line limit alone is not enough, because a single line
	// (e.g. minified JSON) can be as long as the whole output.
	//
	// previewMaxBytesは、大きな出力の先頭と末尾からそれぞれ表示する最大バイト数です。
	// 1行（圧縮されたJSONなど）が出力全体と同じ長さになることもあるため、
	// 行数の上限だけでは不十分です。
	previewMaxBytes = 4096
)

// buildOutputPreview returns the beginning and the end of output, each limited
// to previewLines lines and previewMaxBytes bytes, with a note in between that
// says how much was omitted. Output that fits within the limits is returned as is.
//
// buildOutputPreviewは、出力の先頭と末尾を、それぞれpreviewLines行かつ
// previewMaxBytesバイト以内で返し、その間に省略した量を示します。
// 上限に収まる出力はそのまま返します。
func buildOutputPreview(output string) string {
	// The preview is output[:headEnd] + note + output[tailStart:].
	// Start by showing everything, then narrow the range by lines and by bytes.
	// プレビューは output[:headEnd] + 省略の注記 + output[tailStart:] です。
	// 全体を表示する状態から始め、行数とバイト数で範囲を狭めます。
	headEnd, tailStart := len(output), 0

	// Limit by lines.
	// 行数で制限します。
	lines := strings.Split(output, "\n")
	if len(lines) > previewLines*2 {
		headEnd = len(strings.Join(lines[:previewLines], "\n")) + 1 // +1 for the line break / +1は改行の分
		tailStart = len(output) - len(strings.Join(lines[len(lines)-previewLines:], "\n"))
	}
	omitted := fmt.Sprintf("%d lines", len(lines)-previewLines*2)

	// Limit by bytes.
	// バイト数で制限します。
	cutByBytes := false
	if headEnd > previewMaxBytes {
		headEnd = previewMaxBytes
		cutByBytes = true
	}
	if tailStart < len(output)-previewMaxBytes {
		tailStart = len(output) - previewMaxBytes
		cutByBytes = true
	}

	// The head and the tail meet or overlap, so nothing needs to be omitted.
	// 先頭部分と末尾部分が接するか重なるため、省略は不要です。
	if headEnd >= tailStart {
		return output
	}

	if cutByBytes {
		// Move the cut positions to character boundaries so that a multibyte
		// UTF-8 character is not split in half.
		// マルチバイトのUTF-8文字が途中で切れないよう、切る位置を文字の境界に
		// 移動します。
		for headEnd > 0 && !utf8.RuneStart(output[headEnd]) {
			headEnd--
		}
		for tailStart < len(output) && !utf8.RuneStart(output[tailStart]) {
			tailStart++
		}
		// Lines may be cut in the middle, so a byte count is used instead of a line count.
		// 行の途中で切れることがあるため、行数ではなくバイト数で示します。
		omitted = fmt.Sprintf("%d bytes", tailStart-headEnd)
	}

	return fmt.Sprintf("%s\n... (%s omitted) ...\n\n%s", output[:headEnd], omitted, output[tailStart:])
}

// GetHostCommandTools returns the MCP tool definitions for host command operations.
// These are appended to the main tool list when host commands are enabled.
//
// GetHostCommandToolsはホストコマンド操作のMCPツール定義を返します。
// ホストコマンドが有効な場合、メインのツールリストに追加されます。
func GetHostCommandTools() []Tool {
	return []Tool{
		{
			Name:        "exec_host_command",
			Description: "Execute a whitelisted CLI command on the host OS. Commands must be configured in the host_commands whitelist. Use dangerously=true for commands in the dangerously list.",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]ToolProperty{
					"command": {
						Type:        "string",
						Description: "Command to execute (must be whitelisted in config)",
					},
					"dangerously": {
						Type:        "boolean",
						Description: "Enable dangerous mode to execute commands from the dangerously list",
					},
				},
				Required: []string{"command"},
			},
		},
	}
}

// toolExecHostCommand implements the exec_host_command MCP tool.
// toolExecHostCommandはexec_host_command MCPツールを実装します。
func (s *Server) toolExecHostCommand(ctx context.Context, args map[string]any) (any, error) {
	if s.hostCommandPolicy == nil {
		return nil, fmt.Errorf("host commands are not configured")
	}

	command, ok := args["command"].(string)
	if !ok {
		return nil, fmt.Errorf("missing or invalid command parameter")
	}

	dangerously := false
	if d, ok := args["dangerously"].(bool); ok {
		dangerously = d
	}

	// Check security policy
	// セキュリティポリシーをチェック
	var allowed bool
	var err error
	if dangerously {
		slog.Warn("Executing host command (DANGEROUS MODE)", "command", command)
		allowed, err = s.hostCommandPolicy.CanExecHostCommandDangerously(command)
	} else {
		slog.Info("Executing host command", "command", command)
		allowed, err = s.hostCommandPolicy.CanExecHostCommand(command)
	}

	if err != nil {
		slog.Warn("Host command blocked", "command", command, "dangerously", dangerously, "error", err.Error())
		return nil, err
	}
	if !allowed {
		slog.Warn("Host command not allowed", "command", command, "dangerously", dangerously)
		return nil, fmt.Errorf("command not allowed: %s", command)
	}

	// Defensive check: workspaceRoot must be set (should be caught by config.Validate)
	// 防御的チェック: workspaceRootが設定されている必要がある（config.Validateで検出されるはず）
	if s.workspaceRoot == "" {
		return nil, fmt.Errorf("workspace root is not configured")
	}

	// Execute the command
	// コマンドを実行
	result, err := hosttools.ExecHostCommand(command, s.workspaceRoot, s.hostCommandTimeout)
	if err != nil {
		return nil, err
	}

	// Mask env file values (none are passed to host commands, but a command
	// could still print them), then apply output masking
	// 環境変数ファイルの値をマスクし（ホストコマンドには値を渡さないが、コマンドが値を
	// 出力することはありうる）、次に出力マスキングを適用
	output := result.String()
	output = s.maskEnvFileValues(output, nil)
	output = s.docker.GetPolicy().MaskExec(output)
	output = s.docker.GetPolicy().MaskHostPaths(output)

	// Add warning for dangerous mode
	// 危険モードの場合は警告を追加
	prefix := ""
	if dangerously {
		prefix = "⚠️ [DANGEROUS MODE] "
	}

	content := fmt.Sprintf("%sCommand: %s\nExit Code: %d\n\nOutput:\n%s",
		prefix, command, result.ExitCode, output)
	return textResponse(content), nil
}
