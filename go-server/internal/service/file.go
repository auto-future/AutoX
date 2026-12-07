package service

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AutoX/go-server/internal/config"
)

// ======================== 文件树 ========================

// FileTreeNode 文件树节点
type FileTreeNode struct {
	Name     string          `json:"name"`
	Path     string          `json:"path"`
	Type     string          `json:"type"`
	Size     *int64          `json:"size,omitempty"`
	Children []*FileTreeNode `json:"children,omitempty"`
}

// BuildFileTree 构建文件树（仅一层，前端懒加载）
func BuildFileTree(dirPath string) []*FileTreeNode {
	actualDir := config.AppDir
	if dirPath != "" {
		trimmed := strings.TrimSpace(dirPath)
		if filepath.IsAbs(trimmed) {
			actualDir = filepath.Clean(ensureDriveLetter(trimmed))
		} else {
			actualDir = ResolvePath(trimmed)
		}
	}

	entries, err := os.ReadDir(actualDir)
	if err != nil {
		return []*FileTreeNode{}
	}

	nodes := []*FileTreeNode{}
	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(actualDir, name)
		if entry.IsDir() {
			nodes = append(nodes, &FileTreeNode{Name: name, Path: full, Type: "directory"})
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		nodes = append(nodes, &FileTreeNode{Name: name, Path: full, Type: "file", Size: &size})
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Type != nodes[j].Type {
			return nodes[i].Type == "directory"
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	return nodes
}

// ensureDriveLetter Windows 下补全缺失的盘符
func ensureDriveLetter(p string) string {
	if os.PathSeparator != '\\' {
		return p
	}
	if len(p) > 0 && (p[0] == '\\' || p[0] == '/') {
		if len(p) < 2 || p[1] != ':' {
			wd, err := os.Getwd()
			if err == nil && len(wd) >= 2 && wd[1] == ':' {
				return string(wd[0]) + ":" + p
			}
		}
	}
	return p
}

// ResolvePath 解析路径：绝对路径直接返回，相对路径基于 AppDir
func ResolvePath(relPath string) string {
	trimmed := strings.TrimSpace(relPath)
	if filepath.IsAbs(trimmed) {
		return filepath.Clean(ensureDriveLetter(trimmed))
	}
	normalized := strings.ReplaceAll(trimmed, "/", string(os.PathSeparator))
	return filepath.Join(config.AppDir, normalized)
}

// ReadFileContent 读取文件内容（UTF-8）
func ReadFileContent(relPath string) (string, error) {
	abs := ResolvePath(relPath)
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// WriteFileContent 写入文件内容（强制 UTF-8）
func WriteFileContent(relPath, content string) error {
	abs := ResolvePath(relPath)
	if dir := filepath.Dir(abs); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	return os.WriteFile(abs, []byte(content), 0o644)
}

// ======================== 路径安全校验 ========================

// AssertSafePath 确保路径在允许的目录内（通用模式下跳过检查）
func AssertSafePath(filePath string, allowedDirs []string, generalMode bool) error {
	if generalMode {
		return nil
	}
	resolved, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}
	for _, dir := range allowedDirs {
		absDir, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(absDir, resolved)
		if err != nil {
			continue
		}
		if !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
			return nil
		}
	}
	return fmt.Errorf("路径 %s 不在允许的目录范围内", filePath)
}

// ======================== 文件/目录操作 ========================

// DeletePath 删除文件或目录（目录递归删除）
func DeletePath(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("缺少必填参数: path")
	}
	abs := ResolvePath(path)
	return os.RemoveAll(abs)
}

// copyDir 递归复制目录
func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		s := filepath.Join(src, entry.Name())
		d := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(s, d); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(s, d); err != nil {
			return err
		}
	}
	return nil
}

// copyFile 复制单个文件
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// resolveTargetPath 计算粘贴/复制/移动的目标路径
func resolveTargetPath(src, destDir string) (string, string, error) {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(destDir) == "" {
		return "", "", fmt.Errorf("缺少必填参数: path 或 destDir")
	}
	srcAbs := ResolvePath(src)
	if _, err := os.Lstat(srcAbs); err != nil {
		return "", "", err
	}
	destAbs := ResolvePath(destDir)
	dir := destAbs
	if info, err := os.Stat(destAbs); err == nil && !info.IsDir() {
		// destDir 实际传成文件时，落到其父目录
		dir = filepath.Dir(destAbs)
	}
	target := filepath.Join(dir, filepath.Base(srcAbs))
	if strings.EqualFold(filepath.Clean(srcAbs), filepath.Clean(target)) {
		return "", "", fmt.Errorf("源路径和目标路径相同")
	}
	if _, err := os.Lstat(target); err == nil {
		return "", "", fmt.Errorf("目标已存在: %s", target)
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	return srcAbs, target, nil
}

// CopyPath 复制文件或目录到目标目录，返回实际写入路径
func CopyPath(src, destDir string) (string, error) {
	srcAbs, target, err := resolveTargetPath(src, destDir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(srcAbs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		if err := copyDir(srcAbs, target); err != nil {
			return "", err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		if err := copyFile(srcAbs, target); err != nil {
			return "", err
		}
	}
	return target, nil
}

// MovePath 移动文件或目录到目标目录，返回实际写入路径
func MovePath(src, destDir string) (string, error) {
	srcAbs, target, err := resolveTargetPath(src, destDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(srcAbs, target); err == nil {
		return target, nil
	}
	// Windows 跨盘或文件系统限制时退化为复制 + 删除
	info, err := os.Stat(srcAbs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		if err := copyDir(srcAbs, target); err != nil {
			return "", err
		}
	} else {
		if err := copyFile(srcAbs, target); err != nil {
			return "", err
		}
	}
	if err := os.RemoveAll(srcAbs); err != nil {
		return "", err
	}
	return target, nil
}

// RenamePath 重命名文件或目录，返回新路径
func RenamePath(path, newName string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(newName) == "" {
		return "", fmt.Errorf("缺少必填参数: path 或 newName")
	}
	newName = strings.TrimSpace(newName)
	if newName == "." || newName == ".." || strings.ContainsAny(newName, `\/`) {
		return "", fmt.Errorf("非法的新名称: %s", newName)
	}
	srcAbs := ResolvePath(path)
	if _, err := os.Lstat(srcAbs); err != nil {
		return "", err
	}
	target := filepath.Join(filepath.Dir(srcAbs), newName)
	if strings.EqualFold(filepath.Clean(srcAbs), filepath.Clean(target)) {
		return "", fmt.Errorf("新名称与原名称相同")
	}
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("目标已存在: %s", target)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(srcAbs, target); err != nil {
		return "", err
	}
	return target, nil
}

// MkdirPath 在指定目录下新建文件夹，返回新路径
func MkdirPath(parentDir, name string) (string, error) {
	if strings.TrimSpace(parentDir) == "" || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("缺少必填参数: parentDir 或 name")
	}
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || strings.ContainsAny(name, `\/`) {
		return "", fmt.Errorf("非法的文件夹名称: %s", name)
	}
	parentAbs := ResolvePath(parentDir)
	target := filepath.Join(parentAbs, name)
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("目标已存在: %s", target)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	return target, nil
}
