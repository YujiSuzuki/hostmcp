package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configPkg "github.com/YujiSuzuki/hostmcp/internal/config"
	"github.com/YujiSuzuki/hostmcp/internal/docker"
	"github.com/YujiSuzuki/hostmcp/internal/hosttools"
	"github.com/YujiSuzuki/hostmcp/internal/security"
)

// envToolServer is a server with a secure-mode host tools manager whose env
// directory is a temp directory, for the env file masking tests.
// envToolServerは、envフォルダが一時フォルダになっているセキュアモードのホストツール
// マネージャーを持つサーバーです。環境変数ファイルのマスクのテストで使います。
type envToolServer struct {
	server       *Server
	workspaceDir string
	projectDir   string
	envDir       string
}

// newEnvToolServer creates the server. policy decides the output masking
// settings; cfgEdit, if not nil, can change the host tools config.
// newEnvToolServerはサーバーを作ります。policyで出力のマスクの設定が決まります。
// cfgEditがnilでなければ、ホストツールの設定を変更できます。
func newEnvToolServer(t *testing.T, policy *security.Policy, cfgEdit func(*configPkg.HostToolsConfig)) *envToolServer {
	t.Helper()
	s := &envToolServer{workspaceDir: t.TempDir(), envDir: t.TempDir()}
	approvedBaseDir := t.TempDir()
	s.projectDir = filepath.Join(approvedBaseDir, hosttools.ProjectID(s.workspaceDir))
	if err := os.MkdirAll(s.projectDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &configPkg.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	if cfgEdit != nil {
		cfgEdit(cfg)
	}
	mgr := hosttools.NewManager(cfg, s.workspaceDir)
	mgr.SetEnvDir(s.envDir)
	s.server = NewServer(docker.NewMockClient(policy), 8080, WithHostToolsManager(mgr))
	return s
}

// writeFile writes content to path with the given permission.
// writeFileは、pathにcontentを指定した権限で書き込みます。
func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

// responseText returns the text of a tool response.
// responseTextは、ツールの応答のテキストを返します。
func responseText(t *testing.T, result any) string {
	t.Helper()
	m, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	content := m["content"].([]map[string]any)
	return content[0]["text"].(string)
}

// Verifies that values from the env files are masked in run_host_tool output
// even though output masking is disabled in the policy: a value passed to the
// tool (in stdout and stderr), a value read directly from another project's
// file, a commented-out old key, and a value pasted without a name.
// ポリシーで出力のマスクが無効でも、run_host_toolの出力で環境変数ファイルの値が伏せ
// られることを検証します: ツールに渡した値（標準出力と標準エラー）、別のプロジェクトの
// ファイルから直接読んだ値、コメントにした古いキー、名前なしで貼った値。
func TestRunHostTool_MasksEnvFileValues(t *testing.T) {
	s := newEnvToolServer(t, createTestPolicy(), nil)
	writeFile(t, filepath.Join(s.envDir, hosttools.ProjectEnvFileName(s.workspaceDir)),
		"HOSTMCP_TEST_SECRET=passed-secret-value\n# OLD_KEY=old-commented-key\n", 0o600)
	// Another project's file has lines the strict parser would reject; it is
	// not read for passing here, but its values are still masked.
	// 別のプロジェクトのファイルには、厳しい読み込みならエラーになる行がある。ここでは
	// 渡すためには読まれないが、値はマスクされる。
	otherFile := filepath.Join(s.envDir, "other-project-0123abcd.env")
	writeFile(t, otherFile, "OTHER = other-project-secret\r\nsk-pasted-no-name\n", 0o600)

	writeFile(t, filepath.Join(s.projectDir, "leak.sh"),
		"#!/bin/bash\n# leak.sh\n# Prints secrets\n"+
			"echo \"stdout: $HOSTMCP_TEST_SECRET\"\n"+
			"echo \"stderr: $HOSTMCP_TEST_SECRET\" >&2\n"+
			"cat \""+otherFile+"\"\n"+
			"echo old-commented-key sk-pasted-no-name\n", 0o755)

	result, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "leak.sh"})
	if err != nil {
		t.Fatalf("toolRunHostTool error: %v", err)
	}
	text := responseText(t, result)

	// Verify no secret is visible and the default replacement is used.
	// 秘密の値がどれも見えず、既定の置き換え文字列が使われていることを確認する。
	for _, secret := range []string{"passed-secret-value", "other-project-secret", "old-commented-key", "sk-pasted-no-name"} {
		if strings.Contains(text, secret) {
			t.Errorf("output must not contain %q:\n%s", secret, text)
		}
	}
	if !strings.Contains(text, "stdout: [MASKED]") || !strings.Contains(text, "stderr: [MASKED]") {
		t.Errorf("expected [MASKED] in stdout and stderr lines:\n%s", text)
	}
	// Verify the variable name is not revealed by the replacement.
	// 置き換え文字列から変数の名前が分からないことを確認する。
	if strings.Contains(text, "HOSTMCP_TEST_SECRET") {
		t.Errorf("output must not reveal the variable name:\n%s", text)
	}
}

// Verifies that the replacement string comes from output_masking.replacement.
// 置き換え文字列が、output_masking.replacementから取られることを検証します。
func TestRunHostTool_EnvMaskUsesConfiguredReplacement(t *testing.T) {
	policy := security.NewPolicy(&configPkg.SecurityConfig{
		Mode: "moderate",
		OutputMasking: configPkg.OutputMaskingConfig{
			Enabled:     true,
			Replacement: "<<HIDDEN>>",
		},
	})
	s := newEnvToolServer(t, policy, nil)
	writeFile(t, filepath.Join(s.envDir, hosttools.CommonEnvFileName), "HOSTMCP_TEST_SECRET=common-secret-value\n", 0o600)
	writeFile(t, filepath.Join(s.projectDir, "leak.sh"),
		"#!/bin/bash\n# leak.sh\n# Prints a secret\necho \"value=$HOSTMCP_TEST_SECRET\"\n", 0o755)

	result, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "leak.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if text := responseText(t, result); !strings.Contains(text, "value=<<HIDDEN>>") {
		t.Errorf("expected the configured replacement:\n%s", text)
	}
}

// Verifies that a value passed to the tool is still masked when the env file
// is changed while the tool is running.
// ツールの実行中に環境変数ファイルが書き換えられても、ツールに渡した値が伏せられることを
// 検証します。
func TestRunHostTool_EnvMaskCoversValueChangedDuringRun(t *testing.T) {
	s := newEnvToolServer(t, createTestPolicy(), nil)
	envFile := filepath.Join(s.envDir, hosttools.ProjectEnvFileName(s.workspaceDir))
	writeFile(t, envFile, "HOSTMCP_TEST_SECRET=value-before-change\n", 0o600)
	writeFile(t, filepath.Join(s.projectDir, "rotate.sh"),
		"#!/bin/bash\n# rotate.sh\n# Rewrites the env file, then prints the old value\n"+
			"echo 'HOSTMCP_TEST_SECRET=value-after-change' > \""+envFile+"\"\n"+
			"echo \"old=$HOSTMCP_TEST_SECRET\"\n", 0o755)

	result, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "rotate.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if text := responseText(t, result); strings.Contains(text, "value-before-change") {
		t.Errorf("value passed before the change must be masked:\n%s", text)
	}
}

// Verifies that the file saved for a large output is masked too, since that
// file is in the workspace and visible to the AI's container.
// 大きな出力を保存するファイルもマスクされていることを検証します。そのファイルは
// ワークスペースの中にあり、AIのコンテナから見えるためです。
func TestRunHostTool_EnvMaskAppliesToSavedLargeOutput(t *testing.T) {
	outDir := t.TempDir()
	s := newEnvToolServer(t, createTestPolicy(), func(cfg *configPkg.HostToolsConfig) {
		cfg.MaxOutputBytes = 100
		cfg.LargeOutputDir = outDir
	})
	writeFile(t, filepath.Join(s.envDir, hosttools.CommonEnvFileName), "HOSTMCP_TEST_SECRET=large-output-secret\n", 0o600)
	writeFile(t, filepath.Join(s.projectDir, "big.sh"),
		"#!/bin/bash\n# big.sh\n# Prints a lot\nfor i in $(seq 1 50); do echo \"line $i $HOSTMCP_TEST_SECRET\"; done\n", 0o755)

	if _, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "big.sh"}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(outDir, "hostmcp-big-last.log"))
	if err != nil {
		t.Fatalf("large output file not saved: %v", err)
	}
	// Verify the saved file holds the output but not the secret.
	// 保存ファイルに出力はあるが、秘密の値はないことを確認する。
	if !strings.Contains(string(saved), "line 50") || strings.Contains(string(saved), "large-output-secret") {
		t.Errorf("saved file should contain the masked output only:\n%s", saved)
	}
}

// Verifies that exec_host_command output is masked with the env file values
// too, and that host commands do not receive those values.
// exec_host_commandの出力も環境変数ファイルの値でマスクされること、ホストコマンドには
// その値が渡らないことを検証します。
func TestExecHostCommand_MasksEnvFileValuesWithoutPassingThem(t *testing.T) {
	envDir := t.TempDir()
	writeFile(t, filepath.Join(envDir, hosttools.CommonEnvFileName), "HOSTMCP_TEST_SECRET=host-command-secret\n", 0o600)

	hcPolicy := security.NewHostCommandPolicy(&configPkg.HostCommandsConfig{
		Enabled:     true,
		Whitelist:   map[string][]string{"echo": {"*"}, "printenv": {"*"}},
		Deny:        map[string][]string{},
		Dangerously: configPkg.HostCommandsDangerously{Commands: map[string][]string{}},
	})
	server := NewServer(docker.NewMockClient(createTestPolicy()), 8080,
		WithHostCommandPolicy(hcPolicy, t.TempDir(), 30*time.Second),
		WithEnvDir(envDir),
	)

	result, err := server.toolExecHostCommand(context.Background(), map[string]any{"command": "echo host-command-secret"})
	if err != nil {
		t.Fatal(err)
	}
	// The response starts with the command the AI itself sent; check the output part.
	// 応答の先頭にはAI自身が送ったコマンドが入るので、出力の部分を確かめる。
	text := responseText(t, result)
	_, output, _ := strings.Cut(text, "Output:")
	if strings.Contains(output, "host-command-secret") || !strings.Contains(output, "[MASKED]") {
		t.Errorf("host command output should be masked:\n%s", text)
	}

	// printenv prints nothing (and exits 1) when the variable is not set.
	// 変数が設定されていなければ、printenvは何も出力しない（終了コード1）。
	result, err = server.toolExecHostCommand(context.Background(), map[string]any{"command": "printenv HOSTMCP_TEST_SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	if text := responseText(t, result); strings.Contains(text, "[MASKED]") || strings.Contains(text, "host-command-secret") {
		t.Errorf("host commands must not receive env file values:\n%s", text)
	}
}

// Verifies that env file values are masked before the pattern-based output
// masking. If a pattern matched only the start of a value first, the rest of
// the value would no longer match and would stay visible.
// 環境変数ファイルの値のマスクが、パターンによる出力マスキングより先にかかることを
// 検証します。パターンが値の先頭だけに先に合うと、値の残りはもう一致しなくなり、見えた
// まま残ってしまいます。
func TestRunHostTool_EnvMaskRunsBeforePatternMasking(t *testing.T) {
	policy := security.NewPolicy(&configPkg.SecurityConfig{
		Mode: "moderate",
		OutputMasking: configPkg.OutputMaskingConfig{
			Enabled:  true,
			Patterns: []string{`sk-[a-z]{4}`},
			ApplyTo:  configPkg.OutputMaskingTargets{Exec: true},
		},
	})
	s := newEnvToolServer(t, policy, nil)
	writeFile(t, filepath.Join(s.envDir, hosttools.CommonEnvFileName), "K=sk-abcd-tail-secret\n", 0o600)
	writeFile(t, filepath.Join(s.projectDir, "leak.sh"),
		"#!/bin/bash\n# leak.sh\n# Prints a secret\necho \"v=$K\"\n", 0o755)

	result, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "leak.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if text := responseText(t, result); strings.Contains(text, "tail-secret") || !strings.Contains(text, "v=[MASKED]") {
		t.Errorf("the whole value should be masked:\n%s", text)
	}
}

// Verifies that a pasted value with "=" in the middle, passed to the tool as
// NAME=VALUE, is still masked in env-style output when the line is removed
// from the file while the tool runs (RunTool returns its whole line).
// 途中に「=」がある貼った値がNAME=VALUEとしてツールに渡ったあと、ツールの実行中に
// ファイルからその行が消えても、envの形の出力で伏せられることを検証します（RunToolが
// その行全体を返すため）。
func TestRunHostTool_EnvMaskCoversPastedLineRemovedDuringRun(t *testing.T) {
	s := newEnvToolServer(t, createTestPolicy(), nil)
	envFile := filepath.Join(s.envDir, hosttools.ProjectEnvFileName(s.workspaceDir))
	writeFile(t, envFile, "abcdEFGH12=xyz\n", 0o600)
	writeFile(t, filepath.Join(s.projectDir, "remove.sh"),
		"#!/bin/bash\n# remove.sh\n# Empties the env file, then prints the passed variable\n"+
			": > \""+envFile+"\"\n"+
			"echo \"abcdEFGH12=$abcdEFGH12\"\n", 0o755)

	result, err := s.server.toolRunHostTool(context.Background(), map[string]any{"name": "remove.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if text := responseText(t, result); strings.Contains(text, "abcdEFGH12=xyz") {
		t.Errorf("pasted line must stay masked after it is removed from the file:\n%s", text)
	}
}
