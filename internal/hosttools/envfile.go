package hosttools

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Host tool environment files.
//
// Environment variables for host tools (API keys and the like) can be written
// to files under ~/.hostmcp/env/ on the host OS. That directory is outside the
// workspace, so it is not mounted into the AI's container. The files are read
// again every time a host tool runs, so a change takes effect on the next run
// without restarting `hostmcp serve`.
//
//   - ~/.hostmcp/env/_common.env            used by every workspace
//   - ~/.hostmcp/env/<project-id>.env       used by one workspace (see ProjectID)
//
// Values are passed only to approved tools (see Manager.RunTool). Every value
// found in any of these files is masked in host tool and host command output,
// whether or not it was passed (see EnvMaskCandidates and MaskEnvValues),
// because code running on the host can read the files directly.
//
// ホストツール用の環境変数ファイル。
//
// ホストツールに渡す環境変数（APIキーなど）は、ホストOSの ~/.hostmcp/env/ の下の
// ファイルに書けます。このフォルダはワークスペースの外にあるので、AIのコンテナには
// マウントされません。ファイルはホストツールを実行するたびに読み直すので、変更は
// `hostmcp serve` を再起動しなくても次の実行から反映されます。
//
//   - ~/.hostmcp/env/_common.env            すべてのワークスペースで使う
//   - ~/.hostmcp/env/<プロジェクトID>.env    1つのワークスペースで使う（ProjectID参照）
//
// 値を渡すのは承認済みのツールだけです（Manager.RunTool参照）。これらのファイルにある
// 値はすべて、渡したかどうかに関係なく、ホストツールとホストコマンドの出力でマスク
// します（EnvMaskCandidatesとMaskEnvValues参照）。ホストで動くコードは、ファイルを
// 直接読めるためです。

// CommonEnvFileName is the name of the env file shared by every workspace.
// CommonEnvFileNameは、すべてのワークスペースで共有する環境変数ファイルの名前です。
const CommonEnvFileName = "_common.env"

// envDisplayDir is how the env directory is shown in error messages. Errors
// from running a host tool reach the AI without host path masking, so the
// real absolute path (which contains the user name) is never shown.
// envDisplayDirは、エラーメッセージでのenvフォルダの表し方です。ホストツールの実行で
// 起きたエラーは、ホストパスのマスクを通らずにAIへ届くため、実際の絶対パス（ユーザー名を
// 含む）は決して表示しません。
const envDisplayDir = "~/.hostmcp/env"

// minMaskLength is the shortest value, in bytes, that is masked. Masking very
// short values (such as "1" or "true") would make output unreadable.
// minMaskLengthは、マスクする値の最短のバイト数です。とても短い値（"1"や"true"など）
// までマスクすると、出力が読めなくなるためです。
const minMaskLength = 8

// envNamePattern is the allowed form of a variable name.
// envNamePatternは、変数名として許される形です。
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// EnvVar is one variable read from an env file.
// EnvVarは、環境変数ファイルから読んだ1つの変数です。
type EnvVar struct {
	Name  string
	Value string
}

// DefaultEnvDir returns the absolute path of ~/.hostmcp/env.
// DefaultEnvDirは、~/.hostmcp/env の絶対パスを返します。
func DefaultEnvDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot resolve home directory: %w", err)
	}
	return filepath.Join(home, ".hostmcp", "env"), nil
}

// ProjectEnvFileName returns the env file name for a workspace: the same
// project ID used for the approved tools directory, plus ".env". The ID always
// ends in "-" and 8 hex digits, so it never collides with CommonEnvFileName.
// ProjectEnvFileNameは、ワークスペースの環境変数ファイルの名前を返します。承認済み
// ツールのフォルダと同じプロジェクトIDに".env"を付けたものです。IDの末尾は必ず「-」と
// 16進数8桁なので、CommonEnvFileNameとぶつかることはありません。
func ProjectEnvFileName(workspaceRoot string) string {
	return ProjectID(workspaceRoot) + ".env"
}

// envDisplayPath returns how an env file is named in error messages.
// envDisplayPathは、エラーメッセージでの環境変数ファイルの表し方を返します。
func envDisplayPath(fileName string) string {
	return envDisplayDir + "/" + fileName
}

// splitEnvLines removes a leading UTF-8 byte order mark, splits the content
// into lines on "\n", and removes a trailing "\r" from each line, so files
// with CRLF line endings are read the same way. The whole content is split at
// once rather than with bufio.Scanner, so there is no line length limit.
// splitEnvLinesは、先頭のUTF-8のBOMを外し、内容を"\n"で行に分け、各行の末尾の"\r"を
// 取り除きます。これにより、CRLFの改行のファイルも同じように読めます。bufio.Scannerでは
// なく内容全体を一度に分けるので、1行の長さに上限はありません。
func splitEnvLines(data []byte) []string {
	content := strings.TrimPrefix(string(data), "\xEF\xBB\xBF")
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// unquoteEnvValue removes one pair of matching quotes (" or ') surrounding the
// value, if there is such a pair. Nothing else is interpreted: no escapes, no
// variable expansion. Because only the outermost pair is removed, any one-line
// value written as NAME="value" reads back unchanged.
// unquoteEnvValueは、値を囲む同じ種類の引用符（"か'）の組が1組あれば外します。ほかには
// 何も解釈しません（エスケープも変数の展開もしません）。外側の1組だけを外すので、
// NAME="値" の形で書いた1行の値は、読み戻すと元に戻ります。
func unquoteEnvValue(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// parseEnvStrict reads the variables to pass to tools. Blank lines and lines
// starting with "#" are ignored, and a leading "export " is allowed. Each
// other line must be NAME=VALUE with a valid name and no space before "=".
// A line without "=", an invalid name, or a name defined twice in the same
// file is an error. The error names the file by displayPath and gives the line
// number only: never the line's content (it may hold a secret) or the name
// (names are not shown to the AI either).
// parseEnvStrictは、ツールに渡す変数を読みます。空行と「#」で始まる行は無視し、先頭の
// 「export 」は許します。それ以外の行は、正しい名前で「=」の前に空白のない NAME=VALUE で
// なければなりません。「=」のない行、正しくない名前、同じファイルの中で2回ある名前は
// エラーです。エラーでは、displayPathでファイルを示し、行番号だけを出します。行の内容
// （秘密の値を含みうる）も名前も出しません（名前もAIには見せないため）。
func parseEnvStrict(data []byte, displayPath string) ([]EnvVar, error) {
	entries, _, err := parseEnvStrictEntries(data, displayPath)
	if err != nil {
		return nil, err
	}
	vars := make([]EnvVar, 0, len(entries))
	for _, e := range entries {
		vars = append(vars, e.EnvVar)
	}
	return vars, nil
}

// envEntry is a variable read by the strict parser, with the index of the
// line it came from (so `env set` / `env unset` can rewrite that line).
// envEntryは、厳しい読み込みで読んだ変数と、それがあった行の番号（0始まり）です
// （`env set` / `env unset` がその行を書き換えられるように）。
type envEntry struct {
	EnvVar
	lineIndex int
}

// parseEnvStrictEntries does the work of parseEnvStrict and also returns the
// file's lines (after splitEnvLines) and each variable's line index.
// parseEnvStrictEntriesは、parseEnvStrictの処理を行い、ファイルの行（splitEnvLinesの
// 後のもの）と、各変数の行番号も返します。
func parseEnvStrictEntries(data []byte, displayPath string) ([]envEntry, []string, error) {
	var entries []envEntry
	firstLine := map[string]int{}
	lines := splitEnvLines(data)

	for i, raw := range lines {
		lineNum := i + 1
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimLeft(rest, " \t")
		}

		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, nil, fmt.Errorf("%s: line %d: expected NAME=VALUE", displayPath, lineNum)
		}
		if !envNamePattern.MatchString(name) {
			return nil, nil, fmt.Errorf("%s: line %d: invalid variable name (letters, digits and _ only, not starting with a digit, no space before =)", displayPath, lineNum)
		}
		if prev, dup := firstLine[name]; dup {
			return nil, nil, fmt.Errorf("%s: line %d: the same variable name is already defined on line %d", displayPath, lineNum, prev)
		}
		firstLine[name] = lineNum
		entries = append(entries, envEntry{EnvVar: EnvVar{Name: name, Value: unquoteEnvValue(value)}, lineIndex: i})
	}
	return entries, lines, nil
}

// parseEnvLenient extracts candidate values for masking. It reads more lines
// than parseEnvStrict and never fails, because the goal is to hide anything
// that might be a secret, including from files that contain mistakes.
// Compared with parseEnvStrict it uses the same steps (BOM, "\r", trimming,
// blank lines, "export ", splitting at the first "="), skips the name and
// duplicate checks, trims spaces around the value before removing quotes, and
// also reads two kinds of lines parseEnvStrict ignores or rejects:
//   - a "#" line that contains "=": a key kept as a comment (e.g. an old key)
//   - a non-"#" line without "=": a value pasted without a name
//
// A "#" line without "=" is a plain comment and yields nothing.
//
// For every line that contains "=" (after removing "#" and "export "), the
// candidates are the value and also the whole line. A value pasted without a
// name may itself contain "=" (e.g. padded Base64 "QWxh...NDU2=="); the strict
// parser then accepts it as a variable whose name is the secret, and its
// "value" is only "=" or empty, too short to be masked. The whole line covers
// output in the NAME=VALUE form (env, cat). The name is a candidate too when
// it looks like such a pasted value, so other forms (bash's
// `declare -x NAME="="`, Python's os.environ, a list of names) are covered.
// Which candidates a NAME=VALUE pair yields is decided in one place,
// assignmentCandidates, also used for the values passed to a tool.
//
// parseEnvLenientは、マスクの候補となる値を取り出します。parseEnvStrictより多くの行を
// 読み、失敗することはありません。誤りのあるファイルも含めて、秘密の値かもしれないものを
// 伏せるのが目的だからです。parseEnvStrictと比べると、同じ手順（BOM、"\r"、前後の空白、
// 空行、「export 」、最初の「=」で分ける）を使い、名前と重複の確認を省き、値の前後の
// 空白を取ってから引用符を外します。さらに、parseEnvStrictが無視するかエラーにする
// 2種類の行も読みます:
//   - 「=」を含む「#」の行: コメントにして残したキー（古いキーなど）
//   - 「=」のない「#」以外の行: 名前を付けずに貼った値
//
// 「=」のない「#」の行は、ふつうのコメントなので何も取り出しません。
//
// 「=」を含む行（「#」と「export 」を外したあと）では、値に加えて行全体も候補にします。
// 名前を付けずに貼った値が「=」を含むことがあります（例: パディング付きのBase64
// "QWxh...NDU2=="）。厳しい読み込みは、秘密の値が名前になった変数として受け付け、その
// 「値」は「=」だけか空なので、短すぎてマスクされません。行全体の候補で、NAME=VALUEの
// 形の出力（env、cat）を伏せます。さらに、名前がそうした貼った値に見える場合は、名前も
// 候補にします。これで、ほかの形（bashの `declare -x NAME="="`、Pythonのos.environ、
// 名前の一覧）も伏せられます。NAME=VALUEの組からどの候補を作るかは、1か所
// （assignmentCandidates）で決め、ツールに渡す値にも同じ関数を使います。
func parseEnvLenient(data []byte) []string {
	var values []string
	for _, raw := range splitEnvLines(data) {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			line = strings.TrimSpace(strings.TrimLeft(line, "#"))
			if !strings.Contains(line, "=") {
				continue
			}
		} else if !strings.Contains(line, "=") {
			values = append(values, line)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimLeft(rest, " \t")
		}
		name, rawValue, _ := strings.Cut(line, "=")
		value := unquoteEnvValue(strings.TrimSpace(rawValue))
		values = append(values, assignmentCandidates(strings.TrimSpace(name), value, line)...)
	}
	return values
}

// assignmentCandidates returns the mask candidates for one NAME=VALUE pair.
// It is used both for lines read leniently from the env files (rawLine is the
// line as written, without "#" and "export ") and for the variables passed to
// a tool (rawLine is ""), so the two can never disagree:
//   - the value, always (values under minMaskLength are dropped later);
//   - the whole line, as written and as NAME=VALUE (the form env prints),
//     when the value is long enough to be masked (this only widens it), when
//     the name looks like a value pasted without a name (pastedValueName), or
//     when there is a value and the name is long and looks pasted
//     (nameLooksPasted), e.g. "abcdEFGH12=xyz", a secret with "=" in the
//     middle. Ordinary variables with short values (DEBUG=true, PORT=8080,
//     LOG_LEVEL=info) and ordinary empty variables (no_proxy=) yield no line,
//     so their settings stay visible;
//   - the name, when pastedValueName says the pair is a pasted value.
//
// assignmentCandidatesは、NAME=VALUEの組1つについてマスクの候補を返します。環境変数
// ファイルから緩く読んだ行（rawLineは「#」と「export 」を除いた、書かれたとおりの行）と、
// ツールに渡す変数（rawLineは""）の両方に使うので、2つが食い違うことはありません:
//   - 値は常に（minMaskLength未満の値は、あとで落とします）。
//   - 行全体（書かれたとおりの形と、envが表示するNAME=VALUEの形）は、値がマスクできる
//     長さの場合（範囲を広げるだけ）、名前が名前なしで貼った値に見える場合
//     （pastedValueName）、値があり、名前が長くて貼った値に見える場合
//     （nameLooksPasted。途中に「=」がある秘密の値 "abcdEFGH12=xyz" など）。値の短い
//     ふつうの変数（DEBUG=true、PORT=8080、LOG_LEVEL=info）や、空のふつうの変数
//     （no_proxy=）からは行を作らないので、設定は見えたままです。
//   - 名前は、pastedValueNameが貼った値だと判断した場合。
func assignmentCandidates(name, value, rawLine string) []string {
	candidates := []string{value}
	pasted := pastedValueName(name, value)
	if len(value) >= minMaskLength || pasted || (value != "" && len(name) >= minMaskLength && nameLooksPasted(name)) {
		full := name + "=" + value
		if rawLine != "" && rawLine != full {
			candidates = append(candidates, rawLine)
		}
		candidates = append(candidates, full)
	}
	if pasted {
		candidates = append(candidates, name)
	}
	return candidates
}

// pastedValueName reports whether a NAME=VALUE pair is probably a secret
// pasted without a name, whose own trailing "=" padding was taken as the
// separator (Base64 "QWxh...NDU2==", Base32 "JBSWY3DPEHPK3PX="):
//   - The value is one or more "=" characters only: a real variable whose
//     value is only "=" is very unlikely, so it is taken as a secret if the
//     name consists of Base64 / Base32 characters (see base64Chars).
//   - The value is empty: ordinary variables such as FLAG= or no_proxy= look
//     the same, so it is taken as a secret only if nameLooksPasted.
//
// Names shorter than minMaskLength are never masked anyway.
// pastedValueNameは、NAME=VALUEの組が、名前なしで貼った秘密の値である可能性が高いかを
// 返します。値自身の末尾の「=」のパディングが区切りと見なされた場合です（Base64
// "QWxh...NDU2=="、Base32 "JBSWY3DPEHPK3PX="）:
//   - 値が「=」だけ（1つ以上）: 値が「=」だけの本物の変数はまずないので、名前が
//     Base64 / Base32の文字だけ（base64Chars参照）なら、秘密の値と見なします。
//   - 値が空: FLAG= や no_proxy= のようなふつうの変数も同じ形なので、nameLooksPasted
//     の場合だけ、秘密の値と見なします。
//
// minMaskLengthより短い名前は、どのみちマスクしません。
func pastedValueName(name, value string) bool {
	if strings.Trim(value, "=") != "" {
		return false
	}
	if value != "" {
		return base64Chars.MatchString(name)
	}
	return nameLooksPasted(name)
}

// base64Chars matches a string made only of characters used in Base64
// (standard and URL-safe) and Base32. Comment sentences, which contain spaces
// or colons, never match.
// base64Charsは、Base64（標準とURL-safe）とBase32で使う文字だけでできた文字列に一致
// します。空白やコロンを含むコメントの文は一致しません。
var base64Chars = regexp.MustCompile(`^[A-Za-z0-9+/_-]+$`)

// nameLooksPasted reports whether a name looks like part of a secret rather
// than a variable name: it consists of Base64 / Base32 characters, and either
// has no "_" and contains a lowercase letter or a digit (Base64, Base32, hex),
// or has a "_" and contains both (URL-safe Base64 usually has digits).
// Ordinary names use "_" without mixing lowercase and digits (no_proxy,
// http_proxy, DEBUG_MODE), or have neither (PYTHONUNBUFFERED). Over-masked:
// names like GO111MODULE. Missed: URL-safe Base64 with "_" and no digit,
// upper case with "_" and digits, and upper-case Base32 with no digit and one
// "=" of padding (e.g. "ABCDEFGHIJKLMNO=", indistinguishable from an empty
// ordinary variable such as PYTHONUNBUFFERED=).
// nameLooksPastedは、名前が変数名ではなく秘密の値の一部に見えるかを返します:
// Base64 / Base32の文字だけでできていて、「_」を含まず小文字か数字を含む（Base64、
// Base32、16進数）か、「_」を含み小文字と数字の両方を含む（URL-safeのBase64は、たいてい
// 数字を含む）場合です。ふつうの名前は、「_」を使い小文字と数字を混ぜない（no_proxy、
// http_proxy、DEBUG_MODE）か、どちらも含みません（PYTHONUNBUFFERED）。伏せすぎる例:
// GO111MODULEのような名前。取り逃す例: 「_」を含み数字のないURL-safeのBase64、「_」と
// 数字を含む大文字だけのもの、数字を含まずパディングの「=」が1つの大文字だけのBase32
// （"ABCDEFGHIJKLMNO=" など。PYTHONUNBUFFERED= のような空のふつうの変数と区別できない）。
func nameLooksPasted(name string) bool {
	if !base64Chars.MatchString(name) {
		return false
	}
	hasLower := strings.ToUpper(name) != name
	hasDigit := strings.ContainsAny(name, "0123456789")
	if strings.Contains(name, "_") {
		return hasLower && hasDigit
	}
	return hasLower || hasDigit
}

// readEnvFileWith reads fileName inside envDir using readFile (os.ReadFile in
// production; replaceable in tests). found is false, with no error, when the
// file simply does not exist. Any other failure is an error that contains the
// display path and the reason only, never the real absolute path:
//   - The reason is the inner error of *fs.PathError (e.g. "permission
//     denied"), which is just the OS error description. The PathError's own
//     text ("open /Users/<name>/...: ...") contains the absolute path.
//   - A dangling symbolic link makes os.ReadFile report "not exist". It is
//     told apart with os.Lstat and reported as unreadable, so a value the user
//     meant to set is not silently missing. If Lstat instead finds something
//     that is not a symbolic link (a regular file or anything else), it was
//     created after the read (e.g. by a concurrent `env set`), so it is
//     treated as not there yet; the next run reads it (or reports it as
//     unreadable).
//   - If the env directory itself is a dangling symbolic link, that is also
//     reported. A dangling ~/.hostmcp itself is not checked (a limitation).
//
// readEnvFileWithは、envDirの中のfileNameを、readFile（本番ではos.ReadFile。テストでは
// 差し替え可能）で読みます。ファイルが単にない場合は、エラーなしでfoundがfalseになります。
// それ以外の失敗はエラーになり、エラーには表示用のパスと理由だけを含め、実際の絶対パスは
// 含めません:
//   - 理由は *fs.PathError の内側のエラー（例: "permission denied"）で、OSのエラーの
//     説明だけです。PathError自体の文字列（"open /Users/<名前>/...: ..."）は絶対パスを
//     含みます。
//   - リンク先のないシンボリックリンクでは、os.ReadFileが「存在しない」を返します。
//     os.Lstatで見分けて、読めない場合として報告します。設定したつもりの値が黙って
//     欠けないようにするためです。Lstatがシンボリックリンク以外のもの（ふつうのファイル
//     など）を見つけた場合は、読んだあとに作られた（同時に実行した`env set`など）ものなので、
//     まだないものとして扱います。次の実行で読みます（読めなければ、そのときエラーに
//     なります）。
//   - envフォルダ自体がリンク先のないシンボリックリンクの場合も報告します。~/.hostmcp
//     自体がリンク先のないリンクの場合は確かめません（制限）。
func readEnvFileWith(readFile func(string) ([]byte, error), envDir, fileName string) (data []byte, found bool, err error) {
	path := filepath.Join(envDir, fileName)
	// Check the type first (os.Stat follows links and does not open the file):
	// reading a named pipe with no writer, or a device such as /dev/zero, would
	// block or never end, before the tool's timeout even starts.
	// 先に種類を確かめる（os.Statはリンクをたどり、ファイルを開かない）: 書き手のいない
	// 名前付きパイプや、/dev/zeroのようなデバイスを読むと、ツールのタイムアウトが始まる
	// 前に、止まるか終わらなくなるため。
	if fi, serr := os.Stat(path); serr == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
		return nil, false, fmt.Errorf("%s: cannot read: not a regular file", envDisplayPath(fileName))
	}
	data, err = readFile(path)
	if err == nil {
		return data, true, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, unreadableEnvError(envDisplayPath(fileName), err)
	}

	if fi, lerr := os.Lstat(path); lerr == nil {
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, false, fmt.Errorf("%s: cannot read: symbolic link target does not exist", envDisplayPath(fileName))
		}
		return nil, false, nil
	}
	if fi, lerr := os.Lstat(envDir); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
		// Lstat only shows that it is a link; Stat shows whether the target exists.
		// Lstatで分かるのはリンクであることだけで、リンク先があるかはStatで分かる。
		if _, serr := os.Stat(envDir); errors.Is(serr, fs.ErrNotExist) {
			return nil, false, fmt.Errorf("%s: cannot read: symbolic link target does not exist", envDisplayDir)
		}
	}
	return nil, false, nil
}

// unreadableEnvError builds the error for a file that exists but cannot be
// read, without the absolute path (see readEnvFileWith).
// unreadableEnvErrorは、存在するのに読めないファイルのエラーを、絶対パスなしで作ります
// （readEnvFileWith参照）。
func unreadableEnvError(displayPath string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("%s: cannot read: %s", displayPath, pathErr.Err.Error())
	}
	return fmt.Errorf("%s: cannot read", displayPath)
}

// envLoader reads the env files for host tool runs and warns, once per file,
// when a file grants any permission to the group or other users. Host tool
// calls run concurrently, so the warning state is guarded by a mutex.
// envLoaderは、ホストツールの実行のために環境変数ファイルを読み、グループやほかの
// ユーザーに何かの権限があるファイルについては、ファイルごとに1回だけ警告します。
// ホストツールの呼び出しは並行して動くので、警告の状態はミューテックスで守ります。
type envLoader struct {
	// dir is the env directory (normally ~/.hostmcp/env). Empty disables loading.
	// dirはenvフォルダです（通常は ~/.hostmcp/env）。空なら読み込みません。
	dir string

	// warn logs a loose-permission warning. Replaceable in tests.
	// warnは、権限が緩いことの警告をログに出します。テストでは差し替えられます。
	warn func(displayPath string)

	// mu guards warned.
	// muはwarnedを守ります。
	mu sync.Mutex

	// warned records the files already warned about. An entry is removed when
	// the permission is fixed, so loosening it again warns again.
	// warnedは、すでに警告したファイルを記録します。権限が直ると記録を消すので、また緩く
	// なればもう一度警告します。
	warned map[string]bool
}

// newEnvLoader returns a loader for the given env directory.
// newEnvLoaderは、指定したenvフォルダのためのローダーを返します。
func newEnvLoader(dir string) *envLoader {
	return &envLoader{
		dir: dir,
		warn: func(displayPath string) {
			slog.Warn("Host tool env file is accessible by group or other users; run chmod 600 on it", "file", displayPath)
		},
		warned: map[string]bool{},
	}
}

// load reads _common.env and then the workspace's own file, and returns the
// merged variables: a name in the project file overrides the same name from
// _common.env (keeping its position); other names keep their file order. A
// missing file is skipped. Any read or format error stops the load, so the
// tool is not run with values missing.
// loadは、_common.envとワークスペース自身のファイルの順に読み、まとめた変数を返します。
// プロジェクトのファイルの名前は、_common.envの同じ名前を上書きします（位置はそのまま）。
// ほかの名前は、ファイルの順番を保ちます。ないファイルは飛ばします。読み込みや書式の
// エラーがあれば止めます。値が欠けたままツールを実行しないためです。
func (l *envLoader) load(workspaceRoot string) ([]EnvVar, error) {
	if l == nil || l.dir == "" {
		return nil, nil
	}

	var merged []EnvVar
	index := map[string]int{}
	for _, fileName := range []string{CommonEnvFileName, ProjectEnvFileName(workspaceRoot)} {
		data, found, err := readEnvFileWith(os.ReadFile, l.dir, fileName)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		l.checkPermission(fileName)

		vars, err := parseEnvStrict(data, envDisplayPath(fileName))
		if err != nil {
			return nil, err
		}
		for _, v := range vars {
			if i, ok := index[v.Name]; ok {
				merged[i].Value = v.Value
				continue
			}
			index[v.Name] = len(merged)
			merged = append(merged, v)
		}
	}
	return merged, nil
}

// checkPermission warns once when the file grants any permission (read,
// write or execute) to the group or other users. Permission bits are not
// meaningful on Windows.
// checkPermissionは、ファイルがグループやほかのユーザーに何かの権限（読み・書き・
// 実行）を与えているとき、1回だけ警告します。Windowsでは権限のビットに意味がないので確かめません。
func (l *envLoader) checkPermission(fileName string) {
	if runtime.GOOS == "windows" {
		return
	}
	fi, err := os.Stat(filepath.Join(l.dir, fileName))
	if err != nil {
		return
	}
	loose := fi.Mode().Perm()&0o077 != 0

	l.mu.Lock()
	defer l.mu.Unlock()
	if !loose {
		delete(l.warned, fileName)
		return
	}
	if l.warned[fileName] {
		return
	}
	l.warned[fileName] = true
	l.warn(envDisplayPath(fileName))
}

// maxMaskFileSize is the largest file, in bytes, read for mask candidates, so
// that a large unrelated file in the env directory is not read on every run.
// maxMaskFileSizeは、マスクの候補のために読むファイルの最大のバイト数です。envフォルダに
// 関係のない大きなファイルがあっても、実行のたびに読まないようにするためです。
const maxMaskFileSize = 1 << 20

// EnvMaskCandidates returns every value that might be a secret in the files
// of envDir, read leniently (see parseEnvLenient). Files of every project are
// included, because code running on the host can read any of them. The files
// read are those whose name contains ".env", so editor backups that keep old
// values (such as "_common.env~" or "x.env.bak") and the temp files of `env
// set` are covered too. A symbolic link is followed. Skipped: anything that is
// not a regular file, files over maxMaskFileSize, files that cannot be read,
// and files containing a NUL byte (binary files such as vim swap files, whose
// lines would make arbitrary text candidates). The directory is listed with
// os.ReadDir rather than a glob, so a path containing "[" or "*" works. No
// error is returned, so masking never stops a tool from running.
// EnvMaskCandidatesは、envDirのファイルから、秘密の値かもしれない値をすべて、緩い
// 読み込み（parseEnvLenient参照）で返します。ホストで動くコードはどのファイルも読める
// ので、すべてのプロジェクトのファイルを含めます。読むのは名前に".env"を含むファイル
// なので、古い値の残ったエディタのバックアップ（"_common.env~"や"x.env.bak"など）や、
// `env set`の一時ファイルも対象になります。シンボリックリンクはたどります。飛ばすのは、
// ふつうのファイルでないもの、maxMaskFileSizeを超えるファイル、読めないファイル、NUL
// バイトを含むファイル（vimのswapファイルなどのバイナリ。その行から関係のない文字列が
// 候補になってしまうため）です。フォルダの一覧はglobではなくos.ReadDirで取るので、
// 「[」や「*」を含むパスでも動きます。エラーは返しません。マスクのせいでツールが動かなく
// なることがないようにするためです。
func EnvMaskCandidates(envDir string) []string {
	if envDir == "" {
		return nil
	}
	entries, err := os.ReadDir(envDir)
	if err != nil {
		return nil
	}
	var candidates []string
	for _, entry := range entries {
		if !strings.Contains(entry.Name(), ".env") {
			continue
		}
		path := filepath.Join(envDir, entry.Name())
		// os.Stat follows a symbolic link, so a linked file counts as a regular file.
		// os.Statはシンボリックリンクをたどるので、リンクしたファイルもふつうのファイルになる。
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxMaskFileSize {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		candidates = append(candidates, parseEnvLenient(data)...)
	}
	return candidates
}

// MaskEnvValues replaces every occurrence of every candidate value in output
// with replacement. Candidates shorter than minMaskLength bytes are ignored.
// All occurrences are found in the original output first, and overlapping or
// touching ranges are merged before anything is replaced, so no part of an
// overlapping value is left visible (replacing one value at a time could
// split another value and leave its remainder). The replacement never contains
// the variable name.
// MaskEnvValuesは、output中のすべての候補の値の出現を、すべてreplacementに置き換えます。
// minMaskLengthバイトより短い候補は無視します。元の出力の中ですべての出現位置を先に
// 集め、重なる・接する範囲をまとめてから置き換えるので、重なる値の一部が見えたまま残る
// ことはありません（1つずつ置き換えると、別の値を分断して残りが見えることがあります）。
// 置き換え文字列に変数の名前は入れません。
func MaskEnvValues(output string, candidates []string, replacement string) string {
	type span struct{ start, end int }
	var spans []span
	seen := map[string]bool{}
	for _, c := range candidates {
		if len(c) < minMaskLength || seen[c] {
			continue
		}
		seen[c] = true
		// Advance by one byte so occurrences that overlap themselves are all found.
		// 1バイトずつ進めて、自分自身と重なる出現もすべて見つける。
		for from := 0; from < len(output); {
			i := strings.Index(output[from:], c)
			if i < 0 {
				break
			}
			start := from + i
			spans = append(spans, span{start, start + len(c)})
			from = start + 1
		}
	}
	if len(spans) == 0 {
		return output
	}

	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var b strings.Builder
	pos := 0
	cur := spans[0]
	flush := func(s span) {
		b.WriteString(output[pos:s.start])
		b.WriteString(replacement)
		pos = s.end
	}
	for _, s := range spans[1:] {
		if s.start <= cur.end {
			if s.end > cur.end {
				cur.end = s.end
			}
			continue
		}
		flush(cur)
		cur = s
	}
	flush(cur)
	b.WriteString(output[pos:])
	return b.String()
}

// readEnvEntriesForEdit reads fileName for `env set` / `env unset` / `env
// list`. A missing file yields no entries and found=false. A file that cannot
// be read or has a format error is an error, so a broken file is never
// rewritten (the user fixes it first).
// readEnvEntriesForEditは、`env set` / `env unset` / `env list` のためにfileNameを
// 読みます。ファイルがなければ、項目なしでfound=falseです。読めないファイルや書式に
// 誤りのあるファイルはエラーにします。壊れたファイルを書き換えないようにするためです
// （先に利用者が直します）。
func readEnvEntriesForEdit(envDir, fileName string) (entries []envEntry, lines []string, found bool, err error) {
	data, found, err := readEnvFileWith(os.ReadFile, envDir, fileName)
	if err != nil || !found {
		return nil, nil, found, err
	}
	entries, lines, err = parseEnvStrictEntries(data, envDisplayPath(fileName))
	if err != nil {
		return nil, nil, true, err
	}
	return entries, lines, true, nil
}

// writeEnvLines writes lines to fileName inside envDir. The directory is
// created with 0700 if missing. The content goes to a temp file (0600) in the
// same directory, which then replaces the file with rename, so a tool reading
// the file at the same moment sees either the old or the new content, never a
// half-written one. Lines are joined with "\n" (CRLF line endings and a BOM
// are not kept) and the file ends with a newline. Two `env set` commands run
// at the same time are not locked against each other: the one that finishes
// last wins.
// writeEnvLinesは、envDirの中のfileNameにlinesを書き込みます。フォルダがなければ
// 0700で作ります。内容は同じフォルダの一時ファイル（0600）に書き、renameでファイルと
// 置き換えるので、同時にファイルを読むツールには、古い内容か新しい内容のどちらかが
// 見え、書きかけの内容は見えません。行は"\n"でつなぎ（CRLFの改行とBOMは残しません）、
// ファイルの末尾は改行にします。同時に実行した2つの`env set`の間でロックはしないので、
// 後に終わったほうが残ります。
func writeEnvLines(envDir, fileName string, lines []string) (string, error) {
	if err := os.MkdirAll(envDir, 0o700); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", envDir, err)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}

	tmp, err := os.CreateTemp(envDir, ".tmp-"+fileName+"-*")
	if err != nil {
		return "", fmt.Errorf("cannot create a temp file in %s: %w", envDir, err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", fmt.Errorf("cannot set permission on %s: %w", tmpPath, err)
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return "", fmt.Errorf("cannot write %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("cannot write %s: %w", tmpPath, err)
	}
	path := filepath.Join(envDir, fileName)
	if err := os.Rename(tmpPath, path); err != nil {
		return "", fmt.Errorf("cannot replace %s: %w", path, err)
	}
	return path, nil
}

// SetEnvVar saves name=value in fileName inside envDir and returns the file's
// path. The value is always written as NAME="value": because only the
// outermost pair of quotes is removed when reading, any one-line value reads
// back unchanged. A value containing a newline is refused, as one line holds
// one variable. An existing line for the name is replaced in place (a leading
// "export" is dropped); otherwise the line is appended. Other lines, comments
// and their order are kept. A file with a format error is not modified.
// SetEnvVarは、envDirの中のfileNameにname=valueを保存し、ファイルのパスを返します。
// 値はいつも NAME="値" の形で書きます。読むときは外側の1組の引用符だけを外すので、
// どんな1行の値も読み戻すと元に戻ります。1行に1つの変数なので、改行を含む値は拒否
// します。その名前の行がすでにあれば、その場で置き換え（先頭の「export」は外れる）、
// なければ末尾に足します。ほかの行、コメント、順番は残します。書式に誤りのある
// ファイルは変更しません。
func SetEnvVar(envDir, fileName, name, value string) (string, error) {
	if !envNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid variable name %q (letters, digits and _ only, not starting with a digit)", name)
	}
	if strings.Contains(value, "\n") {
		return "", fmt.Errorf("the value must not contain a newline")
	}
	entries, lines, _, err := readEnvEntriesForEdit(envDir, fileName)
	if err != nil {
		return "", err
	}

	newLine := name + "=\"" + value + "\""
	replaced := false
	for _, e := range entries {
		if e.Name == name {
			lines[e.lineIndex] = newLine
			replaced = true
			break
		}
	}
	if !replaced {
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, newLine)
	}
	return writeEnvLines(envDir, fileName, lines)
}

// UnsetEnvVar removes the line for name from fileName inside envDir, keeping
// every other line, and reports whether the name was there. A missing file or
// name is not an error. A file with a format error is not modified.
// UnsetEnvVarは、envDirの中のfileNameからnameの行を消し、ほかの行はすべて残します。
// 名前があったかどうかを返します。ファイルや名前がなくてもエラーにはしません。書式に
// 誤りのあるファイルは変更しません。
func UnsetEnvVar(envDir, fileName, name string) (bool, error) {
	entries, lines, found, err := readEnvEntriesForEdit(envDir, fileName)
	if err != nil || !found {
		return false, err
	}
	for _, e := range entries {
		if e.Name == name {
			lines = append(lines[:e.lineIndex], lines[e.lineIndex+1:]...)
			if _, err := writeEnvLines(envDir, fileName, lines); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

// ListEnvNames returns the variable names in fileName inside envDir, in file
// order. Values are never returned. found is false when the file does not
// exist.
// ListEnvNamesは、envDirの中のfileNameにある変数名を、ファイルの順番で返します。値は
// 決して返しません。ファイルがなければ、foundはfalseです。
func ListEnvNames(envDir, fileName string) (names []string, found bool, err error) {
	entries, _, found, err := readEnvEntriesForEdit(envDir, fileName)
	if err != nil {
		return nil, found, err
	}
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names, found, nil
}
