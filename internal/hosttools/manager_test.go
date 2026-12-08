package hosttools

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YujiSuzuki/hostmcp/internal/config"
)

// TestManager_Disabled verifies that Manager correctly rejects all operations when disabled.
//
// TestManager_Disabledは、無効化されたManagerがすべての操作を適切に拒否することを確認します。
func TestManager_Disabled(t *testing.T) {
	cfg := &config.HostToolsConfig{Enabled: false}
	m := NewManager(cfg, "/tmp")

	if m.IsEnabled() {
		t.Error("Manager.IsEnabled() should be false when disabled")
	}

	_, err := m.ListTools()
	if err == nil {
		t.Error("ListTools should error when disabled")
	}

	_, err = m.GetToolInfo("tool.go")
	if err == nil {
		t.Error("GetToolInfo should error when disabled")
	}

	_, _, err = m.RunTool("tool.go", nil)
	if err == nil {
		t.Error("RunTool should error when disabled")
	}
}

// TestManager_NilConfig verifies that Manager handles nil config safely by reporting as disabled.
//
// TestManager_NilConfigは、Managerがnil設定を安全に処理し、無効状態を返すことを確認します。
func TestManager_NilConfig(t *testing.T) {
	m := NewManager(nil, "/tmp")

	if m.IsEnabled() {
		t.Error("Manager.IsEnabled() should be false with nil config")
	}
}

// TestManager_ListTools verifies that Manager correctly discovers and lists tools from configured directories.
//
// TestManager_ListToolsは、Managerが設定されたディレクトリからツールを正しく検出してリスト化することを確認します。
func TestManager_ListTools(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	// Create test tools
	os.WriteFile(filepath.Join(toolsDir, "tool1.sh"), []byte("#!/bin/bash\n# tool1.sh\n# First tool\n"), 0755)
	os.WriteFile(filepath.Join(toolsDir, "tool2.go"), []byte("// Second tool\npackage main\n"), 0644)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh", ".go"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}

	if len(tools) != 2 {
		t.Errorf("ListTools returned %d tools, want 2", len(tools))
	}
}

// TestManager_GetToolInfo verifies that Manager retrieves tool metadata correctly.
//
// TestManager_GetToolInfoは、Managerがツールのメタデータを正しく取得することを確認します。
func TestManager_GetToolInfo(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	os.WriteFile(filepath.Join(toolsDir, "mytool.sh"), []byte("#!/bin/bash\n# mytool.sh\n# My useful tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	info, err := m.GetToolInfo("mytool.sh")
	if err != nil {
		t.Fatalf("GetToolInfo error: %v", err)
	}

	if info.Name != "mytool.sh" {
		t.Errorf("Name = %q, want mytool.sh", info.Name)
	}
	if info.Description != "My useful tool" {
		t.Errorf("Description = %q, want 'My useful tool'", info.Description)
	}
}

// TestManager_GetToolInfo_NotFound verifies that Manager returns an error for nonexistent tools.
//
// TestManager_GetToolInfo_NotFoundは、存在しないツールに対してManagerがエラーを返すことを確認します。
func TestManager_GetToolInfo_NotFound(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	_, err := m.GetToolInfo("nonexistent.sh")
	if err == nil {
		t.Error("GetToolInfo should error for nonexistent tool")
	}
}

// TestManager_RunTool verifies that Manager executes tools with arguments correctly.
//
// TestManager_RunToolは、Managerが引数付きでツールを正しく実行することを確認します。
func TestManager_RunTool(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	os.WriteFile(filepath.Join(toolsDir, "greet.sh"), []byte("#!/bin/bash\n# greet.sh\n# Greet tool\necho \"Hello $1\"\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	result, _, err := m.RunTool("greet.sh", []string{"World"})
	if err != nil {
		t.Fatalf("RunTool error: %v", err)
	}

	if result.Stdout != "Hello World\n" {
		t.Errorf("Stdout = %q, want 'Hello World\\n'", result.Stdout)
	}
}

// TestManager_RunTool_NotFound verifies that Manager returns an error when attempting to run nonexistent tools.
//
// TestManager_RunTool_NotFoundは、存在しないツールの実行時にManagerがエラーを返すことを確認します。
func TestManager_RunTool_NotFound(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	_, _, err := m.RunTool("nonexistent.sh", nil)
	if err == nil {
		t.Error("RunTool should error for nonexistent tool")
	}
}

// TestManager_RunTool_UsesDeclaredTimeout verifies that a tool's own
// "@timeout:" declaration overrides the global default, letting it run
// longer than the global timeout alone would permit.
//
// TestManager_RunTool_UsesDeclaredTimeoutは、ツール自身の「@timeout:」宣言が
// グローバル既定値を上書きし、グローバルタイムアウトだけでは許されない長さの
// 実行を可能にすることを確認します。
func TestManager_RunTool_UsesDeclaredTimeout(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	// Declares 3s and sleeps 1.5s: the 1s global default alone would kill
	// this, so success proves the declaration was honored.
	os.WriteFile(filepath.Join(toolsDir, "slow.sh"),
		[]byte("#!/bin/bash\n# slow.sh\n# @timeout: 3\n# Slow tool\nsleep 1.5\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    5,
	}
	m := NewManager(cfg, dir)

	result, _, err := m.RunTool("slow.sh", nil)
	if err != nil {
		t.Fatalf("RunTool error: %v", err)
	}
	if result.Stdout != "done\n" {
		t.Errorf("Stdout = %q, want 'done\\n'", result.Stdout)
	}
}

// TestManager_RunTool_DeclaredTimeoutExceedsCeiling_Clamped verifies that a
// declared timeout above max_tool_timeout is clamped down rather than
// honored as-is, so a script cannot escape the ceiling just by declaring a
// larger value.
//
// TestManager_RunTool_DeclaredTimeoutExceedsCeiling_Clampedは、
// max_tool_timeoutを超える宣言値がそのまま使われずクランプされることを
// 確認します。スクリプトが大きな値を宣言するだけで上限を回避できては
// なりません。
func TestManager_RunTool_DeclaredTimeoutExceedsCeiling_Clamped(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	// Declares 10s, but the ceiling is 1s; sleeping 1.5s must still be killed.
	os.WriteFile(filepath.Join(toolsDir, "greedy.sh"),
		[]byte("#!/bin/bash\n# greedy.sh\n# @timeout: 10\n# Greedy tool\nsleep 1.5\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    1,
	}
	m := NewManager(cfg, dir)

	_, _, err := m.RunTool("greedy.sh", nil)
	if err == nil {
		t.Error("RunTool should time out when the declared timeout exceeds max_tool_timeout")
	}
}

// TestManager_RunTool_NoDeclaration_UsesGlobalDefault is a regression test
// confirming that tools without an "@timeout:" declaration keep using the
// global default exactly as before this feature existed.
//
// TestManager_RunTool_NoDeclaration_UsesGlobalDefaultは、「@timeout:」を
// 宣言していないツールが、本機能追加前と変わらずグローバル既定値を
// 使い続けることを確認する回帰テストです。
func TestManager_RunTool_NoDeclaration_UsesGlobalDefault(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)

	os.WriteFile(filepath.Join(toolsDir, "plain.sh"),
		[]byte("#!/bin/bash\n# plain.sh\n# Plain tool\nsleep 1.5\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    5,
	}
	m := NewManager(cfg, dir)

	_, _, err := m.RunTool("plain.sh", nil)
	if err == nil {
		t.Error("RunTool should time out using the global default when no @timeout is declared")
	}
}

// TestManager_EffectiveTimeout_Declared verifies that EffectiveTimeout reports
// a tool's own declared "@timeout:" value without actually running the tool,
// mirroring what RunTool would enforce.
//
// TestManager_EffectiveTimeout_Declaredは、ツールを実際に実行せずに、
// ツール自身が宣言した「@timeout:」値をEffectiveTimeoutが返すことを
// 確認します（RunToolが実際に適用する値と一致することを検証）。
func TestManager_EffectiveTimeout_Declared(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)
	os.WriteFile(filepath.Join(toolsDir, "slow.sh"),
		[]byte("#!/bin/bash\n# slow.sh\n# @timeout: 3\n# Slow tool\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    5,
	}
	m := NewManager(cfg, dir)

	got, err := m.EffectiveTimeout("slow.sh")
	if err != nil {
		t.Fatalf("EffectiveTimeout error: %v", err)
	}
	if got != 3*time.Second {
		t.Errorf("EffectiveTimeout = %v, want 3s", got)
	}
}

// TestManager_EffectiveTimeout_Clamped verifies that EffectiveTimeout applies
// the max_tool_timeout ceiling, so callers pre-checking before RunTool see
// the same clamped value RunTool will actually enforce.
//
// TestManager_EffectiveTimeout_Clampedは、EffectiveTimeoutがmax_tool_timeout
// の上限を適用することを確認します。RunTool呼び出し前に事前チェックする
// 呼び出し元が、RunToolが実際に適用するのと同じクランプ後の値を見られる
// ようにするためです。
func TestManager_EffectiveTimeout_Clamped(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)
	os.WriteFile(filepath.Join(toolsDir, "greedy.sh"),
		[]byte("#!/bin/bash\n# greedy.sh\n# @timeout: 10\n# Greedy tool\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    1,
	}
	m := NewManager(cfg, dir)

	got, err := m.EffectiveTimeout("greedy.sh")
	if err != nil {
		t.Fatalf("EffectiveTimeout error: %v", err)
	}
	if got != 1*time.Second {
		t.Errorf("EffectiveTimeout = %v, want 1s (clamped)", got)
	}
}

// TestManager_EffectiveTimeout_NoDeclaration_UsesGlobalDefault verifies that
// EffectiveTimeout falls back to the global default for a tool that declares
// no "@timeout:" of its own.
//
// TestManager_EffectiveTimeout_NoDeclaration_UsesGlobalDefaultは、
// 「@timeout:」を宣言していないツールに対して、EffectiveTimeoutが
// グローバル既定値にフォールバックすることを確認します。
func TestManager_EffectiveTimeout_NoDeclaration_UsesGlobalDefault(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)
	os.WriteFile(filepath.Join(toolsDir, "plain.sh"),
		[]byte("#!/bin/bash\n# plain.sh\n# Plain tool\necho done\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           1,
		MaxToolTimeout:    5,
	}
	m := NewManager(cfg, dir)

	got, err := m.EffectiveTimeout("plain.sh")
	if err != nil {
		t.Fatalf("EffectiveTimeout error: %v", err)
	}
	if got != 1*time.Second {
		t.Errorf("EffectiveTimeout = %v, want 1s (global default)", got)
	}
}

// TestManager_MultipleDirectories verifies that Manager correctly aggregates tools from multiple configured directories.
//
// TestManager_MultipleDirectoriesは、Managerが複数の設定されたディレクトリからツールを正しく集約することを確認します。
func TestManager_MultipleDirectories(t *testing.T) {
	dir := t.TempDir()
	dir1 := filepath.Join(dir, "tools1")
	dir2 := filepath.Join(dir, "tools2")
	os.MkdirAll(dir1, 0755)
	os.MkdirAll(dir2, 0755)

	os.WriteFile(filepath.Join(dir1, "a.sh"), []byte("#!/bin/bash\n# a.sh\n# Tool A\n"), 0755)
	os.WriteFile(filepath.Join(dir2, "b.sh"), []byte("#!/bin/bash\n# b.sh\n# Tool B\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools1", "tools2"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}

	if len(tools) != 2 {
		t.Errorf("ListTools returned %d tools, want 2 (from two directories)", len(tools))
	}
}

// TestManager_NonexistentDirectory verifies that Manager gracefully skips nonexistent directories without errors.
//
// TestManager_NonexistentDirectoryは、Managerが存在しないディレクトリをエラーなく適切にスキップすることを確認します。
func TestManager_NonexistentDirectory(t *testing.T) {
	dir := t.TempDir()

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"nonexistent-dir"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	// Should return empty list, not error (directory is skipped)
	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 0 {
		t.Errorf("ListTools should return empty list for nonexistent directory, got %d", len(tools))
	}
}

// --- Secure mode tests ---

// TestManager_SecureMode_ListTools verifies that Manager in secure mode only lists approved tools from project-specific directories.
//
// TestManager_SecureMode_ListToolsは、セキュアモードのManagerがプロジェクト固有のディレクトリから承認済みツールのみをリストすることを確認します。
func TestManager_SecureMode_ListTools(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create tools in project-specific approved directory
	projectID := ProjectID(workspaceDir)
	approvedDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(approvedDir, 0755)
	os.WriteFile(filepath.Join(approvedDir, "approved.sh"),
		[]byte("#!/bin/bash\n# approved.sh\n# An approved tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"staging"},
		Common:            false,
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	if !m.IsSecureMode() {
		t.Error("Manager should be in secure mode when ApprovedDir is set")
	}

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 1 {
		t.Errorf("ListTools returned %d tools, want 1", len(tools))
	}
	if len(tools) > 0 && tools[0].Name != "approved.sh" {
		t.Errorf("tool name = %q, want approved.sh", tools[0].Name)
	}
}

// TestManager_SecureMode_WithCommon verifies that Manager includes both project-specific and common tools when common mode is enabled.
//
// TestManager_SecureMode_WithCommonは、共通モードが有効な場合にManagerがプロジェクト固有のツールと共通ツールの両方を含めることを確認します。
func TestManager_SecureMode_WithCommon(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create project-specific tool
	projectID := ProjectID(workspaceDir)
	projectDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(projectDir, 0755)
	os.WriteFile(filepath.Join(projectDir, "project-tool.sh"),
		[]byte("#!/bin/bash\n# project-tool.sh\n# Project tool\n"), 0755)

	// Create common tool
	commonDir := filepath.Join(approvedBaseDir, "_common")
	os.MkdirAll(commonDir, 0755)
	os.WriteFile(filepath.Join(commonDir, "common-tool.sh"),
		[]byte("#!/bin/bash\n# common-tool.sh\n# Common tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		Common:            true,
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 2 {
		t.Errorf("ListTools returned %d tools, want 2 (project + common)", len(tools))
	}
}

// TestManager_SecureMode_ProjectOverridesCommon verifies that project-specific tools take priority over same-named common tools.
//
// TestManager_SecureMode_ProjectOverridesCommonは、プロジェクト固有のツールが同名の共通ツールよりも優先されることを確認します。
func TestManager_SecureMode_ProjectOverridesCommon(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create same-named tool in both project and common
	projectID := ProjectID(workspaceDir)
	projectDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(projectDir, 0755)
	os.WriteFile(filepath.Join(projectDir, "tool.sh"),
		[]byte("#!/bin/bash\n# tool.sh\n# Project version\n"), 0755)

	commonDir := filepath.Join(approvedBaseDir, "_common")
	os.MkdirAll(commonDir, 0755)
	os.WriteFile(filepath.Join(commonDir, "tool.sh"),
		[]byte("#!/bin/bash\n# tool.sh\n# Common version\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		Common:            true,
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	// Should only return 1 tool (project takes priority, deduplicates)
	if len(tools) != 1 {
		t.Errorf("ListTools returned %d tools, want 1 (project overrides common)", len(tools))
	}
	if len(tools) > 0 && tools[0].Description != "Project version" {
		t.Errorf("tool description = %q, want 'Project version' (project should override common)", tools[0].Description)
	}
}

// TestManager_SecureMode_StagingNotExecuted verifies that staging tools are not listed or executed in secure mode without dev mode enabled.
//
// TestManager_SecureMode_StagingNotExecutedは、開発モードが無効な場合にステージングツールがリストや実行の対象外となることを確認します。
func TestManager_SecureMode_StagingNotExecuted(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create tool ONLY in staging (not approved)
	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "unapproved.sh"),
		[]byte("#!/bin/bash\n# unapproved.sh\n# Unapproved tool\necho dangerous\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	// ListTools should not show staging tools
	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 0 {
		t.Errorf("ListTools returned %d tools, want 0 (staging tools should not be listed)", len(tools))
	}

	// RunTool should not find staging tools
	_, _, err = m.RunTool("unapproved.sh", nil)
	if err == nil {
		t.Error("RunTool should fail for unapproved tool in staging")
	}
}

// --- Dev mode tests ---

// TestManager_DevMode_StagingOverridesApproved verifies that staging tools override approved tools when dev mode is enabled.
//
// TestManager_DevMode_StagingOverridesApprovedは、開発モードが有効な場合にステージングツールが承認済みツールを上書きすることを確認します。
func TestManager_DevMode_StagingOverridesApproved(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create tool in approved with old content
	projectID := ProjectID(workspaceDir)
	approvedDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(approvedDir, 0755)
	os.WriteFile(filepath.Join(approvedDir, "tool.sh"),
		[]byte("#!/bin/bash\n# tool.sh\n# Approved version\necho approved\n"), 0755)

	// Create same tool in staging with new content
	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "tool.sh"),
		[]byte("#!/bin/bash\n# tool.sh\n# Staging version\necho staging\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)
	m.SetDevMode(true)

	if !m.IsDevMode() {
		t.Error("Manager should be in dev mode after SetDevMode(true)")
	}

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 1 {
		t.Errorf("ListTools returned %d tools, want 1 (staging overrides approved)", len(tools))
	}
	// Staging version should win (highest priority)
	if len(tools) > 0 && tools[0].Description != "Staging version" {
		t.Errorf("tool description = %q, want 'Staging version' (staging should override approved)", tools[0].Description)
	}
}

// TestManager_DevMode_StagingNewTool verifies that new tools in staging are available alongside approved tools when dev mode is enabled.
//
// TestManager_DevMode_StagingNewToolは、開発モードが有効な場合にステージングの新規ツールが承認済みツールと並行して利用可能になることを確認します。
func TestManager_DevMode_StagingNewTool(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create approved tool
	projectID := ProjectID(workspaceDir)
	approvedDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(approvedDir, 0755)
	os.WriteFile(filepath.Join(approvedDir, "approved.sh"),
		[]byte("#!/bin/bash\n# approved.sh\n# Approved tool\n"), 0755)

	// Create new tool only in staging
	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "new-tool.sh"),
		[]byte("#!/bin/bash\n# new-tool.sh\n# New staging tool\necho new\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)
	m.SetDevMode(true)

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	// Should see both: new-tool from staging + approved from approved dir
	if len(tools) != 2 {
		t.Errorf("ListTools returned %d tools, want 2 (staging new + approved)", len(tools))
	}
}

// TestManager_DevMode_Disabled_StagingNotIncluded verifies that staging tools are excluded when dev mode is disabled.
//
// TestManager_DevMode_Disabled_StagingNotIncludedは、開発モードが無効な場合にステージングツールが除外されることを確認します。
func TestManager_DevMode_Disabled_StagingNotIncluded(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	// Create tool only in staging
	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "staging-only.sh"),
		[]byte("#!/bin/bash\n# staging-only.sh\n# Staging only tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)
	// devMode NOT set

	if m.IsDevMode() {
		t.Error("Manager should NOT be in dev mode by default")
	}

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	// Staging tool should NOT be visible without dev mode
	if len(tools) != 0 {
		t.Errorf("ListTools returned %d tools, want 0 (staging not included without dev mode)", len(tools))
	}
}

// TestManager_LegacyMode verifies that Manager operates in legacy mode when ApprovedDir is not configured.
//
// TestManager_LegacyModeは、ApprovedDirが設定されていない場合にManagerがレガシーモードで動作することを確認します。
func TestManager_LegacyMode(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)
	os.WriteFile(filepath.Join(toolsDir, "tool.sh"),
		[]byte("#!/bin/bash\n# tool.sh\n# Legacy tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		ApprovedDir:       "", // empty = legacy mode
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	if m.IsSecureMode() {
		t.Error("Manager should NOT be in secure mode when ApprovedDir is empty")
	}

	tools, err := m.ListTools()
	if err != nil {
		t.Fatalf("ListTools error: %v", err)
	}
	if len(tools) != 1 {
		t.Errorf("ListTools returned %d tools, want 1", len(tools))
	}
}

// --- PendingApproval tests ---

// TestManager_PendingApproval_LegacyMode verifies that PendingApproval returns
// nothing in legacy mode, since there is no staging/approval workflow there.
//
// TestManager_PendingApproval_LegacyModeは、レガシーモードにはステージング/承認
// ワークフローが存在しないため、PendingApprovalが何も返さないことを確認します。
func TestManager_PendingApproval_LegacyMode(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "tools")
	os.MkdirAll(toolsDir, 0755)
	os.WriteFile(filepath.Join(toolsDir, "tool1.sh"), []byte("#!/bin/bash\n# tool1.sh\n# First tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		Directories:       []string{"tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, dir)

	pending, err := m.PendingApproval()
	if err != nil {
		t.Fatalf("PendingApproval error: %v", err)
	}
	if len(pending) != 0 {
		t.Errorf("PendingApproval returned %d items, want 0 in legacy mode", len(pending))
	}
}

// TestManager_PendingApproval_NewTool verifies that a tool present in staging
// but absent from the approved directory is reported as pending (SyncNew).
//
// TestManager_PendingApproval_NewToolは、ステージングには存在するが承認済み
// ディレクトリにはないツールがpending（SyncNew）として報告されることを確認します。
func TestManager_PendingApproval_NewTool(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "new-tool.sh"),
		[]byte("#!/bin/bash\n# new-tool.sh\n# A brand new tool\n"), 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	pending, err := m.PendingApproval()
	if err != nil {
		t.Fatalf("PendingApproval error: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("PendingApproval returned %d items, want 1", len(pending))
	}
	if pending[0].Name != "new-tool.sh" {
		t.Errorf("pending item name = %q, want new-tool.sh", pending[0].Name)
	}
	if pending[0].Status != SyncNew {
		t.Errorf("pending item status = %v, want SyncNew", pending[0].Status)
	}
}

// TestManager_PendingApproval_ApprovedNotPending verifies that a tool already
// approved with matching content is not reported as pending.
//
// TestManager_PendingApproval_ApprovedNotPendingは、既に承認済みで内容が一致する
// ツールがpendingとして報告されないことを確認します。
func TestManager_PendingApproval_ApprovedNotPending(t *testing.T) {
	workspaceDir := t.TempDir()
	approvedBaseDir := t.TempDir()

	content := []byte("#!/bin/bash\n# approved.sh\n# Already approved\n")
	stagingDir := filepath.Join(workspaceDir, "host-tools")
	os.MkdirAll(stagingDir, 0755)
	os.WriteFile(filepath.Join(stagingDir, "approved.sh"), content, 0755)

	projectID := ProjectID(workspaceDir)
	approvedDir := filepath.Join(approvedBaseDir, projectID)
	os.MkdirAll(approvedDir, 0755)
	os.WriteFile(filepath.Join(approvedDir, "approved.sh"), content, 0755)

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	m := NewManager(cfg, workspaceDir)

	pending, err := m.PendingApproval()
	if err != nil {
		t.Fatalf("PendingApproval error: %v", err)
	}
	if len(pending) != 0 {
		t.Errorf("PendingApproval returned %d items, want 0 for unchanged tool", len(pending))
	}
}
