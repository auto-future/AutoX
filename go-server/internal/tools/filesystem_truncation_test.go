package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenerateWriteDiff_NoLineCap 验证 diff 输出不再有 120 行上限：
// 构造 500 行变更，所有变更行都必须出现在输出里。
func TestGenerateWriteDiff_NoLineCap(t *testing.T) {
	var oldB, newB strings.Builder
	const n = 500
	for i := 0; i < n; i++ {
		oldB.WriteString("old-line-" + itoa(i) + "\n")
		newB.WriteString("new-line-" + itoa(i) + "\n")
	}
	diff := generateWriteDiff(oldB.String(), newB.String())

	for i := 0; i < n; i++ {
		if !strings.Contains(diff, "old-line-"+itoa(i)) {
			t.Fatalf("diff 缺失第 %d 行旧内容（输出被截断）", i)
		}
		if !strings.Contains(diff, "new-line-"+itoa(i)) {
			t.Fatalf("diff 缺失第 %d 行新内容（输出被截断）", i)
		}
	}
	if strings.Contains(diff, "差异超过") || strings.Contains(diff, "已截断") {
		t.Fatalf("diff 输出仍包含截断提示: %s", diff)
	}
}

// TestReadBinaryFile_NoSizeCap 验证读取大文件不再被 1MB/8MB 上限截断。
func TestReadBinaryFile_NoSizeCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.bin")
	const size = 2 * 1024 * 1024 // 2MB，超过旧的 1MB 默认上限
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 256)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写测试文件失败: %v", err)
	}

	// maxBytes=0 应读取全部内容
	out, err := ReadBinaryFile(path, 0, 0, "hex")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	// hex 编码每字节 2 字符
	if len(out) < size*2 {
		t.Fatalf("读取不完整: 期望约 %d 字节 hex，实际 %d", size*2, len(out))
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
