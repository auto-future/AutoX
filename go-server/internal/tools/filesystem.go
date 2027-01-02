// Package tools 实现智能体可调用的工具层。
package tools

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/service"
)

const (
	backupDirName = ".autox-backups"
	// maxLcsCells 仅用于在超大文件上避免 O(n×m) LCS 吃光内存；
	// 超过该阈值时退化为完整逐行输出（内容不丢，只是不做智能对齐）。
	maxLcsCells = 4000000
)

// formatSize 格式化文件大小
func formatSize(size int64) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%dB", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(size)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(size)/1024/1024)
	}
}

// ResolvePath 把工具传入的路径归一化为绝对路径。
//
// 规则：
//   - 空路径原样返回（由各工具自行报「缺少 path」错误）
//   - 绝对路径原样返回
//   - 相对路径：若「设置 → 系统设置 → 默认工作目录」已配置，则拼接其下；
//     否则相对当前进程工作目录解析为绝对路径
//
// 这样 AI 助手可以直接用 "src/main.go" 这类相对路径操作默认工作目录里的文件。
func ResolvePath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return path
	}
	if filepath.IsAbs(p) {
		return p
	}
	// 数据存储根目录与工作区默认目录职责分离：文件工具以 DataRoot 为基准
	if base := strings.TrimSpace(config.EffectiveDataRoot()); base != "" {
		return filepath.Join(base, p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// readLines 使用 utils.go 的 ReadFileByLine 流式读取文件，返回行切片（不含换行符）
// 单行最大 10MB（与 ReadFileByLine 一致），避免超长行导致 Scanner 报错
func readLines(path string) ([]string, error) {
	var lines []string
	err := ReadFileByLine(path, func(line string) bool {
		lines = append(lines, line)
		return true
	})
	return lines, err
}

// detectEol 探测文件换行风格：读取前 8KB 判断是否为 CRLF
func detectEol(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "\n"
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	if strings.Contains(string(buf[:n]), "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// ======================== 文件系统工具 ========================

// ReadFile 读取文件（支持行范围，行号从 1 开始，包含两端）
func ReadFile(path string, startLine, endLine *int) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	// readLines 使用 ReadFileByLine 逐行流式读取，避免一次性把整个文件加载进内存
	lines, err := readLines(path)
	total := len(lines)
	if err != nil {
		return fmt.Sprintf("读取文件失败: %v", err), nil
	}
	var b strings.Builder
	// 不指定行号：读取前200行
	if startLine == nil && endLine == nil {
		b.WriteString("因为 startLine 和 endLine 未指定，默认返回前 200 行预览：\n")
		end := 200
		if total < end {
			end = total
		}
		b.WriteString(strings.Join(lines[0:end], "\n"))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("已读取 %d 行，文件共 %d 行\n", end, total))
		return b.String(), nil
	}

	start := 1
	if startLine != nil {
		start = *startLine
	}
	end := total
	if endLine != nil {
		end = *endLine
	}
	if start < 1 || end < start {
		start = 1
	}
	if end > total {
		end = total
	}

	fmt.Fprintf(&b, "[文件 %s，第 %d-%d 行（共 %d 行）]\n", path, start, end, total)
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "第%6d行，内容:%s", i, lines[i-1])
		if i < end {
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// normalizeContentForWrite 把 LLM 传入的 content 归一化成可直接落盘的正确文本。
//
// 处理两类换行符问题（都来自 LLM 生成的 step TOON 里换行符转义层数不对）：
//  1. 整篇被多转义：content 里没有真实换行符，却充满字面量 \\n（反斜杠+n）。
//     判定：不含 0x0A 且含 "\\n" → 整体做一次反转义（\\n→换行、\\t→Tab、\\r→回车、\\"→"、\\\\→\\）。
//  2. 换行风格与目标文件不一致：已有真实换行但与目标文件原有 EOL（CRLF/LF）不同 → 统一为原 EOL。
//
// 返回归一化后的 content 与人类可读的修复说明（无需修复时说明为空串）。
func normalizeContentForWrite(path, content string) (string, string) {
	var notes []string

	// ① 整篇被多转义：没有真实换行，却有字面量 "\\n"
	if content != "" && !strings.ContainsRune(content, '\n') && strings.Contains(content, "\\n") {
		content = unescapeLiteralOnce(content)
		notes = append(notes, "content 中的字面量 \\n 已还原为真实换行符（TOON 转义层数过多）")
	}

	// 所有 content 先统一成 LF 内部表示，再按目标 EOL 输出，避免 CRLF/LF 混合
	lf := toLF(content)

	// ② 对齐目标文件原有换行风格；文件不存在则用 LF
	eol := "\n"
	if _, err := os.Stat(path); err == nil {
		eol = detectEol(path)
	}
	if eol == "\r\n" {
		result := strings.ReplaceAll(lf, "\n", "\r\n")
		if result != content {
			notes = append(notes, "已按目标文件换行风格输出 CRLF")
		}
		return result, strings.Join(notes, "；")
	}
	if toLF(content) != content {
		notes = append(notes, "已把 CRLF 统一为 LF")
	}
	return lf, strings.Join(notes, "；")
}

// unescapeLiteralOnce 对整段被多转义的文本做一次反转义（只解一层）。
// 按顺序扫描，保证 "\\\\n"（转义的反斜杠 + n）不会被误当成分隔符。
func unescapeLiteralOnce(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case '"':
			b.WriteByte('"')
			i++
		case '\\':
			b.WriteByte('\\')
			i++
		default:
			// 其它转义序列保持原样（如正则、Windows 路径中的 \_ 等）
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// toLF 把 CRLF / CR 统一为 LF（内容本来就用 LF 时原样返回）。
func toLF(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// WriteFile 写入文件（自动创建目录，强制 UTF-8，自动修复换行符）
func WriteFile(path, content string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Sprintf("写入文件失败: %v", err), nil
		}
	}
	normalized, fixNote := normalizeContentForWrite(path, content)
	content = normalized
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Sprintf("写入文件失败: %v", err), nil
	}
	lineCount := strings.Count(content, "\n")
	if len(content) > 0 {
		lineCount++
	}
	msg := fmt.Sprintf("文件已写入: %s (%d 字符, %d 行)", path, len([]rune(content)), lineCount)
	if fixNote != "" {
		msg += "\n[换行符自动修复] " + fixNote
	}
	return msg, nil
}

// createWriteBackup 在写入前保存历史版本。即使目标文件不存在，也会创建空内容备份，保证每次 write_file 都有可确认的备份。
func createWriteBackup(path, oldContent string) (backupPath, backupID string, err error) {
	if path == "" {
		return "", "", fmt.Errorf("缺少文件路径")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", fmt.Errorf("解析文件路径失败: %v", err)
	}
	dir := filepath.Join(filepath.Dir(abs), backupDirName, sanitizeBackupName(filepath.Base(abs)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建备份目录失败: %v", err)
	}
	now := time.Now()
	stamp := now.Format("20060102_150405_000000000")
	base := fmt.Sprintf("%s_pid%d_ns%d.bak", stamp, os.Getpid(), now.UnixNano())
	backupPath = filepath.Join(dir, base)
	if err := os.WriteFile(backupPath, []byte(oldContent), 0o644); err != nil {
		return "", "", fmt.Errorf("写入备份文件失败: %v", err)
	}
	return backupPath, base, nil
}

func sanitizeBackupName(name string) string {
	re := regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	safe := re.ReplaceAllString(name, "_")
	if safe == "" || safe == "." || safe == ".." {
		return "file"
	}
	return safe
}

func removeWriteBackup(backupPath string) {
	if backupPath != "" {
		_ = os.Remove(backupPath)
	}
}

// generateWriteDiff 生成备份旧内容与新内容的完整行级差异（不截断输出）。
func generateWriteDiff(oldContent, newContent string) string {
	oldLines := splitDiffLines(oldContent)
	newLines := splitDiffLines(newContent)
	if len(oldLines) > 0 && len(newLines) > 0 && int64(len(oldLines))*int64(len(newLines)) > maxLcsCells {
		return generateDiffPreview(oldLines, newLines)
	}
	ops := diffLines(oldLines, newLines)
	var b strings.Builder
	fmt.Fprintf(&b, "--- 备份版本 (%d 行)\n+++ 新文件 (%d 行)\n", len(oldLines), len(newLines))
	shown := 0
	for _, op := range ops {
		if op.kind == ' ' {
			continue
		}
		if op.kind == '-' {
			fmt.Fprintf(&b, "@@ -%d +%d @@\n-%s\n", op.oldNo, op.newNo, op.text)
		} else {
			fmt.Fprintf(&b, "@@ -%d +%d @@\n+%s\n", op.oldNo, op.newNo, op.text)
		}
		shown++
	}
	if shown == 0 {
		b.WriteString("(无内容变化，或仅存在换行风格差异)\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func generateDiffPreview(oldLines, newLines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "文件较大，跳过逐行 LCS diff（old=%d 行, new=%d 行），输出完整内容（不做智能对齐）：\n", len(oldLines), len(newLines))
	b.WriteString("--- 备份版本完整内容\n")
	b.WriteString(previewDiffLines(oldLines))
	b.WriteString("+++ 新文件完整内容\n")
	b.WriteString(previewDiffLines(newLines))
	return strings.TrimRight(b.String(), "\n")
}

// previewDiffLines 输出全部行（不再只取首尾若干行）。
func previewDiffLines(lines []string) string {
	if len(lines) == 0 {
		return "(空)\n"
	}
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "%6d  %s\n", i+1, line)
	}
	return b.String()
}

type diffLineOp struct {
	kind  byte
	text  string
	oldNo int
	newNo int
}

func splitDiffLines(content string) []string {
	if content == "" {
		return []string{}
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return strings.Split(normalized, "\n")
}

func diffLines(oldLines, newLines []string) []diffLineOp {
	n, m := len(oldLines), len(newLines)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	ops := make([]diffLineOp, 0)
	i, j := 0, 0
	for i < n && j < m {
		if oldLines[i] == newLines[j] {
			ops = append(ops, diffLineOp{kind: ' ', text: oldLines[i], oldNo: i + 1, newNo: j + 1})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffLineOp{kind: '-', text: oldLines[i], oldNo: i + 1, newNo: j + 1})
			i++
		} else {
			ops = append(ops, diffLineOp{kind: '+', text: newLines[j], oldNo: i + 1, newNo: j + 1})
			j++
		}
	}
	for i < n {
		ops = append(ops, diffLineOp{kind: '-', text: oldLines[i], oldNo: i + 1, newNo: j + 1})
		i++
	}
	for j < m {
		ops = append(ops, diffLineOp{kind: '+', text: newLines[j], oldNo: i + 1, newNo: j + 1})
		j++
	}
	return ops
}

func backupDirForWrite(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("缺少文件路径")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析文件路径失败: %v", err)
	}
	return filepath.Join(filepath.Dir(abs), backupDirName, sanitizeBackupName(filepath.Base(abs))), nil
}

func confirmFileWrite(in ConfirmFileWriteInput) (string, error) {
	if in.Path == "" {
		return "缺少必填参数: path（目标文件路径）", nil
	}
	if in.BackupId == "" {
		return "缺少必填参数: backupId（write_file 返回的备份 ID）", nil
	}
	if strings.ContainsAny(in.BackupId, `/\`+"\x00") {
		return "backupId 参数非法", nil
	}
	dir, err := backupDirForWrite(in.Path)
	if err != nil {
		return fmt.Sprintf("确认文件写入失败: %v", err), nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Sprintf("未找到备份目录: %s", dir), nil
		}
		return fmt.Sprintf("读取备份目录失败: %v", err), nil
	}
	prefix := strings.TrimSuffix(in.BackupId, ".bak")
	var matches []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == in.BackupId || strings.HasPrefix(name, prefix) {
			matches = append(matches, filepath.Join(dir, name))
		}
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return fmt.Sprintf("未找到备份: backupId=%s, 目录=%s", in.BackupId, dir), nil
	}
	deleted := 0
	for _, backupPath := range matches {
		if err := os.Remove(backupPath); err != nil {
			return fmt.Sprintf("删除备份失败: %s: %v", backupPath, err), nil
		}
		deleted++
	}
	return fmt.Sprintf("文件写入已确认: %s，已删除 %d 个对应备份（backupId=%s）", in.Path, deleted, in.BackupId), nil
}

// EditFileLines 替换指定行范围（需校验原始文本）
func EditFileLines(path string, startLine, endLine int, oldText, newText string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	if startLine < 1 || endLine < startLine {
		return fmt.Sprintf("行号参数错误: startLine=%d, endLine=%d", startLine, endLine), nil
	}

	// 兼容 LLM 多转义的字面量 \n（不含真实换行却含 \\n 的内容）
	oldText = normalizeMultilineArg(oldText)
	newText = normalizeMultilineArg(newText)

	// readLines 使用 ReadFileByLine 逐行流式读取（换行符已统一为 \n）
	lines, err := readLines(path)
	total := len(lines)
	if err != nil {
		return fmt.Sprintf("编辑文件失败: %v", err), nil
	}

	if endLine > total {
		return fmt.Sprintf("行号超出范围: 文件共 %d 行，请求结束行 %d", total, endLine), nil
	}

	actual := strings.Join(lines[startLine-1:endLine], "\n")
	if actual != oldText {
		return fmt.Sprintf("校验失败：目标行内容与预期不符。\n预期:\n%s\n实际:\n%s", oldText, actual), nil
	}

	newLines := strings.Split(toLF(newText), "\n")
	result := make([]string, 0, len(lines)-(endLine-startLine+1)+len(newLines))
	result = append(result, lines[:startLine-1]...)
	result = append(result, newLines...)
	result = append(result, lines[endLine:]...)

	sep := detectEol(path)
	if err := os.WriteFile(path, []byte(strings.Join(result, sep)), 0o644); err != nil {
		return fmt.Sprintf("编辑文件失败: %v", err), nil
	}
	return fmt.Sprintf("成功替换 L%d-L%d (total %d 行 → %d 行): %s",
		startLine, endLine, total, len(result), path), nil
}

// normalizeMultilineArg 处理多行参数（oldText/newText/content）被多转义的情况：
// 不含真实换行却含字面量 \\n 时整体反转义一次。
func normalizeMultilineArg(s string) string {
	if s != "" && !strings.ContainsRune(s, '\n') && strings.Contains(s, "\\n") {
		return unescapeLiteralOnce(s)
	}
	return s
}

// InsertFileLines 在指定行后插入内容（line=0 表示文件开头）
func InsertFileLines(path string, line int, content string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	content = normalizeMultilineArg(content)

	// readLines 使用 ReadFileByLine 逐行流式读取（换行符已统一为 \n）
	lines, err := readLines(path)
	if err != nil {
		return fmt.Sprintf("插入内容失败: %v", err), nil
	}

	if line < 0 || line > len(lines) {
		return fmt.Sprintf("行号错误: line=%d, 文件共 %d 行（有效范围: 0-%d）", line, len(lines), len(lines)), nil
	}

	newLines := strings.Split(toLF(content), "\n")
	result := make([]string, 0, len(lines)+len(newLines))
	result = append(result, lines[:line]...)
	result = append(result, newLines...)
	result = append(result, lines[line:]...)

	sep := detectEol(path)
	if err := os.WriteFile(path, []byte(strings.Join(result, sep)), 0o644); err != nil {
		return fmt.Sprintf("插入内容失败: %v", err), nil
	}
	return fmt.Sprintf("已在 L%d 后插入 %d 行: %s", line, len(newLines), path), nil
}

// DeleteFileLines 删除指定行范围（不允许删除全部行）
func DeleteFileLines(path string, startLine, endLine int) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	// readLines 使用 ReadFileByLine 逐行流式读取（换行符已统一为 \n）
	lines, err := readLines(path)
	if err != nil {
		return fmt.Sprintf("删除行失败: %v", err), nil
	}

	if startLine < 1 || endLine > len(lines) || startLine > endLine {
		return fmt.Sprintf("行号范围错误: startLine=%d, endLine=%d, 文件共 %d 行", startLine, endLine, len(lines)), nil
	}
	if endLine-startLine+1 >= len(lines) {
		return fmt.Sprintf("安全限制: 不允许删除全部 %d 行，请使用 delete_file 删除整个文件", len(lines)), nil
	}

	deleted := strings.Join(lines[startLine-1:endLine], "\n")
	result := make([]string, 0, len(lines))
	result = append(result, lines[:startLine-1]...)
	result = append(result, lines[endLine:]...)

	sep := detectEol(path)
	if err := os.WriteFile(path, []byte(strings.Join(result, sep)), 0o644); err != nil {
		return fmt.Sprintf("删除行失败: %v", err), nil
	}
	return fmt.Sprintf("已删除 L%d-L%d (%d 行): %s\n删除内容:\n%s",
		startLine, endLine, endLine-startLine+1, path, deleted), nil
}

// ListDirectory 列出目录内容
func ListDirectory(path string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（目录路径）", nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Sprintf("列出目录失败: %v", err), nil
	}
	if len(entries) == 0 {
		return "(空目录)", nil
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		icon := "📄"
		if e.IsDir() {
			icon = "📁"
		}
		lines = append(lines, fmt.Sprintf("%s %s", icon, e.Name()))
	}
	return strings.Join(lines, "\n"), nil
}

// FindFiles 按文件名模式查找（glob，最多 50 个，深度 5）
func FindFiles(root, pattern string) (string, error) {
	if root == "" {
		return "缺少必填参数: path（搜索根目录）", nil
	}
	if pattern == "" {
		return "缺少必填参数: pattern（文件名模式，如 *.sh）", nil
	}

	// glob 转正则
	escaped := regexp.QuoteMeta(pattern)
	escaped = strings.ReplaceAll(escaped, `\*`, `.*`)
	escaped = strings.ReplaceAll(escaped, `\?`, `.`)
	re, err := regexp.Compile("(?i)^" + escaped + "$")
	if err != nil {
		return fmt.Sprintf("模式无效: %v", err), nil
	}

	results := []string{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 5 || len(results) >= 50 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(results) >= 50 {
				return
			}
			full := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" {
					walk(full, depth+1)
				}
				continue
			}
			if re.MatchString(e.Name()) {
				results = append(results, full)
			}
		}
	}
	walk(root, 0)

	if len(results) == 0 {
		return "未找到匹配的文件", nil
	}
	sort.Strings(results)
	return fmt.Sprintf("找到 %d 个文件:\n%s", len(results), strings.Join(results, "\n")), nil
}

// FileInfo 获取文件/目录信息
func FileInfo(path string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Sprintf("获取文件信息失败: %v", err), nil
	}

	kind := "其他"
	if info.IsDir() {
		kind = "目录"
	} else if info.Mode().IsRegular() {
		kind = "文件"
	}

	size := info.Size()
	sizeStr := formatSize(size)

	lines := []string{
		fmt.Sprintf("路径: %s", path),
		fmt.Sprintf("类型: %s", kind),
		fmt.Sprintf("大小: %s (%d 字节)", sizeStr, size),
		fmt.Sprintf("修改时间: %s", info.ModTime().UTC().Format("2006-01-02T15:04:05.000Z")),
	}

	if !info.IsDir() && size > 100*1024 {
		lines = append(lines, "",
			"⚠️ 大文件提示：",
			fmt.Sprintf("此文件超过 100KB (%s)，不建议直接用 read_file 读取全部内容。", sizeStr),
			"建议使用 startLine/endLine 分段读取，或用 execute_command 配合 Select-String / grep 精确检索。")
	}
	return strings.Join(lines, "\n"), nil
}

// ReadBinaryFile 读取二进制文件（返回 base64 / hex 内容 + 元信息）
// offset 起始字节偏移；maxBytes 最多读取字节数（<=0 读取到文件末尾）；encoding 取 base64 或 hex
func ReadBinaryFile(path string, offset, maxBytes int64, encoding string) (string, error) {
	if path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Sprintf("读取二进制文件失败: %v", err), nil
	}
	if info.IsDir() {
		return fmt.Sprintf("读取二进制文件失败: %s 是目录，不是文件", path), nil
	}

	if offset < 0 {
		offset = 0
	}
	// 不再限制读取上限：maxBytes<=0 时读取到文件末尾
	if maxBytes <= 0 {
		maxBytes = info.Size() - offset
	}
	fileSize := info.Size()
	if offset >= fileSize {
		return fmt.Sprintf("偏移超出文件大小: offset=%d, 文件共 %d 字节", offset, fileSize), nil
	}

	toRead := maxBytes
	if offset+toRead > fileSize {
		toRead = fileSize - offset
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Sprintf("读取二进制文件失败: %v", err), nil
	}
	defer f.Close()

	// magic bytes：文件头前 16 字节
	headLen := int64(16)
	if fileSize < headLen {
		headLen = fileSize
	}
	head := make([]byte, headLen)
	if _, err := f.ReadAt(head, 0); err != nil && err != io.EOF {
		return fmt.Sprintf("读取二进制文件失败: %v", err), nil
	}

	buf := make([]byte, toRead)
	if _, err := f.ReadAt(buf, offset); err != nil && err != io.EOF {
		return fmt.Sprintf("读取二进制文件失败: %v", err), nil
	}

	var body string
	if encoding == "hex" {
		raw := hex.EncodeToString(buf)
		var sb strings.Builder
		for i := 0; i < len(raw); i += 2 {
			sb.WriteString(raw[i : i+2])
			sb.WriteByte(' ')
		}
		body = strings.TrimSpace(sb.String())
	} else {
		body = base64.StdEncoding.EncodeToString(buf)
	}

	rawMagic := hex.EncodeToString(head)
	var mb strings.Builder
	for i := 0; i < len(rawMagic); i += 2 {
		mb.WriteString(rawMagic[i : i+2])
		mb.WriteByte(' ')
	}

	header := []string{
		fmt.Sprintf("[二进制文件 %s]", path),
		fmt.Sprintf("大小: %s (%d 字节)", formatSize(fileSize), fileSize),
		fmt.Sprintf("magic bytes: %s", strings.TrimSpace(mb.String())),
		fmt.Sprintf("读取范围: offset=%d, 长度=%d 字节, 编码=%s", offset, toRead, encoding),
	}
	if toRead < fileSize-offset {
		header = append(header, "⚠️ 文件较大，仅返回部分内容，可再次调用 read_binary_file 并增大 offset 继续分段读取（仅 read_binary_file 支持 offset 参数）")
	}
	return strings.Join(header, "\n") + "\n\n" + body, nil
}

// ======================== Input Structs ========================

type ReadFileInput struct {
	Path      string `json:"path" jsonschema:"文件路径（绝对或相对路径）"`
	StartLine *int   `json:"startLine,omitempty" jsonschema:"起始行号（从1开始，包含）"`
	EndLine   *int   `json:"endLine,omitempty" jsonschema:"结束行号（从1开始，包含）"`
}

type WriteFileInput struct {
	Path    string `json:"path" jsonschema:"文件路径"`
	Content string `json:"content" jsonschema:"文件完整内容。多行时换行符使用 JSON 标准转义 \\n（只需1个反斜杠，不是2个或4个）"`
}

// ConfirmFileWriteInput 确认一次 write_file 成功，并删除对应历史备份。
type ConfirmFileWriteInput struct {
	Path     string `json:"path" jsonschema:"被写入的目标文件路径，与 write_file 的 path 一致"`
	BackupId string `json:"backupId" jsonschema:"write_file 返回的备份 ID，确认后删除该备份"`
}

type DeleteFileInput struct {
	Path string `json:"path" jsonschema:"文件路径"`
}

type ListDirectoryInput struct {
	Path string `json:"path" jsonschema:"目录路径"`
}

type FindFilesInput struct {
	Path    string `json:"path" jsonschema:"搜索根目录"`
	Pattern string `json:"pattern" jsonschema:"文件名 glob 模式（如 *.go, *.vue）"`
}

type FileInfoInput struct {
	Path string `json:"path" jsonschema:"文件或目录路径"`
}

type ReadBinaryFileInput struct {
	Path     string `json:"path" jsonschema:"文件路径"`
	Offset   int64  `json:"offset,omitempty" jsonschema:"起始字节偏移（默认0）"`
	MaxBytes int64  `json:"maxBytes,omitempty" jsonschema:"最多读取字节数（默认读取到文件末尾）"`
	Encoding string `json:"encoding,omitempty" jsonschema:"输出编码: base64（默认）或 hex"`
}


type EditFileLinesInput struct {
	Path      string `json:"path" jsonschema:"文件路径"`
	StartLine int    `json:"startLine" jsonschema:"起始行号（从1开始）"`
	EndLine   int    `json:"endLine" jsonschema:"结束行号（从1开始）"`
	OldText   string `json:"oldText" jsonschema:"目标行的预期原文（用于安全校验）。换行符使用 JSON 标准转义 \\n（只需1个反斜杠）"`
	NewText   string `json:"newText" jsonschema:"替换后的新文本。换行符使用 JSON 标准转义 \\n（只需1个反斜杠）"`
}

type InsertFileLinesInput struct {
	Path    string `json:"path" jsonschema:"文件路径"`
	Line    int    `json:"line" jsonschema:"在此行之后插入（0表示文件开头）"`
	Content string `json:"content" jsonschema:"要插入的文本内容。多行时换行符使用 JSON 标准转义 \\n（只需1个反斜杠）"`
}

type DeleteFileLinesInput struct {
	Path      string `json:"path" jsonschema:"文件路径"`
	StartLine int    `json:"startLine" jsonschema:"起始行号（从1开始）"`
	EndLine   int    `json:"endLine" jsonschema:"结束行号（从1开始）"`
}

// ======================== MCP 工具自注册 ========================

func init() {
	RegisterPathTool("filesystem", "read_file", "读取文件内容（支持按行范围读取）",
		func(in ReadFileInput) (string, error) { return ReadFile(in.Path, in.StartLine, in.EndLine) })
	RegisterPathTool("filesystem", "write_file", "写入文件（整体覆盖，自动创建目录、历史备份、变更日志，并返回备份与 diff）", handleWriteFile)
	RegisterPathTool("filesystem", "confirm_file_write", "确认 write_file 修改完成，并删除对应的历史备份文件", confirmFileWrite)
	RegisterPathTool("filesystem", "delete_file", "删除文件（记录变更日志）", handleDeleteFile)
	RegisterPathTool("filesystem", "list_directory", "列出目录内容",
		func(in ListDirectoryInput) (string, error) { return ListDirectory(in.Path) })
	RegisterPathTool("filesystem", "find_files", "按文件名 glob 模式搜索文件（最多50个，深度5）",
		func(in FindFilesInput) (string, error) { return FindFiles(in.Path, in.Pattern) })
	RegisterPathTool("filesystem", "file_info", "获取文件或目录的详细信息（大小、修改时间等）",
		func(in FileInfoInput) (string, error) { return FileInfo(in.Path) })
	RegisterPathTool("filesystem", "read_binary_file", "读取二进制文件（返回 base64/hex 编码内容 + 元信息）",
		func(in ReadBinaryFileInput) (string, error) {
			return ReadBinaryFile(in.Path, in.Offset, in.MaxBytes, in.Encoding)
		})
	RegisterPathTool("filesystem", "edit_file_lines", "替换文件指定行范围的内容（需提供原文校验）。oldText/newText如果有换行符，只需1个反斜杠，不要多加", handleEditFileLines)
	RegisterPathTool("filesystem", "insert_file_lines", "在文件指定行后插入新内容", handleInsertFileLines)
	RegisterPathTool("filesystem", "delete_file_lines", "删除文件指定行范围（不允许删除全部行）", handleDeleteFileLines)
}

// ======================== typed MCP handlers（带变更日志） ========================

func handleWriteFile(in WriteFileInput) (string, error) {
	if in.Path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	if in.Content == "" {
		return "缺少必填参数: content（文件内容不能为空）", nil
	}
	// 先归一化换行符，保证后续 diff / 变更日志与真正落盘的内容一致
	normalized, _ := normalizeContentForWrite(in.Path, in.Content)
	in.Content = normalized

	oldCode := ""
	isNewFile := true
	if _, err := os.Stat(in.Path); err == nil {
		if data, err := os.ReadFile(in.Path); err == nil {
			oldCode = string(data)
		}
		isNewFile = false
	}

	backupPath, backupID, err := createWriteBackup(in.Path, oldCode)
	if err != nil {
		return fmt.Sprintf("写入文件失败: 创建备份失败: %v", err), nil
	}

	result, err := WriteFile(in.Path, in.Content)
	if err != nil {
		removeWriteBackup(backupPath)
		return result, err
	}
	if strings.Contains(result, "失败") {
		removeWriteBackup(backupPath)
		return result, nil
	}

	changeType := "update"
	if isNewFile {
		changeType = "create"
	}
	_, _ = service.LogChange(service.LogChangeParams{
		FilePath: in.Path, ChangeType: changeType,
		Description: fmt.Sprintf("write_file 操作，备份ID=%s", backupID), OldCode: oldCode, NewCode: in.Content,
	})

	diffText := generateWriteDiff(oldCode, in.Content)
	var b strings.Builder
	b.WriteString(result)
	b.WriteString("\n\n[写入备份]\n")
	fmt.Fprintf(&b, "backupId: %s\n", backupID)
	fmt.Fprintf(&b, "backupPath: %s\n", backupPath)
	b.WriteString("历史备份目录会保留未确认版本。确认修改无误后请调用 confirm_file_write 删除该备份。\n")
	b.WriteString("\n[备份与写入后文件 diff]\n")
	b.WriteString(diffText)
	return b.String(), nil
}

func handleDeleteFile(in DeleteFileInput) (string, error) {
	if in.Path == "" {
		return "缺少 path 参数", nil
	}
	oldCode := ""
	if data, err := os.ReadFile(in.Path); err == nil {
		oldCode = string(data)
	}
	if err := os.Remove(in.Path); err != nil {
		return fmt.Sprintf("删除文件失败: %v", err), nil
	}
	_, _ = service.LogChange(service.LogChangeParams{
		FilePath: in.Path, ChangeType: "delete",
		Description: "delete_file 操作", OldCode: oldCode, NewCode: "",
	})
	return fmt.Sprintf("文件已删除: %s", in.Path), nil
}

func handleEditFileLines(in EditFileLinesInput) (string, error) {
	if in.Path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	oldCode := ""
	if data, err := os.ReadFile(in.Path); err == nil {
		oldCode = string(data)
	}
	result, err := EditFileLines(in.Path, in.StartLine, in.EndLine, in.OldText, in.NewText)
	if err != nil {
		return result, err
	}
	if !strings.Contains(result, "失败") && !strings.Contains(result, "校验失败") {
		newCode := ""
		if data, err := os.ReadFile(in.Path); err == nil {
			newCode = string(data)
		}
		_, _ = service.LogChange(service.LogChangeParams{
			FilePath: in.Path, ChangeType: "update", Description: "edit_file_lines 操作", OldCode: oldCode, NewCode: newCode,
		})
	}
	return result, nil
}

func handleInsertFileLines(in InsertFileLinesInput) (string, error) {
	if in.Path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	oldCode := ""
	if data, err := os.ReadFile(in.Path); err == nil {
		oldCode = string(data)
	}
	result, err := InsertFileLines(in.Path, in.Line, in.Content)
	if err != nil {
		return result, err
	}
	if !strings.Contains(result, "失败") {
		newCode := ""
		if data, err := os.ReadFile(in.Path); err == nil {
			newCode = string(data)
		}
		_, _ = service.LogChange(service.LogChangeParams{
			FilePath: in.Path, ChangeType: "update", Description: "insert_file_lines 操作", OldCode: oldCode, NewCode: newCode,
		})
	}
	return result, nil
}

func handleDeleteFileLines(in DeleteFileLinesInput) (string, error) {
	if in.Path == "" {
		return "缺少必填参数: path（文件路径）", nil
	}
	oldCode := ""
	if data, err := os.ReadFile(in.Path); err == nil {
		oldCode = string(data)
	}
	result, err := DeleteFileLines(in.Path, in.StartLine, in.EndLine)
	if err != nil {
		return result, err
	}
	if !strings.Contains(result, "失败") && !strings.Contains(result, "安全限制") {
		newCode := ""
		if data, err := os.ReadFile(in.Path); err == nil {
			newCode = string(data)
		}
		_, _ = service.LogChange(service.LogChangeParams{
			FilePath: in.Path, ChangeType: "update", Description: "delete_file_lines 操作", OldCode: oldCode, NewCode: newCode,
		})
	}
	return result, nil
}