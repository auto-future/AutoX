package service

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AutoX/go-server/internal/config"
)

// ======================== 文件树 ========================

var ignoredDirs = map[string]bool{
	"node_modules": true, ".git": true, ".idea": true, "dist": true, "__pycache__": true,
	"images": true, ".vscode": true, ".next": true, ".nuxt": true, ".output": true,
	".cache": true, ".turbo": true, ".vercel": true, ".netlify": true,
}

var ignoredExts = map[string]bool{
	".jar": true, ".tar": true, ".gz": true, ".tgz": true, ".zip": true, ".png": true,
	".jpg": true, ".jpeg": true, ".ico": true, ".woff": true, ".woff2": true, ".ttf": true,
	".eot": true, ".docx": true, ".xlsx": true,
}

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
		if ignoredDirs[name] {
			continue
		}
		if ignoredExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		full := filepath.Join(actualDir, name)
		if entry.IsDir() {
			nodes = append(nodes, &FileTreeNode{Name: name, Path: full, Type: "directory"})
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 500*1024 {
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
