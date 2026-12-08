package hosttools

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// Verifies that any one-line value saved with SetEnvVar reads back unchanged
// through the strict parser used for passing values to tools.
// SetEnvVarで保存した1行の値は、ツールに値を渡すための厳しい読み込みで読み戻すと、
// どれも元に戻ることを検証します。
func TestSetEnvVar_RoundTrip(t *testing.T) {
	values := []string{
		"",
		"plain",
		`"`,
		`""`,
		`'abc'`,
		`"double-quoted"`,
		"  leading and trailing spaces  ",
		"has # hash",
		"a=b=c",
		"tab\tinside",
		"carriage\rreturn inside",
		"日本語の値",
		strings.Repeat("x", 100*1024),
	}
	for i, value := range values {
		envDir := t.TempDir()
		if _, err := SetEnvVar(envDir, "test.env", "NAME", value); err != nil {
			t.Fatalf("case %d: SetEnvVar error: %v", i, err)
		}
		data, err := os.ReadFile(filepath.Join(envDir, "test.env"))
		if err != nil {
			t.Fatal(err)
		}
		vars, err := parseEnvStrict(data, "test.env")
		if err != nil {
			t.Fatalf("case %d: saved file does not parse: %v", i, err)
		}
		// Verify the value reads back exactly.
		// 値がそのまま読み戻せることを確認する。
		if len(vars) != 1 || vars[0].Value != value {
			t.Errorf("case %d: round trip changed the value: got %#v, want %q", i, vars, value)
		}
	}
}

// Verifies the permissions of a newly created env directory (0700) and file
// (0600).
// 新しく作ったenvフォルダ（0700）とファイル（0600）の権限を検証します。
func TestSetEnvVar_Permissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	envDir := filepath.Join(t.TempDir(), "env")
	path, err := SetEnvVar(envDir, "test.env", "NAME", "value")
	if err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(envDir)
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 || fileInfo.Mode().Perm() != 0o600 {
		t.Errorf("dir perm = %o, file perm = %o; want 700 and 600", dirInfo.Mode().Perm(), fileInfo.Mode().Perm())
	}
}

// Verifies that SetEnvVar replaces the file with rename instead of rewriting
// it in place: a reader that opened the file before keeps seeing the complete
// old content, so a tool reading the file at that moment never sees a
// half-written file. Skipped on Windows, where an open file cannot be
// replaced by rename.
// SetEnvVarが、その場で書き直すのではなくrenameでファイルを置き換えることを検証します:
// 先にファイルを開いていた読み手は、古い内容をそのまま全部読めるので、その瞬間に
// ファイルを読むツールが書きかけのファイルを見ることはありません。開いているファイルを
// renameで置き換えられないWindowsでは飛ばします。
func TestSetEnvVar_ReplacesWithRename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be replaced by rename on Windows")
	}
	envDir := t.TempDir()
	old := "OLD=old-content-value\n"
	path := writeEnvFile(t, envDir, "test.env", old)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if _, err := SetEnvVar(envDir, "test.env", "NEW", "new-value"); err != nil {
		t.Fatal(err)
	}
	// Verify the reader that opened the file first still reads the old content.
	// 先に開いていた読み手が、まだ古い内容を読めることを確認する。
	data := make([]byte, 100)
	n, _ := f.Read(data)
	if string(data[:n]) != old {
		t.Errorf("open reader saw %q, want the old content %q", data[:n], old)
	}
}

// Verifies that setting an existing name replaces that line in place (dropping
// "export"), keeping the other lines, comments and order, and that a new name
// is appended.
// 既存の名前を設定すると、その行をその場で置き換え（「export」は外れる）、ほかの行・
// コメント・順番は残ること、新しい名前は末尾に足されることを検証します。
func TestSetEnvVar_ReplacesInPlace(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, "test.env", "# header\nFIRST=1\nexport TARGET=old\n# note\nLAST=3\n")

	if _, err := SetEnvVar(envDir, "test.env", "TARGET", "new"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetEnvVar(envDir, "test.env", "ADDED", "4"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(envDir, "test.env"))
	want := "# header\nFIRST=1\nTARGET=\"new\"\n# note\nLAST=3\nADDED=\"4\"\n"
	if string(data) != want {
		t.Errorf("file content mismatch\n got: %q\nwant: %q", data, want)
	}
}

// Verifies that UnsetEnvVar removes only the named line and keeps the rest,
// and reports whether the name was present.
// UnsetEnvVarが、指定した名前の行だけを消してほかは残し、名前があったかどうかを返すことを
// 検証します。
func TestUnsetEnvVar(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, "test.env", "# header\nKEEP=1\nREMOVE=2\n# note\n")

	removed, err := UnsetEnvVar(envDir, "test.env", "REMOVE")
	if err != nil || !removed {
		t.Fatalf("UnsetEnvVar = %v, %v; want true, nil", removed, err)
	}
	data, _ := os.ReadFile(filepath.Join(envDir, "test.env"))
	if string(data) != "# header\nKEEP=1\n# note\n" {
		t.Errorf("file content after unset: %q", data)
	}

	// Removing a name that is not there is not an error.
	// ない名前を消してもエラーにはならない。
	removed, err = UnsetEnvVar(envDir, "test.env", "MISSING")
	if err != nil || removed {
		t.Errorf("UnsetEnvVar(missing) = %v, %v; want false, nil", removed, err)
	}
	// Neither is a missing file.
	// ファイルがなくてもエラーにはならない。
	removed, err = UnsetEnvVar(envDir, "none.env", "X")
	if err != nil || removed {
		t.Errorf("UnsetEnvVar(no file) = %v, %v; want false, nil", removed, err)
	}
}

// Verifies the input checks: an invalid name or a value containing a newline
// is refused, and a file with a format error is not modified by set or unset.
// 入力の確認を検証します: 正しくない名前や改行を含む値は拒否し、書式に誤りのある
// ファイルはsetでもunsetでも変更しないこと。
func TestSetEnvVar_Refusals(t *testing.T) {
	envDir := t.TempDir()
	if _, err := SetEnvVar(envDir, "test.env", "BAD NAME", "v"); err == nil {
		t.Error("expected an error for an invalid name")
	}
	if _, err := SetEnvVar(envDir, "test.env", "NAME", "line1\nline2"); err == nil {
		t.Error("expected an error for a value with a newline")
	}

	broken := "GOOD=1\nbroken line\n"
	path := writeEnvFile(t, envDir, "broken.env", broken)
	if _, err := SetEnvVar(envDir, "broken.env", "NEW", "v"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("set on a broken file should fail with the line number, got %v", err)
	}
	if _, err := UnsetEnvVar(envDir, "broken.env", "GOOD"); err == nil {
		t.Error("unset on a broken file should fail")
	}
	// Verify the broken file was left untouched.
	// 誤りのあるファイルが変更されていないことを確認する。
	if data, _ := os.ReadFile(path); string(data) != broken {
		t.Errorf("broken file was modified: %q", data)
	}
}

// Verifies that ListEnvNames returns names only, in file order, and reports a
// missing file without error.
// ListEnvNamesが、名前だけをファイルの順番で返し、ファイルがない場合はエラーなしで
// それを知らせることを検証します。
func TestListEnvNames(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, "test.env", "# c\nB=secret-b\nexport A=secret-a\n")

	names, found, err := ListEnvNames(envDir, "test.env")
	if err != nil || !found || !reflect.DeepEqual(names, []string{"B", "A"}) {
		t.Errorf("ListEnvNames = %v, %v, %v", names, found, err)
	}
	names, found, err = ListEnvNames(envDir, "none.env")
	if err != nil || found || len(names) != 0 {
		t.Errorf("ListEnvNames(no file) = %v, %v, %v", names, found, err)
	}
}
