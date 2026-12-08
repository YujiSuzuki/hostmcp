package hosttools

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/YujiSuzuki/hostmcp/internal/config"
)

// printEnvTool is a host tool that prints two environment variables, so a
// test can see what the tool received.
// printEnvToolは、2つの環境変数を出力するホストツールです。ツールが何を受け取ったかを
// テストで確かめるために使います。
const printEnvTool = "#!/bin/bash\n# print-env.sh\n# Prints test variables\n" +
	"echo \"FROM_FILE=${HOSTMCP_TEST_FROM_FILE:-unset}\"\n" +
	"echo \"INHERITED=${HOSTMCP_TEST_INHERITED:-unset}\"\n" +
	"echo \"PATH_SET=${PATH:+yes}\"\n"

// envTestSetup holds the directories of a secure-mode manager for env tests.
// envTestSetupは、環境変数のテスト用のセキュアモードのマネージャーのフォルダを持ちます。
type envTestSetup struct {
	manager      *Manager
	workspaceDir string
	stagingDir   string
	projectDir   string
	commonDir    string
	envDir       string
}

// newEnvTestSetup creates a secure-mode manager whose env directory is a temp
// directory, with empty staging, project-approved and common-approved
// directories.
// newEnvTestSetupは、envフォルダが一時フォルダになっているセキュアモードのマネージャーを
// 作ります。ステージング、プロジェクトの承認済み、共通の承認済みのフォルダは空です。
func newEnvTestSetup(t *testing.T) *envTestSetup {
	t.Helper()
	s := &envTestSetup{workspaceDir: t.TempDir(), envDir: t.TempDir()}
	approvedBaseDir := t.TempDir()

	s.stagingDir = filepath.Join(s.workspaceDir, "host-tools")
	s.projectDir = filepath.Join(approvedBaseDir, ProjectID(s.workspaceDir))
	s.commonDir = filepath.Join(approvedBaseDir, "_common")
	for _, d := range []string{s.stagingDir, s.projectDir, s.commonDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &config.HostToolsConfig{
		Enabled:           true,
		ApprovedDir:       approvedBaseDir,
		StagingDirs:       []string{"host-tools"},
		Common:            true,
		AllowedExtensions: []string{".sh"},
		Timeout:           30,
	}
	s.manager = NewManager(cfg, s.workspaceDir)
	s.manager.SetEnvDir(s.envDir)
	return s
}

// writeTool writes a tool script into dir.
// writeToolは、dirにツールのスクリプトを書き込みます。
func writeTool(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Verifies that an approved tool (project or common) receives the variables
// from the env files, keeps inherited variables such as PATH, sees the file
// value win over an inherited variable of the same name, and that RunTool
// returns the passed values.
// 承認済みのツール（プロジェクトか共通）が、環境変数ファイルの変数を受け取り、PATHなどの
// 受け継いだ変数も残っていること、同じ名前の受け継いだ変数よりファイルの値が優先される
// こと、RunToolが渡した値を返すことを検証します。
func TestManager_RunTool_ApprovedToolGetsEnv(t *testing.T) {
	t.Setenv("HOSTMCP_TEST_INHERITED", "inherited-value")

	for _, where := range []string{"project", "common"} {
		t.Run(where, func(t *testing.T) {
			s := newEnvTestSetup(t)
			dir := s.projectDir
			if where == "common" {
				dir = s.commonDir
			}
			writeTool(t, dir, "print-env.sh", printEnvTool)
			writeEnvFile(t, s.envDir, ProjectEnvFileName(s.workspaceDir),
				"HOSTMCP_TEST_FROM_FILE=file-value-123\nHOSTMCP_TEST_INHERITED=overridden-by-file\n")

			result, passed, err := s.manager.RunTool("print-env.sh", nil)
			if err != nil {
				t.Fatalf("RunTool error: %v", err)
			}
			// Verify the tool saw the file values and still has PATH.
			// ツールがファイルの値を受け取り、PATHも残っていることを確認する。
			for _, want := range []string{"FROM_FILE=file-value-123", "INHERITED=overridden-by-file", "PATH_SET=yes"} {
				if !strings.Contains(result.Stdout, want) {
					t.Errorf("stdout should contain %q, got:\n%s", want, result.Stdout)
				}
			}
			// Verify RunTool reports the mask candidates of what it passed: each
			// value, and NAME=VALUE since the values are long enough to be masked.
			// RunToolが、渡したもののマスクの候補を返すことを確認する: 各値と、値が
			// マスクできる長さなのでNAME=VALUEも。
			want := []string{"file-value-123", "HOSTMCP_TEST_FROM_FILE=file-value-123", "overridden-by-file", "HOSTMCP_TEST_INHERITED=overridden-by-file"}
			if !reflect.DeepEqual(passed, want) {
				t.Errorf("passed values = %v", passed)
			}
		})
	}
}

// Verifies that a change to the env file is picked up on the next run of the
// same manager, without creating a new one (no serve restart needed).
// 環境変数ファイルの変更が、新しいマネージャーを作らなくても、同じマネージャーの次の
// 実行で反映されること（serveの再起動が要らないこと）を検証します。
func TestManager_RunTool_EnvFileChangeTakesEffect(t *testing.T) {
	s := newEnvTestSetup(t)
	writeTool(t, s.projectDir, "print-env.sh", printEnvTool)
	envFile := ProjectEnvFileName(s.workspaceDir)

	writeEnvFile(t, s.envDir, envFile, "HOSTMCP_TEST_FROM_FILE=first-value-1\n")
	first, _, err := s.manager.RunTool("print-env.sh", nil)
	if err != nil {
		t.Fatal(err)
	}
	writeEnvFile(t, s.envDir, envFile, "HOSTMCP_TEST_FROM_FILE=second-value-2\n")
	second, _, err := s.manager.RunTool("print-env.sh", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Verify each run saw the file content at that moment.
	// それぞれの実行が、その時点のファイルの内容を受け取ったことを確認する。
	if !strings.Contains(first.Stdout, "FROM_FILE=first-value-1") || !strings.Contains(second.Stdout, "FROM_FILE=second-value-2") {
		t.Errorf("file change not picked up:\nfirst: %s\nsecond: %s", first.Stdout, second.Stdout)
	}
}

// Verifies that tools which did not go through approval get no values from
// the env files: a staging tool in dev mode (including one that shadows an
// approved tool of the same name) and any tool in legacy mode. Inherited
// variables still reach them, as before.
// 承認を経ていないツールには、環境変数ファイルの値が渡らないことを検証します。dev
// モードのステージングのツール（同じ名前の承認済みツールを覆い隠すものを含む）と、
// レガシーモードのツールです。受け継いだ変数は、今までどおり渡ります。
func TestManager_RunTool_UnapprovedToolsGetNoEnv(t *testing.T) {
	t.Setenv("HOSTMCP_TEST_INHERITED", "inherited-value")

	t.Run("dev mode staging", func(t *testing.T) {
		s := newEnvTestSetup(t)
		s.manager.SetDevMode(true)
		writeTool(t, s.stagingDir, "print-env.sh", printEnvTool)
		writeTool(t, s.projectDir, "print-env.sh", printEnvTool)
		writeTool(t, s.projectDir, "approved-only.sh", printEnvTool)
		writeEnvFile(t, s.envDir, ProjectEnvFileName(s.workspaceDir), "HOSTMCP_TEST_FROM_FILE=file-value-123\n")

		// The staging copy shadows the approved one, so it runs without values.
		// ステージングのものが承認済みのものを覆い隠すので、値なしで動く。
		result, passed, err := s.manager.RunTool("print-env.sh", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Stdout, "FROM_FILE=unset") || !strings.Contains(result.Stdout, "INHERITED=inherited-value") || len(passed) != 0 {
			t.Errorf("staging tool must not get file values, got passed=%v stdout:\n%s", passed, result.Stdout)
		}

		// A tool only in the approved directory still gets the values in dev mode.
		// 承認済みのフォルダにだけあるツールは、devモードでも値を受け取る。
		result, _, err = s.manager.RunTool("approved-only.sh", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Stdout, "FROM_FILE=file-value-123") {
			t.Errorf("approved tool should get file values in dev mode, got:\n%s", result.Stdout)
		}
	})

	t.Run("legacy mode", func(t *testing.T) {
		workspaceDir := t.TempDir()
		envDir := t.TempDir()
		toolDir := filepath.Join(workspaceDir, "tools")
		if err := os.MkdirAll(toolDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTool(t, toolDir, "print-env.sh", printEnvTool)
		writeEnvFile(t, envDir, ProjectEnvFileName(workspaceDir), "HOSTMCP_TEST_FROM_FILE=file-value-123\n")
		writeEnvFile(t, envDir, CommonEnvFileName, "HOSTMCP_TEST_FROM_FILE=common-value-123\n")

		cfg := &config.HostToolsConfig{
			Enabled:           true,
			Directories:       []string{"tools"},
			AllowedExtensions: []string{".sh"},
			Timeout:           30,
		}
		m := NewManager(cfg, workspaceDir)
		m.SetEnvDir(envDir)
		result, passed, err := m.RunTool("print-env.sh", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Stdout, "FROM_FILE=unset") || len(passed) != 0 {
			t.Errorf("legacy mode tool must not get file values, got passed=%v stdout:\n%s", passed, result.Stdout)
		}
	})
}

// Verifies that a format error in an env file stops the run before the tool
// starts, so the tool never runs with values missing.
// 環境変数ファイルに書式の誤りがあると、ツールが始まる前に実行が止まり、値が欠けたまま
// ツールが動くことはないことを検証します。
func TestManager_RunTool_EnvErrorStopsRun(t *testing.T) {
	s := newEnvTestSetup(t)
	marker := filepath.Join(t.TempDir(), "ran")
	writeTool(t, s.projectDir, "touch.sh", "#!/bin/bash\n# touch.sh\n# Touches a marker\ntouch \""+marker+"\"\n")
	writeEnvFile(t, s.envDir, ProjectEnvFileName(s.workspaceDir), "not a valid line\n")

	_, _, err := s.manager.RunTool("touch.sh", nil)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	// Verify the tool did not run.
	// ツールが動かなかったことを確認する。
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Error("tool ran despite the env file error")
	}
}

// Verifies that the loose-permission warning is logged only once even when
// many tool runs read the same file at the same time (run with -race).
// 多くのツールの実行が同時に同じファイルを読んでも、権限が緩いことの警告は1回だけ出る
// ことを検証します（-raceで実行する）。
func TestEnvLoader_ConcurrentWarningOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	envDir := t.TempDir()
	path := writeEnvFile(t, envDir, CommonEnvFileName, "A=1\n")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	l := newEnvLoader(envDir)
	var mu sync.Mutex
	count := 0
	l.warn = func(string) {
		mu.Lock()
		count++
		mu.Unlock()
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = l.load("/some/workspace")
		}()
	}
	wg.Wait()
	// Verify exactly one warning.
	// 警告がちょうど1回であることを確認する。
	if count != 1 {
		t.Errorf("expected 1 warning, got %d", count)
	}
}

// Verifies that when the name of a passed variable looks like a value pasted
// without a name (padded Base32 here), RunTool also returns the name, so it
// stays masked even if the line is removed from the file while the tool runs.
// 渡した変数の名前が、名前なしで貼った値に見える場合（ここではパディング付きの
// Base32）、RunToolが名前も返すことを検証します。ツールの実行中にファイルからその行が
// 消えても、名前が伏せられたままになるようにするためです。
func TestManager_RunTool_ReturnsPastedValueNames(t *testing.T) {
	s := newEnvTestSetup(t)
	writeTool(t, s.projectDir, "noop.sh", "#!/bin/bash\n# noop.sh\n# Does nothing\ntrue\n")
	writeEnvFile(t, s.envDir, ProjectEnvFileName(s.workspaceDir), "JBSWY3DPEHPK3PX=\nORDINARY=plain-value\n")

	_, passed, err := s.manager.RunTool("noop.sh", nil)
	if err != nil {
		t.Fatal(err)
	}
	has := func(v string) bool {
		for _, p := range passed {
			if p == v {
				return true
			}
		}
		return false
	}
	// Verify the pasted name is returned, but an ordinary name is not.
	// 貼った値の名前は返り、ふつうの名前は返らないことを確認する。
	if !has("JBSWY3DPEHPK3PX") || !has("plain-value") || has("ORDINARY") {
		t.Errorf("passed = %v", passed)
	}
}
