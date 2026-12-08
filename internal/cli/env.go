// env.go implements `hostmcp env`, which manages the host tool environment
// files (~/.hostmcp/env/*.env) on the host OS. See internal/hosttools/envfile.go
// for how the files are read when a host tool runs.
//
// env.goは`hostmcp env`を実装します。ホストOSのホストツール用の環境変数ファイル
// （~/.hostmcp/env/*.env）を管理するコマンドです。ホストツールの実行時にファイルを
// どう読むかは、internal/hosttools/envfile.goを参照してください。
package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/moby/term"
	"github.com/spf13/cobra"

	"github.com/YujiSuzuki/hostmcp/internal/config"
	"github.com/YujiSuzuki/hostmcp/internal/hosttools"
)

// envCmd is the parent command for managing host tool environment files.
// envCmdは、ホストツール用の環境変数ファイルを管理するための親コマンドです。
var envCmd = &cobra.Command{
	Use:   "env",
	Short: "Manage environment variables passed to approved host tools",
	Long: `Manage environment variables (API keys and the like) passed to approved host tools.

Variables are stored on the host OS, outside the workspace, so the AI's container
cannot read them:
  ~/.hostmcp/env/_common.env          used by every workspace (--common)
  ~/.hostmcp/env/<project-id>.env     used by one workspace

The files are read every time a host tool runs, so changes take effect on the
next run without restarting "hostmcp serve". Values found in these files are
masked in host tool and host command output.

Run these commands on the host OS, not inside the container.`,
}

// envSetCmd saves one variable.
// envSetCmdは、変数を1つ保存します。
var envSetCmd = &cobra.Command{
	Use:   "set NAME",
	Short: "Save a variable (the value is read from the terminal without echo, or from stdin)",
	Args:  cobra.ExactArgs(1),
	RunE:  runEnvSet,
}

// envUnsetCmd removes one variable.
// envUnsetCmdは、変数を1つ削除します。
var envUnsetCmd = &cobra.Command{
	Use:   "unset NAME",
	Short: "Remove a variable",
	Args:  cobra.ExactArgs(1),
	RunE:  runEnvUnset,
}

// envListCmd shows the files and the variable names (never the values).
// envListCmdは、ファイルと変数名を表示します（値は決して表示しません）。
var envListCmd = &cobra.Command{
	Use:   "list",
	Short: "Show the env files and the variable names (values are never shown)",
	Args:  cobra.NoArgs,
	RunE:  runEnvList,
}

// flagEnvWorkspace is --workspace for `hostmcp env`: the workspace root, from
// which the config path is also derived (same as `hostmcp tools`).
// flagEnvWorkspaceは`hostmcp env`の--workspaceです。ワークスペースのルートで、設定
// ファイルのパスもここから決まります（`hostmcp tools`と同じ）。
var flagEnvWorkspace string

// flagEnvWorkspaceRoot is --workspace-root for `hostmcp env`: overrides the
// workspace root only (same as `hostmcp tools`).
// flagEnvWorkspaceRootは`hostmcp env`の--workspace-rootです。ワークスペースのルート
// だけを上書きします（`hostmcp tools`と同じ）。
var flagEnvWorkspaceRoot string

// flagEnvCommon is --common for `env set` / `env unset`: use _common.env,
// shared by every workspace, instead of the workspace's own file.
// flagEnvCommonは`env set` / `env unset`の--commonです。ワークスペース自身のファイルの
// 代わりに、すべてのワークスペースで共有する_common.envを使います。
var flagEnvCommon bool

// envDirFunc returns the env directory. Replaceable in tests.
// envDirFuncは、envフォルダを返します。テストで差し替えられます。
var envDirFunc = hosttools.DefaultEnvDir

// envInContainer reports whether this process runs inside a container, where
// the env files would never reach the host's hostmcp. Replaceable in tests,
// which themselves may run in a container.
// envInContainerは、このプロセスがコンテナの中で動いているかを返します。コンテナの中の
// 環境変数ファイルは、ホストのhostmcpには届きません。テスト自体がコンテナの中で動く
// ことがあるので、テストで差し替えられます。
var envInContainer = func() bool {
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	return false
}

// envStdin is where `env set` reads a piped value. Replaceable in tests.
// envStdinは、`env set`がパイプの値を読む入力元です。テストで差し替えられます。
var envStdin io.Reader = os.Stdin

// envStdinIsTerminal reports whether stdin is a terminal. Replaceable in tests.
// envStdinIsTerminalは、標準入力が端末かどうかを返します。テストで差し替えられます。
var envStdinIsTerminal = func() bool {
	return term.IsTerminal(os.Stdin.Fd())
}

// envReadSecret prompts on stderr and reads one line from the terminal with
// echo turned off. Replaceable in tests.
//
// DisableEcho turns off only echo; Ctrl-C still sends SIGINT, whose default
// action ends the process without running deferred calls, which would leave
// the terminal with echo off. So while reading, SIGINT and SIGTERM are caught:
// the terminal is restored first, then the process exits with 128 plus the
// signal number (130 for SIGINT, 143 for SIGTERM). The handler is removed
// right after reading, before anything is written.
//
// envReadSecretは、標準エラーに入力を促し、端末の表示を止めて1行を読みます。テストで
// 差し替えられます。
//
// DisableEchoが止めるのは表示だけで、Ctrl-CはSIGINTを送ります。SIGINTの既定の動きは、
// deferの処理を実行せずにプロセスを終わらせるので、端末の表示が止まったまま残って
// しまいます。そのため、読んでいる間はSIGINTとSIGTERMを受け取り、先に端末を元に戻して
// から、128にシグナル番号を足した終了コード（SIGINTは130、SIGTERMは143）で終了します。
// 受け取りは、読み終わったらすぐ（何かを書き込む前に）解除します。
var envReadSecret = func(prompt string) (string, error) {
	fd := os.Stdin.Fd()
	fmt.Fprint(os.Stderr, prompt)
	state, err := term.SaveState(fd)
	if err != nil {
		return "", fmt.Errorf("cannot read from the terminal: %w", err)
	}
	if err := term.DisableEcho(fd, state); err != nil {
		return "", fmt.Errorf("cannot turn off terminal echo: %w", err)
	}

	sigs := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigs:
			_ = term.RestoreTerminal(fd, state)
			fmt.Fprintln(os.Stderr)
			if sig == syscall.SIGTERM {
				os.Exit(143)
			}
			os.Exit(130)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(sigs)
		close(done)
		_ = term.RestoreTerminal(fd, state)
		fmt.Fprintln(os.Stderr)
	}()
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("cannot read from the terminal: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func init() {
	rootCmd.AddCommand(envCmd)
	envCmd.AddCommand(envSetCmd)
	envCmd.AddCommand(envUnsetCmd)
	envCmd.AddCommand(envListCmd)

	envCmd.PersistentFlags().StringVar(&flagEnvWorkspace, "workspace", "", "Workspace root directory; also derives the config file path (mutually exclusive with --config)")
	envCmd.PersistentFlags().StringVar(&flagEnvWorkspaceRoot, "workspace-root", "", "Override workspace_root only, without affecting config file resolution (combinable with --config)")
	envSetCmd.Flags().BoolVar(&flagEnvCommon, "common", false, "Use _common.env, shared by every workspace (no config or workspace needed)")
	envUnsetCmd.Flags().BoolVar(&flagEnvCommon, "common", false, "Use _common.env, shared by every workspace (no config or workspace needed)")
}

// refuseInContainer returns an error when running inside a container.
// refuseInContainerは、コンテナの中で動いているときにエラーを返します。
func refuseInContainer() error {
	if envInContainer() {
		return fmt.Errorf("hostmcp env must be run on the host OS: a file written inside the container never reaches the host's hostmcp")
	}
	return nil
}

// envTarget is the env file a command works on.
// envTargetは、コマンドが扱う環境変数ファイルです。
type envTarget struct {
	// envDir is the env directory (normally ~/.hostmcp/env).
	// envDirはenvフォルダです（通常は ~/.hostmcp/env）。
	envDir string

	// fileName is the file inside envDir.
	// fileNameは、envDirの中のファイル名です。
	fileName string

	// workspace is the resolved workspace root, or "" for _common.env.
	// workspaceは、解決したワークスペースのルートです。_common.envなら""です。
	workspace string

	// confirmed is true when the workspace confirmation question was asked, which
	// already showed the workspace, so it is not shown again.
	// confirmedは、ワークスペースの確認の質問をした場合にtrueです。その質問ですでに
	// ワークスペースを表示したので、もう一度は表示しません。
	confirmed bool
}

// path returns the full path of the env file.
// pathは、環境変数ファイルのフルパスを返します。
func (t envTarget) path() string {
	return filepath.Join(t.envDir, t.fileName)
}

// resolveEnvTarget decides which env file a command works on, the same way
// `hostmcp tools sync` decides the workspace, so the file name matches the
// project ID that `hostmcp serve` uses. With --common, no config or workspace
// is needed. Otherwise:
//   - forWrite: host_tools must be enabled in secure mode (requireSecure), or
//     the values would never be passed to any tool.
//   - forWrite and neither --workspace nor --workspace-root: the resolved
//     workspace came from the config file as is, so it is confirmed like
//     `tools sync` does. If stdin is not a terminal, this fails instead of
//     asking, so a piped value is never read as the answer.
//
// resolveEnvTargetは、コマンドが扱う環境変数ファイルを、`hostmcp tools sync`が
// ワークスペースを決めるのと同じ方法で決めます。ファイル名が、`hostmcp serve`の使う
// プロジェクトIDと一致するようにするためです。--commonなら、設定もワークスペースも
// 要りません。それ以外では:
//   - forWrite: host_toolsが有効でセキュアモードであること（requireSecure）。そうで
//     なければ、値はどのツールにも渡らないためです。
//   - forWriteで、--workspaceも--workspace-rootもない場合: 解決したワークスペースは
//     設定ファイルからそのまま来たものなので、`tools sync`と同じく確認します。標準入力が
//     端末でなければ、質問せずに失敗します。パイプで渡した値を答えとして読まないため
//     です。
func resolveEnvTarget(cmdName string, useCommon, forWrite, requireSecure bool) (target envTarget, proceed bool, err error) {
	envDir, err := envDirFunc()
	if err != nil {
		return envTarget{}, false, err
	}
	if useCommon {
		// _common.env needs no workspace; a workspace option given with it would be
		// silently ignored, so it is refused instead.
		// _common.envにはワークスペースが要らない。一緒に指定されたワークスペースの指定は
		// 黙って無視されてしまうので、代わりに拒否する。
		if flagEnvWorkspace != "" || flagEnvWorkspaceRoot != "" || cfgFile != "" {
			return envTarget{}, false, fmt.Errorf("--common cannot be combined with --workspace, --workspace-root or --config")
		}
		return envTarget{envDir: envDir, fileName: hosttools.CommonEnvFileName}, true, nil
	}

	resolvedConfig, err := resolveConfigFile(cfgFile, flagEnvWorkspace, cmdName)
	if err != nil {
		return envTarget{}, false, err
	}
	cfg, err := config.Load(resolvedConfig)
	if err != nil {
		return envTarget{}, false, fmt.Errorf("failed to load config: %w", err)
	}
	if requireSecure {
		if !cfg.HostAccess.HostTools.Enabled {
			return envTarget{}, false, fmt.Errorf("host_tools is not enabled in configuration, so the values would never be passed to any tool")
		}
		if !cfg.HostAccess.HostTools.IsSecureMode() {
			return envTarget{}, false, fmt.Errorf("host_tools.approved_dir is not configured (legacy mode); env file values are passed only to approved tools, so they would never be used")
		}
	}

	workspace, err := resolveHostToolsWorkspace(cfg, flagEnvWorkspace, flagEnvWorkspaceRoot)
	if err != nil {
		return envTarget{}, false, err
	}
	if forWrite && flagEnvWorkspace == "" && flagEnvWorkspaceRoot == "" {
		if !envStdinIsTerminal() {
			return envTarget{}, false, fmt.Errorf("the workspace (%s) came from the config file and needs confirmation, but stdin is not a terminal; pass --workspace or --workspace-root to choose it explicitly", workspace)
		}
		if !confirmWorkspaceRoot(workspace) {
			fmt.Println("Aborted.")
			return envTarget{}, false, nil
		}
		return envTarget{envDir: envDir, fileName: hosttools.ProjectEnvFileName(workspace), workspace: workspace, confirmed: true}, true, nil
	}
	return envTarget{envDir: envDir, fileName: hosttools.ProjectEnvFileName(workspace), workspace: workspace}, true, nil
}

// readEnvValue reads the value for `env set`: from the terminal with echo
// turned off, or from piped stdin. For piped input one trailing newline ("\n"
// or "\r\n") is removed; a value spanning several lines is refused by
// hosttools.SetEnvVar.
// readEnvValueは、`env set`の値を読みます。端末なら表示を止めて読み、そうでなければ
// パイプの標準入力から読みます。パイプの入力では、末尾の改行（"\n"か"\r\n"）を1つだけ
// 取り除きます。複数行にわたる値は、hosttools.SetEnvVarが拒否します。
func readEnvValue(name string) (string, error) {
	if envStdinIsTerminal() {
		return envReadSecret(fmt.Sprintf("Value for %s: ", name))
	}
	data, err := io.ReadAll(envStdin)
	if err != nil {
		return "", fmt.Errorf("cannot read the value from stdin: %w", err)
	}
	value := string(data)
	if v, ok := strings.CutSuffix(value, "\n"); ok {
		value = strings.TrimSuffix(v, "\r")
	}
	return value, nil
}

// runEnvSet implements `hostmcp env set NAME`.
// runEnvSetは`hostmcp env set NAME`を実装します。
func runEnvSet(cmd *cobra.Command, args []string) error {
	if err := refuseInContainer(); err != nil {
		return err
	}
	name := args[0]
	target, proceed, err := resolveEnvTarget("env set", flagEnvCommon, true, true)
	if err != nil || !proceed {
		return err
	}
	// Show where the value will go before asking for it, so a wrong workspace
	// (e.g. `--workspace .` run from another directory) can be noticed before
	// the secret is typed, rather than after it has been written.
	// 値を聞く前に保存先を表示する。間違ったワークスペース（別のフォルダで実行した
	// `--workspace .` など）に、秘密の値を書き込んだあとではなく、入力する前に気づける
	// ようにするため。
	printEnvTarget(target)
	fmt.Printf("Saving %s to %s\n", name, target.path())
	value, err := readEnvValue(name)
	if err != nil {
		return err
	}
	// An empty value is refused so that pressing Enter alone, or piping
	// nothing, does not overwrite an existing value by mistake.
	// 空の値は拒否する。Enterだけを押したり、何もパイプで渡さなかったりして、既存の値を
	// 誤って上書きしないようにするため。
	if value == "" {
		return fmt.Errorf("the value is empty; to remove %s use `hostmcp env unset`, and to store an empty value edit the file directly", name)
	}
	path, err := hosttools.SetEnvVar(target.envDir, target.fileName, name, value)
	if err != nil {
		return err
	}
	fmt.Printf("Saved %s to %s\n", name, path)
	return nil
}

// runEnvUnset implements `hostmcp env unset NAME`.
// runEnvUnsetは`hostmcp env unset NAME`を実装します。
func runEnvUnset(cmd *cobra.Command, args []string) error {
	if err := refuseInContainer(); err != nil {
		return err
	}
	name := args[0]
	target, proceed, err := resolveEnvTarget("env unset", flagEnvCommon, true, false)
	if err != nil || !proceed {
		return err
	}
	removed, err := hosttools.UnsetEnvVar(target.envDir, target.fileName, name)
	if err != nil {
		return err
	}
	printEnvTarget(target)
	path := target.path()
	if removed {
		fmt.Printf("Removed %s from %s\n", name, path)
	} else {
		fmt.Printf("%s is not set in %s\n", name, path)
	}
	return nil
}

// runEnvList implements `hostmcp env list`: the workspace, then for the
// workspace's file and _common.env, the path and the variable names. Values
// are never shown. Nothing is written, so no confirmation is asked.
// runEnvListは`hostmcp env list`を実装します。ワークスペースを表示し、ワークスペースの
// ファイルと_common.envのそれぞれについて、パスと変数名を表示します。値は決して表示
// しません。何も書き込まないので、確認はしません。
func runEnvList(cmd *cobra.Command, args []string) error {
	if err := refuseInContainer(); err != nil {
		return err
	}
	target, _, err := resolveEnvTarget("env list", false, false, false)
	if err != nil {
		return err
	}
	printEnvTarget(target)
	for _, fileName := range []string{target.fileName, hosttools.CommonEnvFileName} {
		path := filepath.Join(target.envDir, fileName)
		names, found, err := hosttools.ListEnvNames(target.envDir, fileName)
		switch {
		case err != nil:
			fmt.Printf("\n%s\n  (error: %v)\n", path, err)
		case !found:
			fmt.Printf("\n%s\n  (no file)\n", path)
		case len(names) == 0:
			fmt.Printf("\n%s\n  (no variables)\n", path)
		default:
			fmt.Printf("\n%s\n", path)
			for _, n := range names {
				fmt.Printf("  %s\n", n)
			}
		}
	}
	return nil
}

// printEnvTarget prints the workspace a command uses. Nothing is printed for
// _common.env, or when the confirmation question already showed it.
// printEnvTargetは、コマンドが使うワークスペースを表示します。_common.envの場合と、
// 確認の質問ですでに表示した場合は、何も表示しません。
func printEnvTarget(target envTarget) {
	if target.workspace != "" && !target.confirmed {
		fmt.Printf("Workspace: %s\n", target.workspace)
	}
}
