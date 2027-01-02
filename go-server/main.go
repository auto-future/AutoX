// Command go-server 是「自主代码管理平台」的 Go 语言实现。
//
// 特性：
//   - 单二进制部署（Windows exe / Linux 可执行文件）
//   - 内嵌/托管前端静态资源，SPA 路由回退
//   - SQLite 纯 Go 驱动（无 CGO），跨平台交叉编译
//   - AI 智能体（ReAct 循环 + 工具调用 + SSE 流式）
//   - 代码分析（链路图）
//
// 用法：
//
//	go-server                    # 默认监听 0.0.0.0:3200
//	go-server -port 8080         # 指定端口
//	go-server -data D:\data      # 指定数据目录
//	go-server -version           # 查看版本
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AutoX/go-server/internal/api"
	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/db"
	"github.com/AutoX/go-server/internal/embedserver"
	"github.com/AutoX/go-server/internal/service"
	"github.com/AutoX/go-server/internal/tools"
)

// Version 版本号（构建时可通过 -ldflags 覆盖）
var Version = "3.0.0-go"

func main() {
	var (
		port        int
		host        string
		dataDir     string
		showVersion bool
	)
	flag.IntVar(&port, "port", 0, "HTTP 监听端口（默认 3200，可用环境变量 PORT 覆盖）")
	flag.StringVar(&host, "host", "", "监听地址（默认 0.0.0.0）")
	flag.StringVar(&dataDir, "data", "", "数据目录（默认 <程序目录>/.data，可用环境变量 ACM_DATA_DIR 覆盖）")
	flag.BoolVar(&showVersion, "version", false, "显示版本号")
	flag.Parse()

	if showVersion {
		fmt.Printf("AutoX go-server %s\n", Version)
		return
	}

	// 命令行参数优先于环境变量
	if port > 0 {
		os.Setenv("PORT", fmt.Sprintf("%d", port))
	}
	if host != "" {
		os.Setenv("HOST", host)
	}
	if dataDir != "" {
		os.Setenv("ACM_DATA_DIR", dataDir)
	}

	config.Init()

	// 初始化数据库
	if _, err := db.Get(); err != nil {
		log.Fatalf("[Fatal] 数据库初始化失败: %v", err)
	}
	defer db.Close()
	defer embedserver.Stop()

	// 重置上次运行残留的进程状态（新实例无法接管旧子进程）
	service.ResetProjectProcessesOnBoot()

	// 重置上次运行中断的任务状态（崩溃/强制关闭），写入 stopped 标记
	service.ResetIncompleteTasksOnBoot()

	// 注入工具层（避免 service ↔ tools 循环依赖）
	service.SetToolSpecsProvider(tools.ToolSpecs)
	service.SetToolCaller(tools.CallTool)
	service.SetToolCallerOutput(tools.CallToolRich)

	// 工具调用传输模式：local（默认，内置工具走进程内直连）/ auto / mcp
	toolMode := tools.ToolTransportMode()
	log.Printf("[Tools] 传输模式: %s（内置工具 %d 个支持进程内直连）",
		toolMode, len(tools.LocalToolNames()))


	// 注入本地内置工具清单到连接池：工具发现（searchMemory scope=tools）
	// 不再依赖 MCP 连接是否正常，MCP 挂掉时内置工具依然可见可调。
	localMetas := tools.LocalToolMetas()
	localInfos := make([]service.McpToolInfo, 0, len(localMetas))
	for _, m := range localMetas {
		localInfos = append(localInfos, service.McpToolInfo{
			Name:        m.Name,
			Description: m.Description,
			ServerName:  m.Group,
			ServerID:    "builtin-" + m.Group,
			InputSchema: m.InputSchema,
		})
	}
	service.McpGetPool().RegisterLocalTools(localInfos)
	// 初始化本地内置 MCP Server（每个域一个独立 Server，外部 MCP Server 也各自独立注册）。
	// 注意：这里失败不再 Fatal —— 关键工具（execute_command 等）默认走进程内直连，
	// 不依赖 MCP 传输层；MCP Server 仅用于工具发现/展示与远程客户端接入。
	sessions, err := tools.InitBuiltinMcpServers()
	if err != nil {
		log.Printf("[MCP] 本地 MCP Server 初始化失败: %v（不影响内置工具调用，已降级为进程内直连）", err)
		sessions = nil
	}
	for _, s := range sessions {
		if err := service.McpGetPool().RegisterLocalSession(s.Session, s.Group); err != nil {
			log.Printf("[MCP] 注册本地 MCP session [%s] 失败: %v（该组工具仍可通过进程内直连调用）", s.Group, err)
		}
	}

	// 加载远程 MCP Server（已注册的）
	if err := service.McpGetPool().Reload(); err != nil {
		log.Printf("[MCP] 初始化远程连接池失败: %v（稍后可通过 /api/mcp/servers/reload 重试）", err)
	}

	// 后端统一启动本地 Embedding 服务，并初始化引擎（异步健康检查会记录状态）
	embedserver.StartIfReady()
	service.GetEmbeddingEngine()

	// 启动队列监控线程
	service.StartQueueMonitor()
	defer service.StopQueueMonitor()

	// 启动 HTTP 服务
	addr := fmt.Sprintf("%s:%d", config.Host, config.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.Router(),
		ReadHeaderTimeout: 30 * time.Second,
		// 智能体流式响应可能持续很久，不设置 WriteTimeout
	}

	printBanner(addr)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	// 后台自动下载内置 embedding 模型（首次启动时），下载完成后立即启动本地服务
	go func() {
		if err := api.EnsureBuiltinModel(); err != nil {
			log.Printf("[Embedding] 内置模型自动下载失败: %v", err)
			log.Printf("[Embedding]   可在设置页手动下载或配置远程 endpoint")
		} else {
			log.Printf("[Embedding] 内置模型已就绪")
			embedserver.StartIfReady()
		}
	}()

	// 优雅关闭
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Fatalf("[Fatal] 服务启动失败: %v", err)
	case sig := <-quit:
		fmt.Printf("\n[Server] 收到信号 %v，正在关闭...\n", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("[Server] 关闭异常: %v", err)
		}
		fmt.Println("[Server] 已退出")
	}
}

func printBanner(addr string) {
	fmt.Printf(`
  ╔══════════════════════════════════════════════╗
  ║   自主代码管理平台 · Go 版  v%s
  ╚══════════════════════════════════════════════╝

  Local:    http://localhost:%d
  Listen:   %s
  AppDir:   %s
  DataDir:  %s
  Frontend: %s

`, Version, config.Port, addr, config.AppDir, config.DataDir, config.FrontendDist())
}