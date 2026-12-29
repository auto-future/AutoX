// Package config 提供应用路径与运行配置。
//
// 路径解析规则（与 TypeScript 版保持一致）：
//   - APP_DIR：应用根目录（包含 frontend/、server/ 等），默认取可执行文件所在目录
//   - DATA_DIR：数据目录（app.db、向量库、链路图），支持 ACM_DATA_DIR 环境变量覆盖
//
// 用户可在「设置」页修改「数据库存储位置」与「默认工作目录」。
// 由于数据目录必须在进程启动时确定，修改后写入引导配置文件
// <AppDir>/acm-config.json，下次启动时优先读取。
package config

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	// AppDir 应用根目录
	AppDir string
	// DataDir 数据目录
	DataDir string
	// Port HTTP 监听端口
	Port int
	// Host 监听地址
	Host string
	// DefaultWorkspace 工作区默认目录（AI 助手左侧「工作区」面板默认打开的目录）
	DefaultWorkspace string
	// DataRoot 数据存储默认根目录（文件读写工具未指定路径时的默认根目录）
	// 与 DefaultWorkspace 职责分离：前者只影响工作区面板展示，后者是文件工具的根目录。
	DataRoot string
	// ToolResultLLM 是否启用 LLM 对工具结果做结构化识别（tool_result step）。
	// 默认 true：由 LLM 识别后的结果才会以 tool_result step 封装并写入上下文。
	// 设为 false 时退化为纯规则识别（零成本、零延迟，但摘要/关键词质量较弱）。
	ToolResultLLM bool

	// EmbeddedFS 可选的内嵌前端资源（桌面版单 exe 分发时由 desktop 包注入）。
	// 其根目录应直接包含 index.html、assets/ 等前端构建产物。
	// 磁盘上的 FrontendDist() 不存在时，静态文件服务会回退到这里。
	EmbeddedFS fs.FS
)

// BootstrapConfig 引导配置（存放在 AppDir 下，独立于数据目录）。
//
// 【为什么单独放一个文件】数据目录本身是可配置的，如果把「数据目录位置」
// 存在数据目录里，一旦用户改了位置就再也找不到这条记录了。
type BootstrapConfig struct {
	// DataDir 数据库/向量库等用户数据的存放目录
	DataDir string `json:"dataDir,omitempty"`
	// DefaultWorkspace 工作区默认目录（仅影响工作区面板默认打开位置）
	DefaultWorkspace string `json:"defaultWorkspace,omitempty"`
	// DataRoot 数据存储默认根目录（文件读写工具的默认根目录）
	DataRoot string `json:"dataRoot,omitempty"`
	// ToolResultLLM 是否启用 LLM 对工具结果做结构化识别（tool_result step）。
	// 关闭时退化为规则识别（零成本、零延迟）；开启后对「有实质内容」的结果调用模型
	// 生成更准确的关键词/摘要/文件/操作类型。指针类型用于区分「未配置」（默认开启）与「显式关闭」。
	ToolResultLLM *bool `json:"toolResultLLM,omitempty"`
}

// BootstrapPath 返回引导配置文件路径。
func BootstrapPath() string { return filepath.Join(AppDir, "acm-config.json") }

// LoadBootstrap 读取引导配置，文件不存在或解析失败时返回空配置。
func LoadBootstrap() BootstrapConfig {
	var cfg BootstrapConfig
	data, err := os.ReadFile(BootstrapPath())
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(data, &cfg)
	return cfg
}

// SaveBootstrap 写入引导配置。
func SaveBootstrap(cfg BootstrapConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(BootstrapPath(), data, 0o644)
}

// Init 初始化全局配置。必须在任何其他包使用前调用。
func Init() {
	AppDir = resolveAppDir()

	boot := LoadBootstrap()
	DataDir = resolveDataDir(boot.DataDir)
	DefaultWorkspace = boot.DefaultWorkspace
	DataRoot = boot.DataRoot
	// tool_result 的 LLM 识别默认开启（未配置时视为 true）。
	ToolResultLLM = boot.ToolResultLLM == nil || *boot.ToolResultLLM

	Port = 3200
	if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			Port = n
		}
	}
	Host = os.Getenv("HOST")
	if Host == "" {
		Host = "0.0.0.0"
	}

	_ = os.MkdirAll(DataDir, 0o755)
}

// SetDataDir 运行时切换数据目录（设置页 / 初始配置向导保存后立即生效）。
func SetDataDir(dir string) { DataDir = dir }

// SetDataRoot 运行时更新数据存储默认根目录（设置页保存后立即生效）。
func SetDataRoot(dir string) { DataRoot = dir }

// SetToolResultLLM 运行时更新「工具结果 LLM 识别」开关（设置页保存后立即生效）。
func SetToolResultLLM(enabled bool) { ToolResultLLM = enabled }

// EffectiveDataRoot 返回实际生效的数据根目录。
// 优先级：DataRoot > DefaultWorkspace > AppDir，保证文件工具始终有可用根目录。
func EffectiveDataRoot() string {
	if DataRoot != "" {
		return DataRoot
	}
	if DefaultWorkspace != "" {
		return DefaultWorkspace
	}
	return AppDir
}

// resolveAppDir 解析应用根目录。
// 优先使用 ACM_APP_DIR 环境变量；否则取可执行文件所在目录；
// 若可执行文件位于 bin/ 子目录，则上跳一级。
func resolveAppDir() string {
	if v := os.Getenv("ACM_APP_DIR"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
	}
	exe, err := os.Executable()
	if err != nil {
		wd, _ := os.Getwd()
		return wd
	}
	dir := filepath.Dir(exe)
	// go run / IDE 调试场景：可执行文件在临时目录，回退到工作目录
	if strings.Contains(dir, "go-build") || strings.HasPrefix(filepath.Base(dir), "go-build") ||
		strings.Contains(dir, "JetBrains") {
		wd, _ := os.Getwd()
		return wd
	}
	// 若在 bin/ 下，上跳一级
	if strings.EqualFold(filepath.Base(dir), "bin") {
		return filepath.Dir(dir)
	}
	return dir
}

// resolveDataDir 解析数据目录。
// 优先级：引导配置文件（用户在设置页配置）> ACM_DATA_DIR 环境变量 > <AppDir>/.data
// 【重要】配置优先于环境变量：避免用户已在设置页指定数据目录后，
// 重启时又被残留的 ACM_DATA_DIR 环境变量覆盖，导致连到别的数据库、看起来像配置丢失。
func resolveDataDir(fromBootstrap string) string {
	if fromBootstrap != "" {
		if abs, err := filepath.Abs(fromBootstrap); err == nil {
			return abs
		}
	}
	if v := os.Getenv("ACM_DATA_DIR"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
	}
	return filepath.Join(AppDir, ".data")
}

// DBPath 返回 SQLite 数据库文件路径。
func DBPath() string { return filepath.Join(DataDir, "app.db") }

// EmbeddingDir 返回 Embedding 模型文件的默认存放目录。
func EmbeddingDir() string {
	return filepath.Join(EffectiveDataRoot(), "embedding")
}

// BGEModelsDir 返回 Embedding 模型文件的默认存放目录。
// 保留旧函数名以兼容已有调用，实际目录统一使用 embedding。
func BGEModelsDir() string {
	return EmbeddingDir()
}

// FrontendDist 返回前端构建产物目录。
// 优先使用 <AppDir>/frontend/dist；若不存在，回退到 <AppDir>/../frontend/dist
// （开发场景：go-server 与 frontend 平级）。
func FrontendDist() string {
	primary := filepath.Join(AppDir, "frontend", "dist")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	fallback := filepath.Join(filepath.Dir(AppDir), "frontend", "dist")
	if _, err := os.Stat(fallback); err == nil {
		return fallback
	}
	return primary
}

// FrontendDistExists 判断磁盘上是否存在可用的前端构建产物。
func FrontendDistExists() bool {
	_, err := os.Stat(filepath.Join(FrontendDist(), "index.html"))
	return err == nil
}

// HasEmbeddedFrontend 判断是否注入了内嵌前端资源。
func HasEmbeddedFrontend() bool {
	if EmbeddedFS == nil {
		return false
	}
	_, err := fs.Stat(EmbeddedFS, "index.html")
	return err == nil
}