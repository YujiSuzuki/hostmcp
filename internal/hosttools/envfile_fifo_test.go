//go:build !windows

package hosttools

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// makeFIFO creates a named pipe at path. When the test ends, it opens the pipe
// write-only and non-blocking, then closes it, so any goroutine left blocked
// opening the pipe for reading (if the code under test wrongly tried to read
// it) returns. POSIX defines this open: it succeeds when a reader is waiting,
// and fails at once with ENXIO when there is none (the failure is ignored).
// makeFIFOは、pathに名前付きパイプを作ります。テストの終わりに、パイプを書き込み専用・
// 非ブロックで開いて閉じるので、（テスト対象のコードが誤ってパイプを読もうとして）読む
// ためにパイプを開くところで止まったままのgoroutineも戻ります。この開き方はPOSIXで
// 決まっています: 読み手が待っていれば成功し、いなければENXIOですぐ失敗します（失敗は
// 無視します）。
func makeFIFO(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	t.Cleanup(func() {
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
}

// withinTimeout runs fn and fails the test if it does not return in time.
// withinTimeoutは、fnを実行し、時間内に戻らなければテストを失敗させます。
func withinTimeout(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s did not return: it seems to be blocked reading a FIFO", what)
	}
}

// Verifies that a named pipe in the env directory does not block collecting
// mask candidates (reading a FIFO with no writer would wait forever, and with
// it every host tool and host command response), and that other files are
// still read.
// envフォルダの名前付きパイプがあっても、マスクの候補を集める処理が止まらないこと
// （書き手のいないFIFOを読むといつまでも待ち、ホストツールとホストコマンドの応答も
// 返らなくなる）、ほかのファイルは読まれることを検証します。
func TestEnvMaskCandidates_SkipsFIFO(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, CommonEnvFileName, "A=regular-file-value\n")
	makeFIFO(t, filepath.Join(envDir, "pipe.env"))

	var candidates []string
	withinTimeout(t, "EnvMaskCandidates", func() { candidates = EnvMaskCandidates(envDir) })
	found := false
	for _, c := range candidates {
		if c == "regular-file-value" {
			found = true
		}
	}
	if !found {
		t.Errorf("value of the regular file should still be a candidate, got %v", candidates)
	}
}

// Verifies that a project or common env file that is a named pipe (directly
// or through a symbolic link) makes the load fail at once with "not a regular
// file" instead of blocking before the tool's timeout starts, and that env set
// refuses it the same way.
// プロジェクトか共通の環境変数ファイルが名前付きパイプ（直接か、シンボリックリンク
// 経由）の場合、ツールのタイムアウトが始まる前に止まるのではなく、すぐに「not a regular
// file」で読み込みが失敗すること、env setも同じように拒否することを検証します。
func TestLoadToolEnv_FIFORefused(t *testing.T) {
	for _, viaLink := range []bool{false, true} {
		envDir := t.TempDir()
		target := filepath.Join(envDir, CommonEnvFileName)
		if viaLink {
			fifo := filepath.Join(t.TempDir(), "secret-pipe")
			makeFIFO(t, fifo)
			if err := os.Symlink(fifo, target); err != nil {
				t.Fatal(err)
			}
		} else {
			makeFIFO(t, target)
		}

		var err error
		withinTimeout(t, "load", func() { _, err = newEnvLoader(envDir).load("/some/workspace") })
		if err == nil || !strings.Contains(err.Error(), "not a regular file") || strings.Contains(err.Error(), envDir) {
			t.Errorf("viaLink=%v: expected a 'not a regular file' error without the real path, got %v", viaLink, err)
		}
		withinTimeout(t, "SetEnvVar", func() { _, err = SetEnvVar(envDir, CommonEnvFileName, "NAME", "value") })
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("viaLink=%v: env set should refuse a FIFO, got %v", viaLink, err)
		}
	}
}
