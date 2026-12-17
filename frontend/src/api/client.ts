 import axios from 'axios'

const http = axios.create({
  baseURL: '/api',
  timeout: 600000, // 10 分钟
})

// 文件树节点
export interface FileNode {
  name: string
  path: string
  type: 'file' | 'directory'
  size?: number
  children?: FileNode[]
}

// Git 提交记录
export interface GitCommit {
  hash: string
  shortHash: string
  message: string
  author: string
  date: string
  files?: string[]
}

// Git 综合信息
export interface GitInfo {
  installed: boolean
  version: string
  branch: string
  remotes: Array<{ name: string; refs: { fetch?: string; push?: string } }>
  user: { name: string; email: string }
}


// AI 对话消息
export interface ChatMessage {
  role: 'system' | 'user' | 'assistant'
  content: string
}

// 版本信息
export interface VersionInfo {
  version: string
  branch: string
  lastCommit: string
  lastCommitDate: string
  pendingChanges: number
}

// 系统设置（工作区默认目录 + 数据存储默认根目录 + 数据库存储位置）
export interface SystemConfigState {
  appDir: string
  dataDir: string
  dbPath: string
  /** 工作区默认目录：AI 助手左侧「工作区」默认打开的目录 */
  defaultWorkspace: string
  /** 数据存储默认根目录：文件读写工具解析相对路径的基准目录 */
  dataRoot: string
  /** 是否启用 LLM 对工具结果做结构化识别（tool_result step），未配置时默认开启 */
  toolResultLLM?: boolean
  bootstrapPath: string
  dataDirFromEnv: boolean
  dataDirNeedRestart: boolean
  /** 各类索引文件的完整路径（均位于数据目录下） */
  indexFiles?: {
    skillsIndex: string
    toolIndex: string
    chainGraph: string
  }
}

// 外部 MCP Server 记录
export interface McpServerRecord {
  id: string
  name: string
  transport: 'streamable' | 'sse'
  url: string
  headers: Record<string, string>
  enabled: boolean
  description: string | null
  createdAt: string
  updatedAt: string
}

// BGE Embedding 配置
export interface BgeConfig {
  endpoint: string
  model: string
  apiKey: string
  available?: boolean
  dimension?: number
  modelsDir?: string
  hasModel?: boolean
  models?: Record<string, { downloaded: boolean }>
}

// 新增/更新 MCP Server 的输入
export interface McpServerInput {
  name: string
  transport: 'streamable' | 'sse'
  url: string
  headers?: Record<string, string>
  enabled?: boolean
  description?: string
}

// Skill 记录
export interface SkillRecord {
  id: string
  name: string
  description: string
  dirPath: string
  enabled: boolean
  createdAt: string
  updatedAt: string
}

// 项目进程记录
export interface ProjectProcessRecord {
  id: string
  name: string
  command: string
  workDir: string
  description: string | null
  pid: number | null
  status: 'running' | 'stopped'
  startedAt: string | null
  stoppedAt: string | null
  createdAt: string
  updatedAt: string
  managed?: boolean
}

// 数据库连接记录
export type DbType = 'mysql' | 'postgres' | 'dm'

export interface DbConnectionRecord {
  id: string
  name: string
  type: DbType
  host: string
  port: number
  username: string
  password: string
  database: string
  schema: string | null
  description: string | null
  createdAt: string
  updatedAt: string
  hasPassword?: boolean
}

// 数据库查询结果
export interface DbQueryResult {
  ok: boolean
  columns: string[]
  rows: Record<string, any>[]
  rowCount: number
  affectedRows: number | null
  durationMs: number
  truncated: boolean
}





export const api = {
  // 获取版本信息
  async getVersionInfo(): Promise<VersionInfo> {
    const { data } = await http.get('/version')
    return data
  },

  // 获取文件树
  async getFileTree(path?: string): Promise<FileNode[]> {
    const { data } = await http.get('/files/tree', { params: { path } })
    return data
  },

  // 获取文件内容
  async getFileContent(filePath: string): Promise<string> {
    const { data } = await http.get('/files/content', { params: { path: filePath } })
    return data.content
  },

  // 保存文件内容
  async saveFileContent(filePath: string, content: string): Promise<void> {
    await http.put('/files/content', { path: filePath, content })
  },

  // ==================== 文件/目录操作 ====================

  /** 复制文件或目录到目标目录，返回实际写入路径 */
  async copyPath(src: string, destDir: string): Promise<string> {
    const { data } = await http.post('/files/copy', { src, destDir })
    return data.target
  },

  /** 移动（剪切）文件或目录到目标目录，返回实际写入路径 */
  async movePath(src: string, destDir: string): Promise<string> {
    const { data } = await http.post('/files/move', { src, destDir })
    return data.target
  },

  /** 删除文件或目录 */
  async deletePath(path: string): Promise<void> {
    await http.post('/files/delete', { path })
  },

  /** 重命名文件或目录，返回新路径 */
  async renamePath(path: string, newName: string): Promise<string> {
    const { data } = await http.post('/files/rename', { path, newName })
    return data.target
  },

  /** 新建文件夹，返回新路径 */
  async createDirectory(parentDir: string, name: string): Promise<string> {
    const { data } = await http.post('/files/mkdir', { parentDir, name })
    return data.target
  },


  // 获取 Git 历史
  async getGitHistory(maxCount = 20, projectDir?: string): Promise<GitCommit[]> {
    const { data } = await http.get('/git/history', { params: { maxCount, projectDir } })
    return data
  },

  // 获取 Git diff
  async getGitDiff(hash: string, projectDir?: string): Promise<string> {
    const { data } = await http.get('/git/diff', { params: { hash, projectDir } })
    return data.diff
  },

  // 获取未提交的变更
  async getGitStatus(projectDir?: string): Promise<{ changed: string[]; untracked: string[] }> {
    const { data } = await http.get('/git/status', { params: { projectDir } })
    return data
  },

  // 提交到 Git
  async gitCommit(params: {
    message: string
    files?: string[]
    projectDir?: string
  }): Promise<{ success: boolean; hash: string }> {
    const { data } = await http.post('/git/commit', params)
    return data
  },

  // 获取 Git 综合信息
  async getGitInfo(projectDir?: string): Promise<GitInfo> {
    const { data } = await http.get('/git/info', { params: { projectDir } })
    return data
  },

  // 设置 Git 配置
  async setGitConfig(key: string, value: string, projectDir?: string): Promise<void> {
    await http.post('/git/config', { key, value, projectDir })
  },

  // 设置远程仓库
  async setGitRemote(name: string, url: string, projectDir?: string): Promise<void> {
    await http.post('/git/remote', { name, url, projectDir })
  },

  // 删除远程仓库
  async removeGitRemote(name: string, projectDir?: string): Promise<void> {
    await http.delete(`/git/remote/${name}`, { params: { projectDir } })
  },

  // 拉取远程
  async gitPull(remote?: string, branch?: string, projectDir?: string): Promise<{ summary: any }> {
    const { data } = await http.post('/git/pull', { remote, branch, projectDir })
    return data
  },

  // 推送远程
  async gitPush(remote?: string, branch?: string, projectDir?: string): Promise<{ pushed: string[]; remote: string; branch: string }> {
    const { data } = await http.post('/git/push', { remote, branch, projectDir })
    return data
  },

  // 安装 Git
  async installGit(): Promise<{ success: boolean; message: string }> {
    const { data } = await http.post('/git/install')
    return data
  },

  // ==================== AI 配置 API ====================

  // 获取完整 AI 配置
  async getAiConfig(): Promise<any> {
    const { data } = await http.get('/config/ai')
    return data
  },

  // 覆盖完整 AI 配置
  async saveAiConfig(config: any): Promise<void> {
    await http.put('/config/ai', config)
  },

  // 获取提供商列表
  async getAiProviders(): Promise<any[]> {
    const { data } = await http.get('/config/ai/providers')
    return data
  },

  // 新增提供商
  async addAiProvider(provider: Partial<any>): Promise<any> {
    const { data } = await http.post('/config/ai/providers', provider)
    return data
  },

  // 更新提供商
  async updateAiProvider(id: string, provider: Partial<any>): Promise<any> {
    const { data } = await http.put(`/config/ai/providers/${id}`, provider)
    return data
  },

  // 删除提供商
  async deleteAiProvider(id: string): Promise<any> {
    const { data } = await http.delete(`/config/ai/providers/${id}`)
    return data
  },

  // 设置激活的提供商
  async setActiveProvider(activeProviderId: string): Promise<void> {
    await http.put('/config/ai/active', { activeProviderId })
  },

  // 更新全局选项
  async updateAiOptions(options: { useKnowledge?: boolean; useMCP?: boolean; selectedProjectId?: string }): Promise<void> {
    await http.put('/config/ai/options', options)
  },

  // ==================== 系统设置（默认工作目录 / 数据库存储位置）====================

  async getSystemConfig(): Promise<SystemConfigState> {
    const { data } = await http.get('/config/system')
    return data
  },

  async saveSystemConfig(payload: { defaultWorkspace?: string; dataRoot?: string; dataDir?: string; toolResultLLM?: boolean }): Promise<{
    ok: boolean
    needRestart: boolean
    config: SystemConfigState
  }> {
    const { data } = await http.put('/config/system', payload)
    return data
  },


  // ==================== AI 对话 API ====================

  // 流式对话（返回 EventSource 用于 SSE）
  async chatStream(params: {
    messages: ChatMessage[]
    files?: File[]
    apiKey?: string
    apiUrl?: string
    model?: string
    useKnowledge?: boolean
    projectId?: string
    useMCP?: boolean
    generalMode?: boolean
    userId?: string
    onText: (text: string) => void
    onRetrieval?: (info: { matchedChunks: number; services: string[]; chains: number }) => void
    onTool?: (event: { type: string; tool: string; args?: Record<string, unknown>; result?: string; error?: string }) => void
    onAgent?: (event: { type: string; round: number; messageId?: number; content?: string; tool?: string; args?: Record<string, unknown>; result?: string; error?: string; description?: string; usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number; cost?: number } }) => void
    onTaskInfo?: (info: { messageId: number; state: string; dependsOnMessage?: number; evaluation?: string; evalNote?: string; project?: string; remark?: string }) => void
    onTaskQueued?: (info: { message: string; reason: string }) => void
    onDone: () => void
    onError: (error: string) => void
  }): Promise<AbortController> {
    const controller = new AbortController()
    const formData = new FormData()
    formData.append('data', JSON.stringify({
      messages: params.messages,
      apiKey: params.apiKey,
      apiUrl: params.apiUrl,
      model: params.model,
      useKnowledge: params.useKnowledge,
      projectId: params.projectId,
      useMCP: params.useMCP,
      generalMode: params.generalMode,
      userId: params.userId,
    }))
    if (params.files) {
      for (const file of params.files) {
        formData.append('files', file)
      }
    }

    // Use fetch for SSE streaming
    fetch('/api/ai/chat/stream', {
      method: 'POST',
      body: formData,
      signal: controller.signal,
    }).then(async response => {
      if (!response.ok) {
        const err = await response.json().catch(() => ({ error: '请求失败' }))
        params.onError(err.error || `HTTP ${response.status}`)
        return
      }
      const reader = response.body?.getReader()
      if (!reader) { params.onError('无法读取响应流'); return }
      const decoder = new TextDecoder()
      let buffer = ''
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''
        for (const line of lines) {
          if (!line.startsWith('data: ')) continue
          const payload = line.slice(6).trim()
          if (payload === '[DONE]') { params.onDone(); return }
          try {
            const msg = JSON.parse(payload)
            if (msg.type === 'text') params.onText(msg.content)
            else if (msg.type === 'retrieval') params.onRetrieval?.(msg.data)
            else if (msg.type === 'agent') params.onAgent?.(msg.data)
            else if (msg.type === 'tool') params.onTool?.(msg)
            else if (msg.type === 'task_info') params.onTaskInfo?.(msg)
            else if (msg.type === 'task_queued') params.onTaskQueued?.(msg)
            else if (msg.type === 'done') { params.onDone(); return }
            else if (msg.type === 'error') { params.onError(msg.message); return }
          } catch { /* skip malformed */ }
        }
      }
      params.onDone()
    }).catch(err => {
      if (err.name !== 'AbortError') params.onError(err.message)
    })

    return controller
  },


  /**
   * 订阅活跃任务的实时事件（GET SSE，支持页面刷新后重连回放）。
   * 返回关闭函数；连接失败（404 无任务）时回调 onUnavailable。
   *
   * 注意：探测请求必须用 AbortController 及时释放。
   * 后端 live 端点是长连接（flushHeaders 后挂起推送），若探测 fetch 不 abort，
   * 每次订阅都会泄漏一个 SSE 连接；反复离开/回到页面会耗尽浏览器同域 6 连接上限，
   * 导致后续 EventSource 排队、永远连不上（表现为「SSE 没重新连上」）。
   */
  subscribeLive(userId: string, handlers: {
    onAgent?: (event: { type: string; round: number; messageId?: number; content?: string; tool?: string; args?: Record<string, unknown>; result?: string; error?: string; description?: string; usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number; cost?: number } }) => void
    onDone?: () => void
    onUnavailable?: () => void
    onError?: (err: string) => void
    /** 连接建立/重连成功。后端每次连接都会从头回放全部事件，调用方可据此清空本地缓冲避免重复 */
    onOpen?: () => void
  }): () => void {
    let closed = false
    let doneFired = false
    let es: EventSource | null = null
    const probeController = new AbortController()

    const fireDone = () => {
      if (doneFired) return
      doneFired = true
      handlers.onDone?.()
    }

    // 先用 fetch 探测任务是否存在（EventSource 无法读取 404 状态码）。
    // 探测只为拿到状态码，拿到响应头后立即 abort，释放连接，避免泄漏。
    fetch(`/api/ai/chat/live/${encodeURIComponent(userId)}`, {
      method: 'GET',
      headers: { Accept: 'text/event-stream' },
      signal: probeController.signal,
    }).then((resp) => {
      // 无论成功与否，探测连接立即释放
      probeController.abort()
      if (closed) return
      if (!resp.ok) {
        handlers.onUnavailable?.()
        return
      }
      // 任务存在：用 EventSource 建立长连接（自带断线重连）
      es = new EventSource(`/api/ai/chat/live/${encodeURIComponent(userId)}`)
      es.onopen = () => {
        if (!closed) handlers.onOpen?.()
      }
      es.onmessage = (ev) => {
        const payload = ev.data
        if (payload === '[DONE]') {
          fireDone()
          es?.close()
          return
        }
        try {
          const msg = JSON.parse(payload)
          if (msg.type === 'agent') handlers.onAgent?.(msg.data)
          else if (msg.type === 'done') fireDone()
          else if (msg.type === 'error') handlers.onError?.(msg.message)
        } catch { /* skip */ }
      }
      es.onerror = () => {
        if (closed) {
          es?.close()
          return
        }
        // readyState=CLOSED：连接被永久关闭（如后端 404 / 任务已结束），
        // EventSource 不会再自动重连。此时若还没收到 done，退回轮询确认最终状态，
        // 否则前端会一直卡在「运行中」且不再刷新。
        if (es && es.readyState === EventSource.CLOSED) {
          es.close()
          es = null
          if (!doneFired) handlers.onUnavailable?.()
        }
        // readyState=CONNECTING：浏览器正在自动重连，忽略
      }
    }).catch(() => {
      if (closed) return
      // abort 导致的异常不算失败
      if (probeController.signal.aborted && es) return
      handlers.onUnavailable?.()
    })

    return () => {
      closed = true
      probeController.abort()
      es?.close()
      es = null
    }
  },

  /**
   * 按 messageId 订阅任务的实时事件（GET SSE，支持页面刷新后重连回放）。
   * 与 subscribeLive（按 userId）不同，本方法按独立消息 ID 订阅，
   * 多任务并行时各任务的事件互不干扰。
   */
  subscribeTaskLive(messageId: number, handlers: {
    onAgent?: (event: { type: string; round: number; messageId?: number; content?: string; tool?: string; args?: Record<string, unknown>; result?: string; error?: string; description?: string; usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number; cost?: number } }) => void
    onDone?: () => void
    onUnavailable?: () => void
    onError?: (err: string) => void
    onOpen?: () => void
  }): () => void {
    let closed = false
    let doneFired = false
    let es: EventSource | null = null
    const probeController = new AbortController()

    const fireDone = () => {
      if (doneFired) return
      doneFired = true
      handlers.onDone?.()
    }

    fetch(`/api/tasks/${encodeURIComponent(messageId)}/live`, {
      method: 'GET',
      headers: { Accept: 'text/event-stream' },
      signal: probeController.signal,
    }).then((resp) => {
      probeController.abort()
      if (closed) return
      if (!resp.ok) {
        handlers.onUnavailable?.()
        return
      }
      es = new EventSource(`/api/tasks/${encodeURIComponent(messageId)}/live`)
      es.onopen = () => {
        if (!closed) handlers.onOpen?.()
      }
      es.onmessage = (ev) => {
        const payload = ev.data
        if (payload === '[DONE]') {
          fireDone()
          es?.close()
          return
        }
        try {
          const msg = JSON.parse(payload)
          if (msg.type === 'agent') handlers.onAgent?.(msg.data)
          else if (msg.type === 'done') fireDone()
          else if (msg.type === 'error') handlers.onError?.(msg.message)
        } catch { /* skip */ }
      }
      es.onerror = () => {
        if (closed) {
          es?.close()
          return
        }
        if (es && es.readyState === EventSource.CLOSED) {
          es.close()
          es = null
          if (!doneFired) handlers.onUnavailable?.()
        }
      }
    }).catch(() => {
      if (closed) return
      if (probeController.signal.aborted && es) return
      handlers.onUnavailable?.()
    })

    return () => {
      closed = true
      probeController.abort()
      es?.close()
      es = null
    }
  },

  /** 显式停止正在运行的后台任务 */
  async stopChat(userId: string): Promise<{ ok: boolean; message: string }> {
    const { data } = await http.post(`/ai/chat/stop/${encodeURIComponent(userId)}`)
    return data
  },

  // ==================== 聊天历史 API ====================

  async getHistoryList(): Promise<Array<{ id: string; title?: string; createdAt: string; updatedAt: string; messageCount?: number; [key: string]: any }>> {
    const { data } = await http.get('/history')
    // 后端返回任务维度（UserTaskItem[]）：每个用户输入即一个任务。
    const list = Array.isArray(data) ? data : []
    return list.map((t: any) => ({
      // 去 session 概念：任务 id 直接用 messageId（用户消息 ID），后端按 message_id 返回详情。
      id: String(t.messageId || ''),
      title: t.title || t.content || t.userContent || '新对话',
      content: t.content || t.userContent || '',
      userContent: t.userContent || t.content || '',
      createdAt: t.createdAt,
      updatedAt: t.updatedAt || t.assistantAt || t.createdAt,
      messageCount: t.roundCount || 0,
      roundCount: t.roundCount || 0,
      assistantContent: t.assistantContent || '',
      // 后端按 parent_id 绑定的真实助手消息 ID（列表/详情/步骤加载统一使用）
      assistantMessageId: t.assistantMessageId || undefined,
      // 状态字段（后端 ListUserTasks 返回的 chat_messages.state）
      state: t.state || 'done',
      // 额外携带任务字段，供后续按任务维度展示
      messageId: t.messageId,
      project: t.project,
      remark: t.remark,
    }))
  },

  async getHistory(id: string): Promise<any> {
    const { data } = await http.get(`/history/${id}`)
    return data
  },

  /** 获取单条消息的执行日志明细（历史回看时按需加载） */
  async getMessageLogs(id: string, messageId: number): Promise<any[]> {
    const { data } = await http.get(`/history/${id}/logs`, { params: { messageId } })
    return data
  },

  /** 获取会话内所有消息的最终回答文本（补全内容为空的历史消息） */
  async getFinalTexts(id: string): Promise<Record<string, string>> {
    const { data } = await http.get(`/history/${id}/final-texts`)
    return data
  },

  async saveHistory(id: string, messages: ChatMessage[], displayMessages: any[]): Promise<void> {
    await http.post('/history', { id, messages, displayMessages })
  },

  async deleteHistory(id: string): Promise<void> {
    await http.delete(`/history/${id}`)
  },

  /** 删除单条用户输入及其助手回复、步骤日志 */
  async deleteUserMessage(userId: string, messageId: number): Promise<{ ok: boolean; deleted: number[] }> {
    const { data } = await http.delete(`/history/${userId}/messages/${messageId}`)
    return data
  },


  async clearHistory(): Promise<void> {
    await http.delete('/history')
  },

  // ==================== 服务器管理 API ====================

  /** 获取服务器列表 */
  async getServers(): Promise<any[]> {
    const { data } = await http.get('/server')
    return data
  },

  /** 获取服务器详情 */
  async getServer(id: number): Promise<any> {
    const { data } = await http.get(`/server/${id}`)
    return data
  },

  /** 创建服务器 */
  async createServer(params: {
    name: string
    host: string
    port?: number
    username: string
    authType?: 'password' | 'key'
    password?: string
    privateKey?: string
    passphrase?: string
    description?: string
  }): Promise<{ id: number; name: string; host: string }> {
    const { data } = await http.post('/server', params)
    return data
  },

  /** 更新服务器 */
  async updateServer(id: number, params: {
    name?: string
    host?: string
    port?: number
    username?: string
    authType?: 'password' | 'key'
    password?: string
    privateKey?: string
    passphrase?: string
    description?: string
  }): Promise<void> {
    await http.put(`/server/${id}`, params)
  },

  /** 删除服务器 */
  async deleteServer(id: number): Promise<void> {
    await http.delete(`/server/${id}`)
  },

  /** 测试 SSH 连接 */
  async testServerConnection(id: number): Promise<{ success: boolean; message: string }> {
    const { data } = await http.post(`/server/${id}/test`)
    return data
  },

  /** 执行 SSH 命令 */
  async executeSSHCommand(id: number, command: string, sessionId?: string): Promise<{
    server: string
    command: string
    output: string
    error: string
    exitCode: number
  }> {
    const { data } = await http.post(`/server/${id}/execute`, { command, sessionId })
    return data
  },

  /** 获取服务器执行历史 */
  async getServerExecutions(id: number, limit = 50): Promise<any[]> {
    const { data } = await http.get(`/server/${id}/executions`, { params: { limit } })
    return data
  },

  /** 获取会话的执行历史 */
  async getSessionExecutions(sessionId: string): Promise<any[]> {
    const { data } = await http.get(`/server/session/${sessionId}/executions`)
    return data
  },

  // ==================== MCP 工具调用统计 API ====================

  /** 获取工具调用统计摘要（全局） */
  async getToolStatsSummary(params?: { startTime?: string; endTime?: string }): Promise<{
    totalCalls: number
    totalSuccess: number
    totalFail: number
    overallSuccessRate: number
    toolCount: number
    tools: Array<{
      toolName: string
      totalCalls: number
      successCount: number
      failCount: number
      successRate: number
      avgDurationMs: number
      lastCalledAt: string
    }>
  }> {
    const { data } = await http.get('/tool-stats/summary', { params })
    return data
  },

  /** 获取指定会话的工具调用统计 */
  async getToolStatsByUser(userId: string, messageId?: number): Promise<{
    userId: string
    messageId?: number
    totalCalls: number
    successCount: number
    failCount: number
    successRate: number
    avgDurationMs: number
    tools: Array<{
      toolName: string
      totalCalls: number
      successCount: number
      failCount: number
      successRate: number
      avgDurationMs: number
    }>
    recentCalls: Array<{
      id: number
      toolName: string
      success: boolean
      durationMs: number | null
      errorMessage: string | null
      createdAt: string
    }>
  }> {
    const params: Record<string, string | number> = {}
    if (messageId !== undefined) params.messageId = messageId
    const { data } = await http.get(`/tool-stats/user/${encodeURIComponent(userId)}`, { params })
    return data
  },

  /** 清空工具调用统计数据 */
  async clearToolStats(): Promise<{ message: string }> {
    const { data } = await http.delete('/tool-stats')
    return data
  },

  // ==================== 外部 MCP Server ====================

  /** 列出所有外部 MCP Server */
  async listMcpServers(): Promise<McpServerRecord[]> {
    const { data } = await http.get('/mcp/servers')
    return data
  },

  /** 新增外部 MCP Server */
  async createMcpServer(payload: McpServerInput): Promise<{ ok: boolean; server: McpServerRecord }> {
    const { data } = await http.post('/mcp/servers', payload)
    return data
  },

  /** 更新外部 MCP Server */
  async updateMcpServer(id: string, payload: Partial<McpServerInput>): Promise<{ ok: boolean; server: McpServerRecord }> {
    const { data } = await http.put(`/mcp/servers/${encodeURIComponent(id)}`, payload)
    return data
  },

  /** 删除外部 MCP Server */
  async deleteMcpServer(id: string): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/mcp/servers/${encodeURIComponent(id)}`)
    return data
  },

  /** 测试 MCP Server 连通性（未保存的配置） */
  async testMcpServer(payload: { transport: 'streamable' | 'sse'; url: string; headers?: Record<string, string> }): Promise<{ ok: boolean; tools?: string[]; error?: string }> {
    const { data } = await http.post('/mcp/servers/test', payload)
    return data
  },

  /** 测试已保存的 MCP Server */
  async testSavedMcpServer(id: string): Promise<{ ok: boolean; tools?: string[]; error?: string }> {
    const { data } = await http.post(`/mcp/servers/${encodeURIComponent(id)}/test`)
    return data
  },

  /** 重新加载所有外部 MCP Server */
  async reloadMcpServers(): Promise<{ ok: boolean }> {
    const { data } = await http.post('/mcp/reload')
    return data
  },

  /** 列出当前所有可执行工具（含来源） */
  async listMcpTools(): Promise<Array<{ name: string; description: string; source: 'mcp' | 'builtin'; serverName?: string }>> {
    const { data } = await http.get('/mcp/tools')
    return data
  },

  // ==================== Skills ====================

  /** 列出所有 skills */
  async listSkills(): Promise<SkillRecord[]> {
    const { data } = await http.get('/skills')
    return data
  },

  /** 从目录导入 skill */
  async importSkill(dirPath: string): Promise<{ ok: boolean; skill: SkillRecord }> {
    const { data } = await http.post('/skills', { dirPath })
    return data
  },

  /** 更新 skill */
  async updateSkill(id: string, payload: Partial<{ name: string; description: string; dirPath: string; enabled: boolean }>): Promise<{ ok: boolean; skill: SkillRecord }> {
    const { data } = await http.put(`/skills/${encodeURIComponent(id)}`, payload)
    return data
  },

  /** 删除 skill */
  async deleteSkill(id: string): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/skills/${encodeURIComponent(id)}`)
    return data
  },

  /** 读取 SKILL.md 全文 */
  async getSkillContent(id: string): Promise<{ content: string }> {
    const { data } = await http.get(`/skills/${encodeURIComponent(id)}/content`)
    return data
  },

  /** 重建 skills 向量索引 */
  async rebuildSkillIndex(): Promise<{ ok: boolean; count: number; engine: string; dimension: number }> {
    const { data } = await http.post('/skills/rebuild-index')
    return data
  },

  /** skills 索引统计 */
  async getSkillIndexStats(): Promise<{ built: boolean; skillCount: number; engine: string; dimension: number; buildTime: string; embeddedCount?: number }> {
    const { data } = await http.get('/skills/index-stats')
    return data
  },

  /** 上传 zip 包导入 skill（自动解压并解析 SKILL.md） */
  async uploadSkillZip(file: File): Promise<{ ok: boolean; skill: SkillRecord }> {
    const formData = new FormData()
    formData.append('file', file)
    const { data } = await http.post('/skills/upload-zip', formData, {
      headers: { 'Content-Type': 'multipart/form-data' },
    })
    return data
  },


  // ==================== 项目进程管理 ====================

  /** 列出所有项目进程 */
  async listProcesses(): Promise<ProjectProcessRecord[]> {
    const { data } = await http.get('/processes')
    return data
  },

  /** 新增项目进程 */
  async createProcess(payload: { name: string; command: string; workDir: string; description?: string }): Promise<{ ok: boolean; process: ProjectProcessRecord }> {
    const { data } = await http.post('/processes', payload)
    return data
  },

  /** 更新项目进程 */
  async updateProcess(id: string, payload: Partial<{ name: string; command: string; workDir: string; description: string }>): Promise<{ ok: boolean; process: ProjectProcessRecord }> {
    const { data } = await http.put(`/processes/${encodeURIComponent(id)}`, payload)
    return data
  },

  /** 删除项目进程 */
  async deleteProcess(id: string): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/processes/${encodeURIComponent(id)}`)
    return data
  },

  /** 启动项目进程 */
  async startProcess(id: string): Promise<{ ok: boolean; pid?: number }> {
    const { data } = await http.post(`/processes/${encodeURIComponent(id)}/start`)
    return data
  },

  /** 停止项目进程 */
  async stopProcess(id: string): Promise<{ ok: boolean }> {
    const { data } = await http.post(`/processes/${encodeURIComponent(id)}/stop`)
    return data
  },

  /** 查看进程最近输出日志 */

  // ==================== 数据库管理 ====================

  /** 列出数据库连接（支持关键词检索） */
  async listDatabases(keyword?: string): Promise<DbConnectionRecord[]> {
    const { data } = await http.get('/databases', { params: keyword ? { keyword } : {} })
    return data
  },

  /** 新增数据库连接 */
  async createDatabase(payload: Partial<DbConnectionRecord>): Promise<{ ok: boolean; connection: DbConnectionRecord }> {
    const { data } = await http.post('/databases', payload)
    return data
  },

  /** 更新数据库连接 */
  async updateDatabase(id: string, payload: Partial<DbConnectionRecord>): Promise<{ ok: boolean; connection: DbConnectionRecord }> {
    const { data } = await http.put(`/databases/${encodeURIComponent(id)}`, payload)
    return data
  },

  /** 删除数据库连接 */
  async deleteDatabase(id: string): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/databases/${encodeURIComponent(id)}`)
    return data
  },

  /** 测试已保存的连接 */
  async testDatabase(id: string): Promise<{ ok: boolean; message: string; durationMs: number }> {
    const { data } = await http.post(`/databases/${encodeURIComponent(id)}/test`)
    return data
  },

  /** 用临时配置测试连接（保存前验证） */
  async testDatabaseConfig(payload: Partial<DbConnectionRecord>): Promise<{ ok: boolean; message: string; durationMs: number }> {
    const { data } = await http.post('/databases/test', payload)
    return data
  },

  /** 执行 SQL 查询 */
  async queryDatabase(id: string, sql: string): Promise<DbQueryResult> {
    const { data } = await http.post(`/databases/${encodeURIComponent(id)}/query`, { sql })
    return data
  },

  async getProcessLogs(id: string): Promise<{ logs: string[] }> {
    const { data } = await http.get(`/processes/${encodeURIComponent(id)}/logs`)
    return data
  },
  // ==================== 变更日志管理 ====================

  /** 变更日志条目 */
  async listChangeLogs(params?: {
    fileType?: string
    changeType?: string
    sessionId?: string
    startTime?: string
    endTime?: string
    limit?: number
    offset?: number
  }): Promise<any[]> {
    const { data } = await http.get('/change-logs', { params })
    return data
  },

  /** 清空所有变更日志 */
  async clearChangeLogs(): Promise<{ success: boolean }> {
    const { data } = await http.delete('/change-logs')
    return data
  },

  /** 搜索变更日志 */
  async searchChangeLogs(q: string, limit?: number): Promise<any[]> {
    const { data } = await http.get('/change-logs/search', { params: { q, limit } })
    return data
  },

  /** 变更日志统计 */
  async getChangeLogStats(startTime?: string, endTime?: string): Promise<Record<string, number>> {
    const { data } = await http.get('/change-logs/stats', { params: { startTime, endTime } })
    return data
  },

  /** 获取按会话的变更日志 */
  async getChangeLogsBySession(sessionId: string, limit?: number): Promise<any[]> {
    const { data } = await http.get(`/change-logs/session/${encodeURIComponent(sessionId)}`, { params: { limit } })
    return data
  },

  /** 获取变更日志详情 */
  async getChangeLogDetail(id: number | string): Promise<any> {
    const { data } = await http.get(`/change-logs/${id}`)
    return data
  },

  /** 删除变更日志 */
  async deleteChangeLog(id: number | string): Promise<{ success: boolean }> {
    const { data } = await http.delete(`/change-logs/${id}`)
    return data
  },

  // ==================== 执行日志（自主智能体运行日志） ====================

  /** 执行日志条目 */
  async listExecutionLogs(params?: {
    page?: number
    pageSize?: number
    sessionId?: string
    messageId?: number
    eventType?: string
    toolName?: string
    keyword?: string
    status?: string
    onlyError?: boolean
    startTime?: string
    endTime?: string
    order?: 'desc' | 'asc'
  }): Promise<{ list: any[]; total: number; page: number; pageSize: number }> {
    const { data } = await http.get('/execution-logs', { params })
    return data
  },

  /** 执行日志统计 */
  async getExecutionLogsStats(params?: {
    sessionId?: string
    eventType?: string
    toolName?: string
    keyword?: string
    status?: string
    onlyError?: boolean
    startTime?: string
    endTime?: string
  }): Promise<any> {
    const { data } = await http.get('/execution-logs/stats', { params })
    return data
  },

  /** 执行日志筛选选项 */
  async getExecutionLogsOptions(): Promise<any> {
    const { data } = await http.get('/execution-logs/options')
    return data
  },

  /** 获取执行日志详情 */
  async getExecutionLogDetail(id: number | string): Promise<any> {
    const { data } = await http.get(`/execution-logs/${id}`)
    return data
  },

  // ==================== 进程运行日志 ====================

  /** 进程日志条目 */
  async listProcessLogs(params?: {
    page?: number
    pageSize?: number
    processId?: number
    stream?: 'stdout' | 'stderr' | 'system'
    keyword?: string
    startTime?: string
    endTime?: string
  }): Promise<{ total: number; page: number; size: number; items: any[] }> {
    const { data } = await http.get('/process-logs', { params })
    return data
  },

  /** 进程日志筛选选项（有日志的进程列表） */
  async getProcessLogsOptions(): Promise<any[]> {
    const { data } = await http.get('/process-logs/options')
    return data
  },

  /** 清空进程日志 */
  async clearProcessLogs(processId?: number): Promise<{ ok: boolean }> {
    const { data } = await http.post('/process-logs/clear', { processId: processId || 0 })
    return data
  },

  // ==================== Embedding 配置 ====================

  /** 获取 Embedding 配置 */
  async getEmbeddingConfig(): Promise<BgeConfig> {
    const { data } = await http.get('/config/embedding')
    return data
  },

  /** 保存 Embedding 配置 */
  async saveEmbeddingConfig(cfg: { endpoint: string; model: string; apiKey: string }): Promise<{ ok: boolean }> {
    const { data } = await http.put('/config/embedding', cfg)
    return data
  },

  /** 测试 Embedding 服务连通性 */
  async testEmbedding(cfg?: { endpoint?: string; model?: string; apiKey?: string }): Promise<{
    ok: boolean; status?: number; elapsedMs?: number; dimension?: number; error?: string
  }> {
    const { data } = await http.post('/config/embedding/test', cfg || {})
    return data
  },

  /** 触发内置模型下载 */
  async downloadBgeModel(model?: string): Promise<{ ok: boolean; model?: string; error?: string; running?: boolean }> {
    const { data } = await http.post('/config/embedding/download-model', { model: model || '' })
    return data
  },

  /** 查询模型下载进度 */
  async getBgeDownloadStatus(): Promise<{
    running: boolean; done: boolean; model: string; file: string;
    total: number; current: number; error: string
  }> {
    const { data } = await http.get('/config/embedding/download-status')
    return data
  },

  // ==================== 消息队列 ====================

  /** 获取会话的消息队列 */
  async getMessageQueue(userId: string): Promise<{
    id: number; userId: string; messageId: number; attachments: string;
    state: string; dependsOn?: number; sortOrder: number; createdAt: string; updatedAt: string
  }[]> {
    const { data } = await http.get('/message-queue', { params: { userId } })
    return data
  },

  /** 添加消息到队列 */
  async addMessageQueueItem(userId: string, text: string, attachments?: { name: string; type: string; size: number; mimeType?: string; content?: string }[]): Promise<{ ok: boolean; id: number }> {
    const { data } = await http.post('/message-queue', { userId, text, attachments: attachments || [] })
    return data
  },

  /** 删除单条队列消息 */
  async deleteMessageQueueItem(id: number): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/message-queue/${id}`)
    return data
  },

  /** 清空会话的消息队列 */
  async clearMessageQueue(userId: string): Promise<{ ok: boolean }> {
    const { data } = await http.delete('/message-queue', { params: { userId } })
    return data
  },

  // ==================== 智能体任务管理 ====================

  // ==================== 桌面端初始配置 ====================

  /** 获取桌面端初始化状态 */
  async getDesktopSetupStatus(): Promise<{
    firstRun: boolean; dataDir: string; hasModel: boolean;
    modelsDir: string; appDir: string; appVersion: string
  }> {
    const { data } = await http.get('/desktop/setup/status')
    return data
  },

  /** 标记初始配置完成 */
  async completeDesktopSetup(): Promise<{ ok: boolean }> {
    const { data } = await http.post('/desktop/setup/complete')
    return data
  },

  /** 重置初始配置标记（重新进入配置向导） */
  async resetDesktopSetup(): Promise<{ ok: boolean }> {
    const { data } = await http.post('/desktop/setup/reset')
    return data
  },

  /** 获取所有任务列表（含 token 统计） */
  async getTasks(limit?: number): Promise<{
    messageId: number; assistantMessageId?: number; userId: string; userInput: string; state: string;
    dependsOn?: number; projectGroup?: string; evalNote?: string; project?: string; remark?: string;
    createdAt: string; startedAt?: string; finishedAt?: string;
    totalRounds: number;
    evalPromptTokens: number; evalCompletionTokens: number;
    agentPromptTokens: number; agentCompletionTokens: number;
    totalTokens: number;
  }[]> {
    const { data } = await http.get('/tasks', { params: { limit: limit || 50 } })
    return data
  },

  /** 获取单个任务详情（含 token 统计） */
  async getTask(messageId: number): Promise<{ task: any; stats: any }> {
    const { data } = await http.get(`/tasks/${messageId}`)
    return data
  },

  /** 停止任务 */
  async stopTask(messageId: number): Promise<{ ok: boolean }> {
    const { data } = await http.delete(`/tasks/${messageId}`)
    return data
  },

}