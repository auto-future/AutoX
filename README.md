<div align="center">
  <img src="https://via.placeholder.com/120x120/4f46e5/ffffff?text=A" alt="AutoX Logo" width="80" style="border-radius: 16px;">
  <h1>AutoX</h1>
  <p><strong>Autonomous Code Management Platform · AI-Powered Developer Assistant</strong></p>
  <p>
    <img src="https://img.shields.io/badge/version-3.0.0--desktop-blue" alt="Version">
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go">
    <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vue.js&logoColor=white" alt="Vue">
    <img src="https://img.shields.io/badge/Wails-2.10-purple?logo=wails&logoColor=white" alt="Wails">
    <img src="https://img.shields.io/badge/License-Apache%202.0-blue" alt="License">
  </p>
  <p>
    🌐 <a href="https://auto-future.github.io/autox-doc-web"><strong>auto-future.github.io/autox-doc-web</strong></a> — Official Website & Documentation
  </p>
  <p>
    <b>English</b> · <a href="README.zh-CN.md">中文</a>
  </p>
</div>

---

## 🇺🇸 English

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
| 🔍 **Code Semantic Search** | Embedding vector model powered multi-dimensional search across code blocks, chat history, and change records |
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
│  net/http · SQLite · WebSocket · SSH · Embedding            │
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
| Vector Search | Embedding (multilingual-e5-small / bge-m3) | Local ONNX inference or HTTP service |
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
| Timed Waiting | `wait_for` | Wait for a specified duration |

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
├── embedding/                # Local Embedding models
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