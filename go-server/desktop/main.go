// Command desktop 是「自主代码管理平台」的 Windows 桌面版入口。
//
// 与 go-server（服务端模式）的区别：
//   - 不打开浏览器，而是用 Wails + WebView2 打开原生窗口
//   - 前端资源内嵌进 exe，单文件分发，双击即用
//   - 内部仍启动一个仅监听 127.0.0.1 的 HTTP 服务，窗口加载该地址
//     （这样 SSE 流式响应、fetch、EventSource 全部走标准 HTTP，行为与服务端模式完全一致）
//   - 数据目录默认 %APPDATA%\AutoX，避免安装在 Program Files 时无写权限
//
// 构建：
//
//	cd go-server/desktop
//	wails build -clean -platform windows/amd64
package main

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/AutoX/go-server/internal/api"
	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/db"
	"github.com/AutoX/go-server/internal/embedserver"

	"github.com/AutoX/go-server/internal/service"
	"github.com/AutoX/go-server/internal/tools"
)

// Version 版本号（构建时可通过 -ldflags 覆盖）
var Version = "3.0.0-desktop"

// frontendDist 内嵌前端构建产物（构建前由 build-desktop.ps1 从 ../frontend/dist 复制而来）
//
//go:embed all:frontend/dist
var frontendDist embed.FS

// loadingHTML 窗口启动时的占位页，避免白屏
//
//go:embed loading.html
var loadingHTML []byte

// embeddedModels 桌面端内置 ONNX embedding 模型资源（构建时随 exe 一起嵌入）。
//
//go:embed all:embed/embedding
var embeddedModels embed.FS

// app 持有运行时状态
type app struct {
	ctx       context.Context
	server    *http.Server
	addr      string
	navigated sync.Once
}

func main() {
	// ── 0. 早期崩溃兜底：捕获 setupLogging 之前的 panic ──
	// 此时日志系统尚未初始化，只能直接写文件
	defer func() {
		if r := recover(); r != nil {
			crashFile := "crash-early.log"
			if config.DataDir != "" {
				crashFile = filepath.Join(config.DataDir, "logs", "crash-early.log")
			}
			if f, err := os.OpenFile(crashFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				fmt.Fprintf(f, "\n========== [EARLY CRASH] %s ==========\n", time.Now().Format("2006-01-02 15:04:05"))
				fmt.Fprintf(f, "Panic: %v\n\n%s\n", r, debug.Stack())
				f.Close()
			}
			os.Exit(1)
		}
	}()

	// ── 1. 数据目录：桌面版首次运行时把默认目录写入引导配置 ──
	// 【重要】不再通过 ACM_DATA_DIR 环境变量传递默认数据目录。
	// 环境变量会覆盖用户后续在设置页配置的路径，导致重启后数据目录被重置。
	// 改为：仅当引导配置里没有 dataDir 时，写入一次默认 AppData 路径，
	// 之后一切以引导配置（用户设置）为准。
	config.Init()
	if config.LoadBootstrap().DataDir == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			boot := config.LoadBootstrap()
			boot.DataDir = filepath.Join(dir, "autox")
			_ = config.SaveBootstrap(boot)
			// 重新初始化以应用刚写入的默认数据目录
			config.Init()
		}
	}
	// 桌面版内置 ONNX embedding 模型；启动本地服务时自动释放到数据目录，无需下载。
	embedserver.ConfigureEmbeddedAssets(embeddedModels, "embed/embedding")

	// 桌面版固定监听本机回环，不对外暴露
	os.Setenv("HOST", "127.0.0.1")

	// ── 禁用 WebView2 的触摸板手势导航与捏合缩放 ──
	// 默认情况下，触摸板双指左右滑动会被 WebView2 识别为「历史导航」（前进/后退），
	// 表现为整个页面被拉跑；双指上下滑动则触发 overscroll 橡皮筋回弹。
	// 通过 Chromium 启动参数关闭这两类手势，页面只保留内容区自身的纵向滚动。
	setWebView2Args()

	// ── 2. 日志写文件（GUI 程序无控制台，stdout 会丢失）──
	setupLogging()

	// ── 2.1 崩溃恢复：捕获 panic 并写入日志，防止闪退无任何信息 ──
	defer crashRecover()

	// ── 2.2 信号处理：捕获 SIGINT/SIGTERM 优雅退出 ──
	quit := setupSignalHandler()
	defer stopSignalHandler(quit)

	// ── 2.3 心跳日志：每 5 分钟输出一次，便于定位崩溃时间点 ──
	go heartbeatLogger()

	// ── 3. 注入内嵌前端资源 ──
	if sub, err := fs.Sub(frontendDist, "frontend/dist"); err == nil {
		if _, statErr := fs.Stat(sub, "index.html"); statErr == nil {
			config.EmbeddedFS = sub
			log.Printf("[Desktop] 已加载内嵌前端资源")
		} else {
			log.Printf("[Desktop] 内嵌前端资源缺少 index.html，将回退到磁盘目录: %v", statErr)
		}
	}

	// ── 4. 初始化数据库与工具层 ──
	if _, err := db.Get(); err != nil {
		fatalDialog("数据库初始化失败", err)
		return
	}
	defer db.Close()

	service.SetToolSpecsProvider(tools.ToolSpecs)
	service.SetToolCaller(tools.CallTool)
	service.SetToolCallerOutput(tools.CallToolRich)

	// ── 4.1 重置上次运行残留的进程状态 ──
	service.ResetProjectProcessesOnBoot()

	// ── 4.1.1 重置上次运行中断的任务状态（崩溃/强制关闭）──
	service.ResetIncompleteTasksOnBoot()

	// ── 4.2 初始化本地内置 MCP Server（每个域一个独立 Server）──
	builtinSessions, err := tools.InitBuiltinMcpServers()
	if err != nil {
		log.Printf("[Desktop] 内置 MCP Server 初始化失败: %v", err)
	} else {
		for _, s := range builtinSessions {
			if err := service.McpGetPool().RegisterLocalSession(s.Session, s.Group); err != nil {
				log.Printf("[Desktop] 注册本地 MCP session [%s] 失败: %v", s.Group, err)
			}
		}
	}

	// ── 4.3 加载远程 MCP Server（已注册的）──
	if err := service.McpGetPool().Reload(); err != nil {
		log.Printf("[Desktop] 加载远程 MCP Server 失败: %v", err)
	}

	// ── 4.4 启动队列监控线程 ──
	service.StartQueueMonitor()
	defer service.StopQueueMonitor()

	// ── 4.5 启动 Embedding 引擎和本地服务（与 Go 后端共用同一实现）──
	embedserver.StartIfReady()
	service.GetEmbeddingEngine() // 触发引擎初始化，异步检测连通性并打印日志

	// ── 5. 启动内部 HTTP 服务（随机空闲端口）──
	a := &app{}
	if err := a.startServer(); err != nil {
		fatalDialog("本地服务启动失败", err)
		return
	}
	defer a.stopServer()

	log.Printf("[Desktop] 本地服务已启动: %s", a.addr)
	log.Printf("[Desktop] 数据目录: %s", config.DataDir)

	// ── 6. 打开桌面窗口 ──
	// Frameless: 去掉原生标题栏，标题栏（含菜单和最小化/最大化/关闭按钮）由前端自绘，
	// 拖拽与边缘缩放由 window.go 里的 Win32 子类化处理，体验与原生窗口一致。
	//
	// 尺寸说明：这里的 1280×820 只是「期望值」，实际尺寸在 OnStartup 里由
	// fitWindowToScreen() 按屏幕工作区重新计算并居中，避免在小屏 / 高缩放下
	// 窗口超出屏幕且无边框拉不回来。
	err = wails.Run(&options.App{
		Title:     "自主代码管理平台",
		Width:     1280,
		Height:    820,
		MinWidth:  900,
		MinHeight: 600,
		Frameless: true,
		AssetServer: &assetserver.Options{
			// 占位页，DOM 就绪后立即跳转到本地 HTTP 服务
			Assets: newLoadingFS(),
		},
		// 与前端内容区同色（#f5f6f8）。窗口底色在 WebView2 内容渲染前、
		// 以及滚动越界（overscroll）时可见，用深色会在上下拉动时露出黑边。
		BackgroundColour: &options.RGBA{R: 245, G: 246, B: 248, A: 1},
		OnStartup:        a.onStartup,
		OnDomReady:       a.onDomReady,
		OnShutdown:       a.onShutdown,
		Windows: &windows.Options{
			WebviewUserDataPath: filepath.Join(config.DataDir, "webview"),
			DisableWindowIcon:   false,
			Theme:               windows.SystemDefault,
			// 完全去掉原生窗口装饰（标题栏、边框），由前端自绘标题栏接管
			DisableFramelessWindowDecorations: true,

			// ── 禁止页面缩放（双指捏合 / Ctrl+滚轮 / Ctrl+加减）──
			// 这三个开关走的是 WebView2 官方设置 API，在 WebView2 环境创建后由
			// wails internal/frontend/desktop/windows/frontend.go 调用：
			//   settings.PutIsZoomControlEnabled(opts.IsZoomControlEnabled)
			//   settings.PutIsPinchZoomEnabled(!opts.DisablePinchZoom)
			//   chromium.PutZoomFactor(opts.ZoomFactor)
			//
			// 【重要】DisablePinchZoom 的零值是 false，Wails 会据此调用
			// PutIsPinchZoomEnabled(true) —— 也就是「主动打开捏合缩放」。
			// 这正是此前 WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS 里的 --disable-pinch
			// 迟迟不生效的原因：命令行 flag 被这里的 API 调用覆盖了。
			// 必须显式置为 true。
			DisablePinchZoom: true,
			// 关掉缩放控件（Ctrl+滚轮、Ctrl+加减、部分触控板捏合最终都走这条路径）
			IsZoomControlEnabled: false,
			// WebView2 的页面缩放比例持久化在 userData 目录里，
			// 用户此前若缩放到 125%，即使禁用了缩放能力，重启后仍是 125%。
			// ZoomFactor > 0 时 Wails 会调用 PutZoomFactor，强制每次启动复位到 100%。
			ZoomFactor: 1.0,
		},
		Debug: options.Debug{OpenInspectorOnStartup: false},
	})
	if err != nil {
		log.Printf("[Desktop] 窗口异常退出: %v", err)
	}
}

// startServer 在 127.0.0.1 的随机空闲端口启动 HTTP 服务
func (a *app) startServer() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("监听本地端口失败: %w", err)
	}
	a.addr = "http://" + ln.Addr().String()

	// 桌面专用路由（窗口控制 + 初始配置）优先匹配，其余全部交给通用 API 路由
	mux := http.NewServeMux()
	mux.HandleFunc("/api/desktop/window/", a.handleWindow)
	mux.HandleFunc("/api/desktop/setup/status", handleSetupStatus)
	mux.HandleFunc("/api/desktop/setup/complete", handleSetupComplete)
	mux.HandleFunc("/api/desktop/setup/reset", handleSetupReset)
	mux.HandleFunc("/setup", a.serveSetupPage)
	mux.Handle("/", api.Router())

	a.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 30 * time.Second,
		// 智能体流式响应可能持续很久，不设置 WriteTimeout
	}

	go func() {
		if err := a.server.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("[Desktop] HTTP 服务异常: %v", err)
		}
	}()
	return nil
}

// stopServer 优雅关闭 HTTP 服务
func (a *app) stopServer() {
	if a.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = a.server.Shutdown(ctx)
}

// onStartup 窗口创建后记录上下文
func (a *app) onStartup(ctx context.Context) {
	a.ctx = ctx
	// 子类化窗口过程，恢复无边框窗口的拖拽 / 边缘缩放 / 双击最大化
	installWindowSubclass()
	// 按屏幕工作区适配窗口尺寸并居中，防止默认尺寸超出屏幕后拉不回来
	fitWindowToScreen(ctx)
	log.Printf("[Desktop] 窗口已创建，本地服务地址: %s", a.addr)
}

// onDomReady 占位页 DOM 就绪后，把窗口导航到本地 HTTP 服务。
//
// 为什么不用 AssetServer 直接代理：Wails 的 AssetServer 会缓冲整个响应体，
// 导致 /api/ai/chat/stream 这类 SSE 流式接口无法逐块推送。
// 导航到真实 HTTP 地址后，所有请求（fetch / EventSource / SSE）都是标准 HTTP 行为。
func (a *app) onDomReady(ctx context.Context) {
	// 窗口句柄可能到这一步才真正就绪，再尝试一次（内部幂等）
	installWindowSubclass()

	// 尺寸适配：onStartup 时窗口可能还没创建完成（FindWindowW 返回 0），
	// 这里再补一次；Wails 也可能在窗口显示后按 Width/Height 重设尺寸，
	// 所以延迟一点再适配，确保最终尺寸落在屏幕工作区内。
	go func() {
		for i := 0; i < 8; i++ {
			time.Sleep(250 * time.Millisecond)
			if findMainWindow() != 0 {
				fitWindowToScreen(ctx)
				installWindowSubclass()
				return
			}
		}
	}()

	// OnDomReady 在每次页面加载完成后都会触发（包括导航到本地服务之后），
	// 必须只跳转一次，否则会陷入无限重定向循环。
	a.navigated.Do(func() {
		// 首次运行时跳转到初始配置页，否则进入主界面
		target := "/?desktop=1"
		if isFirstRun() {
			target = "/setup?desktop=1"
			log.Printf("[Desktop] 首次运行，进入初始配置页")
		}
		js := fmt.Sprintf("window.location.replace(%q)", a.addr+target)
		runtime.WindowExecJS(ctx, js)
		log.Printf("[Desktop] 窗口已导航到: %s", a.addr+target)
	})
}

// onShutdown 窗口关闭时释放资源
func (a *app) onShutdown(ctx context.Context) {
	log.Printf("[Desktop] 窗口关闭，正在退出...")
	embedserver.Stop()
	a.stopServer()
}

// setupLogging 把日志同时写入 <DataDir>/logs/desktop.log
func setupLogging() {
	logDir := filepath.Join(config.DataDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(logDir, "desktop.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_SYNC, 0o644)
	if err != nil {
		return
	}
	// 保存原始 stderr，供从命令行启动桌面版时在终端回显日志
	realStderr := os.Stderr
	// 桌面 GUI 无控制台：service 层用 fmt.Printf（写 os.Stdout）打印工具调用记录，
	// 若不重定向会直接丢失（finish_task 等工具调用记录进不了 desktop.log）。
	// 这里把 stdout/stderr 都指向日志文件，保证这些记录也落盘。
	os.Stdout = f
	os.Stderr = f
	// log 包输出同时写日志文件和原始 stderr（从终端启动时可见）
	log.SetOutput(io.MultiWriter(f, realStderr))
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("========== 桌面版启动 v%s ==========", Version)

	// 检查上次运行是否异常退出（崩溃检测）
	marker := filepath.Join(logDir, ".running")
	if data, err := os.ReadFile(marker); err == nil {
		log.Printf("[Crash] ⚠ 检测到上次运行可能异常退出 (最后记录: %s)", strings.TrimSpace(string(data)))
	}
	_ = os.WriteFile(marker, []byte(time.Now().Format("2006-01-02 15:04:05")), 0o644)
}

// heartbeatLogger 定期输出心跳日志，帮助定位闪退时间点
func heartbeatLogger() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		log.Printf("[Heartbeat] 应用运行中 goroutines=%d", goruntime.NumGoroutine())
	}
}

// crashRecover 捕获 panic 并写入崩溃日志（defer 在 main 中调用）
func crashRecover() {
	if r := recover(); r != nil {
		stack := string(debug.Stack())

		// 写入主日志（带完整堆栈）
		log.Printf("[CRASH] ========== 应用崩溃恢复 ==========")
		log.Printf("[CRASH] Panic: %v", r)
		log.Printf("[CRASH] Stack:\n%s", stack)
		log.Printf("[CRASH] ====================================")

		// 同时写入独立的崩溃日志文件，便于快速定位
		if config.DataDir != "" {
			crashPath := filepath.Join(config.DataDir, "logs", "crash.log")
			if f, err := os.OpenFile(crashPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_SYNC, 0o644); err == nil {
				fmt.Fprintf(f, "\n========== [CRASH] %s ==========\n", time.Now().Format("2006-01-02 15:04:05"))
				fmt.Fprintf(f, "Panic: %v\n\nStack Trace:\n%s\n", r, stack)
				f.Close()
			}
		}

		// 清除运行标记
		if config.DataDir != "" {
			_ = os.Remove(filepath.Join(config.DataDir, "logs", ".running"))
		}
	}

	// 清除运行标记（正常退出路径）
	if config.DataDir != "" {
		_ = os.Remove(filepath.Join(config.DataDir, "logs", ".running"))
	}
}

// setupSignalHandler 注册系统信号处理，返回信号通道
func setupSignalHandler() chan os.Signal {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-quit
		log.Printf("[Desktop] 收到退出信号 %v，正在关闭...", sig)
		os.Exit(0)
	}()
	return quit
}

// stopSignalHandler 停止信号监听
func stopSignalHandler(quit chan os.Signal) {
	signal.Stop(quit)
}

// fatalDialog 启动失败时弹窗提示（GUI 程序看不到控制台）
func fatalDialog(title string, err error) {
	msg := fmt.Sprintf("%s\n\n%v\n\n数据目录: %s", title, err, config.DataDir)
	log.Printf("[Fatal] %s: %v", title, err)
	// 用系统 MessageBox 提示，避免用户双击后无任何反应
	messageBox(title, msg)
}

// setWebView2Args 通过环境变量向 WebView2 注入 Chromium 启动参数。
//
// 解决的问题：
//   - 触摸板双指左右滑动被识别为「历史导航」，整个页面被拉跑（前进/后退）
//   - 双指上下滑动触发 overscroll 橡皮筋回弹，页面被拉动后弹回
//   - 双指捏合触发页面缩放（本函数只做辅助，主开关见 windows.Options.DisablePinchZoom）
//
// 关闭后，页面只保留内容区自身的纵向滚动，横向与回弹均不再发生。
func setWebView2Args() {
	const key = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"

	// 需要追加的参数（去重，避免与用户已有配置重复）
	wanted := []string{
		"--disable-features=OverscrollHistoryNavigation", // 禁用双指左右滑动触发前进/后退
		// 辅助开关：真正生效的是 windows.Options.DisablePinchZoom（API 优先于命令行 flag）
		"--disable-pinch",
		"--overscroll-history-navigation=0", // 旧版 Chromium 的等价开关
	}

	existing := strings.TrimSpace(os.Getenv(key))
	set := make(map[string]bool)
	for _, a := range strings.Fields(existing) {
		set[a] = true
	}

	var add []string
	for _, a := range wanted {
		if !set[a] {
			add = append(add, a)
		}
	}
	if len(add) == 0 {
		return
	}

	merged := strings.TrimSpace(existing + " " + strings.Join(add, " "))
	if err := os.Setenv(key, merged); err != nil {
		log.Printf("[Desktop] 设置 WebView2 启动参数失败: %v", err)
		return
	}
	log.Printf("[Desktop] WebView2 启动参数: %s", merged)
}