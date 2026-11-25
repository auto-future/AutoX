<div align="center">
  <img src="https://via.placeholder.com/120x120/4f46e5/ffffff?text=A" alt="AutoX Logo" width="80" style="border-radius: 16px;">
  <h1>AutoX</h1>
  <p><strong>自主代码管理平台 · AI 驱动的开发者助手</strong></p>
  <p>
    <img src="https://img.shields.io/badge/version-2.0.0--desktop-blue" alt="Version">
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go">
    <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vue.js&logoColor=white" alt="Vue">
    <img src="https://img.shields.io/badge/Wails-2.10-purple?logo=wails&logoColor=white" alt="Wails">
    <img src="https://img.shields.io/badge/License-Apache%202.0-blue" alt="License">
  </p>
  <p>
    <a href="#-中文介绍">中文</a> · <a href="#-english">English</a>
  </p>
</div>

---

<h2 id="-中文介绍">🇨🇳 中文介绍</h2>

AutoX 是一款面向开发者的 **AI 自主代码管理平台**，将智能体（Agent）能力深度融入代码开发与运维工作流。项目采用前后端分离架构，支持 **Windows 桌面端**（Wails）、**Web 端** 及 **Linux 服务端** 三种部署形态。

<p align="center">
  <img src="assets/screenshots/setup.png" alt="AutoX 桌面端欢迎页" width="520">
</p>

<p align="center">
  <img src="assets/screenshots/chat.png" alt="AutoX AI 对话界面" width="720">
</p>

### ✨ 核心特性

#### 🚀 多任务并行调度 — 告别排队，同时推进多个项目

| 能力 | 说明 |
|------|------|
| 🔄 **多项目并行执行** | 不同项目的任务同时运行，互不干扰，大幅提升开发效率 |
| 🧠 **LLM 智能评估** | 新任务提交时，AI 自动分析是否与运行中的任务属于同一项目 |
| 🚦 **冲突避免排队** | 同项目任务自动排队，避免多智能体同时修改相同文件导致冲突 |
| 🔗 **依赖自动解析** | 被依赖任务完成后，排队中的后续任务自动启动，无需人工干预 |
| 📝 **上下文传递** | 评估阶段生成的摘要自动注入新任务，智能体启动即可了解当前项目状态 |

```
用户连续发送 3 条指令：
  ① "帮我重构项目 A 的登录模块"
  ② "给项目 B 加一个支付功能"
  ③ "把项目 A 的登录接口加上单元测试"

AutoX 调度结果：
  ├─ 任务 ① → 立即运行（项目 A）
  ├─ 任务 ② → 立即并行运行（项目 B，与 ① 无冲突）
  └─ 任务 ③ → 排队等待 ① 完成（同属项目 A，避免文件冲突）
       └─ ① 完成 → ③ 自动启动，并继承 ① 的上下文
```

#### 🛠️ 全栈开发能力

| 模块 | 能力描述 |
|------|--------|
| 🤖 **AI 智能体对话** | ReAct 决策循环，Function Calling 工具调用，SSE 流式输出，支持上下文自动归档 |
| 📁 **工作区管理** | 本地项目目录浏览、文件读写、代码编辑（Monaco Editor）、语义搜索 |
| 🔍 **代码语义检索** | 基于 BGE 向量模型，支持代码块、对话历史、变更记录的多维度语义检索 |
| 🗄️ **数据库管理** | 可视化管理 MySQL、PostgreSQL、SQLite、达梦等数据库 |
| 🖥️ **服务器 & SSH** | 服务器资产管理、Web SSH 终端、远程命令执行与历史追踪 |
| 🔌 **MCP Server** | 接入 Model Context Protocol 生态，扩展 AI 工具能力边界 |
| ⚙️ **进程管理** | 本地及远程进程监控、启动、停止、日志追踪 |
| 📝 **变更追踪** | 自动记录代码变更（新增/修改/删除），支持 diff 对比与回溯 |
| 🧩 **Skills 技能** | 自定义 AI 技能（Skills），打造专属智能工作流 |
| 📊 **日志与审计** | 执行日志全记录、工具调用统计、异常分析 |

### 🏗️ 技术架构

```
┌─────────────────────────────────────────────────────────────┐
│                        前端 (Frontend)                       │
│  Vue 3 · TypeScript · Vite · Ant Design Vue · Pinia · G6   │
│        Monaco Editor · XTerm.js · Mermaid                   │
└──────────────────────────┬──────────────────────────────────┘
                           │ HTTP / WebSocket
┌──────────────────────────▼──────────────────────────────────┐
│                        后端 (Go Server)                      │
│  net/http · SQLite · WebSocket · SSH · BGE Embedding        │
│        MCP SDK · Wails Runtime (Desktop Mode)               │
└─────────────────────────────────────────────────────────────┘
```

| 层级 | 技术选型 | 说明 |
|------|---------|------|
| 前端框架 | Vue 3 + Vite | 组合式 API，极速热更新 |
| UI 组件 | Ant Design Vue 4 | 企业级设计体系 |
| 代码编辑 | Monaco Editor | VS Code 同款编辑器内核 |
| 终端模拟 | XTerm.js | Web 端 SSH 终端 |
| 后端语言 | Go 1.26+ | 纯 Go 实现，零 CGO 依赖 |
| 数据库 | SQLite (modernc.org/sqlite) | 嵌入式，交叉编译友好 |
| 桌面框架 | Wails v2 | Go + Web 技术构建原生桌面应用 |
| 向量检索 | BGE (multilingual-e5-small / bge-m3) | ONNX 本地推理或 HTTP 服务调用 |
| 协议支持 | MCP (Model Context Protocol) | 标准化 AI 工具扩展协议 |

### 🧠 智能体架构设计

AutoX 的核心是一个**通用自主智能体（Autonomous Agent）**，采用 ReAct（Reasoning + Acting）决策循环，不依赖 LLM 原生的 Function Calling，通过 Markdown Step 代码块实现模型无关的工具调用。

<p align="center">
  <a href="docs/agent-design.html">
    <img src="docs/agent-architecture.svg" alt="通用自主智能体系统架构图" width="900">
  </a>
</p>

> 📖 **详细设计文档**：包含循环机制、工具调用方式、对话检索、系统提示词设计、上下文压缩策略等完整说明。  
> 在线查看：[docs/agent-design.html](docs/agent-design.html)

**核心设计要点**：

| 设计点 | 实现方式 | 优势 |
|--------|----------|------|
| 工具调用 | Markdown ` ```step ` JSON 代码块 | 模型无关、可调试、易扩展 |
| 循环控制 | LLM 自主决策 + `finish_task` 终止 | 避免硬编码轮次限制 |
| 错误处理 | 解析错误回填 + LLM 自我纠正 | 不依赖模型完美输出 |
| 上下文管理 | 请求前四级压缩 + 语义检索回补 | 支持百轮以上长对话 |
| 记忆检索 | 向量语义搜索 + 多 scope 隔离 | 精准召回历史信息 |
| 异步等待 | `wait_for` + 信箱机制 | 避免轮询消耗上下文 |

### 🚀 快速开始

#### 一、Windows 桌面端（推荐）

需要预先安装：Go 1.26+、Node.js 18+、Wails CLI（`go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2`）

```powershell
# 1. 进入后端目录
cd go-server

# 2. 构建桌面端（包含前端资源）
.\build-desktop.ps1

# 3. 运行
cd desktop\build\bin
.\AutoX.exe
```

产物路径：`go-server/desktop/build/bin/AutoX.exe`（约 31MB，单文件双击即运行）

数据目录：`%APPDATA%\auto-code-manager`（首次启动自动创建）

#### 二、Web 服务端

```powershell
# 1. 构建前端
cd frontend
npm install
npm run build

# 2. 构建并运行后端
cd ../go-server
go run . -port 3200
```

浏览器访问 http://localhost:3200

#### 三、Linux 服务部署

```bash
# 交叉编译（Windows 上也可完成）
cd frontend && npm run build && cd ../go-server
GOOS=linux GOARCH=amd64 go build -o acm-server -ldflags "-s -w" .

# 上传到服务器并运行
scp acm-server root@your-server:/opt/acm/
ssh root@your-server
cd /opt/acm && chmod +x acm-server
./acm-server -port 3200
```

### ⚙️ 配置 AI 提供商

首次启动后，在「设置 → AI 配置」中添加：

| 字段 | 示例 |
|------|------|
| 名称 | DeepSeek |
| API 地址 | `https://api.deepseek.com/v1` |
| API Key | `sk-xxxxxxxx` |
| 模型 | `deepseek-chat` |

或通过环境变量兜底：

```bash
OPENAI_API_KEY=sk-xxx
OPENAI_API_BASE=https://api.deepseek.com/v1
OPENAI_MODEL=deepseek-chat
```

### 📂 项目结构

```
AutoX/
├── frontend/                 # Vue 3 前端
│   ├── src/
│   │   ├── components/       # 业务组件
│   │   ├── views/            # 页面视图
│   │   ├── api/              # API 客户端
│   │   ├── composables/      # 组合式逻辑
│   │   └── stores/           # Pinia 状态管理
│   └── dist/                 # 构建产物
├── go-server/                # Go 后端
│   ├── internal/
│   │   ├── api/              # HTTP 路由与处理器
│   │   ├── service/          # 业务逻辑层
│   │   ├── dao/              # 数据访问层
│   │   ├── tools/            # Agent 工具实现
│   │   └── db/               # 数据库连接
│   ├── desktop/              # Wails 桌面端入口
│   └── main.go               # 服务端入口
├── bge-models/               # 本地 Embedding 模型
└── acm-config.json           # 全局配置文件
```

### 🛠️ 开发指南

```bash
# 前端开发
cd frontend
npm install
npm run dev-ui

# 后端开发
cd go-server
go run . -port 3200 -data ./.data

# 运行测试
cd go-server
go test ./...
```

### 📋 命令行参数

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-port` | HTTP 监听端口 | `3200` |
| `-host` | 监听地址 | `0.0.0.0` |
| `-data` | 数据目录 | `<程序目录>/.data` |
| `-version` | 显示版本号 | — |

环境变量优先级：命令行参数 > 环境变量 > 配置文件 > 默认值。

### 📖 后端开发文档

如需查看完整 API 接口、构建参数、智能体工具说明与排错指南，请参考 [go-server/README.md](go-server/README.md)。

### 🔒 许可证

本项目基于 [Apache License 2.0](LICENSE) 开源协议发布。

---

<h2 id="-english">🇺🇸 English</h2>

AutoX is an **AI-powered autonomous code management platform** designed for developers, deeply integrating Agent capabilities into the code development and DevOps workflow. It features a decoupled frontend/backend architecture and supports three deployment modes: **Windows Desktop** (Wails), **Web**, and **Linux Server**.

<p align="center">
  <img src="assets/screenshots/setup.png" alt="AutoX Desktop Welcome" width="520">
</p>

<p align="center">
  <img src="assets/screenshots/chat.png" alt="AutoX AI Chat Interface" width="720">
</p>

### ✨ Key Features

#### 🚀 Multi-Task Parallel Scheduling — No More Waiting, Run Multiple Projects Simultaneously

| Capability | Description |
|-----------|-------------|
| 🔄 **Multi-Project Parallelism** | Tasks for different projects run simultaneously without interference |
| 🧠 **LLM-Powered Evaluation** | AI automatically analyzes whether a new task conflicts with running tasks |
| 🚦 **Conflict-Avoidance Queuing** | Same-project tasks are automatically queued to prevent file conflicts |
| 🔗 **Auto Dependency Resolution** | Queued tasks start automatically when their dependencies complete |
| 📝 **Context Passing** | Evaluation summaries are injected into new tasks for immediate context awareness |

```
User sends 3 commands in sequence:
  ① "Refactor the login module in Project A"
  ② "Add payment functionality to Project B"
  ③ "Write unit tests for Project A's login API"

AutoX scheduling result:
  ├─ Task ① → Runs immediately (Project A)
  ├─ Task ② → Runs in parallel (Project B, no conflict with ①)
  └─ Task ③ → Queued behind ① (same Project A, avoids file conflicts)
       └─ ① completes → ③ auto-starts with inherited context
```

#### 🛠️ Full-Stack Development Capabilities

| Module | Description |
|--------|-------------|
| 🤖 **AI Agent Chat** | ReAct decision loop, Function Calling tool invocation, SSE streaming output, with automatic context archival |
| 📁 **Workspace Management** | Local project directory browsing, file read/write, code editing (Monaco Editor), semantic search |
| 🔍 **Code Semantic Search** | BGE vector model powered multi-dimensional search across code blocks, chat history, and change records |
| 🗄️ **Database Management** | Visual management of MySQL, PostgreSQL, SQLite, Dameng, and more |
| 🖥️ **Server & SSH** | Server asset management, Web SSH terminal, remote command execution with history tracking |
| 🔌 **MCP Server** | Integrate with the Model Context Protocol ecosystem to extend AI tool capabilities |
| ⚙️ **Process Management** | Local and remote process monitoring, start/stop, and log tracing |
| 📝 **Change Tracking** | Auto-record code changes (add/modify/delete) with diff comparison and rollback support |
| 🧩 **Skills** | Define custom AI Skills to build personalized intelligent workflows |
| 📊 **Logging & Audit** | Full execution log recording, tool usage statistics, and anomaly analysis |

### 🏗️ Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                        Frontend                             │
│  Vue 3 · TypeScript · Vite · Ant Design Vue · Pinia · G6   │
│        Monaco Editor · XTerm.js · Mermaid                   │
└──────────────────────────┬──────────────────────────────────┘
                           │ HTTP / WebSocket
┌──────────────────────────▼──────────────────────────────────┐
│                        Backend (Go)                          │
│  net/http · SQLite · WebSocket · SSH · BGE Embedding        │
│        MCP SDK · Wails Runtime (Desktop Mode)               │
└─────────────────────────────────────────────────────────────┘
```

| Layer | Technology | Notes |
|-------|-----------|-------|
| Frontend Framework | Vue 3 + Vite | Composition API, ultra-fast HMR |
| UI Components | Ant Design Vue 4 | Enterprise-grade design system |
| Code Editor | Monaco Editor | Same core as VS Code |
| Terminal | XTerm.js | Web-based SSH terminal |
| Backend | Go 1.26+ | Pure Go implementation, zero CGO dependency |
| Database | SQLite (modernc.org/sqlite) | Embedded, cross-compile friendly |
| Desktop | Wails v2 | Build native desktop apps with Go + Web tech |
| Vector Search | BGE (multilingual-e5-small / bge-m3) | Local ONNX inference or HTTP service |
| Protocol | MCP (Model Context Protocol) | Standardized AI tool extension protocol |

### 🧠 Agent Architecture Design

The core of AutoX is a **general-purpose autonomous agent** that adopts the ReAct (Reasoning + Acting) decision loop. It does not rely on the LLM's native Function Calling, achieving model-agnostic tool invocation through Markdown Step code blocks.

<p align="center">
  <a href="docs/agent-design.html">
    <img src="docs/agent-architecture.svg" alt="Autonomous Agent System Architecture" width="900">
  </a>
</p>

> 📖 **Detailed Design Document**: Covers loop mechanism, tool invocation, memory retrieval, system prompt design, context compression strategy, and more.  
> View online: [docs/agent-design.html](docs/agent-design.html)

**Key Design Highlights**:

| Design Point | Implementation | Advantage |
|--------------|----------------|-----------|
| Tool Invocation | Markdown ` ```step ` JSON blocks | Model-agnostic, debuggable, extensible |
| Loop Control | LLM self-decision + `finish_task` termination | No hardcoded round limits |
| Error Handling | Parse error feedback + LLM self-correction | No need for perfect model output |
| Context Management | Pre-request 4-level compression + semantic retrieval | Supports 100+ round conversations |
| Memory Retrieval | Vector semantic search + multi-scope isolation | Precise historical recall |
| Async Waiting | `wait_for` + mailbox mechanism | Avoids polling overhead |

### 🚀 Quick Start

#### Option 1: Windows Desktop (Recommended)

Prerequisites: Go 1.26+, Node.js 18+, Wails CLI (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2`)

```powershell
# 1. Enter backend directory
cd go-server

# 2. Build desktop app (includes frontend assets)
.\build-desktop.ps1

# 3. Run
cd desktop\build\bin
.\AutoX.exe
```

Output: `go-server/desktop/build/bin/AutoX.exe` (~31MB, single file, double-click to run)

Data directory: `%APPDATA%\auto-code-manager` (auto-created on first launch)

#### Option 2: Web Server

```powershell
# 1. Build frontend
cd frontend
npm install
npm run build

# 2. Build and run backend
cd ../go-server
go run . -port 3200
```

Open http://localhost:3200 in your browser.

#### Option 3: Linux Server Deployment

```bash
# Cross-compile (can also be done on Windows)
cd frontend && npm run build && cd ../go-server
GOOS=linux GOARCH=amd64 go build -o acm-server -ldflags "-s -w" .

# Upload to server and run
scp acm-server root@your-server:/opt/acm/
ssh root@your-server
cd /opt/acm && chmod +x acm-server
./acm-server -port 3200
```

### ⚙️ Configure AI Provider

After first launch, go to **Settings → AI Config** and add:

| Field | Example |
|-------|---------|
| Name | DeepSeek |
| API URL | `https://api.deepseek.com/v1` |
| API Key | `sk-xxxxxxxx` |
| Model | `deepseek-chat` |

Or use environment variables as fallback:

```bash
OPENAI_API_KEY=sk-xxx
OPENAI_API_BASE=https://api.deepseek.com/v1
OPENAI_MODEL=deepseek-chat
```

### 📂 Project Structure

```
AutoX/
├── frontend/                 # Vue 3 Frontend
│   ├── src/
│   │   ├── components/       # Business components
│   │   ├── views/            # Page views
│   │   ├── api/              # API client
│   │   ├── composables/      # Composition logic
│   │   └── stores/           # Pinia state management
│   └── dist/                 # Build artifacts
├── go-server/                # Go Backend
│   ├── internal/
│   │   ├── api/              # HTTP routes & handlers
│   │   ├── service/          # Business logic layer
│   │   ├── dao/              # Data access layer
│   │   ├── tools/            # Agent tool implementations
│   │   └── db/               # Database connection
│   ├── desktop/              # Wails desktop entry
│   └── main.go               # Server entry point
├── bge-models/               # Local Embedding models
└── acm-config.json           # Global configuration
```

### 🛠️ Development

```bash
# Frontend development
cd frontend
npm install
npm run dev-ui

# Backend development
cd go-server
go run . -port 3200 -data ./.data

# Run tests
cd go-server
go test ./...
```

### 📋 CLI Flags

| Flag | Description | Default |
|------|-------------|---------|
| `-port` | HTTP listen port | `3200` |
| `-host` | Listen address | `0.0.0.0` |
| `-data` | Data directory | `<exe-dir>/.data` |
| `-version` | Show version | — |

Priority: CLI flags > Environment variables > Config file > Defaults.

### 📖 Backend Documentation

For the complete API reference, build parameters, agent tool specifications, and troubleshooting guide, see [go-server/README.md](go-server/README.md).

### 🔒 License

This project is licensed under the [Apache License 2.0](LICENSE).

---

<div align="center">
  <sub>Built with ❤️ by the AutoX Team</sub>
</div>
