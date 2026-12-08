package hosttools

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// writeEnvFile writes content to name inside dir with permission 0600 and
// fails the test on error.
// writeEnvFileは、dirの中のnameにcontentを権限0600で書き込みます。失敗したらテストを
// 失敗させます。
func writeEnvFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// Verifies that the strict parser (used for the values passed to tools)
// accepts every documented form and returns the values exactly as written.
// 厳しい読み込み（ツールに渡す値に使う）が、仕様にあるすべての書き方を受け付け、
// 書かれたとおりの値を返すことを検証します。
func TestParseEnvStrict_AcceptedForms(t *testing.T) {
	content := "\xEF\xBB\xBF# comment line\r\n" +
		"\n" +
		"PLAIN=value1\r\n" +
		"  export EXPORTED=value2  \n" +
		"DOUBLE=\"quoted value\"\n" +
		"SINGLE='single'\n" +
		"HASH=abc#def\n" +
		"EQUALS=a=b=c\n" +
		"EMPTY=\n" +
		"INNER_QUOTE=\"a\"b\"\n" +
		"LONE_QUOTE=\"\n" +
		"MIXED='abc\"\n"

	vars, err := parseEnvStrict([]byte(content), "~/.hostmcp/env/test.env")
	if err != nil {
		t.Fatalf("parseEnvStrict returned error: %v", err)
	}

	want := []EnvVar{
		{"PLAIN", "value1"},
		{"EXPORTED", "value2"},
		{"DOUBLE", "quoted value"},
		{"SINGLE", "single"},
		{"HASH", "abc#def"},
		{"EQUALS", "a=b=c"},
		{"EMPTY", ""},
		// Only the outermost pair of quotes is removed.
		// 外側の1組の引用符だけを外す。
		{"INNER_QUOTE", "a\"b"},
		// A single quote character is not a pair, so it stays.
		// 引用符1文字だけは組にならないので、そのまま残る。
		{"LONE_QUOTE", "\""},
		// Different quote characters at the ends are not a pair.
		// 両端の引用符の種類が違えば、組にならない。
		{"MIXED", "'abc\""},
	}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("parseEnvStrict mismatch\n got: %#v\nwant: %#v", vars, want)
	}
}

// Verifies that a value longer than bufio.Scanner's default 64KB line limit
// is read in full.
// bufio.Scannerの既定の上限（1行64KB）より長い値も、すべて読めることを検証します。
func TestParseEnvStrict_LongValue(t *testing.T) {
	long := strings.Repeat("x", 100*1024)
	vars, err := parseEnvStrict([]byte("LONG="+long+"\n"), "~/.hostmcp/env/test.env")
	if err != nil {
		t.Fatalf("parseEnvStrict returned error: %v", err)
	}
	// Verify the whole value was read.
	// 値がすべて読めたことを確認する。
	if len(vars) != 1 || vars[0].Value != long {
		t.Fatalf("long value was not read in full (got %d vars)", len(vars))
	}
}

// Verifies that each invalid line makes the strict parser fail with the
// display path and the line number, and that the error never contains the
// line's content (which may hold a secret) or the variable name.
// 誤りのある行では、厳しい読み込みが表示用のパスと行番号つきのエラーになり、エラーに
// 行の内容（秘密の値を含みうる）や変数の名前が含まれないことを検証します。
func TestParseEnvStrict_Errors(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantLine string
	}{
		{"missing equals", "GOOD=1\nsk-secret-pasted-value\n", "line 2"},
		{"space before equals", "SECRET_NAME = secret-value-123\n", "line 1"},
		{"invalid name", "1BAD=secret-value-123\n", "line 1"},
		{"invalid name char", "BAD-NAME=secret-value-123\n", "line 1"},
		{"duplicate", "SECRET_NAME=first-value-1\nOTHER=x\nSECRET_NAME=second-value-2\n", "line 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseEnvStrict([]byte(tt.content), "~/.hostmcp/env/test.env")
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			msg := err.Error()
			// Verify the error names the file by its display path and the line.
			// エラーが、表示用のパスと行番号でファイルを示していることを確認する。
			if !strings.Contains(msg, "~/.hostmcp/env/test.env") || !strings.Contains(msg, tt.wantLine) {
				t.Errorf("error should contain the display path and %q, got: %s", tt.wantLine, msg)
			}
			// Verify no value or variable name leaks into the error.
			// 値や変数の名前がエラーに出ていないことを確認する。
			for _, secret := range []string{"secret", "SECRET_NAME", "first-value", "second-value"} {
				if strings.Contains(msg, secret) {
					t.Errorf("error must not contain %q, got: %s", secret, msg)
				}
			}
		})
	}
}

// Verifies that a variable defined in both _common.env and the project file
// is not an error: the project file wins. Also verifies the merged order and
// that a missing file is simply skipped.
// _common.envとプロジェクトのファイルの両方にある変数はエラーにならず、プロジェクト側が
// 優先されることを検証します。まとめた後の順番と、ないファイルは飛ばすことも検証します。
func TestLoadToolEnv_Precedence(t *testing.T) {
	envDir := t.TempDir()
	workspace := "/some/workspace"
	writeEnvFile(t, envDir, CommonEnvFileName, "SHARED=from-common\nCOMMON_ONLY=c\n")
	writeEnvFile(t, envDir, ProjectEnvFileName(workspace), "SHARED=from-project\nPROJECT_ONLY=p\n")

	l := newEnvLoader(envDir)
	vars, err := l.load(workspace)
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	want := []EnvVar{
		{"SHARED", "from-project"},
		{"COMMON_ONLY", "c"},
		{"PROJECT_ONLY", "p"},
	}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("load mismatch\n got: %#v\nwant: %#v", vars, want)
	}

	// With no files at all, nothing is added and there is no error.
	// ファイルが1つもなければ、何も足さず、エラーにもしない。
	vars, err = newEnvLoader(t.TempDir()).load(workspace)
	if err != nil || len(vars) != 0 {
		t.Errorf("expected no vars and no error without files, got %v, %v", vars, err)
	}
}

// Verifies that a format error in _common.env stops the load, since that file
// is read for every workspace.
// _common.envに書式の誤りがあると、読み込みが止まることを検証します。このファイルは
// すべてのワークスペースで読まれます。
func TestLoadToolEnv_CommonErrorStops(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, CommonEnvFileName, "broken line\n")
	_, err := newEnvLoader(envDir).load("/some/workspace")
	if err == nil || !strings.Contains(err.Error(), "~/.hostmcp/env/_common.env") {
		t.Fatalf("expected an error naming _common.env, got %v", err)
	}
}

// Verifies that a file that exists but cannot be read stops the load, and
// that the error contains only the display path and the reason, never the
// absolute path of the real directory.
// 存在するのに読めないファイルでは読み込みが止まり、エラーには表示用のパスと理由だけが
// 出て、実際のフォルダの絶対パスは出ないことを検証します。
func TestLoadToolEnv_UnreadableFiles(t *testing.T) {
	workspace := "/some/workspace"
	projectFile := ProjectEnvFileName(workspace)

	tests := []struct {
		name       string
		setup      func(t *testing.T, envDir string)
		wantReason string
	}{
		{
			name: "directory",
			setup: func(t *testing.T, envDir string) {
				if err := os.Mkdir(filepath.Join(envDir, projectFile), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			wantReason: "is a directory",
		},
		{
			name: "dangling symlink",
			setup: func(t *testing.T, envDir string) {
				if err := os.Symlink(filepath.Join(envDir, "missing-target"), filepath.Join(envDir, projectFile)); err != nil {
					t.Fatal(err)
				}
			},
			wantReason: "symbolic link target does not exist",
		},
		{
			name: "symlink loop",
			setup: func(t *testing.T, envDir string) {
				if err := os.Symlink(filepath.Join(envDir, projectFile), filepath.Join(envDir, projectFile)); err != nil {
					t.Fatal(err)
				}
			},
			wantReason: "too many levels of symbolic links",
		},
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		tests = append(tests, struct {
			name       string
			setup      func(t *testing.T, envDir string)
			wantReason string
		}{
			name: "permission denied",
			setup: func(t *testing.T, envDir string) {
				path := writeEnvFile(t, envDir, projectFile, "A=1\n")
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			},
			wantReason: "permission denied",
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envDir := t.TempDir()
			tt.setup(t, envDir)
			_, err := newEnvLoader(envDir).load(workspace)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			msg := err.Error()
			// Verify the display path and the reason are present.
			// 表示用のパスと理由が含まれていることを確認する。
			if !strings.Contains(msg, "~/.hostmcp/env/"+projectFile) || !strings.Contains(msg, tt.wantReason) {
				t.Errorf("error should contain the display path and %q, got: %s", tt.wantReason, msg)
			}
			// Verify the real absolute path does not leak.
			// 実際の絶対パスが出ていないことを確認する。
			if strings.Contains(msg, envDir) {
				t.Errorf("error must not contain the real path %q, got: %s", envDir, msg)
			}
		})
	}
}

// Verifies that when the env directory itself is a dangling symbolic link,
// loading fails instead of silently passing nothing.
// envフォルダ自体がリンク先のないシンボリックリンクのとき、黙って何も渡さないのではなく、
// 読み込みがエラーになることを検証します。
func TestLoadToolEnv_DanglingEnvDir(t *testing.T) {
	base := t.TempDir()
	envDir := filepath.Join(base, "env")
	if err := os.Symlink(filepath.Join(base, "missing-target"), envDir); err != nil {
		t.Fatal(err)
	}
	_, err := newEnvLoader(envDir).load("/some/workspace")
	if err == nil || !strings.Contains(err.Error(), "~/.hostmcp/env") || strings.Contains(err.Error(), base) {
		t.Fatalf("expected an error with the display path only, got %v", err)
	}
}

// Verifies that a regular file appearing between the failed read and the
// Lstat (a concurrent `env set` creating it) is treated as "not there yet"
// rather than as a dangling link.
// 読み込みの失敗とLstatの間にふつうのファイルが現れた場合（同時に`env set`が作った
// 場合）、リンク先のないリンクではなく「まだない」として扱うことを検証します。
func TestReadEnvFile_CreatedDuringCheck(t *testing.T) {
	envDir := t.TempDir()
	path := filepath.Join(envDir, "x.env")
	// Simulate the race: the read reports "not exist", then the file appears.
	// 競合を再現する: 読み込みが「存在しない」を返し、そのあとでファイルが現れる。
	readFile := func(string) ([]byte, error) {
		writeEnvFile(t, envDir, "x.env", "A=1\n")
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
	}
	data, found, err := readEnvFileWith(readFile, envDir, "x.env")
	if err != nil || found || data != nil {
		t.Fatalf("expected not found without error, got data=%q found=%v err=%v", data, found, err)
	}
}

// Verifies that a loose file permission is warned about only once per file,
// even when loaded repeatedly, and warned again after being fixed and loosened.
// 緩い権限のファイルについて、何度読んでも警告は1回だけで、直したあとにまた緩くなったら
// もう一度警告することを検証します。
func TestEnvLoader_LoosePermissionWarnedOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	envDir := t.TempDir()
	path := writeEnvFile(t, envDir, CommonEnvFileName, "A=1\n")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	l := newEnvLoader(envDir)
	var warned []string
	l.warn = func(display string) { warned = append(warned, display) }

	for i := 0; i < 3; i++ {
		if _, err := l.load("/some/workspace"); err != nil {
			t.Fatal(err)
		}
	}
	// Verify one warning for three loads.
	// 3回読んで警告が1回であることを確認する。
	if len(warned) != 1 {
		t.Fatalf("expected 1 warning, got %d: %v", len(warned), warned)
	}

	// Fix the permission, load, then loosen it again.
	// 権限を直して読み、もう一度緩くする。
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.load("/some/workspace"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := l.load("/some/workspace"); err != nil {
		t.Fatal(err)
	}
	// Verify a second warning after loosening again.
	// また緩くしたあとに、2回目の警告が出ることを確認する。
	if len(warned) != 2 {
		t.Fatalf("expected 2 warnings after re-loosening, got %d: %v", len(warned), warned)
	}
}

// Verifies that the lenient parser (used only for masking) extracts candidate
// values from lines the strict parser would reject or ignore, normalizes them,
// and skips plain comments.
// 緩い読み込み（マスクだけに使う）が、厳しい読み込みならエラーか無視になる行からも
// 候補を取り出して整え、ふつうのコメントは飛ばすことを検証します。
func TestParseEnvLenient(t *testing.T) {
	content := "\xEF\xBB\xBFNORMAL=normal-value\r\n" +
		"SPACED = spaced-value\n" +
		"QUOTED_SPACED = \"quoted-spaced\"\n" +
		"export EXPORTED=exported-value\n" +
		"# OLD_KEY=commented-old-key\n" +
		"#export OLD2 = \"commented-old-2\"\n" +
		"# just a plain comment\n" +
		"sk-pasted-without-name\n" +
		"DUP=dup-first\n" +
		"DUP=dup-second\n" +
		"INNER=\"  keep inner  \"\n" +
		"\n"

	got := parseEnvLenient([]byte(content))
	// For each NAME=VALUE line (all values here are 8 bytes or longer): the
	// value, the line as written (without "#" and "export "), and NAME=VALUE as
	// env prints it when that differs. Names are not candidates here.
	// NAME=VALUEの各行について（ここの値はどれも8バイト以上）: 値、書かれたとおりの行
	// （「#」と「export 」を除いたもの）、それと違う場合はenvが表示する形のNAME=VALUE。
	// ここでは名前は候補にならない。
	want := []string{
		"normal-value", "NORMAL=normal-value",
		"spaced-value", "SPACED = spaced-value", "SPACED=spaced-value",
		"quoted-spaced", "QUOTED_SPACED = \"quoted-spaced\"", "QUOTED_SPACED=quoted-spaced",
		"exported-value", "EXPORTED=exported-value",
		"commented-old-key", "OLD_KEY=commented-old-key",
		"commented-old-2", "OLD2 = \"commented-old-2\"", "OLD2=commented-old-2",
		"sk-pasted-without-name",
		"dup-first", "DUP=dup-first",
		"dup-second", "DUP=dup-second",
		"  keep inner  ", "INNER=\"  keep inner  \"", "INNER=  keep inner  ",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseEnvLenient mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

// Verifies that a value pasted without a name is masked even when it contains
// "=" so that the line looks like NAME=VALUE (e.g. padded Base64 or Base32,
// which the strict parser accepts as a variable whose name is the secret).
// The whole line is a candidate, and the name is too when pastedValueName
// says it looks like a pasted value: always when the value is only "=", and
// for an empty value when the name has no "_" and contains a lowercase letter
// or a digit, or has a "_" and contains both. Ordinary variables, including
// empty ones such as PYTHONUNBUFFERED= or no_proxy=, keep their names and
// assignments visible.
// 名前を付けずに貼った値が「=」を含み、行が NAME=VALUE のように見える場合（例:
// パディング付きのBase64やBase32。厳しい読み込みは、秘密の値が名前になった変数として
// 受け付ける）でも、伏せられることを検証します。行全体が候補になり、pastedValueNameが
// 貼った値に見えると判断した場合は名前も候補になります: 値が「=」だけなら常に、値が
// 空なら、名前が「_」を含まず小文字か数字を含む場合か、「_」を含み両方を含む場合です。
// ふつうの変数は、PYTHONUNBUFFERED= や no_proxy= のような空のものも含めて、名前も代入も
// 見えたままです。
func TestParseEnvLenient_PastedValueWithEquals(t *testing.T) {
	const two = "QWxhZGRpbjpvcGVuU2VzYW1lMTIzNDU2" // followed by "=="
	const one = "QWxhZGRpbjpvcGVuU2VzYW1lMTIzNDU"  // followed by "="
	const cmt = "Q29tbWVudGVkT3V0QmFzZTY0VmFsdWVz" // commented out, followed by "=="
	const nodigit = "abcdEFGHijklMNOPqrstUVWX"     // followed by "="; letters only
	// Each pasted secret is parsed on its own, so another line's candidate (two
	// and one share a prefix) cannot hide it.
	// 貼った秘密の値はそれぞれ単独で読むので、ほかの行の候補（twoとoneは先頭が同じ）で
	// 隠れることはない。
	candidatesFor := map[string][]string{
		two:     parseEnvLenient([]byte(two + "==\n")),
		one:     parseEnvLenient([]byte(one + "=\n")),
		cmt:     parseEnvLenient([]byte("# " + cmt + "==\n")),
		nodigit: parseEnvLenient([]byte(nodigit + "=\n")),
	}
	candidates := parseEnvLenient([]byte("OPENAI_API_KEY=sk-ordinary-value\n"))

	// Each output form, with the secret it shows.
	// 出力の形と、それが示す秘密の値。
	outputs := []struct{ out, secret string }{
		{two + "==", two},                     // env, or cat of the file
		{"declare -x " + two + "=\"=\"", two}, // bash export -p
		{"'" + two + "': '='", two},           // Python os.environ
		{two, two},                            // env | cut -d= -f1
		{one + "=", one},                      // env with one padding character
		{"declare -x " + one + "=\"\"", one},  // export -p with an empty value
		{cmt + "==", cmt},                     // cat of the commented-out line
		// No digit and an empty value: masked only because of the lowercase letters.
		// 数字がなく値が空: 小文字を含むことだけで伏せられる。
		{"declare -x " + nodigit + "=\"\"", nodigit},
		{nodigit, nodigit},
	}
	for _, o := range outputs {
		masked := MaskEnvValues("before "+o.out+" after", candidatesFor[o.secret], "[X]")
		// Verify no 5-character piece of the pasted secret remains.
		// 貼った秘密の値の5文字の断片が残っていないことを確認する。
		for k := 0; k+5 <= len(o.secret); k++ {
			if strings.Contains(masked, o.secret[k:k+5]) {
				t.Errorf("output %q was not fully masked: %q", o.out, masked)
				break
			}
		}
	}

	// Base32 values (upper case and digits 2-7, padded to a multiple of 8)
	// pasted without a name. Each is parsed on its own, so no other line's
	// candidate can hide it, and no 5-character piece of it may remain:
	//   - 4 or 3 padding characters: the value is only "=", so the name is a
	//     candidate whatever its case (the one without digits relies on this).
	//   - 1 padding character: the value is empty, so the name is a candidate
	//     only because it has digits and no "_".
	// 名前なしで貼ったBase32の値（大文字と数字2〜7、8の倍数の長さにパディング）。それぞれ
	// 単独で読むので、ほかの行の候補で隠れることはなく、5文字の断片も残ってはならない:
	//   - パディング4つか3つ: 値が「=」だけなので、大文字・小文字に関係なく名前が候補に
	//     なる（数字を含まないものは、これだけが頼り）。
	//   - パディング1つ: 値が空なので、名前が候補になるのは、数字を含み「_」を含まない
	//     ためだけ。
	for _, tc := range []struct{ secret, padding string }{
		{"JBSWYDPEHPKA", "===="},
		{"KRUGKIDROVUW", "===="},
		{"JBSWY3DPEHPK3", "==="},
		{"JBSWY3DPEHPK3PX", "="},
		{"MZXW6YTBOI2DMNZUGEZDGNBVGY3", "="},
	} {
		candidates := parseEnvLenient([]byte(tc.secret + tc.padding + "\n"))
		for _, out := range []string{"declare -x " + tc.secret + "=\"" + tc.padding[1:] + "\"", "'" + tc.secret + "': ''", tc.secret} {
			masked := MaskEnvValues("x "+out+" y", candidates, "[X]")
			for k := 0; k+5 <= len(tc.secret); k++ {
				if strings.Contains(masked, tc.secret[k:k+5]) {
					t.Errorf("Base32 %s%s: output %q was not fully masked: %q", tc.secret, tc.padding, out, masked)
					break
				}
			}
		}
	}

	// Ordinary variables with short values (under 8 bytes) yield no candidate,
	// so their settings stay visible. Short names are not taken as pasted values
	// either. A pasted value with "=" in the middle has its whole line masked.
	// 値の短い（8バイト未満の）ふつうの変数からは候補が出ないので、設定は見えたまま。
	// 短い名前も貼った値とは見なさない。途中に「=」がある貼った値は、行全体を伏せる。
	shortVars := parseEnvLenient([]byte("DEBUG=true\nPORT=8080\nLOG_LEVEL=info\nPYTHONUNBUFFERED=1\neditor=vim\nGOAMD64=v3\nPORT2=80\n"))
	for _, out := range []string{"DEBUG=true PORT=8080 LOG_LEVEL=info", "environment: PYTHONUNBUFFERED=1 set", "editor=vim GOAMD64=v3 PORT2=80"} {
		if masked := MaskEnvValues(out, shortVars, "[X]"); masked != out {
			t.Errorf("short ordinary value over-masked: %q -> %q", out, masked)
		}
	}
	midEquals := parseEnvLenient([]byte("abcdEFGH12=xyz\n"))
	if masked := MaskEnvValues("abcdEFGH12=xyz", midEquals, "[X]"); masked != "[X]" {
		t.Errorf("pasted value with = in the middle should be masked: %q", masked)
	}

	// Comment sentences are not taken as pasted values: the "name" must consist
	// of Base64 / Base32 characters only.
	// コメントの文は貼った値と見なさない: 「名前」はBase64 / Base32の文字だけでなければ
	// ならない。
	comments := parseEnvLenient([]byte("# TODO: fix this==\n# Usage: hostmcp env set KEY=\n"))
	for _, out := range []string{"TODO: fix this later", "Usage: hostmcp env set KEY"} {
		if masked := MaskEnvValues(out, comments, "[X]"); masked != out {
			t.Errorf("comment sentence over-masked: %q -> %q", out, masked)
		}
	}
	plusSlash := parseEnvLenient([]byte("ab+/cdEF12==\n"))
	if masked := MaskEnvValues("ab+/cdEF12", plusSlash, "[X]"); masked != "[X]" {
		t.Errorf("Base64 with + and / should be masked: %q", masked)
	}

	// Ordinary empty variables yield no candidate at all, so neither their names
	// nor other assignments to them are masked.
	// ふつうの空の変数からは候補が出ないので、名前も、その変数へのほかの代入も伏せない。
	emptyVars := parseEnvLenient([]byte("PYTHONUNBUFFERED=\nno_proxy=\nhttp_proxy=\nNODE_OPTIONS=\n"))
	for _, out := range []string{"PYTHONUNBUFFERED=1", "no_proxy=localhost", "NODE_OPTIONS=--max-old-space-size=4096", "see http_proxy docs"} {
		if masked := MaskEnvValues(out, emptyVars, "[X]"); masked != out {
			t.Errorf("ordinary empty variable over-masked: %q -> %q", out, masked)
		}
	}

	// Ordinary empty variables keep their names visible: no digit, or a "_".
	// ふつうの空の変数の名前は見えたまま: 数字がないか、「_」を含むため。
	ordinary := parseEnvLenient([]byte("PYTHONDONTWRITEBYTECODE=\nPYTHONUNBUFFERED=\nFLAG=\nDEBUG_MODE=\n"))
	for _, name := range []string{"PYTHONDONTWRITEBYTECODE", "PYTHONUNBUFFERED", "FLAG", "DEBUG_MODE"} {
		if masked := MaskEnvValues(name+" is set", ordinary, "[X]"); masked != name+" is set" {
			t.Errorf("ordinary name %s should stay visible: %q", name, masked)
		}
	}

	// The ordinary name stays visible; its value is masked.
	// ふつうの名前は見えたままで、値は伏せられる。
	masked := MaskEnvValues("OPENAI_API_KEY is set; value sk-ordinary-value", candidates, "[X]")
	if masked != "OPENAI_API_KEY is set; value [X]" {
		t.Errorf("ordinary name should stay visible: %q", masked)
	}
}

// Verifies that mask candidates come from every *.env file in the directory
// (other projects included), that unreadable or broken files are skipped
// without error, and that non-.env files are ignored.
// マスクの候補が、フォルダ内のすべての*.envファイル（別のプロジェクトも含む）から
// 取られること、読めないファイルや誤りのあるファイルはエラーにせず扱うこと、.env以外の
// ファイルは無視することを検証します。
func TestEnvMaskCandidates(t *testing.T) {
	envDir := t.TempDir()
	writeEnvFile(t, envDir, CommonEnvFileName, "A=common-value-1\n")
	writeEnvFile(t, envDir, "other-project-12345678.env", "B = other-project-value\r\n")
	writeEnvFile(t, envDir, "notes.txt", "C=not-an-env-file\n")
	if err := os.Mkdir(filepath.Join(envDir, "dir.env"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(envDir, "missing"), filepath.Join(envDir, "dangling.env")); err != nil {
		t.Fatal(err)
	}

	got := EnvMaskCandidates(envDir)
	has := func(v string) bool {
		for _, c := range got {
			if c == v {
				return true
			}
		}
		return false
	}
	// Verify values from both .env files are present.
	// 2つの.envファイルの値が入っていることを確認する。
	if !has("common-value-1") || !has("other-project-value") {
		t.Errorf("missing expected candidates, got %v", got)
	}
	// Verify non-.env files are ignored.
	// .env以外のファイルは無視されることを確認する。
	if has("not-an-env-file") {
		t.Errorf("notes.txt must be ignored, got %v", got)
	}

	// A missing directory yields no candidates and no panic.
	// フォルダがなければ、候補なしで、panicもしない。
	if c := EnvMaskCandidates(filepath.Join(envDir, "nope")); len(c) != 0 {
		t.Errorf("expected no candidates for a missing dir, got %v", c)
	}
}

// Verifies the masking rules: every occurrence is replaced, values shorter
// than 8 bytes are not, overlapping and adjacent values leave no visible
// remainder, and the replacement string is the one given.
// マスクの規則を検証します: すべての出現を置き換えること、8バイト未満の値は置き換えない
// こと、重なる値や接する値で残りが見えないこと、置き換え文字列は渡したものを使うこと。
func TestMaskEnvValues(t *testing.T) {
	tests := []struct {
		name       string
		output     string
		candidates []string
		want       string
	}{
		{
			name:       "all occurrences",
			output:     "a secret-123 b secret-123",
			candidates: []string{"secret-123"},
			want:       "a [X] b [X]",
		},
		{
			name:       "short values are not masked",
			output:     "true 1234567 12345678",
			candidates: []string{"true", "1234567", "12345678"},
			want:       "true 1234567 [X]",
		},
		{
			name:       "overlapping values",
			output:     "x 12345678abcdEFGH5678 y",
			candidates: []string{"12345678abcd", "abcdEFGH5678"},
			want:       "x [X] y",
		},
		{
			name:       "adjacent values",
			output:     "AAAAAAAABBBBBBBB",
			candidates: []string{"AAAAAAAA", "BBBBBBBB"},
			want:       "[X]",
		},
		{
			name:       "value contained in another",
			output:     "long-secret-value and secret-v",
			candidates: []string{"secret-value", "long-secret-value"},
			want:       "[X] and secret-v",
		},
		{
			name:       "repeated characters overlap themselves",
			output:     "aaaaaaaaaa",
			candidates: []string{"aaaaaaaa"},
			want:       "[X]",
		},
		{
			name:       "duplicates and empty",
			output:     "dup-value-1",
			candidates: []string{"dup-value-1", "dup-value-1", ""},
			want:       "[X]",
		},
		{
			name:       "no candidates",
			output:     "unchanged",
			candidates: nil,
			want:       "unchanged",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MaskEnvValues(tt.output, tt.candidates, "[X]")
			if got != tt.want {
				t.Errorf("MaskEnvValues(%q) = %q, want %q", tt.output, got, tt.want)
			}
		})
	}
}

// Verifies which files are read for mask candidates: names containing ".env"
// (editor backups and env set's temp files too), including symbolic links to
// such files; not files with NUL bytes (binary, e.g. vim swap files), files
// over 1 MiB, unreadable files, or directories. Also verifies that a directory
// path containing glob metacharacters such as "[" works.
// マスクの候補として読むファイルを検証します: 名前に".env"を含むもの（エディタの
// バックアップやenv setの一時ファイルも）と、そうしたファイルへのシンボリックリンク。
// NULバイトを含むファイル（vimのswapファイルなどのバイナリ）、1 MiBを超えるファイル、
// 読めないファイル、フォルダは読みません。「[」のようなglobの特殊文字を含むフォルダの
// パスでも動くことも検証します。
func TestEnvMaskCandidates_FileSelection(t *testing.T) {
	envDir := filepath.Join(t.TempDir(), "user[1]")
	if err := os.Mkdir(envDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	linked := writeEnvFile(t, outside, "dotfiles.env", "L=linked-file-value\n")

	writeEnvFile(t, envDir, CommonEnvFileName, "A=current-value-1\n")
	writeEnvFile(t, envDir, "_common.env~", "A=backup-tilde-value\n")
	writeEnvFile(t, envDir, "proj-0123abcd.env.bak", "B=backup-bak-value\n")
	writeEnvFile(t, envDir, ".tmp-_common.env-123", "C=temp-file-value\n")
	writeEnvFile(t, envDir, ".proj.env.swp", "b0VIM\x00\x00 D=binary-swap-value\n")
	writeEnvFile(t, envDir, "big.env", "E=too-big-file-value\n"+strings.Repeat("#\n", 600*1024))
	writeEnvFile(t, envDir, "notes.txt", "F=not-an-env-name\n")
	if err := os.Symlink(linked, filepath.Join(envDir, "linked-0123abcd.env")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		path := writeEnvFile(t, envDir, "noperm.env", "G=unreadable-value\n")
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	}

	got := map[string]bool{}
	for _, c := range EnvMaskCandidates(envDir) {
		got[c] = true
	}
	for _, want := range []string{"current-value-1", "backup-tilde-value", "backup-bak-value", "temp-file-value", "linked-file-value"} {
		if !got[want] {
			t.Errorf("expected candidate %q, got %v", want, got)
		}
	}
	for _, unwanted := range []string{"binary-swap-value", "too-big-file-value", "not-an-env-name", "unreadable-value"} {
		if got[unwanted] {
			t.Errorf("unexpected candidate %q", unwanted)
		}
	}
}
