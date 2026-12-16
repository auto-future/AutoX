package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 边界 1：空内容不应触发任何归一化。
func testEdgeEmptyContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.txt")
	got, note := normalizeContentForWrite(path, "")
	if got != "" {
		t.Fatalf("空内容被改动: %q", got)
	}
	if note != "" {
		t.Fatalf("空内容不应有修复说明: %q", note)
	}
	if _, err := WriteFile(path, ""); err != nil {
		t.Fatalf("写入空文件失败: %v", err)
	}
	data, _ := os.ReadFile(path)
	if len(data) != 0 {
		t.Fatalf("空文件落盘后非空: %q", string(data))
	}
}

// 边界 2：字面量 \t / \r / \" / \\ 一次反转义。
func testEdgeUnescapeOtherEscapes(t *testing.T) {
	in := "a\\tb\\rc\\\"d\\\\e"
	// 源码含义：字面 a 制表符转义 b 回车转义 c 引号转义 d 双反斜杠转义 e（整串含元字符，但无真实换行）
	got := unescapeLiteralOnce(in)
	// 期望：a<TAB>b<CR>c"d\e
	want := "a\tb\rc\"d\\e"
	if got != want {
		t.Fatalf("其它转义未还原: got=%q want=%q", got, want)
	}
}

// 边界 3：\\n（转义反斜杠 + n）不应被误当成分隔符。
func testEdgeEscapedBackslashNotNewline(t *testing.T) {
	// Go 源码中的 4 个反斜杠 = 2 个真实反斜杠，后跟 n。
	in := "a\\\\nb"
	got := unescapeLiteralOnce(in)
	want := "a\\nb" // 一个真实反斜杠 + n（不是换行）
	if got != want {
		t.Fatalf("\\\\n 被误还原为换行: got=%q want=%q", got, want)
	}
	if strings.ContainsRune(got, '\n') {
		t.Fatalf("应保留为字面反斜杠+n，不应出现真实换行: %q", got)
	}
}

// 边界 4：已有真实换行时，即使含字面 \n 也不应触发整篇反转义。
func testEdgeRealNewlineSkipsUnescape(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.go")
	src := "line1\nvar s = \"a\\nb\"\nline3\n"
	got, note := normalizeContentForWrite(path, src)
	if got != src {
		t.Fatalf("含真实换行时被误改: got=%q want=%q", got, src)
	}
	if note != "" {
		t.Fatalf("不应产生修复说明: %q", note)
	}
}

// 边界 5：目标文件不存在 → 输出 LF（且不含 CR）。
func testEdgeNoTargetFileUsesLF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "not-exist.txt")
	got, _ := normalizeContentForWrite(path, "a\r\nb\r\n")
	if got != "a\nb\n" {
		t.Fatalf("文件不存在时应输出 LF: %q", got)
	}
	if strings.ContainsRune(got, '\r') {
		t.Fatalf("仍残留 CR: %q", got)
	}
}

// 边界 6：CRLF 目标 + 内容已是 CRLF → 无修复说明。
func testEdgeCRLFTargetCRLFContentNoNote(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crlf.txt")
	if err := os.WriteFile(path, []byte("old\r\n"), 0o644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	got, note := normalizeContentForWrite(path, "a\r\nb\r\n")
	if got != "a\r\nb\r\n" {
		t.Fatalf("CRLF 内容与目标一致却被改: %q", got)
	}
	if note != "" {
		t.Fatalf("风格一致不应有修复说明: %q", note)
	}
}

// 边界 7：LF 目标 + CRLF 内容 → 统一为 LF，且给出说明。
func testEdgeLFTargetCRLFContentConverts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lf.txt")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	got, note := normalizeContentForWrite(path, "a\r\nb\r\n")
	if got != "a\nb\n" {
		t.Fatalf("CRLF 未统一为 LF: %q", got)
	}
	if !strings.Contains(note, "CRLF") {
		t.Fatalf("应提示把 CRLF 统一为 LF: %q", note)
	}
}

// 边界 8：纯 CR（旧 Mac 风格）应转为 LF。
func testEdgeSoloCRToLF(t *testing.T) {
	if got := toLF("a\rb\r"); got != "a\nb\n" {
		t.Fatalf("纯 CR 未转为 LF: %q", got)
	}
	if got := toLF("a\rb\r\nc"); got != "a\nb\nc" {
		t.Fatalf("CR 与 CRLF 混合未统一: %q", got)
	}
}

// 边界 9：末尾孤立反斜杠不应越界 panic。
func testEdgeTrailingBackslashNoPanic(t *testing.T) {
	got := unescapeLiteralOnce("abc\\")
	if got != "abc\\" {
		t.Fatalf("孤立反斜杠被改动: %q", got)
	}
}

// 边界 10：未知转义（正则 \d、十六进制 \x41 等）保持原样。
func testEdgeUnknownEscapeKept(t *testing.T) {
	in := "\\d\\w\\x41\\u1234"
	got := unescapeLiteralOnce(in)
	if got != in {
		t.Fatalf("未知转义被误解: got=%q want=%q", got, in)
	}
}

// 边界 11：归一化幂等——连续两次结果一致。
func testEdgeIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "idem.txt")
	first, _ := normalizeContentForWrite(path, "a\\nb\\nc")
	second, note := normalizeContentForWrite(path, first)
	if second != first {
		t.Fatalf("归一化不幂等: first=%q second=%q", first, second)
	}
	if note != "" {
		t.Fatalf("第二次不应再有修复说明: %q", note)
	}
}

// 边界 12：detectEol 只探测前 8KB——把 CRLF 放在 8KB 之后时识别为 LF（记录现状）。
func testEdgeDetectEolTruncatedProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "far-crlf.txt")
	var b strings.Builder
	b.WriteString(strings.Repeat("a", 9000)) // 前 8KB 内无 CRLF
	b.WriteString("\r\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if eol := detectEol(path); eol != "\n" {
		t.Fatalf("8KB 之外 CRLF 被探测到，与预期不符: %q", eol)
	}
}

func TestNewlineNormalizeEdge(t *testing.T) {
	t.Run("empty-content", testEdgeEmptyContent)
	t.Run("unescape-other-escapes", testEdgeUnescapeOtherEscapes)
	t.Run("escaped-backslash-not-newline", testEdgeEscapedBackslashNotNewline)
	t.Run("real-newline-skips-unescape", testEdgeRealNewlineSkipsUnescape)
	t.Run("no-target-file-uses-lf", testEdgeNoTargetFileUsesLF)
	t.Run("crlf-target-crlf-content-no-note", testEdgeCRLFTargetCRLFContentNoNote)
	t.Run("lf-target-crlf-content-converts", testEdgeLFTargetCRLFContentConverts)
	t.Run("solo-cr-to-lf", testEdgeSoloCRToLF)
	t.Run("trailing-backslash-no-panic", testEdgeTrailingBackslashNoPanic)
	t.Run("unknown-escape-kept", testEdgeUnknownEscapeKept)
	t.Run("idempotent", testEdgeIdempotent)
	t.Run("detect-eol-truncated-probe", testEdgeDetectEolTruncatedProbe)
}
