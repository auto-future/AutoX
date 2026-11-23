# AutoX 后端服务文档

> 本文档面向后端开发者与运维人员。普通用户请从项目根目录 [README.md](../README.md) 开始。
>
> AutoX 是基于 AI 智能体的代码分析与管理系统 —— Go 语言重写版，单二进制部署，支持 Windows 桌面运行与 Linux 服务部署。

---

## 特性

| 能力 | 说明 |
|------|------|
| 🤖 **AI 智能体** | ReAct 循环（决策 → 行动 → 反思），function calling 工具调用，SSE 流式输出 |
| 📊 **代码分析** | 三步管线（文件扫描 → 代码块分析 → 链路组装），BGE 向量检索（OpenAI 兼容 embeddings 接口） |
| 🌐 **链路图谱** | 函数/类调用关系树，支持节点增删改查、调用树查询、图谱可视化数据 |
| 📝 **变更管理** | 文件变更自动记录（新建/修改/删除），含新旧代码对比 |
| 🔍 **语义搜索** | 中英文混合检索，支持项目/代码/修改记录/历史/工具/服务器多维度 |
| 🖥️ **SSH 运维** | 服务器管理、远程命令执行、执行历史 |
| 📦 **单二进制** | 纯 Go 实现（无 CGO），交叉编译 Windows / Linux amd64 / arm64 |

---

## 快速开始

### 一、Windows 桌面运行

```powershell
# 1. 构建（在 go-server 目录）
.\build.ps1

# 2. 运行
cd dist\acm-windows-amd64
.\acm-server.exe
# 或双击 start-windows.bat（自动打开浏览器）
```

浏览器访问 <http://localhost:3200>

### 二、Linux 服务部署

```bash
# 1. 上传发布包到服务器
scp -r dist/acm-linux-amd64/* root@your-server:/tmp/acm/

# 2. 一键安装为 systemd 服务
ssh root@your-server
cd /tmp/acm
chmod +x install-linux.sh
sudo ./install-linux.sh
```

安装脚本会自动完成：创建 `acm` 用户 → 安装到 `/opt/acm` → 配置 systemd → 开机自启 → 防火墙放行。

```bash
# 常用命令
systemctl status  acm-server     # 查看状态
systemctl restart acm-server     # 重启
journalctl -u acm-server -f      # 实时日志
sudo ./install-linux.sh --uninstall   # 卸载
```

### 三、从源码运行（开发）

```bash
cd go-server
go run . -port 3200
```

---

## 命令行参数

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-port` | HTTP 监听端口 | `3200`（环境变量 `PORT`） |
| `-host` | 监听地址 | `0.0.0.0`（环境变量 `HOST`） |
| `-data` | 数据目录 | `<程序目录>/.data`（环境变量 `ACM_DATA_DIR`） |
| `-version` | 显示版本号 | — |

环境变量优先级：命令行参数 > 环境变量 > 默认值。

---

## 目录结构

```
acm-server(.exe)          # 单二进制
frontend/dist/            # 前端静态资源（可选，缺失时仅提供 API）
.data/                    # 数据目录（自动创建）
├── app.db                # SQLite 数据库（会话/配置/变更日志/服务器/统计）
├── .projects.json        # 工程注册表
├── .vector-store-*.json  # 各工程向量库
└── .chain-graph.json     # 链路图
```

---

## 配置 AI 提供商

首次启动后，在界面「设置 → AI 配置」中添加：

| 字段 | 示例 |
|------|------|
| 名称 | DeepSeek |
| API 地址 | `https://api.deepseek.com/v1` |
| API Key | `sk-xxxxxxxx` |
| 模型 | `deepseek-chat` |

也支持环境变量兜底（未在界面配置时生效）：

```bash
OPENAI_API_KEY=sk-xxx
OPENAI_API_BASE=https://api.deepseek.com/v1
OPENAI_MODEL=deepseek-chat
```

---

## API 接口

与 TypeScript 版完全兼容，前端可直接复用。

### 版本与文件

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/version` | 版本、分支、最近提交、待提交变更数 |
| GET | `/api/files/tree?path=` | 文件树（单层，懒加载） |
| GET | `/api/files/content?path=` | 读取文件内容 |
| PUT | `/api/files/content` | 写入文件内容 |

### AI 对话

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/ai/test-connection` | 测试 AI 连接（代理，绕过 CORS） |
| POST | `/api/ai/chat` | 非流式对话 |
| POST | `/api/ai/chat/stream` | 流式对话（SSE） |

SSE 事件格式：

```
data: {"type":"retrieval","data":{...}}          # 知识库检索信息
data: {"type":"agent","data":{"type":"think",...}}    # 智能体思考
data: {"type":"agent","data":{"type":"action",...}}   # 工具调用
data: {"type":"agent","data":{"type":"observation",...}} # 工具结果
data: {"type":"text","content":"..."}            # 文本块
data: {"type":"done","reason":"stop"}            # 完成
data: [DONE]
```

### 代码分析

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/analysis/projects` | 工程列表（含统计） |
| POST | `/api/analysis/projects` | 创建工程 |
| GET/PUT/DELETE | `/api/analysis/projects/{id}` | 工程详情/更新/删除 |
| POST | `/api/analysis/run` | 启动分析管线 |
| POST | `/api/analysis/rebuild` | 强制重建向量库 |
| GET | `/api/analysis/progress?projectId=` | 管线进度 |
| GET | `/api/analysis/stats?projectId=` | 向量库统计 |
| POST | `/api/analysis/search` | 语义检索 |
| GET | `/api/analysis/files` | 文件列表 |
| GET | `/api/analysis/blocks` | 代码块列表 |
| GET | `/api/analysis/chains` | 链路列表 |
| GET | `/api/analysis/graph?projectId=` | 图谱数据（nodes + edges） |
| POST | `/api/analysis/generate-graph` | 基于代码块生成图谱 |

### 会话历史

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/history` | 会话列表 |
| GET | `/api/history/{id}` | 会话详情（消息 + 执行日志） |
| POST | `/api/history` | 保存会话 |
| DELETE | `/api/history/{id}` | 删除会话 |
| DELETE | `/api/history` | 清空所有会话 |

### 配置

| 方法 | 路径 | 说明 |
|------|------|------|
| GET/PUT | `/api/config/ai` | 完整 AI 配置 |
| GET/POST | `/api/config/ai/providers` | 提供商列表 / 新增 |
| PUT/DELETE | `/api/config/ai/providers/{id}` | 更新 / 删除提供商 |
| PUT | `/api/config/ai/active` | 切换激活提供商 |
| PUT | `/api/config/ai/options` | 更新全局选项 |

### 变更日志

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/change-logs` | 变更列表（支持多条件筛选） |
| GET | `/api/change-logs/{id}` | 变更详情（含新旧代码） |
| GET | `/api/change-logs/search?q=` | 搜索变更 |
| GET | `/api/change-logs/stats` | 按类型统计 |
| GET | `/api/change-logs/session/{id}` | 按会话查询 |
| GET | `/api/change-logs/project/{id}` | 按项目查询 |
| DELETE | `/api/change-logs/{id}` | 删除记录 |
| DELETE | `/api/change-logs` | 清空记录 |

### 服务器与 SSH

| 方法 | 路径 | 说明 |
|------|------|------|
| GET/POST | `/api/server` | 服务器列表 / 新增 |
| GET/PUT/DELETE | `/api/server/{id}` | 详情 / 更新 / 删除 |
| POST | `/api/server/{id}/test` | 测试 SSH 连接 |
| POST | `/api/server/{id}/execute` | 执行远程命令 |
| GET | `/api/server/{id}/executions` | 执行历史 |

### 分析任务与工具统计

| 方法 | 路径 | 说明 |
|------|------|------|
| GET/POST | `/api/analyze-tasks` | 任务列表 / 创建 |
| GET | `/api/analyze-tasks/queue` | 队列状态 |
| GET/DELETE | `/api/analyze-tasks/{id}` | 任务详情 / 删除 |
| POST | `/api/analyze-tasks/{id}/stop` | 停止任务 |
| POST | `/api/analyze-tasks/{id}/rerun` | 重跑任务 |
| GET | `/api/tool-stats/summary` | 工具调用统计摘要 |
| GET | `/api/tool-stats/calls` | 调用明细 |
| GET | `/api/tool-stats/failures/{tool}` | 失败记录 |
| GET | `/api/tool-stats/session/{id}` | 会话维度统计 |

### Git

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/git/info` | 安装状态、版本、分支、远程、用户配置 |
| GET | `/api/git/history` | 提交历史 |
| GET | `/api/git/diff?hash=` | 提交 diff |
| GET | `/api/git/status` | 工作区状态 |
| POST | `/api/git/commit` | 提交 |
| POST | `/api/git/config` | 设置配置 |
| POST | `/api/git/remote` | 设置远程 |
| DELETE | `/api/git/remote/{name}` | 删除远程 |
| POST | `/api/git/pull` / `/api/git/push` | 拉取 / 推送 |

---

## 智能体工具

智能体通过 6 个顶层工具工作：

| 工具 | 作用 |
|------|------|
| `think` | 记录思考过程（决策/反思） |
| `searchMemory` | 多维度搜索（projects / code / changes / history / tools / servers） |
| `searchStep` | 语义检索【当前对话】已归档的历史步骤（思考/工具参数/工具结果） |
| `executeTool` | 执行具体操作（见下表） |
| `wait_for` | 等待异步任务通知（信箱机制） |
| `finish_task` | 结束任务并输出最终回答 |

> **工具名校验**：调用不存在的工具名（或 `executeTool` 传入不存在的 `action`）时，直接返回「工具不存在: xxx」并列出可用工具/action，不会静默失败。

### 上下文自动归档（searchStep 的配套机制）

长对话中智能体步骤会不断累积，导致上下文膨胀。Go 版实现了与 TS 版一致的自动归档：

1. 每轮 LLM 调用后检查 `usage.total_tokens`，超过 `MaxTotalTokens × 80%`（默认 128000 × 0.8 = 102400）时触发归档
2. `archiveOldSteps` 按 assistant 消息分组，保留最近 `KeepRecentStepGroups`（默认 6）组，其余从上下文中移除
3. 被移除的步骤**已完整持久化在 `execution_logs` 表**（思考内容、工具参数、工具结果、错误）
4. 向 system prompt 注入「步骤归档提示」，告知 LLM 已归档多少条、如何用 `searchStep` 检索
5. 前端会收到 `context_archive` 观察事件，可展示上下文压缩过程

`searchStep` 检索特性：

- **会话隔离**：强制限定 `session_id`，只检索当前对话，避免跨会话串味
- **关键词打分**：命中次数 + 词长权重排序，中文自动补充 2-gram（"读取文件" → "读取"/"取文"/"文件"）
- **虚词过滤**：自动裁剪「的/了/是/在」等停用字，避免噪声关键词
- **轮次过滤**：`roundTo` 参数可只检索「第 N 轮之前」的步骤
- **无命中回退**：未指定 `roundTo` 时返回最近的步骤，便于 LLM 了解上下文

`executeTool` 支持的 action：

- **文件**：`read_file` `write_file` `delete_file` `list_directory` `find_files` `file_info`
- **按行编辑**：`edit_file_lines` `insert_file_lines` `delete_file_lines`
- **命令**：`execute_command`（Windows 用 PowerShell，Linux 用 bash）
- **批量分析**：`batch_analyze` `batch_task_status` `batch_task_list` `batch_task_stop` `batch_task_delete` `batch_task_rerun` `batch_results_delete`
- **链路图**：`chain_add_node` `chain_update_node` `chain_delete_node` `chain_get_node` `chain_get_children` `chain_get_path` `chain_get_tree` `chain_list_entries` `chain_search` `chain_get_by_file` `chain_stats` `chain_clear`
- **SSH**：`ssh_list` `ssh_execute` `ssh_test`

---

## 技术栈

| 层 | 选型 | 说明 |
|----|------|------|
| HTTP | `net/http` | 标准库，零框架依赖 |
| 数据库 | `modernc.org/sqlite` | 纯 Go 驱动，无 CGO，可交叉编译 |
| SSH | `golang.org/x/crypto/ssh` | 纯 Go SSH 客户端 |
| 向量 | BGE（OpenAI 兼容 embeddings 接口） | 调用本地/远程 BGE 服务，支持 Ollama / Xinference / TEI |
| 前端 | 复用 Vue 3 dist | 静态托管 + SPA 路由回退 |

### 与 TypeScript 版的差异

| 项 | TS 版 | Go 版 |
|----|-------|-------|
| 向量引擎 | BGE-small ONNX（本地推理） | BGE（HTTP 调用，OpenAI 兼容接口） |
| AST 分析 | tree-sitter | 正则静态提取 + LLM 分析 |
| MCP | @modelcontextprotocol/sdk | 内置工具层（等价能力） |
| 部署 | Node.js + npm | 单二进制 |

> 两版均使用 BGE 向量模型，检索精度一致。差异在于调用方式：TS 版通过 `@huggingface/transformers` 在进程内加载 ONNX 模型推理；Go 版通过 HTTP 调用 OpenAI 兼容的 `/v1/embeddings` 接口（Ollama / Xinference / TEI 等均可），进程本身不加载模型。
>
> Go 版配置环境变量：`BGE_ENDPOINT`（默认 `http://localhost:11434/v1/embeddings`）、`BGE_MODEL`（默认 `bge-m3`）、`BGE_API_KEY`（可选）。BGE 服务不可用时检索降级为无结果，不会崩溃。

---

## 构建

```powershell
# Windows
.\build.ps1

# Linux / macOS
chmod +x build.sh
./build.sh

# 只构建 Linux
./build.sh linux

# 跳过前端构建（复用已有 dist）
.\build.ps1 -SkipFrontend
```

产物：

```
dist/
├── acm-windows-amd64/    # acm-server.exe + start-windows.bat + frontend/dist
├── acm-linux-amd64/      # acm-server + install-linux.sh + acm-server.service + frontend/dist
└── acm-linux-arm64/      # 同上（ARM 服务器）
```

---

## 常见问题

**Q: 启动后页面空白 / 提示"前端未构建"？**
A: 需要先构建前端（`cd frontend && npm run build`），或使用 `build.ps1` 全量构建。前端 dist 会放在 `frontend/dist`。

**Q: 语义检索没有结果？**
A: 需要先创建工程并运行分析管线（`POST /api/analysis/run`），向量库构建完成后才能检索。

**Q: AI 对话报"未配置 API Key"？**
A: 在界面「设置 → AI 配置」中添加提供商，或设置 `OPENAI_API_KEY` 环境变量。

**Q: Linux 上端口被占用？**
A: 修改 `/etc/systemd/system/acm-server.service` 中的 `Environment="PORT=xxxx"`，然后 `systemctl daemon-reload && systemctl restart acm-server`。

**Q: 数据备份？**
A: 备份 `/opt/acm/.data` 整个目录即可（含数据库、向量库、链路图）。

**Q: Windows 上 AI 执行命令报 `Access to %1 has been restricted by your Administrator by policy rule %2`？**
A: 这是企业 SRP/AppLocker 策略拦截了 PowerShell 的 `-EncodedCommand` 参数（该参数常被恶意软件用于隐藏命令，很多安全基线会禁用）。Go 版已改为把命令写入临时 `.ps1` 文件（UTF-8 BOM）后用 `-File` 执行，不再使用 `-EncodedCommand`，因此不受该策略影响。若仍失败，说明策略同时禁用了 `-File`，此时会回退到 stdin 方式（`-Command -`）。

**Q: Linux 上执行命令时 stderr 出现 `setlocale: LC_ALL: cannot change locale (en_US.UTF-8)`？**
A: 旧版本强制设置 `LC_ALL=en_US.UTF-8`，在未安装该 locale 的精简系统上会告警。现已改为「仅在系统未设置时才补 `C.UTF-8`」，不再覆盖系统已有配置。


---

## 许可证

本项目基于 [Apache License 2.0](../LICENSE) 开源协议发布。