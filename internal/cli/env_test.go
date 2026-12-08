package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YujiSuzuki/hostmcp/internal/config"
	"github.com/YujiSuzuki/hostmcp/internal/hosttools"
)

// envCLITest holds the state of one `hostmcp env` test: a temp env
// directory, a workspace, and a config file pointing at that workspace.
// envCLITestは、`hostmcp env`のテスト1つ分の状態を持ちます: 一時的なenvフォルダ、
// ワークスペース、そのワークスペースを指す設定ファイルです。
type envCLITest struct {
	envDir       string
	workspaceDir string
	configPath   string
}

// setupEnvCLITest replaces the package-level hooks (env directory, container
// check, stdin, terminal check) and resets the flags, restoring everything
// when the test ends. approvedDir "" makes a legacy-mode config.
// setupEnvCLITestは、パッケージのフック（envフォルダ、コンテナの判定、標準入力、
// 端末の判定）を差し替え、フラグを初期化します。テストの終わりにすべて元に戻します。
// approvedDirが""ならレガシーモードの設定を作ります。
func setupEnvCLITest(t *testing.T, stdin string, isTerminal bool, approved bool) *envCLITest {
	t.Helper()
	tmp := t.TempDir()
	e := &envCLITest{envDir: filepath.Join(tmp, "env"), workspaceDir: filepath.Join(tmp, "workspace")}
	if err := os.MkdirAll(e.workspaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	approvedLine := ""
	if approved {
		approvedLine = "    approved_dir: " + filepath.Join(tmp, "approved")
	}
	e.configPath = writeTestConfig(t, tmp, fmt.Sprintf(`
server:
  port: 8080
security:
  mode: permissive
host_access:
  workspace_root: %s
  host_tools:
    enabled: true
%s
`, e.workspaceDir, approvedLine))

	oldDir, oldContainer, oldStdin, oldTerm, oldConfirm := envDirFunc, envInContainer, envStdin, envStdinIsTerminal, confirmWorkspaceRootInput
	oldCfg, oldWs, oldWsRoot, oldCommon := cfgFile, flagEnvWorkspace, flagEnvWorkspaceRoot, flagEnvCommon
	t.Cleanup(func() {
		envDirFunc, envInContainer, envStdin, envStdinIsTerminal, confirmWorkspaceRootInput = oldDir, oldContainer, oldStdin, oldTerm, oldConfirm
		cfgFile, flagEnvWorkspace, flagEnvWorkspaceRoot, flagEnvCommon = oldCfg, oldWs, oldWsRoot, oldCommon
	})
	envDirFunc = func() (string, error) { return e.envDir, nil }
	envInContainer = func() bool { return false }
	reader := strings.NewReader(stdin)
	envStdin = reader
	confirmWorkspaceRootInput = reader
	envStdinIsTerminal = func() bool { return isTerminal }
	cfgFile, flagEnvWorkspace, flagEnvWorkspaceRoot, flagEnvCommon = "", "", "", false
	return e
}

// captureStdout runs fn and returns what it printed to stdout.
// captureStdoutは、fnを実行し、標準出力に出したものを返します。
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String(), err
}

// projectFile returns the path of the workspace's env file.
// projectFileは、ワークスペースの環境変数ファイルのパスを返します。
func (e *envCLITest) projectFile() string {
	return filepath.Join(e.envDir, hosttools.ProjectEnvFileName(e.workspaceDir))
}

// Verifies `env set --workspace-root`: the value is read from piped stdin
// with one trailing newline removed, saved to the file named by the same
// project ID that serve uses, and the saved path is printed.
// `env set --workspace-root`を検証します: 値はパイプの標準入力から末尾の改行を1つ
// 取って読み、serveと同じプロジェクトIDの名前のファイルに保存し、保存先のパスを表示する
// こと。
func TestEnvSet_PipedValue(t *testing.T) {
	for _, input := range []string{"piped-value\n", "piped-value\r\n", "piped-value"} {
		e := setupEnvCLITest(t, input, false, true)
		cfgFile = e.configPath
		flagEnvWorkspaceRoot = e.workspaceDir

		out, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) })
		if err != nil {
			t.Fatalf("input %q: runEnvSet error: %v", input, err)
		}
		data, err := os.ReadFile(e.projectFile())
		if err != nil {
			t.Fatalf("input %q: project file not written: %v", input, err)
		}
		// Verify the stored line and the printed path.
		// 保存された行と、表示されたパスを確認する。
		if string(data) != "MY_KEY=\"piped-value\"\n" {
			t.Errorf("input %q: file content = %q", input, data)
		}
		if !strings.Contains(out, e.projectFile()) {
			t.Errorf("input %q: output should show the saved path, got:\n%s", input, out)
		}
		// Verify the value is not echoed back.
		// 値が表示されないことを確認する。
		if strings.Contains(out, "piped-value") {
			t.Errorf("input %q: output must not contain the value:\n%s", input, out)
		}
	}
}

// Verifies that a piped value spanning several lines is refused.
// 複数行にわたるパイプの値は拒否することを検証します。
func TestEnvSet_RejectsMultilineValue(t *testing.T) {
	e := setupEnvCLITest(t, "line1\nline2\n", false, true)
	cfgFile = e.configPath
	flagEnvWorkspaceRoot = e.workspaceDir
	if _, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) }); err == nil {
		t.Fatal("expected an error for a multi-line value")
	}
	if _, err := os.Stat(e.projectFile()); err == nil {
		t.Error("file must not be written for a refused value")
	}
}

// Verifies that when the workspace would need confirmation (neither
// --workspace nor --workspace-root) and stdin is not a terminal, set fails
// without asking, so a piped secret is never read as the answer, and nothing
// is written.
// 確認が必要な場合（--workspaceも--workspace-rootもない）で標準入力が端末でなければ、
// setは質問せずに失敗することを検証します。パイプで渡した秘密の値を答えとして読まず、
// 何も書き込みません。
func TestEnvSet_ConfirmationWithPipeFails(t *testing.T) {
	e := setupEnvCLITest(t, "y\n", false, true)
	cfgFile = e.configPath

	out, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) })
	if err == nil || !strings.Contains(err.Error(), "--workspace-root") {
		t.Fatalf("expected an error suggesting --workspace-root, got %v", err)
	}
	if strings.Contains(out, "Continue with this workspace?") {
		t.Errorf("must not ask for confirmation when stdin is not a terminal:\n%s", out)
	}
	if _, statErr := os.Stat(e.projectFile()); statErr == nil {
		t.Error("file must not be written")
	}
}

// Verifies that on a terminal the workspace confirmation is asked, and that
// answering no writes nothing.
// 端末では、ワークスペースの確認を求め、「いいえ」と答えると何も書き込まないことを
// 検証します。
func TestEnvSet_ConfirmationDeclined(t *testing.T) {
	e := setupEnvCLITest(t, "n\n", true, true)
	cfgFile = e.configPath

	out, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) })
	if err != nil {
		t.Fatalf("declining should not be an error, got %v", err)
	}
	if !strings.Contains(out, "Continue with this workspace?") {
		t.Errorf("expected the confirmation question:\n%s", out)
	}
	if _, statErr := os.Stat(e.projectFile()); statErr == nil {
		t.Error("file must not be written after declining")
	}
}

// Verifies `env set --common`: it needs no config or workspace and writes
// _common.env.
// `env set --common`を検証します: 設定もワークスペースも要らず、_common.envに書き込む
// こと。
func TestEnvSet_Common(t *testing.T) {
	e := setupEnvCLITest(t, "common-value\n", false, true)
	flagEnvCommon = true
	if _, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"SHARED_KEY"}) }); err != nil {
		t.Fatalf("runEnvSet --common error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(e.envDir, hosttools.CommonEnvFileName))
	if err != nil || string(data) != "SHARED_KEY=\"common-value\"\n" {
		t.Errorf("_common.env = %q, %v", data, err)
	}
}

// Verifies that `env set` is refused for a legacy-mode config, because the
// values would never be passed to any tool.
// レガシーモードの設定では`env set`を拒否することを検証します。値がどのツールにも
// 渡らないためです。
func TestEnvSet_LegacyModeRefused(t *testing.T) {
	e := setupEnvCLITest(t, "value\n", false, false)
	cfgFile = e.configPath
	flagEnvWorkspaceRoot = e.workspaceDir
	if _, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) }); err == nil || !strings.Contains(err.Error(), "approved_dir") {
		t.Fatalf("expected a legacy-mode error mentioning approved_dir, got %v", err)
	}
}

// Verifies that every `env` subcommand refuses to run inside a container,
// where the file would never reach the host's hostmcp.
// `env`のどのサブコマンドも、コンテナの中では実行を拒否することを検証します。
// コンテナの中のファイルは、ホストのhostmcpには届かないためです。
func TestEnvCommands_RefusedInContainer(t *testing.T) {
	e := setupEnvCLITest(t, "value\n", false, true)
	envInContainer = func() bool { return true }
	cfgFile = e.configPath
	flagEnvWorkspaceRoot = e.workspaceDir

	for name, run := range map[string]func() error{
		"set":   func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) },
		"unset": func() error { return runEnvUnset(envUnsetCmd, []string{"MY_KEY"}) },
		"list":  func() error { return runEnvList(envListCmd, nil) },
	} {
		if _, err := captureStdout(t, run); err == nil || !strings.Contains(err.Error(), "host OS") {
			t.Errorf("%s: expected a container refusal, got %v", name, err)
		}
	}
	if _, err := os.Stat(e.envDir); err == nil {
		t.Error("nothing must be created inside the container")
	}
}

// Verifies `env unset` and `env list`: list shows the workspace, the file
// paths and the names but never the values; unset removes one name.
// `env unset`と`env list`を検証します: listはワークスペース、ファイルのパス、名前を
// 表示し、値は決して表示しないこと。unsetは名前を1つ消すこと。
func TestEnvUnsetAndList(t *testing.T) {
	e := setupEnvCLITest(t, "", false, true)
	if err := os.MkdirAll(e.envDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.projectFile(), []byte("KEEP=keep-secret-1\nDROP=drop-secret-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.envDir, hosttools.CommonEnvFileName), []byte("SHARED=shared-secret-3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile = e.configPath

	// list needs no confirmation even without --workspace / --workspace-root.
	// listは、--workspace / --workspace-rootがなくても確認しない。
	out, err := captureStdout(t, func() error { return runEnvList(envListCmd, nil) })
	if err != nil {
		t.Fatalf("runEnvList error: %v", err)
	}
	for _, want := range []string{e.workspaceDir, e.projectFile(), "KEEP", "DROP", "SHARED"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output should contain %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"keep-secret-1", "drop-secret-2", "shared-secret-3"} {
		if strings.Contains(out, secret) {
			t.Errorf("list output must not contain the value %q:\n%s", secret, out)
		}
	}

	flagEnvWorkspaceRoot = e.workspaceDir
	if _, err := captureStdout(t, func() error { return runEnvUnset(envUnsetCmd, []string{"DROP"}) }); err != nil {
		t.Fatalf("runEnvUnset error: %v", err)
	}
	if data, _ := os.ReadFile(e.projectFile()); string(data) != "KEEP=keep-secret-1\n" {
		t.Errorf("after unset: %q", data)
	}
}

// Verifies the shared workspace resolution: the workspace comes from the
// config's workspace_root unless --workspace / --workspace-root override it,
// and the result is absolute (so the project ID matches serve's when run from
// the same directory).
// 共通のワークスペースの決め方を検証します: --workspace / --workspace-rootで上書き
// しない限り、ワークスペースは設定のworkspace_rootから決まり、結果は絶対パスになる
// こと（同じフォルダで実行すれば、serveとプロジェクトIDが一致するように）。
func TestResolveHostToolsWorkspace(t *testing.T) {
	e := setupEnvCLITest(t, "", false, true)
	cfgFile = e.configPath
	cfg := loadTestConfig(t, e.configPath)

	got, err := resolveHostToolsWorkspace(cfg, "", "")
	if err != nil || got != e.workspaceDir {
		t.Errorf("from config: got %q, %v; want %q", got, err, e.workspaceDir)
	}
	other := t.TempDir()
	if got, _ := resolveHostToolsWorkspace(cfg, "", other); got != other {
		t.Errorf("--workspace-root should win: got %q, want %q", got, other)
	}
	if got, _ := resolveHostToolsWorkspace(cfg, "rel", ""); !filepath.IsAbs(got) {
		t.Errorf("result should be absolute, got %q", got)
	}
}

// loadTestConfig loads a config file and fails the test on error.
// loadTestConfigは、設定ファイルを読み込みます。失敗したらテストを失敗させます。
func loadTestConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}

// Verifies that `hostmcp env` (resolveHostToolsWorkspace) and `hostmcp serve`
// (applyWorkspaceOverrides) arrive at the same project ID for the same config
// and flags when run from the same directory, so `env set` writes the file
// that serve reads. Covers an absolute and a relative workspace_root, an empty
// one, and the --workspace / --workspace-root overrides.
// 同じフォルダで、同じ設定とフラグを使えば、`hostmcp env`（resolveHostToolsWorkspace）と
// `hostmcp serve`（applyWorkspaceOverrides）が同じプロジェクトIDになることを検証します。
// `env set`が書くファイルを、serveが読むようにするためです。絶対パスと相対パスの
// workspace_root、空のもの、--workspace / --workspace-rootでの上書きを確かめます。
func TestEnvWorkspaceMatchesServe(t *testing.T) {
	abs := t.TempDir()
	cases := []struct {
		name, configRoot, flagWorkspace, flagWorkspaceRoot string
	}{
		{"absolute config", abs, "", ""},
		{"relative config", "some/relative/dir", "", ""},
		{"empty config", "", "", ""},
		{"--workspace", abs, t.TempDir(), ""},
		{"--workspace-root", abs, "", t.TempDir()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envCfg := &config.Config{}
			envCfg.HostAccess.WorkspaceRoot = tc.configRoot
			got, err := resolveHostToolsWorkspace(envCfg, tc.flagWorkspace, tc.flagWorkspaceRoot)
			if err != nil {
				t.Fatal(err)
			}

			serveCfg := &config.Config{}
			serveCfg.HostAccess.WorkspaceRoot = tc.configRoot
			if err := applyWorkspaceOverrides(serveCfg, tc.flagWorkspace, tc.flagWorkspaceRoot); err != nil {
				t.Fatal(err)
			}
			// serve passes its WorkspaceRoot to hosttools.ProjectID as is.
			// serveは、WorkspaceRootをそのままhosttools.ProjectIDに渡す。
			if hosttools.ProjectID(got) != hosttools.ProjectID(serveCfg.HostAccess.WorkspaceRoot) {
				t.Errorf("project ID differs: env %q (%s), serve %q (%s)",
					got, hosttools.ProjectID(got), serveCfg.HostAccess.WorkspaceRoot, hosttools.ProjectID(serveCfg.HostAccess.WorkspaceRoot))
			}
		})
	}
}

// Verifies that `env set` refuses an empty value (Enter only, or empty piped
// input), so an existing value is not overwritten by mistake, and that the
// error points to `env unset`.
// `env set`が空の値（Enterだけ、または空のパイプの入力）を拒否することを検証します。
// 誤って既存の値を空で上書きしないためです。エラーが`env unset`を案内することも
// 確かめます。
func TestEnvSet_RejectsEmptyValue(t *testing.T) {
	for _, input := range []string{"", "\n"} {
		e := setupEnvCLITest(t, input, false, true)
		cfgFile = e.configPath
		flagEnvWorkspaceRoot = e.workspaceDir
		_, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) })
		if err == nil || !strings.Contains(err.Error(), "env unset") {
			t.Errorf("input %q: expected an error mentioning env unset, got %v", input, err)
		}
		if _, statErr := os.Stat(e.projectFile()); statErr == nil {
			t.Errorf("input %q: file must not be written", input)
		}
	}
}

// Verifies that `env set` is refused when host_tools is disabled, because the
// values would never be passed to any tool.
// host_toolsが無効なとき、`env set`を拒否することを検証します。値がどのツールにも
// 渡らないためです。
func TestEnvSet_HostToolsDisabledRefused(t *testing.T) {
	e := setupEnvCLITest(t, "value\n", false, true)
	data, err := os.ReadFile(e.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.configPath, []byte(strings.Replace(string(data), "enabled: true", "enabled: false", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = e.configPath
	flagEnvWorkspaceRoot = e.workspaceDir
	if _, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) }); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected a host_tools disabled error, got %v", err)
	}
	if _, statErr := os.Stat(e.projectFile()); statErr == nil {
		t.Error("file must not be written")
	}
}

// Verifies that --common together with a workspace option (--workspace,
// --workspace-root or --config) is an error instead of silently ignoring the
// workspace.
// --commonとワークスペースの指定（--workspace、--workspace-root、--config）を一緒に
// 使うと、ワークスペースの指定を黙って無視するのではなく、エラーにすることを検証します。
func TestEnvCommon_WithWorkspaceOptionRefused(t *testing.T) {
	for _, opt := range []string{"workspace", "workspace-root", "config"} {
		e := setupEnvCLITest(t, "value\n", false, true)
		flagEnvCommon = true
		switch opt {
		case "workspace":
			flagEnvWorkspace = e.workspaceDir
		case "workspace-root":
			flagEnvWorkspaceRoot = e.workspaceDir
		case "config":
			cfgFile = e.configPath
		}
		for name, run := range map[string]func() error{
			"set":   func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) },
			"unset": func() error { return runEnvUnset(envUnsetCmd, []string{"MY_KEY"}) },
		} {
			if _, err := captureStdout(t, run); err == nil || !strings.Contains(err.Error(), "--common") {
				t.Errorf("%s --common with --%s: expected an error, got %v", name, opt, err)
			}
		}
		if _, err := os.Stat(filepath.Join(e.envDir, hosttools.CommonEnvFileName)); err == nil {
			t.Errorf("--%s: _common.env must not be written", opt)
		}
	}
}

// markingReader writes a marker to stdout when it is first read, so a test can
// see what had been printed before the value was read.
// markingReaderは、最初に読まれたときに標準出力へ目印を書きます。値を読む前に何が表示
// されていたかを、テストで確かめるためです。
type markingReader struct {
	r      io.Reader
	marked bool
}

// Read writes the marker on the first call, then reads from the wrapped reader.
// Readは、最初の呼び出しで目印を書き、そのあと包んだ入力元から読みます。
func (m *markingReader) Read(p []byte) (int, error) {
	if !m.marked {
		m.marked = true
		fmt.Print("<<VALUE READ>>\n")
	}
	return m.r.Read(p)
}

// Verifies that `env set` shows the workspace and the file it will write
// before reading the secret value, both from a terminal and from a pipe, and
// for --common, so writing to the wrong project's file can be noticed before
// the secret is typed. The "Saved" line still follows. When the workspace was
// already shown by the confirmation question, it is not shown twice.
// `env set`が、秘密の値を読む前に、ワークスペースと書き込むファイルを表示することを
// 検証します。端末からの入力、パイプからの入力、--commonのいずれでも確かめます。秘密の
// 値を入力する前に、別のプロジェクトのファイルに書こうとしていることに気づけるように
// するためです。「Saved」の行もそのあとに出ます。確認の質問ですでにワークスペースを
// 表示した場合は、2回表示しません。
func TestEnvSet_ShowsTargetBeforeReadingValue(t *testing.T) {
	cases := []struct {
		name       string
		isTerminal bool
		common     bool
		confirm    bool
	}{
		{"pipe", false, false, false},
		{"terminal", true, false, false},
		{"terminal with confirmation", true, false, true},
		{"common", false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdin := "secret-value\n"
			if tc.confirm {
				stdin = "y\n"
			}
			e := setupEnvCLITest(t, stdin, tc.isTerminal, true)
			wantPath := e.projectFile()
			switch {
			case tc.common:
				flagEnvCommon = true
				wantPath = filepath.Join(e.envDir, hosttools.CommonEnvFileName)
			case tc.confirm:
				cfgFile = e.configPath
			default:
				cfgFile = e.configPath
				flagEnvWorkspaceRoot = e.workspaceDir
			}
			envStdin = &markingReader{r: envStdin}
			oldSecret := envReadSecret
			t.Cleanup(func() { envReadSecret = oldSecret })
			envReadSecret = func(string) (string, error) {
				fmt.Print("<<VALUE READ>>\n")
				return "secret-value", nil
			}

			out, err := captureStdout(t, func() error { return runEnvSet(envSetCmd, []string{"MY_KEY"}) })
			if err != nil {
				t.Fatalf("runEnvSet error: %v\n%s", err, out)
			}
			before, after, found := strings.Cut(out, "<<VALUE READ>>")
			if !found {
				t.Fatalf("value was never read:\n%s", out)
			}
			// Verify the target file is shown before the value is read.
			// 値を読む前に、書き込むファイルが表示されていることを確認する。
			if !strings.Contains(before, "Saving MY_KEY to "+wantPath) {
				t.Errorf("target path should be shown before reading the value:\n%s", out)
			}
			if !tc.common && !strings.Contains(before, "Workspace: "+e.workspaceDir) {
				t.Errorf("workspace should be shown before reading the value:\n%s", out)
			}
			if n := strings.Count(out, "Workspace: "); !tc.common && n != 1 {
				t.Errorf("workspace should be shown exactly once, got %d:\n%s", n, out)
			}
			// Verify the result line still follows.
			// 結果の行が、そのあとにも出ることを確認する。
			if !strings.Contains(after, "Saved MY_KEY to "+wantPath) {
				t.Errorf("Saved line should follow:\n%s", out)
			}
		})
	}
}

// Verifies the output of `env unset`: the workspace is shown exactly once
// (also after the confirmation question, which already shows it), and the
// result line names the env file, both when the name was removed and when it
// was not set.
// `env unset`の出力を検証します: ワークスペースはちょうど1回だけ表示されること（確認の
// 質問ですでに表示した場合も）、結果の行に環境変数ファイルのパスが出ること（名前を
// 消した場合も、設定されていなかった場合も）。
func TestEnvUnset_Output(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		stdin := ""
		if confirm {
			stdin = "y\n"
		}
		e := setupEnvCLITest(t, stdin, confirm, true)
		if err := os.MkdirAll(e.envDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.projectFile(), []byte("DROP=drop-secret-value\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgFile = e.configPath
		if !confirm {
			flagEnvWorkspaceRoot = e.workspaceDir
		}

		out, err := captureStdout(t, func() error { return runEnvUnset(envUnsetCmd, []string{"DROP"}) })
		if err != nil {
			t.Fatalf("confirm=%v: runEnvUnset error: %v", confirm, err)
		}
		// Verify the workspace appears once and the removal names the file.
		// ワークスペースが1回だけ出て、削除の行にファイルが出ることを確認する。
		if n := strings.Count(out, "Workspace: "+e.workspaceDir); n != 1 {
			t.Errorf("confirm=%v: workspace should be shown exactly once, got %d:\n%s", confirm, n, out)
		}
		if !strings.Contains(out, "Removed DROP from "+e.projectFile()) {
			t.Errorf("confirm=%v: removal line should name the file:\n%s", confirm, out)
		}

		// Each confirmation reads its own answer, so give the second one a fresh input.
		// 確認の質問は呼ぶたびに答えを読むので、2回目には新しい入力を渡す。
		confirmWorkspaceRootInput = strings.NewReader("y\n")
		out, err = captureStdout(t, func() error { return runEnvUnset(envUnsetCmd, []string{"DROP"}) })
		if err != nil {
			t.Fatalf("confirm=%v: second runEnvUnset error: %v", confirm, err)
		}
		if !strings.Contains(out, "DROP is not set in "+e.projectFile()) {
			t.Errorf("confirm=%v: not-set line should name the file:\n%s", confirm, out)
		}
	}
}
