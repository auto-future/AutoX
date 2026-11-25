/**
 * 对话页共用类型定义
 * 从 AiChat.vue 抽离，供 composables 与子组件共用
 */

/** 智能体执行步骤事件 */
export interface AgentStepEvent {
  type: 'think' | 'action' | 'observation' | 'error' | 'done' | 'final_text' | 'plain'
  round: number
  content?: string
  tool?: string
  args?: Record<string, unknown>
  result?: string
  error?: string
  description?: string
  totalRounds?: number
  expanded?: boolean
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
