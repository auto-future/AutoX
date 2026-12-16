/**
 * 对话页共用类型定义
 * 从 AiChat.vue 抽离，供 composables 与子组件共用
 */

/** 工具结果涉及的文件 */
export interface ToolResultFileRef {
  path: string
  fileType: string
  operation: string
}

/** 工具结果的结构化识别结果（tool_result step 的载荷） */
export interface ToolResultMeta {
  toolName: string
  keywords: string[]
  /** success | failure | partial | empty */
  status: string
  summary: string
  hasFiles: boolean
  files: ToolResultFileRef[]
  fileTypes: string[]
  /** read | write | edit | delete | execute | query | search | wait | other */
  operation: string
  /** 原始结果是否已存储（false 时无法通过 searchMemory 检索，需重新读取） */
  stored: boolean
  rawSize: number
  truncated: boolean
  /** rule | llm */
  analyzer: string
}

/** token 用量与费用（done 事件携带，供前端展示本次消耗） */
export interface UsageInfo {
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  /** 按模型单价折算的费用；模型未配置单价时为 0 或缺失 */
  cost?: number
}

/** 智能体执行步骤事件 */
export interface AgentStepEvent {
  type: 'think' | 'action' | 'observation' | 'error' | 'done' | 'final_text' | 'plain' | 'tool_result'
  round: number
  /** 后端下发的真实助手消息 ID；用于排队/跳过任务唤醒后精确绑定步骤区域 */
  messageId?: number
  content?: string
  tool?: string
  args?: Record<string, unknown>
  result?: string
  error?: string
  description?: string
  totalRounds?: number
  expanded?: boolean
  /** tool_result 专用：工具结果的结构化识别结果 */
  toolResult?: ToolResultMeta
  /** done 事件专用：本次任务的 token 用量与折算费用 */
  usage?: UsageInfo
}

/** 工具调用展示项 */
export interface ToolCallDisplay {
  tool: string
  status: 'calling' | 'done' | 'error'
  args?: Record<string, unknown>
  result?: string
  error?: string
}

/** 消息展示项（含附件、工具调用、智能体步骤） */
export interface DisplayMessage {
  id?: number
  role: 'user' | 'assistant'
  content: string
  attachments?: Array<{ name: string; type: 'file' | 'image' }>
  toolCalls?: Array<{ tool: string; status: string; result?: string; error?: string }>
  agentEvents?: AgentStepEvent[]
  /** 历史消息存在执行日志（明细未加载） */
  hasAgentEvents?: boolean
  /** 执行日志明细是否已加载 */
  logsLoaded?: boolean
  /** 执行日志明细是否正在加载 */
  logsLoading?: boolean
  _inProgress?: boolean
}

/** 左侧用户输入列表项 */
export interface UserMessageItem {
  id: number
  content: string
  createdAt: string
  hasExecution: boolean
  hasStopped?: boolean
  assistantMessageId?: number
  state?: 'waiting' | 'evaluating' | 'running' | 'done' | 'failed'  // 消息状态
}

/** 会话列表项 */
export interface SessionListItem {
  id: string
  title?: string
  createdAt: string
  updatedAt: string
  messageCount?: number
}

/** 工具调用统计 */
export interface ToolStatsData {
  sessionId: string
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
}