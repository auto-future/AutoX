package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 验证「整篇被多转义」的内容（只有字面量 \\n，没有真实换行）会被还原成真正的多行文本。
func testNormalizeLiteralEscape(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	garbled := "line1\\nline2\\nline3"
	if _, err := WriteFile(path, garbled); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	got := string(data)
	want := "line1\nline2\nline3"
	if got != want {
		t.Fatalf("换行符未被还原: got=%q want=%q", got, want)
	}
	if strings.ContainsRune(got, '\\') {
		t.Fatalf("仍残留反斜杠: %q", got)
	}
}

// 验证正常内容（含真实换行）不会被误改。
func testNormalizeKeepNormal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.go")
	src := "package x\n\nvar s = \"a\\nb\"\n"
	if _, err := WriteFile(path, src); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != src {
		t.Fatalf("正常内容被误改: got=%q want=%q", string(data), src)
	}
}

// 验证目标是 CRLF 文件时，新写入内容仍保持 CRLF。
func testWriteFilePreserveCRLF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crlf.txt")
	if err := os.WriteFile(path, []byte("a\r\nb\r\n"), 0o644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if _, err := WriteFile(path, "x\ny\n"); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "x\r\ny\r\n" {
		t.Fatalf("CRLF 未保持: %q", string(data))
	}
}

// 验证插入/删除行不会破坏 CRLF 文件风格。
func testInsertDeletePreserveCRLF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crlf2.txt")
	if err := os.WriteFile(path, []byte("a\r\nb\r\nc\r\n"), 0o644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if _, err := InsertFileLines(path, 1, "ins1\nins2"); err != nil {
		t.Fatalf("插入失败: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "\r\n") || strings.Contains(strings.ReplaceAll(string(data), "\r\n", ""), "\n") {
		t.Fatalf("插入后 CRLF 被破坏: %q", string(data))
	}
	if _, err := DeleteFileLines(path, 1, 1); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(strings.ReplaceAll(string(data), "\r\n", ""), "\n") {
		t.Fatalf("删除后 CRLF 被破坏: %q", string(data))
	}
}

func TestNewlineNormalize(t *testing.T) {
	t.Run("literal-escape", testNormalizeLiteralEscape)
	t.Run("keep-normal", testNormalizeKeepNormal)
	t.Run("write-preserve-crlf", testWriteFilePreserveCRLF)
	t.Run("insert-delete-preserve-crlf", testInsertDeletePreserveCRLF)
}
