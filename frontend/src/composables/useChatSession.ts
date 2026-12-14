/**
 * 对话会话 + 流式执行
 *
 * 从 AiChat.vue 抽离（原 script 约 1370 行），包含：
 *  - 会话列表 / 历史加载 / 增量保存 / 用户输入列表分页
 *  - 流式对话（节流刷新 + 增量分块渲染 + 后台轮询）
 *  - 工具调用统计
 *
 * 性能关键设计（勿随意改动）：
 *  1. chunk 先累积到非响应式变量 streamingTextRaw，按 ~80ms 节流刷新到响应式 streamingText
 *  2. 智能体事件同理，累积到 agentEventsRaw，节流批量 flush
 *  3. 流式期间 markdown 走「轻量模式」：跳过 highlightAuto（最慢的一步）
 *  4. 正文按「代码块外空行」切块，stable 部分缓存 + v-memo，每帧只重建 tail
 */
import { ref, computed, reactive, nextTick, onUnmounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import { api, type ChatMessage } from '@/api/client'
import { useAiConfig } from '@/composables/useAiConfig'
import {
  renderMarkdown,
  renderMermaidDiagrams,
  clearMdCache,
  splitMarkdownBlocks,
  setLiteMarkdownMode,
} from '@/composables/useMarkdown'
import type {
  AgentStepEvent,
  DisplayMessage,
  ToolCallDisplay,
  UserMessageItem,
  SessionListItem,
  ToolStatsData,
} from '@/types/chat'
import { formatRelativeTime } from '@/utils/timeFormat'

const SESSION_KEY = 'ai-chat-session-id'
const USER_PAGE_SIZE = 20
const STREAM_FLUSH_INTERVAL = 150 // ms，流式文本/事件刷新间隔（约 6-7fps，降低步骤区跳动频率，避免刷新过快）
// 流式渲染不再限制字符数

export function useChatSession() {
  // ====== 共享 AI 配置 ======
  const { config: aiConfig, getApiParams, setActiveProvider } = useAiConfig()
  const useKnowledge = computed({
    get: () => aiConfig.useKnowledge,
    set: (val: boolean) => {
      aiConfig.useKnowledge = val
    },
  })
  const useMCP = computed({
    get: () => aiConfig.useMCP,
    set: (val: boolean) => {
      aiConfig.useMCP = val
    },
  })

  // ====== 对话状态 ======
  const messages = ref<ChatMessage[]>([])
  const displayMessages = ref<DisplayMessage[]>([])
  const inputText = ref('')
  const streaming = ref(false)
  const streamingText = ref('')
  const pendingFiles = ref<File[]>([])
  const retrievalInfo = ref<{ matchedChunks: number; services: string[]; chains: number } | null>(null)
  const activeToolCalls = ref<ToolCallDisplay[]>([])
  const agentEvents = ref<AgentStepEvent[]>([])

  // ====== 消息队列 ======
  interface QueuedMessage {
    id?: number
    text: string
    files: File[]
    state?: 'waiting' | 'evaluating' | 'running' | 'done' | 'failed'  // 队列状态
    messageId?: number        // 后端消息 ID（作为任务标识）
    dependsOn?: number      // 依赖的消息 ID
    evaluation?: string     // LLM 评估原因
    project?: string       // 该输入所属项目/归属
    remark?: string       // 用户输入备注
    createdAt?: string
  }
  const messageQueue = ref<QueuedMessage[]>([])
  let queueEventSource: EventSource | null = null  // 队列事件 SSE 订阅

  // ====== 任务跟踪 ======
  const currentMessageId = ref<number>(0)   // 当前占有流式 UI 的消息 ID
  const runningTasks = ref<Array<{        // 运行中 + 排队任务列表（用于多任务面板）
    messageId: number
    userInput: string
    state: string
    dependsOn?: number
    evaluation?: string
    evalNote?: string
    project?: string
    remark?: string
  }>>([])

  // ====== 按任务隔离的流式状态 ======
  // 每个并行任务维护独立的流式缓冲，避免多任务事件混合
  interface TaskStreamState {
    streaming: boolean
    streamingText: string
    agentEvents: AgentStepEvent[]
    activeToolCalls: ToolCallDisplay[]
    userMessageId: number
    assistantMessageId?: number
    // 内部非响应式缓冲（与全局节流机制同构）
    _textRaw: string
    _eventsRaw: AgentStepEvent[]
    _flushTimer: ReturnType<typeof setTimeout> | null
    _flushLast: number
    _stableCacheText: string
    _stableCacheHtml: string
    _stableCacheCount: number
  }
  const taskStreamStates = new Map<number, TaskStreamState>()
  const taskToUserMsgId = new Map<number, number>()   // messageId → userMessage.id
  const taskToAssistantMsgId = new Map<number, number>() // messageId → assistantMessage.id
  const activeMessageId = ref<number>(0)  // 当前占有流式 UI 的消息
  let initialSseAborted = false  // 标记初始 SSE 是否已让位给按任务订阅

  /** 当前正在流式运行或有后台任务的用户消息 id 列表（侧边栏多任务运行指示器） */
  const runningUserMessageIds = computed<number[]>(() => {
    const ids: number[] = []
    for (const [tid, ts] of taskStreamStates) {
      if (ts.streaming && !ids.includes(ts.userMessageId)) {
        ids.push(ts.userMessageId)
      }
    }
    for (const task of runningTasks.value) {
      const uid = taskToUserMsgId.get(task.messageId)
      if (uid != null && !ids.includes(uid)) ids.push(uid)
    }
    return ids
  })

  function createEmptyTaskState(userMsgId: number): TaskStreamState {
    return {
      streaming: false, streamingText: '', agentEvents: [], activeToolCalls: [],
      userMessageId: userMsgId,
      _textRaw: '', _eventsRaw: [], _flushTimer: null, _flushLast: 0,
      _stableCacheText: '', _stableCacheHtml: '', _stableCacheCount: -1,
    }
  }

  /** 保存当前活跃任务的流式状态到 Map */
  function saveActiveTaskState() {
    const tid = activeMessageId.value
    if (!tid) return
    let ts = taskStreamStates.get(tid)
    if (!ts) {
      ts = createEmptyTaskState(0)
      taskStreamStates.set(tid, ts)
    }
    ts.streaming = streaming.value
    ts.streamingText = streamingText.value
    ts.agentEvents = agentEvents.value.slice()
    ts.activeToolCalls = activeToolCalls.value.slice()
    ts._textRaw = streamingTextRaw
    ts._eventsRaw = agentEventsRaw.slice()
  }

  /** 恢复指定任务的流式状态到全局响应式变量 */
  function restoreTaskState(messageId: number) {
    const ts = taskStreamStates.get(messageId)
    if (ts) {
      streaming.value = ts.streaming
      streamingText.value = ts.streamingText
      agentEvents.value = ts.agentEvents.slice()
      activeToolCalls.value = ts.activeToolCalls.slice()
      streamingTextRaw = ts._textRaw
      agentEventsRaw = ts._eventsRaw.slice()
    } else {
      streaming.value = false
      streamingText.value = ''
      agentEvents.value = []
      activeToolCalls.value = []
      streamingTextRaw = ''
      agentEventsRaw = []
    }
    activeMessageId.value = messageId
    currentMessageId.value = messageId
  }

  /** 初始化新任务的流式状态并开始占用 UI */
  function setupTaskForStreaming(messageId: number, userMsgId: number) {
    if (!taskStreamStates.has(messageId)) {
      taskStreamStates.set(messageId, createEmptyTaskState(userMsgId))
    }
    taskToUserMsgId.set(messageId, userMsgId)
    // 保存当前活跃任务状态
    if (activeMessageId.value && activeMessageId.value !== messageId) {
      saveActiveTaskState()
    }
    // 清空全局流式状态并初始化新任务
    streaming.value = true
    streamingText.value = ''
    agentEvents.value = []
    activeToolCalls.value = []
    streamingTextRaw = ''
    agentEventsRaw = []
    resetStreamBuffers()
    setLiteMarkdownMode(true)
    const ts = taskStreamStates.get(messageId)!
    ts.streaming = true
    activeMessageId.value = messageId
    currentMessageId.value = messageId
  }

  /** 从后端加载运行中/排队任务列表（页面刷新后恢复） */
  async function loadRunningTasks() {
    try {
      const tasks = await api.getTasks(50)
      runningTasks.value = tasks
        .filter(t => t.state === 'running' || t.state === 'queued' || t.state === 'pending')
        .map(t => ({
          messageId: t.messageId,
          userInput: t.userInput,
          state: t.state,
          dependsOn: t.dependsOn,
          evaluation: t.evalNote || '',
          project: (t as any).projectGroup || (t as any).project || '',
          remark: (t as any).remark || '',
          evalNote: t.evalNote || '',
        }))
      // 构建 messageId → assistantMessageId 映射
      // 注意：taskToAssistantMsgId 的 value 必须是助手消息 ID，不能直接用 messageId。
      // 正确的助手消息 ID 将从 userMessages 的 assistantMessageId 字段获取。
      // 这里先不预填充，让后续 resolveAssistantId() 和 loadUserMessages 建立正确映射。
      for (const t of tasks) {
        if (!t.messageId) continue
        // 优先使用任务接口返回的真实助手消息 ID：排队后被唤醒时，助手消息可能晚于其他任务创建。
        if (t.assistantMessageId != null && t.assistantMessageId > 0) {
          taskToAssistantMsgId.set(t.messageId, t.assistantMessageId)
          continue
        }
        // 旧版本后端没有 assistantMessageId，再从历史用户消息映射补全。
        const userMsg = allUserMessages.value.find(m => m.id === t.messageId)
        if (userMsg?.assistantMessageId != null) {
          taskToAssistantMsgId.set(t.messageId, userMsg.assistantMessageId)
        }
        // 如果找不到助手消息（排队任务尚未创建助手消息），不预填充，
        // 等 resolveAssistantId / SSE messageId 回调来补全。
      }
      // 为运行中/排队任务建立 taskToUserMsgId 和 taskStreamStates 映射（用于侧边栏运行状态指示器）
      const activeTasks = runningTasks.value.filter(
        t => t.state === 'running' || t.state === 'queued' || t.state === 'pending'
      )
      if (activeTasks.length > 0 && allUserMessages.value.length > 0) {
        // 收集已有映射的 messageId，避免覆盖活跃的流式状态
        const mappedMessageIds = new Set<number>()
        for (const [mid] of taskToUserMsgId) mappedMessageIds.add(mid)

        // 最优先：task.messageId 本身就是用户消息 ID，直接与 userMessages.id 精确匹配。
        // 这比任何「按顺序猜」都可靠，尤其服务重启恢复多任务并行时，
        // 任务顺序与用户消息顺序可能不一致，顺序分配会把步骤绑到错误的输入上。
        for (const task of activeTasks) {
          if (mappedMessageIds.has(task.messageId)) continue
          const direct = allUserMessages.value.find(m => m.id === task.messageId)
          if (direct) {
            taskToUserMsgId.set(task.messageId, direct.id)
            if (!taskStreamStates.has(task.messageId)) {
              const ts = createEmptyTaskState(direct.id)
              ts.streaming = task.state === 'running'
              taskStreamStates.set(task.messageId, ts)
            }
            mappedMessageIds.add(task.messageId)
          }
        }

        // 优先按 assistantMessageId 精确匹配：任务的 messageId 对应助手消息，
        // 助手消息前面的用户消息就是该任务的用户输入
        for (const task of activeTasks) {
          if (mappedMessageIds.has(task.messageId)) continue
          const assistantMsgId = taskToAssistantMsgId.get(task.messageId)
          if (assistantMsgId) {
            const userMsg = allUserMessages.value.find(
              m => m.assistantMessageId === assistantMsgId
            )
            if (userMsg) {
              taskToUserMsgId.set(task.messageId, userMsg.id)
              if (!taskStreamStates.has(task.messageId)) {
                const ts = createEmptyTaskState(userMsg.id)
                ts.streaming = task.state === 'running'
                taskStreamStates.set(task.messageId, ts)
              }
              mappedMessageIds.add(task.messageId)
            }
          }
        }

        // 回退：按顺序分配未匹配的用户消息（!hasExecution && !hasStopped）
        const unassignedUserMsgs = allUserMessages.value.filter(
          m => !m.hasExecution && !m.hasStopped
        )
        let userIdx = 0
        for (const task of activeTasks) {
          if (mappedMessageIds.has(task.messageId)) continue
          if (userIdx < unassignedUserMsgs.length) {
            const uid = unassignedUserMsgs[userIdx].id
            taskToUserMsgId.set(task.messageId, uid)
            if (!taskStreamStates.has(task.messageId)) {
              const ts = createEmptyTaskState(uid)
              ts.streaming = task.state === 'running'
              taskStreamStates.set(task.messageId, ts)
            }
            userIdx++
          }
        }
      }
    } catch (e) {
      console.warn('[Tasks] 加载任务列表失败:', e)
    }
  }

  /** 从数据库加载消息队列 */
  async function loadMessageQueue() {
    try {
      const items = await api.getMessageQueue(currentSessionId.value)
      messageQueue.value = items.map((item: any) => ({
        id: item.id,
        text: item.text || '',  // 从后端 API 获取用户输入内容
        files: [],
        state: item.state || 'waiting',
        messageId: item.messageId,
        dependsOn: item.dependsOn,
        evaluation: item.evaluation || '',
        project: (item as any).project || '',
        remark: (item as any).remark || '',
        createdAt: item.createdAt,
      }))
      // 说明：这里不再把 waiting 伪造成 running。
      // 之前为了“避免页面刷新后闪现 waiting”做了本地状态改写，结果是：
      // 队列面板（用 messageQueue）显示成“运行中”，而对话记录列表读的是
      // 数据库真实状态仍是“等待中”，两边不一致。
      // 现在完全信任后端 state —— 后端 tick 每 500ms 同步真实状态，
      // 且调度器已保证 running 任务重启后仍是 running，不会出现长时间错位。
    } catch (e) {
      console.warn('[Queue] 加载消息队列失败:', e)
    }
  }

  /** 清空本地 + 数据库的消息队列 */
  function clearMessageQueueLocalAndDb() {
    messageQueue.value = []
    const sid = currentSessionId.value
    if (sid) {
      api.clearMessageQueue(sid).catch((e: any) => {
        console.warn('[Queue] 清空数据库队列失败:', e)
      })
    }
  }

  /** 订阅队列事件 SSE */
  function subscribeQueueEvents(sessionId: string) {
    if (queueEventSource) {
      queueEventSource.close()
    }
    queueEventSource = new EventSource(`/api/message-queue/events/${encodeURIComponent(sessionId)}`)
    queueEventSource.onmessage = (ev) => {
      try {
        const event = JSON.parse(ev.data)
        handleQueueEvent(event)
      } catch (e) {
        console.warn('[Queue] 解析队列事件失败:', e)
      }
    }
    queueEventSource.onerror = () => {
      console.warn('[Queue] SSE 连接失败，将自动重连')
    }
  }

  /** 取消订阅队列事件 */
  function unsubscribeQueueEvents() {
    if (queueEventSource) {
      queueEventSource.close()
      queueEventSource = null
    }
  }

  // ====== 队列轮询（替代 SSE，更可靠）======
  let queuePollTimer: ReturnType<typeof setInterval> | null = null

  /** 启动队列轮询：每 2 秒从 DB 同步队列状态 */
  function startQueuePolling() {
    if (queuePollTimer) return // 已在运行
    queuePollTimer = setInterval(async () => {
      if (!currentSessionId.value) return
      // 如果队列里有未完成的项，就同步一次状态
      const hasActive = messageQueue.value.some(q => q.state === 'waiting' || q.state === 'evaluating' || q.state === 'running')
      if (!hasActive && messageQueue.value.length === 0) {
        // 队列空了，停止轮询
        stopQueuePolling()
        return
      }
      await loadMessageQueue()
      // 同步刷新侧边栏用户消息列表（新用户输入可能已写入数据库）
      // 静默：这是后台轮询，用户可能正在阅读步骤区，不应点亮骨架屏。
      await loadUserMessages(true)
      // 检查是否有新进入 running 的项，需要订阅任务 SSE
      for (const item of messageQueue.value) {
        if (item.state === 'running' && item.messageId && !taskStreamStates.has(item.messageId)) {
          // 初始化任务流式状态
          let userMsgId = 0
          if (item.text) {
            const userMsg = allUserMessages.value.find(m => m.content === item.text)
            if (userMsg) userMsgId = userMsg.id
          }
          const ts = createEmptyTaskState(userMsgId)
          ts.streaming = true
          taskStreamStates.set(item.messageId, ts)
          if (userMsgId) {
            taskToUserMsgId.set(item.messageId, userMsgId)
          }
          attachLiveTaskByMessageId(item.messageId)
        }
      }
    }, 2000)
    console.log('[Queue] 轮询已启动')
  }

  /** 停止队列轮询 */
  function stopQueuePolling() {
    if (queuePollTimer) {
      clearInterval(queuePollTimer)
      queuePollTimer = null
      console.log('[Queue] 轮询已停止')
    }
  }

  /** 为队列项初始化任务流式状态并订阅 SSE */
  function initTaskStreamForQueueItem(item: QueuedMessage | undefined, messageId: number) {
    if (messageId && !taskStreamStates.has(messageId)) {
      // item.text 仅作兜底：正常路径下 messageId 就是用户消息 ID（后端 queue 事件透传）。
      // 不能优先按内容匹配——同一会话里完全相同的用户输入可能有多条，
      // find 会命中最早那条，导致运行指示器与步骤区绑定到错误的用户输入（服务重启恢复时尤甚）。
      let userMsgId = 0
      if (allUserMessages.value.some(m => m.id === messageId)) {
        userMsgId = messageId
      } else if (item?.text) {
        const userMsg = allUserMessages.value.find(m => m.content === item.text)
        if (userMsg) userMsgId = userMsg.id
      }
      const ts = createEmptyTaskState(userMsgId)
      ts.streaming = true
      taskStreamStates.set(messageId, ts)
      if (userMsgId) {
        taskToUserMsgId.set(messageId, userMsgId)
      }
    }
    if (messageId) {
      attachLiveTaskByMessageId(messageId)
    }
  }

  /** 处理队列事件 */
  function handleQueueEvent(event: {
    type: string
    queueId: number
    messageId?: number
    dependsOn?: number
    evaluation?: string
    project?: string
    remark?: string
    error?: string
  }) {
    const item = messageQueue.value.find(q => q.id === event.queueId)
    switch (event.type) {
      case 'queue_item_queued': {
        // 评估完成、已排队：状态一律按后端真实值显示为 waiting。
        // 若后端判定可立即执行，会紧接着推 queue_item_running，由该分支切到 running。
        // 不再在前端本地“推测”成 running，避免与后端/对话记录列表状态不一致。
        if (item) {
          item.state = 'waiting'
          item.messageId = event.messageId
          item.dependsOn = event.dependsOn
          item.evaluation = event.evaluation
          item.project = (event as any).project || ''
          item.remark = (event as any).remark || ''
        }
        // 评估完成后用户消息已写入数据库，刷新侧边栏列表
        // 静默：队列事件是后台推送，用户此刻可能正在看步骤区。
        loadUserMessages(true)
        break
      }
      case 'queue_item_running':
        // 开始执行
        if (item) {
          item.state = 'running'
          item.messageId = event.messageId
          if (event.evaluation) item.evaluation = event.evaluation
          if ((event as any).project) item.project = (event as any).project
          if ((event as any).remark) item.remark = (event as any).remark
        }
        if (event.messageId) {
          initTaskStreamForQueueItem(item, event.messageId)
        }
        break
      case 'queue_item_done':
        // 执行完成，从队列移除
        messageQueue.value = messageQueue.value.filter(q => q.id !== event.queueId)
        // 刷新历史（静默：后台推送的完成事件，不应打断当前浏览）
        loadHistory()
        loadUserMessages(true)
        loadRunningTasks()
        break
      case 'queue_item_failed':
        // 执行失败
        if (item) {
          item.state = 'failed'
        }
        message.error(`任务执行失败: ${event.error || '未知错误'}`)
        break
    }
  }

  // ====== 流式节流（性能关键）======
  let streamingTextRaw = ''
  let agentEventsRaw: AgentStepEvent[] = []
  let streamFlushTimer: ReturnType<typeof setTimeout> | null = null
  let streamFlushLast = 0

  function flushStreamState() {
    streamFlushTimer = null
    streamFlushLast = performance.now()
    if (streamingText.value !== streamingTextRaw) {
      streamingText.value = streamingTextRaw
    }
    if (agentEventsRaw.length !== agentEvents.value.length) {
      agentEvents.value = agentEventsRaw.slice()
    }
  }

  /** 节流刷新：同一帧内多次调用只执行一次，且保证最小间隔 */
  function scheduleStreamFlush(immediate = false) {
    if (immediate) {
      if (streamFlushTimer) {
        clearTimeout(streamFlushTimer)
        streamFlushTimer = null
      }
      flushStreamState()
      return
    }
    if (streamFlushTimer) return
    const elapsed = performance.now() - streamFlushLast
    const delay = elapsed >= STREAM_FLUSH_INTERVAL ? 0 : STREAM_FLUSH_INTERVAL - elapsed
    streamFlushTimer = setTimeout(flushStreamState, delay)
  }

  /** 重置流式缓冲（新对话 / 中断 / 完成时调用） */
  function resetStreamBuffers() {
    if (streamFlushTimer) {
      clearTimeout(streamFlushTimer)
      streamFlushTimer = null
    }
    streamingTextRaw = ''
    agentEventsRaw = []
    streamFlushLast = 0
    setLiteMarkdownMode(false)
    // 重置增量渲染的 stable 块缓存，避免上一轮对话的 HTML 串到新对话
    streamStableCacheText = ''
    streamStableCacheHtml = ''
    streamStableCacheCount = -1
  }

  // ====== 流式正文增量渲染 ======
  /** 切块缓存：stable 文本 → 已渲染 HTML */
  let streamStableCacheText = ''
  let streamStableCacheHtml = ''
  let streamStableCacheCount = -1

  /** 流式正文渲染结果：stable（已定型，缓存）+ tail（每帧重渲染） */
  const streamParts = computed<{ stable: string; tail: string; truncated: boolean }>(() => {
    const text = streamingText.value
    if (!text) {
      if (agentEvents.value.length > 0 || activeToolCalls.value.length > 0) {
        return { stable: '', tail: '', truncated: false }
      }
      return { stable: '', tail: renderMarkdown('...'), truncated: false }
    }
    // 流式过程中不再截断：完整渲染全部正文
    const { stable, tail } = splitMarkdownBlocks(text)
    let stableHtml = ''
    if (stable) {
      if (stable === streamStableCacheText) {
        stableHtml = streamStableCacheHtml
      } else {
        stableHtml = renderMarkdown(stable)
        streamStableCacheText = stable
        streamStableCacheHtml = stableHtml
        streamStableCacheCount = stable.length
      }
    } else {
      streamStableCacheText = ''
      streamStableCacheHtml = ''
      streamStableCacheCount = -1
    }
    return { stable: stableHtml, tail: renderMarkdown(tail), truncated: false }
  })

  // ====== 智能体步骤展开状态 ======
  const eventExpanded = ref<Record<string, boolean>>({})

  function isEventExpanded(key: string): boolean {
    return eventExpanded.value[key] === true
  }
  function toggleEventExpand(key: string) {
    eventExpanded.value[key] = !isEventExpanded(key)
  }

  /** 兼容旧调用：切换消息时不再需要重置行高缓存（已无虚拟滚动） */
  function resetRowHeights() {
    /* no-op */
  }

  // ====== DOM 引用 & 流控制 ======
  const messagesRef = ref<HTMLElement>()
  const inputRef = ref<any>()
  let streamController: AbortController | null = null
  let streamingSessionId: string | null = null // 当前流关联的会话 ID，用于过滤过期回调
  let pollTimer: ReturnType<typeof setInterval> | null = null
  const liveSubs = new Map<string, () => void>() // 多任务 SSE 订阅（messageId.toString() → closeFn，session 回退用 '__session__'）
  const taskRunning = ref(false) // 后端智能体是否仍在后台执行

  /** 当前正在运行的用户消息 id（流式中或后台任务轮询中），用于侧边栏展示「运行中」状态与停止按钮 */
  const runningUserMessageId = computed<number | null>(() => {
    // 优先从按任务隔离的状态中查找当前活跃任务
    if (activeMessageId.value) {
      const uid = taskToUserMsgId.get(activeMessageId.value)
      if (uid != null) return uid
    }
    if (!streaming.value && !taskRunning.value) return null
    return allUserMessages.value[0]?.id ?? null
  })

  /** 滚动消息区到底部，并触发 mermaid 图表渲染 */
  function scrollToBottom() {
    nextTick(() => {
      if (messagesRef.value) {
        messagesRef.value.scrollTop = messagesRef.value.scrollHeight
      }
      renderMermaidDiagrams()
    })
  }

  /**
   * 步骤区自动滚动保护：
   * 当前选中的用户输入已经是「已执行」状态时，后台实时推送来的其他用户消息步骤不应抢动滚动条。
   * 用户主动切换/发送/手动触发的滚动不经过这里，保持原行为。
   */
  const autoScrollGuard = {
    selectedIsExecuted(): boolean {
      const idx = selectedUserIndex.value
      if (idx === null || idx < 0 || idx >= userMessages.value.length) return false
      const selected = userMessages.value[idx]
      if (!selected) return false
      const isExecutedTag = selected.state === 'done' || (!selected.state && selected.hasExecution)
      return isExecutedTag && !runningUserMessageIds.value.includes(selected.id)
    },
    /**
     * 当前打开/选中的这条用户对话是否正在运行。
     * 打开历史对话记录（非运行中）时，后台实时推送来的步骤不应触发步骤区自动滚动；
     * 这是所有自动滚动的前置门槛——先判定「当前打开的是不是正在运行的对话记录」。
     */
    currentSelectedIsRunning(): boolean {
      const idx = selectedUserIndex.value
      if (idx === null || idx < 0 || idx >= userMessages.value.length) {
        // 没有明确选中项：仅当当前会话仍有活跃流式渲染时才视为运行中
        return streaming.value || activeMessageId.value > 0
      }
      const selected = userMessages.value[idx]
      if (!selected) return streaming.value || activeMessageId.value > 0
      // 选中的这条用户对话出现在「运行中列表」里 → 是正在运行的对话
      return runningUserMessageIds.value.includes(selected.id)
    },
    shouldScrollForUserMessage(userMessageId?: number | null): boolean {
      // 前置门槛：当前打开的不是正在运行的对话（历史记录），后台推送一律不滚动步骤区
      if (!this.currentSelectedIsRunning()) return false
      if (userMessageId == null) return true
      if (!this.selectedIsExecuted()) return true
      const idx = selectedUserIndex.value
      const selected = idx !== null && idx >= 0 && idx < userMessages.value.length
        ? userMessages.value[idx]
        : undefined
      return selected?.id === userMessageId
    },
    shouldScrollForAgentEvent(event: { messageId?: number }, fallbackUserMessageId?: number | null): boolean {
      // 前置门槛：当前打开的不是正在运行的对话（历史记录），后台推送一律不滚动步骤区
      if (!this.currentSelectedIsRunning()) return false
      const idx = selectedUserIndex.value
      const selected = idx !== null && idx >= 0 && idx < userMessages.value.length
        ? userMessages.value[idx]
        : undefined
      if (!this.selectedIsExecuted() || !selected) return true

      let eventUserMessageId = fallbackUserMessageId ?? null
      if (event.messageId != null && event.messageId > 0) {
        const owner = userMessages.value.find(m => m.assistantMessageId === event.messageId)
        if (owner) eventUserMessageId = owner.id
      }

      if (eventUserMessageId != null) return selected.id === eventUserMessageId

      // 无法确定归属时，若当前不是活跃任务步骤，则不要打扰已执行消息的步骤区。
      const activeUid = activeMessageId.value ? taskToUserMsgId.get(activeMessageId.value) : undefined
      if (activeUid != null) return selected.id === activeUid
      return false
    },
  }

  /** 清理流式状态（中止流、重置状态、停止轮询） */
  function clearStreamState() {
    if (streamController) {
      streamController.abort()
      streamController = null
    }
    streamingSessionId = null
    streaming.value = false
    streamingText.value = ''
    activeToolCalls.value = []
    agentEvents.value = []
    retrievalInfo.value = null
    setLiteMarkdownMode(false)
    resetStreamBuffers()
    stopPolling()
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer)
      pollTimer = null
    }
    for (const close of liveSubs) close[1]()
    liveSubs.clear()
    removeVisibilityHandler()
    taskRunning.value = false
  }

  /** 关闭指定任务的 SSE 订阅（不影响其他任务） */
  function unsubscribeLive(key: string) {
    const close = liveSubs.get(key)
    if (close) {
      close()
      liveSubs.delete(key)
    }
  }

  /** 页面重新可见时重建所有活跃任务的订阅（浏览器会挂起隐藏标签页的长连接） */
  let visibilityHandlerFn: (() => void) | null = null

  function removeVisibilityHandler() {
    if (visibilityHandlerFn) {
      document.removeEventListener('visibilitychange', visibilityHandlerFn)
      visibilityHandlerFn = null
    }
  }

  function ensureVisibilityHandler() {
    removeVisibilityHandler()
    visibilityHandlerFn = () => {
      if (document.visibilityState !== 'visible') return
      if (!taskRunning.value) return
      if (currentSessionId.value !== sessionId) return
      console.log('[Live] 页面重新可见，重建所有活跃订阅')
      for (const [key] of liveSubs) {
        if (key === '__session__') {
          attachLiveTaskBySessionId(currentSessionId.value)
        } else {
          attachLiveTaskByMessageId(Number(key))
        }
      }
    }
    document.addEventListener('visibilitychange', visibilityHandlerFn)
  }

  /**
   * 把一条实时步骤并入 messageLogs（步骤历史的统一存储）。
   *
   * 去重依据：type + round + tool + content/result 前 32 字符。
   * 为什么需要去重：后端每条 SSE 连接都会从头回放全部事件，
   * 重连 / 切回任务时会收到已存在的事件，必须幂等合并，
   * 否则步骤会出现重复条目。
   */
  function pushStepToMessageLogs(aid: number | undefined, step: AgentStepEvent) {
    // 允许负 id：resolveAssistantId 在消息列表刷新前返回 -uid 占位，
    // 上一版此处直接丢弃，导致这段时间的实时步骤全部丢失。
    // 占位桶会在 bindAssistantMessageId 拿到真实 id 后迁移合并。
    if (aid == null) return
    const cur = messageLogs.get(aid)
    const events = cur ? cur.events.slice() : []
    const target = stepSignature(step)

    const idx = events.findIndex((e) => stepSignature(e) === target)
    if (idx >= 0) {
      // 已存在同一条步骤：仅在实时版本带来更完整的 result 时更新
      if (!events[idx].result && step.result) {
        events[idx] = { ...events[idx], result: step.result }
        messageLogs.set(aid, {
          events,
          loading: false,
          loaded: cur?.loaded ?? false,
          live: true,
        })
      }
      return
    }

    events.push(step)
    // 【关键】实时写入不标记 loaded=true。
    //
    // 原因：只要标了 loaded，loadMessageLogs 就会短路返回，数据库里
    // SSE 尚未回放到的更早步骤永远补不进来，切回运行中任务会看到残缺步骤。
    // 这里标记 live=true 表示「含未与数据库对齐的实时增量」，
    // 下次切回时会重新拉一次库并与本数组按签名合并。
    messageLogs.set(aid, {
      events,
      loading: false,
      loaded: cur?.loaded ?? false,
      live: true,
    })
  }

  /**
   * 把「临时占位桶」（key 为负数）里的步骤合并到真实助手消息 id 的桶里。
   *
   * 场景：首条提问刚发出，侧边栏 userMessages 还没拿到 assistantMessageId，
   * resolveAssistantId() 返回 -uid，实时步骤先落到 messageLogs.get(-uid)。
   * 随后 SSE 带来真实 messageId，这里把它并过去并删除临时桶。
   * 合并使用 stepSignature 去重，重复条目不会产生。
   */
  function migrateTempStepBucket(tempAid: number, realAid: number) {
    if (tempAid >= 0 || realAid <= 0) return
    const temp = messageLogs.get(tempAid)
    if (!temp || temp.events.length === 0) {
      if (temp) messageLogs.delete(tempAid)
      return
    }
    const cur = messageLogs.get(realAid)
    const base = cur ? cur.events.slice() : []
    const seen = new Set(base.map((e) => stepSignature(e)))
    for (const e of temp.events) {
      const sig = stepSignature(e)
      if (!seen.has(sig)) {
        base.push(e)
        seen.add(sig)
      }
    }
    messageLogs.set(realAid, {
      events: base,
      loading: false,
      loaded: cur?.loaded ?? false,
      live: true,
    })
    messageLogs.delete(tempAid)
  }

  /**
   * 按 messageId 订阅后端活跃任务的实时事件（GET SSE，支持刷新后重连回放）。
   * 每个任务独立订阅，互不干扰；任务不存在（404）时退回轮询。
   */
  function attachLiveTaskByMessageId(messageId: number) {
    const midStr = String(messageId)
    // 仅清理轮询和该任务的旧订阅，不影响其他活跃任务的订阅
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
    unsubscribeLive(midStr)
    taskRunning.value = true
    console.log('[Live] 按 messageId 订阅任务:', messageId)

    const ts = taskStreamStates.get(messageId)
    if (!ts) {
      console.warn('[Live] 任务状态不存在:', messageId)
      return
    }

    // 主动监控该任务：设置 streaming = true，事件写入独立缓冲而非 messageLogs
    ts.streaming = true
    // 如果当前没有其他活跃任务，同步到全局响应式状态
    if (!activeMessageId.value) {
      restoreTaskState(messageId)
    }

    // 确定该任务对应的助手消息 id（用于写入步骤历史）
    const resolveAssistantId = (): number | undefined => {
      const aid = taskToAssistantMsgId.get(messageId)
      if (aid) return aid
      const uid = ts.userMessageId
      if (uid != null) {
        const userMsg = userMessages.value.find(m => m.id === uid)
        if (userMsg?.assistantMessageId != null) {
          taskToAssistantMsgId.set(messageId, userMsg.assistantMessageId)
          return userMsg.assistantMessageId
        }
        return -uid // 占位 id
      }
      return undefined
    }

    // 后端 AgentEvent 自带真实助手消息 ID。等待任务被重新唤醒时，前端本地的相邻 ID 猜测会失效，
    // 必须以服务端 messageId 为准覆盖映射和侧边栏用户消息的 assistantMessageId。
    const bindAssistantMessageId = (eventMessageId?: number) => {
      if (eventMessageId == null || eventMessageId <= 0) return
      // 迁移占位桶：此前 resolveAssistantId 可能返回过 -uid，
      // 那段时间的实时步骤存在 messageLogs.get(-uid) 里，
      // 现在拿到真实 id，必须把它们并过来，否则早期步骤会丢失。
      const prevAid = taskToAssistantMsgId.get(messageId)
      if (prevAid != null && prevAid < 0) {
        migrateTempStepBucket(prevAid, eventMessageId)
      }
      taskToAssistantMsgId.set(messageId, eventMessageId)
      const uid = ts.userMessageId
      if (uid != null) {
        const idx = userMessages.value.findIndex(m => m.id === uid)
        if (idx >= 0 && userMessages.value[idx].assistantMessageId !== eventMessageId) {
          userMessages.value[idx].assistantMessageId = eventMessageId
        }
        // 同步更新 displayMessages 里该用户消息对应的助手条目 id。
        // 渲染层通过 getMessageLogs(displayMessage.id) 取步骤；恢复执行会创建新的助手消息，
        // 若只改 userMessages 不改 displayMessages，SSE 事件写入新 id 而 UI 仍读旧 id，
        // 步骤就永远显示不出来（服务重启恢复时尤甚）。
        const di = displayMessages.value.findIndex(m => m.role === 'user' && m.id === uid)
        if (di >= 0 && di + 1 < displayMessages.value.length) {
          const am = displayMessages.value[di + 1]
          if (am.role === 'assistant' && am.id !== eventMessageId) {
            displayMessages.value[di + 1] = { ...am, id: eventMessageId, hasAgentEvents: true }
          }
        }
      }
      // 非流式（刷新重连/后台任务）：新助手消息的步骤由 SSE 逐条写入；
      // 但若 SSE 尚未回放或断开，这里主动拉一次历史日志兜底，避免步骤区空白。
      if (!ts.streaming) void loadMessageLogs(eventMessageId)
    }

    liveSubs.set(midStr, api.subscribeTaskLive(messageId, {
      onOpen: () => {
        if (currentSessionId.value !== sessionId) return
        // 后端每条连接都会从头回放全部事件。
        //
        // 【历史缺陷】这里曾直接 `ts._eventsRaw = []` 清空缓冲，
        // 然后依赖回放重建。问题：onOpen 早于回放事件到达，中间存在
        // 一段 UI 空白窗口；若回放因网络/代理缓冲延迟，用户切回运行中
        // 任务看到的步骤区就是空白的，且没有任何兜底数据源。
        //
        // 【现在】不清空任何已有数据。回放事件经 onAgent 写入时，
        // pushStepToMessageLogs 会按内容签名去重，重复回放不会产生
        // 重复步骤；未回放前，内存里已有的步骤继续可见。
        // 内存缓冲同理：仅在为空时才把回放当作初始数据源，
        // 已有内容一律保留，由去重逻辑消除重复。
        if (ts.streaming) {
          taskFlushState(ts, true)
        } else {
          const aid = resolveAssistantId()
          // 不再把 events 置空：保留已加载的历史，回放事件由去重合并追加
          if (aid != null && !messageLogs.has(aid)) {
            messageLogs.set(aid, { events: [], loading: false, loaded: true })
          }
        }
      },
      onAgent: (event) => {
        if (currentSessionId.value !== sessionId) return
        if (event.type === 'final_text') return
        bindAssistantMessageId(event.messageId)
        const step: AgentStepEvent = {
          type: event.type as any,
          round: event.round,
          messageId: event.messageId,
          content: event.content,
          tool: event.tool,
          args: event.args,
          result: event.result,
          error: event.error,
          description: (event as any).description,
        }

        // ── 统一数据源：无论是否流式，这一步都同步写入 messageLogs（步骤历史）──
        // 原因：历史上实时步骤只存内存 Map（taskStreamStates），一旦切走任务 /
        // onOpen 清空缓冲 / onDone 删除 Map，切回时步骤就永久空白。
        // 写入 messageLogs 后，运行中的步骤与历史步骤共用同一份存储，
        // 切换 / 刷新 / 重新订阅都能从 messageLogs 直接渲染，实时只是加速层。
        pushStepToMessageLogs(resolveAssistantId(), step)

        if (!ts.streaming) {
          // 刷新后重连 / 后台任务：已写入 messageLogs，此处仅处理滚动
          if (autoScrollGuard.shouldScrollForUserMessage(ts.userMessageId)) scrollToBottom()
          return
        }
        // 事件写入该任务的独立缓冲（用于实时渲染加速）
        ts._eventsRaw.push(step)
        taskFlushState(ts, false)
        // 如果该任务是当前活跃任务，同步更新全局响应式状态
        if (activeMessageId.value === messageId) {
          agentEventsRaw = ts._eventsRaw
          scheduleStreamFlush()
        }
        if (autoScrollGuard.shouldScrollForUserMessage(ts.userMessageId)) scrollToBottom()
      },
      onDone: async () => {
        if (currentSessionId.value !== sessionId) return
        console.log('[Live] 任务完成:', messageId)
        unsubscribeLive(midStr)
        // 清理该任务的流式状态
        ts.streaming = false
        taskStreamStates.delete(messageId)
        taskToUserMsgId.delete(messageId)

        taskToAssistantMsgId.delete(messageId)
        if (activeMessageId.value === messageId) {
          activeMessageId.value = 0
          currentMessageId.value = 0
          streaming.value = false
          streamingText.value = ''
          agentEvents.value = []
          activeToolCalls.value = []
          resetStreamBuffers()
          setLiteMarkdownMode(false)
        }
        // 如果没有其他活跃订阅，停止轮询标记
        if (liveSubs.size === 0) taskRunning.value = false
        await loadHistory()
        // 静默刷新：用户此刻在关注步骤区，对话记录列表已有内容，不需要再转圈
        await loadUserMessages(true)
        await loadSelectedSteps()
        await loadRunningTasks()
        if (autoScrollGuard.shouldScrollForUserMessage(ts.userMessageId)) scrollToBottom()
      },
      onUnavailable: () => {
        console.log('[Live] 任务不存在，退回轮询:', messageId)
        unsubscribeLive(midStr)
        if (liveSubs.size === 0) startPolling(sessionId)
      },
      onError: (err) => {
        console.warn('[Live] 订阅出错:', messageId, err)
      },
    }))

    ensureVisibilityHandler()
  }

  /** 任务级别的节流刷新 */
  const taskFlushTimers = new Map<number, ReturnType<typeof setTimeout>>()
  function taskFlushState(ts: TaskStreamState, immediate: boolean) {
    const mid = [...taskStreamStates.entries()].find(([_, v]) => v === ts)?.[0]
    if (mid === undefined) return
    const doFlush = () => {
      taskFlushTimers.delete(mid)
      if (ts.streamingText !== ts._textRaw) ts.streamingText = ts._textRaw
      if (ts.agentEvents.length !== ts._eventsRaw.length) ts.agentEvents = ts._eventsRaw.slice()
    }
    if (immediate) {
      const t = taskFlushTimers.get(mid)
      if (t) clearTimeout(t)
      doFlush()
      return
    }
    if (taskFlushTimers.has(mid)) return
    taskFlushTimers.set(mid, setTimeout(doFlush, STREAM_FLUSH_INTERVAL))
  }

  /**
   * 回退方案：按 sessionID 订阅任务实时事件（用于无法确定 messageId 的场景）。
   * 注意：多任务并行时应优先使用 attachLiveTaskByMessageId。
   */
  function attachLiveTaskBySessionId(targetSessionId: string) {
    // 仅清理轮询和 session 级旧订阅，不影响按 taskID 的活跃订阅
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
    unsubscribeLive('__session__')
    taskRunning.value = true
    console.log('[Live] 按 sessionID 回退订阅:', targetSessionId)

    let liveTargetAssistantId: number | undefined
    const resolveTargetAssistantId = (): number | undefined => {
      if (liveTargetAssistantId !== undefined) return liveTargetAssistantId
      const runningId = runningUserMessageId.value
      if (runningId != null) {
        const running = userMessages.value.find((m) => m.id === runningId)
        if (running?.assistantMessageId != null) {
          liveTargetAssistantId = running.assistantMessageId
          return liveTargetAssistantId
        }
        liveTargetAssistantId = -runningId
        return liveTargetAssistantId
      }
      const idx = selectedUserIndex.value
      if (idx === null || idx >= userMessages.value.length) return undefined
      const aid = userMessages.value[idx]?.assistantMessageId
      if (aid != null) liveTargetAssistantId = aid
      return liveTargetAssistantId
    }

    // session 级回放同样以服务端 messageId 为准，避免等待任务唤醒后步骤写到错误的助手消息上。
    const bindSessionAssistantMessageId = (eventMessageId?: number) => {
      if (eventMessageId == null || eventMessageId <= 0) return
      liveTargetAssistantId = eventMessageId
      const runningId = runningUserMessageId.value
      const targetUid = runningId != null ? runningId : userMessages.value[selectedUserIndex.value ?? -1]?.id
      if (targetUid == null) return
      const idx = userMessages.value.findIndex(m => m.id === targetUid)
      if (idx >= 0) userMessages.value[idx].assistantMessageId = eventMessageId
    }

    liveSubs.set('__session__', api.subscribeLive(targetSessionId, {
      onOpen: () => {
        if (currentSessionId.value !== targetSessionId) return
        agentEventsRaw = []
        scheduleStreamFlush(true)
        if (!streaming.value) {
          const aid = resolveTargetAssistantId()
          if (aid != null) {
            messageLogs.set(aid, { events: [], loading: false, loaded: true })
          }
        }
      },
      onAgent: (event) => {
        if (currentSessionId.value !== targetSessionId) return
        if (event.type === 'final_text') return
        bindSessionAssistantMessageId(event.messageId)
        const step: AgentStepEvent = {
          type: event.type as any,
          round: event.round,
          messageId: event.messageId,
          content: event.content,
          tool: event.tool,
          args: event.args,
          result: event.result,
          error: event.error,
          description: (event as any).description,
        }
        if (!streaming.value) {
          const aid = resolveTargetAssistantId()
          if (aid != null) {
            const cur = messageLogs.get(aid)
            const events = cur ? cur.events.slice() : []
            events.push(step)
            messageLogs.set(aid, { events, loading: false, loaded: true })
          }
          if (autoScrollGuard.shouldScrollForAgentEvent(event)) scrollToBottom()
          return
        }
        agentEventsRaw.push(step)
        scheduleStreamFlush()
        if (autoScrollGuard.shouldScrollForAgentEvent(event)) scrollToBottom()
      },
      onDone: async () => {
        if (currentSessionId.value !== targetSessionId) return
        console.log('[Live] 任务完成，刷新历史')
        stopPolling()
        await loadHistory()
        // 静默刷新：任务刚结束，用户正盯着步骤区，对话记录列表已有内容，
        // 再点亮骨架屏纯属干扰。loadUserMessages 内部会在「列表为空」时兜底显示 loading。
        await loadUserMessages(true)
        await loadSelectedSteps()
        if (autoScrollGuard.selectedIsExecuted() && activeMessageId.value === 0) {
          // 当前查看的是已执行历史，会话级任务完成后不抢动步骤区滚动条。
        } else {
          scrollToBottom()
        }
      },
      onUnavailable: () => {
        console.log('[Live] 无活跃任务，退回轮询')
        unsubscribeLive('__session__')
        startPolling(targetSessionId)
      },
      onError: (err) => {
        console.warn('[Live] 订阅出错:', err)
      },
    }))

    ensureVisibilityHandler()
  }

  /** 轮询数据库，检测后端智能体是否已完成 */
  function startPolling(targetSessionId: string) {
    stopPolling()
    taskRunning.value = true
    console.log('[Polling] 开始轮询会话:', targetSessionId)
    let attempts = 0
    pollTimer = setInterval(async () => {
      attempts++
      if (attempts > 200 || currentSessionId.value !== targetSessionId) {
        console.log('[Polling] 停止轮询 (超过上限或已切换会话)')
        stopPolling()
        return
      }
      try {
        const session = await api.getHistory(targetSessionId)
        if (!session?.messages?.length) return

        // 完成判定必须基于 done / final_text 事件。
        // 不能用 content 非空判断：流式过程中后端会持续写入助手消息内容，
        // 会导致任务还在运行时就被判定为完成、停止轮询，页面从此不再刷新。
        //
        // 服务重启恢复场景：最后一条消息可能仍是用户消息（新的助手消息尚未创建），
        // 此时只看最后一条会永远判定「未完成」，轮询空转到上限且步骤区一直空白。
        // 因此改为：检查所有 running 队列项，只要存在未完成的就继续轮询并刷新步骤。
        const runningItems = messageQueue.value.filter(
          (item) => item.state === 'running' && item.messageId
        )
        let allDone = true
        for (const item of runningItems) {
          const userMsg = session.messages.find((m: any) => m.id === item.messageId)
          const assistantId = userMsg?.assistantMessageId
          if (!assistantId || assistantId <= 0) {
            allDone = false
            break
          }
          const summary = session.logSummary?.[assistantId]
          const finished = !!(summary?.hasDone || summary?.hasFinalText || summary?.hasStopped)
          if (!finished) {
            allDone = false
            break
          }
        }

        // 即便尚未全部完成，也要刷新一次步骤，确保恢复执行后新产生的步骤能及时展示。
        // 这里是轮询兜底路径（SSE 不可用时每轮都会走到），必须是静默刷新：
        // 否则对话记录列表会随轮询周期反复闪烁骨架屏，非常刺眼。
        await loadHistory()
        await loadUserMessages(true)
        await loadSelectedSteps()

        if (runningItems.length === 0 || allDone) {
          console.log('[Polling] 检测到任务完成')
          stopPolling()
          if (autoScrollGuard.selectedIsExecuted() && activeMessageId.value === 0) {
            // 当前查看的是已执行历史，后台轮询完成不抢动步骤区滚动条。
          } else {
            scrollToBottom()
          }
          message.success('后台任务已完成')
        }
      } catch (e) {
        console.warn('[Polling] 轮询失败:', e)
      }
    }, 3000)
  }

  // ====== 会话 ======
  let sessionId = localStorage.getItem(SESSION_KEY) || ''
  if (!sessionId) {
    sessionId = `session-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    localStorage.setItem(SESSION_KEY, sessionId)
  }

  const currentSessionId = ref(sessionId)
  const historyLoading = ref(false)
  const sessionList = ref<SessionListItem[]>([])



  async function loadSessionList() {
    try {
      const list = await api.getHistoryList()
      // 按 updatedAt 倒序排列，最近更新的会话排在最前面
      sessionList.value = (list || []).sort((a: any, b: any) => {
        const timeA = new Date(a.updatedAt || a.createdAt || 0).getTime()
        const timeB = new Date(b.updatedAt || b.createdAt || 0).getTime()
        return timeB - timeA
      })
    } catch (e) {
      console.warn('[History] 加载会话列表失败:', e)
    }
  }

  async function handleSessionChange(newSessionId: string) {
    console.log('[Session] 切换会话触发:', newSessionId, '当前:', currentSessionId.value)
    if (currentSessionId.value === newSessionId) return

    // 中止当前流（如果有），后端智能体不受影响，继续在后台运行写库
    clearStreamState()

    currentSessionId.value = newSessionId
    sessionId = newSessionId
    localStorage.setItem(SESSION_KEY, newSessionId)

    messages.value = []
    displayMessages.value = []
    allUserMessages.value = []
    selectedUserIndex.value = null
    resetRowHeights()
    clearMdCache()

    await loadHistory()
    await loadUserMessages()
    await loadMessageQueue()
    // 切换会话：同样先加载最新一条用户输入的步骤历史，再重建 SSE 连接
    if (selectedUserIndex.value === null && userMessages.value.length > 0) {
      selectedUserIndex.value = 0
    }
    await loadSelectedSteps()

    // 重新订阅队列事件 SSE
    subscribeQueueEvents(newSessionId)

    // 为队列中正在运行的任务建立 SSE 订阅
    const runningQueueItems = messageQueue.value.filter(item => item.state === 'running' && item.messageId)
    if (runningQueueItems.length > 0) {
      for (const item of runningQueueItems) {
        if (item.messageId) {
          if (!taskToUserMsgId.has(item.messageId)) {
            const uid = allUserMessages.value.find(m => m.id === item.messageId)?.id ?? allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id ?? Date.now()
            taskToUserMsgId.set(item.messageId, uid)
            const ts = createEmptyTaskState(uid)
            ts.streaming = true
            taskStreamStates.set(item.messageId, ts)
          }
          attachLiveTaskByMessageId(item.messageId)
        }
      }
    } else if (pendingIncompleteTask.value) {
      pendingIncompleteTask.value = false
      // 为所有运行中的任务建立 SSE 订阅（多任务并行）
      const activeRunningTasks = runningTasks.value.filter(t => t.state === 'running')
      if (activeRunningTasks.length > 0) {
        for (const rt of activeRunningTasks) {
          if (!taskToUserMsgId.has(rt.messageId)) {
            const uid = allUserMessages.value.find(m => m.id === rt.messageId)?.id ?? allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id
            if (uid) {
              taskToUserMsgId.set(rt.messageId, uid)
              const ts = createEmptyTaskState(uid)
              ts.streaming = false
              taskStreamStates.set(rt.messageId, ts)
            }
          }
          attachLiveTaskByMessageId(rt.messageId)
        }
      } else {
        attachLiveTaskBySessionId(currentSessionId.value)
      }
    }
  }

  async function handleDeleteSession() {
    if (!currentSessionId.value) return

    Modal.confirm({
      title: '确认删除',
      content: '确定要删除当前会话吗？此操作不可恢复。',
      okText: '删除',
      okType: 'danger',
      cancelText: '取消',
      async onOk() {
        try {
          const deletedSessionId = currentSessionId.value
          await api.deleteHistory(deletedSessionId)
          message.success('会话已删除')

          // 中止流（后端智能体不受影响）
          clearStreamState()
          clearMessageQueueLocalAndDb()
          messages.value = []
          displayMessages.value = []
          allUserMessages.value = []
          selectedUserIndex.value = null
          inputText.value = ''
          clearMdCache()

          if (sessionList.value.length > 1) {
            const firstSession = sessionList.value.find((s) => s.id !== deletedSessionId)
            if (firstSession) {
              currentSessionId.value = firstSession.id
              sessionId = firstSession.id
              localStorage.setItem(SESSION_KEY, firstSession.id)
              await loadHistory()
              await loadUserMessages()
            }
          } else {
            handleNewChat()
          }

          await loadSessionList()
        } catch (e: any) {
          message.error('删除失败: ' + (e.message || '未知错误'))
        }
      },
    })
  }

  /** 删除单条用户输入及其助手回复、步骤日志 */
  async function handleDeleteUserMessage(item: UserMessageItem) {
    if (!currentSessionId.value) return
    if (runningUserMessageIds.value.includes(item.id)) {
      message.warning('该对话正在运行中，请先停止再删除')
      return
    }

    Modal.confirm({
      title: '确认删除',
      content: '确定要删除这条对话及其执行步骤吗？此操作不可恢复。',
      okText: '删除',
      okType: 'danger',
      cancelText: '取消',
      async onOk() {
        try {
          await api.deleteUserMessage(currentSessionId.value, item.id)
          message.success('已删除')

          // 记录删除前的选中项，用于删除后修正选中索引
          const prevSelectedId =
            selectedUserIndex.value !== null
              ? allUserMessages.value[selectedUserIndex.value]?.id
              : undefined

          await loadUserMessages()
          await loadHistory()

          // 修正选中项：优先保持原来选中的那条，否则回到最新一条
          if (allUserMessages.value.length === 0) {
            selectedUserIndex.value = null
            messageLogs.clear()
            eventExpanded.value = {}
          } else {
            const keepIdx = prevSelectedId
              ? allUserMessages.value.findIndex((m) => m.id === prevSelectedId)
              : -1
            selectedUserIndex.value = keepIdx >= 0 ? keepIdx : 0
            eventExpanded.value = {}
            await loadSelectedSteps()
          }
        } catch (e: any) {
          message.error('删除失败: ' + (e.message || '未知错误'))
        }
      },
    })
  }


  // ====== 用户输入列表：分页加载 ======
  // 全量数据存 allUserMessages，userMessages 只暴露当前已加载的页（最新的 N 条）。
  // 列表按时间倒序（最新在最前），分页从最新往前追加，下标稳定，selectedUserIndex 语义不变。
  const allUserMessages = ref<UserMessageItem[]>([])
  const userPage = ref(1)
  const userLoadingMore = ref(false)
  const sidebarRef = ref<HTMLElement>()

  const userMessages = computed<UserMessageItem[]>(() =>
    allUserMessages.value.slice(0, userPage.value * USER_PAGE_SIZE)
  )
  const hasMoreUserMessages = computed(
    () => userMessages.value.length < allUserMessages.value.length
  )

  const selectedUserIndex = ref<number | null>(null)

  const filteredDisplayMessages = computed(() => {
    if (selectedUserIndex.value === null || selectedUserIndex.value >= userMessages.value.length) {
      return []
    }
    const selectedUser = userMessages.value[selectedUserIndex.value]
    const result: DisplayMessage[] = []
    // 优先按消息 id 精确匹配（内容相同的两条提问不会串），无 id 时回退按内容匹配
    let userIdx = -1
    if (selectedUser.id != null) {
      userIdx = displayMessages.value.findIndex(
        (m) => m.role === 'user' && m.id != null && m.id === selectedUser.id
      )
    }
    if (userIdx < 0) {
      // 回退用反向遍历：侧边栏默认选中最新用户消息，
      // 从尾部匹配可避免内容相同时错误地命中旧消息（导致显示前一个任务的回复）
      for (let i = displayMessages.value.length - 1; i >= 0; i--) {
        const m = displayMessages.value[i]
        if (m.role === 'user' && m.content === selectedUser.content) {
          userIdx = i
          break
        }
      }
    }
    if (userIdx >= 0) {
      const assistantMsg = displayMessages.value[userIdx + 1]
      if (assistantMsg && assistantMsg.role === 'assistant') {
        result.push(assistantMsg)
      }
    }
    return result
  })

  /**
   * 点击侧边栏用户输入：切换选中项，并动态加载该条输入对应的执行步骤历史。
   * 切换时先取消 SSE 订阅、保存当前任务状态；
   * 如果切回正在运行的任务，先加载历史再重新建立 SSE 订阅。
   */
  async function selectUserMessage(index: number) {
    if (selectedUserIndex.value !== index) {
      resetRowHeights()
      // 切换用户输入消息时，重置所有步骤的折叠状态
      eventExpanded.value = {}
    }

    // ── 1. 取消当前 SSE 订阅，保存活跃任务状态 ──
    // 多任务模式下不关闭所有订阅，仅保存当前活跃任务状态
    if (activeMessageId.value) {
      saveActiveTaskState()
    }

    selectedUserIndex.value = index
    scrollToBottom()

    // ── 2. 检查选中的用户输入是否对应一个正在运行的任务 ──
    const selectedItem = userMessages.value[index]
    let targetMessageId = 0
    if (selectedItem) {
      for (const [mid, ts] of taskStreamStates) {
        if (ts.streaming && ts.userMessageId === selectedItem.id) {
          targetMessageId = mid
          break
        }
      }
    }

    if (targetMessageId) {
      // ── 3a. 切换到运行中的任务：先恢复状态 + 加载历史，再重新订阅 SSE ──
      restoreTaskState(targetMessageId)
      await loadSelectedSteps()
      // 历史加载完毕，重新建立 SSE 订阅（服务端会回放已有事件，onOpen 清空缓冲后重新接收）
      attachLiveTaskByMessageId(targetMessageId)
    } else {
      // ── 3b. 切换到非运行中的任务：清空流式 UI + 加载历史 ──
      streaming.value = false
      streamingText.value = ''
      agentEvents.value = []
      activeToolCalls.value = []
      activeMessageId.value = 0
      currentMessageId.value = 0
      resetStreamBuffers()
      setLiteMarkdownMode(false)
      await loadSelectedSteps()
    }
    scrollToBottom()
  }

  /** 加载下一页（追加更早的对话记录） */
  function loadMoreUserMessages() {
    if (!hasMoreUserMessages.value || userLoadingMore.value) return
    userLoadingMore.value = true
    // 用 nextTick 让按钮 loading 先渲染出来，再追加数据
    nextTick(() => {
      userPage.value += 1
      userLoadingMore.value = false
    })
  }

  /** 侧边栏滚动到底部时自动加载下一页 */
  function onSidebarScroll(e: Event) {
    const el = e.target as HTMLElement
    if (!el) return
    if (el.scrollTop + el.clientHeight >= el.scrollHeight - 40) {
      loadMoreUserMessages()
    }
  }

  /**
   * 加载用户消息列表（对话记录侧栏）。
   *
   * @param silent 静默刷新：不点亮 historyLoading（不显示骨架/转圈）。
   *   任务完成（onDone）、切换选中项、刷新步骤等场景会连带刷新此列表，
   *   但用户此刻关注的是步骤区，对话记录已有内容时再转圈纯属干扰。
   *   仅在「当前没有任何已加载数据」时才强制显示 loading 提示。
   */
  async function loadUserMessages(silent = false) {
    // 静默模式且已有数据：不显示 loading，避免无意义的骨架闪烁
    const showLoading = !silent || allUserMessages.value.length === 0
    if (showLoading) historyLoading.value = true
    try {
      const session = await api.getHistory(currentSessionId.value)
      if (session && session.messages) {
        allUserMessages.value = session.messages
          .filter((m: any) => m.role === 'user')
          .map((m: any) => {
            // 后端按 parent_id 绑定的真实助手消息优先。
            // 排队/跳过等待场景下，助手消息创建顺序可能和用户消息顺序不同，不能按相邻 ID 猜。
            const nextAssistant = m.assistantMessageId != null
              ? session.messages.find((am: any) => am.id === m.assistantMessageId)
              : session.messages.find(
                  (am: any) => am.role === 'assistant' && am.id > m.id
                )
            // 「已执行」= 智能体循环真正结束（done 事件）或产出了最终回答（final_text）。
            // 不能用「有任意执行日志」判断：首条 think 日志在任务刚开始时就会写入，
            // 会把正在运行的对话误标为已执行。
            // 「已停止」= 用户点了停止按钮（stopped 事件），与「已执行」区分展示。
            const summary = nextAssistant ? session.logSummary?.[nextAssistant.id] : undefined
            const hasStopped = !!summary?.hasStopped
            const hasExecution = !!(summary?.hasDone || summary?.hasFinalText)
            return {
              id: m.id,
              content: m.content || '',
              createdAt: m.createdAt,
              hasExecution,
              hasStopped,
              assistantMessageId: nextAssistant?.id,
              state: m.state || 'done',  // 从后端获取消息状态
              project: (m as any).project || '',
              remark: (m as any).remark || '',
            }
          })
          .reverse()
        // 重置分页：默认只展示第一页（最新的 20 条）
        userPage.value = 1
        if (allUserMessages.value.length > 0 && selectedUserIndex.value === null) {
          selectedUserIndex.value = 0
        }
      } else {
        allUserMessages.value = []
        userPage.value = 1
      }
    } catch (e) {
      console.warn('[History] 加载用户消息失败:', e)
    } finally {
      // 只有真正点亮过 loading 才复位，避免静默刷新误清掉其它流程的 loading 状态
      if (showLoading) historyLoading.value = false
    }
  }

  async function handleNewChat() {
    clearStreamState()
    const newSid = `session-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    currentSessionId.value = newSid
    sessionId = newSid
    localStorage.setItem(SESSION_KEY, newSid)

    messages.value = []
    displayMessages.value = []
    allUserMessages.value = []
    selectedUserIndex.value = null
    resetRowHeights()
    inputText.value = ''
    clearMessageQueueLocalAndDb()
    clearMdCache()

    try {
      await api.saveHistory(newSid, [], [])
    } catch (e) {
      console.warn('[History] 创建空会话失败:', e)
    }

    await loadSessionList()
    await loadUserMessages()
  }

  /**
   * 相对时间显示（今天 HH:mm / 昨天 / N天前 / MM-DD）。
   *
   * 【历史缺陷】原实现直接 `new Date(timeStr)`。后端 SQLite 的
   * `datetime('now')` 存的是 UTC 且格式为 `YYYY-MM-DD HH:mm:ss`（无 T、
   * 无时区），Chrome 会按本地时区解析，导致整体偏移一个时区（东八区差 8 小时）。
   * 现统一交给 parseBackendTime 处理：无时区串按 UTC 解析后再转本地显示。
   */
  function formatTime(timeStr: string): string {
    return formatRelativeTime(timeStr)
  }



  async function loadHistory() {
    try {
      const session = await api.getHistory(currentSessionId.value)
      if (session) {
        messages.value =
          session.messages?.map((m: any) => ({
            id: m.id,
            role: m.role,
            content: m.content || '',
          })) || []

        // 内容为空的历史消息，正文保存在 final_text 事件里，一次性批量取回补全
        const hasEmptyAssistant = (session.messages || []).some(
          (m: any) => m.role === 'assistant' && !m.content
        )
        const finalTexts = hasEmptyAssistant
          ? await api.getFinalTexts(currentSessionId.value)
          : {}

        displayMessages.value = []
        // 会话内容整体重建：标记旧日志缓存需要刷新，但保留事件避免 UI 闪烁
        for (const [key, val] of messageLogs) {
          messageLogs.set(key, { events: val.events, loading: false, loaded: false })
        }
        for (const msg of session.messages || []) {
          const displayMsg: DisplayMessage = {
            id: msg.id,
            role: msg.role as 'user' | 'assistant',
            content: msg.content || finalTexts[msg.id] || '',
            attachments: msg.attachments?.map((a: any) => ({
              name: a.fileName,
              type: a.fileType,
            })),
          }
          // 执行日志明细按需加载（大会话可能有上万条日志，全量拉取会卡死）
          if (msg.role === 'assistant') {
            const summary = session.logSummary?.[msg.id]
            if (summary?.count > 0) {
              displayMsg.hasAgentEvents = true
            }
          }
          displayMessages.value.push(displayMsg)
        }

        // 检测最后一条消息是否表示未完成任务（后端智能体仍在后台运行）
        const msgs = session.messages || []
        const lastDbMsg = msgs[msgs.length - 1]
        let hasIncompleteTask = false

        if (lastDbMsg?.role === 'user') {
          // 最后一条是用户消息，说明助手尚未回复 → 任务可能正在后台运行
          hasIncompleteTask = true
        } else if (lastDbMsg?.role === 'assistant') {
          const summary = session.logSummary?.[lastDbMsg.id]
          const hasFinalText = !!summary?.hasFinalText
          const hasDone = !!summary?.hasDone
          const hasStopped = !!summary?.hasStopped
          const hasAgentEvents = (summary?.count || 0) > 0
          // 有执行日志但既没有 done 也没有 final_text → 智能体仍在后台执行中。
          // done 是循环结束的可靠信号；走文本流分支时不会有 final_text。
          if (hasAgentEvents && !hasDone && !hasFinalText && !hasStopped) {
            hasIncompleteTask = true
          }
        }

        // 修复中间部分的孤立用户消息：
        // 多任务场景下，等待中任务还没有助手消息，导致两个用户消息连续出现。
        // 为第一个用户消息创建占位助手消息（负 id），让步骤区域能正常展示，
        // 任务开始执行后 ChatStream 创建真实助手消息，下次 loadHistory 会替换掉占位。
        //
        // 注意：服务重启恢复时，被中断的用户消息本身已经有 assistant 子消息（只是被标记 stopped），
        // 此时不能插入负 id 占位，否则会覆盖真实的 assistantMessageId，导致点击后按占位 id
        // 请求历史日志（assistantId < 0 直接 return），步骤区空白。
        // 因此只在「该用户消息确实没有任何助手消息」时才补占位。
        for (let i = 0; i < displayMessages.value.length - 1; i++) {
          const curr = displayMessages.value[i]
          const next = displayMessages.value[i + 1]
          if (curr.role === 'user' && next?.role === 'user') {
            const userMsg = curr.id != null
              ? userMessages.value.find((m) => m.id === curr.id)
              : undefined
            const hasAssistant = userMsg?.assistantMessageId != null && userMsg.assistantMessageId > 0
            if (!hasAssistant) {
              // 为等待中任务创建占位助手消息（与末尾 hasIncompleteTask 逻辑一致）
              if (curr.id != null) {
                displayMessages.value.splice(i + 1, 0, {
                  id: -curr.id,
                  role: 'assistant',
                  content: '',
                  hasAgentEvents: true,
                })
              } else {
                displayMessages.value.splice(i + 1, 0, { role: 'assistant', content: '' })
              }
            }
            i++
          }
        }

        // 末尾处理：
        // - 未完成任务：为最后一条用户消息挂一个「占位助手消息」（id 取负值），
        //   让实时步骤有地方落、切换选中项时也能正确显示该条输入的步骤。
        //   任务完成后 loadHistory 会整体重建，占位被真实助手消息替换。
        // - 非未完成任务：补一条请求失败提示。
        if (hasIncompleteTask) {
          const last = displayMessages.value[displayMessages.value.length - 1]
          if (last?.role === 'user' && last.id != null) {
            displayMessages.value.push({
              id: -last.id,
              role: 'assistant',
              content: '',
              hasAgentEvents: true,
            })
          }
        } else {
          const last = displayMessages.value[displayMessages.value.length - 1]
          if (last?.role === 'user') {
            const errMsg = '⚠️ **请求失败**: 历史消息丢失，请重新提问'
            displayMessages.value.push({ role: 'assistant', content: errMsg })
            messages.value.push({ role: 'assistant', content: errMsg })
          }
        }

        // 记录未完成任务标志：由调用方在「加载完最新用户输入的步骤历史」之后再重建 SSE 连接，
        // 避免订阅回放的事件与历史步骤重复渲染。
        pendingIncompleteTask.value = hasIncompleteTask

        if (displayMessages.value.length > 0) scrollToBottom()
      }
    } catch (e) {
      console.error('[History] 加载历史失败:', e)
    }
  }

  /**
   * 解析工具参数。后端为控制传输体积会截断超长 JSON（如 write_file 的 content），
   * 截断后的字符串无法 JSON.parse，这里降级为原始文本，保证推理链能正常展示。
   */
  function parseToolArgs(raw: string | null | undefined): Record<string, unknown> | undefined {
    if (!raw) return undefined
    try {
      const parsed = JSON.parse(raw)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>
      }
      return { value: parsed }
    } catch {
      return { value: raw }
    }
  }

  /**
   * 按需加载某条历史消息的执行日志明细。
   * 大会话可能累积上万条日志，历史加载时只取摘要，展开推理链时才拉明细。
   */
  /**
   * 历史消息的执行日志明细，独立于 displayMessages 存储。
   * displayMessages 会在轮询完成 / 切换会话时整体重建，若把明细挂在消息对象上，
   * 重建后引用失效，展开状态和已加载的明细都会丢失（表现为「查看推理过程」点了没反应）。
   */
  const messageLogs = reactive(
    new Map<
      number,
      {
        events: AgentStepEvent[]
        loading: boolean
        /** 是否已从数据库完整加载（实时增量写入的条目不置 true） */
        loaded: boolean
        /** 条目中含尚未与数据库对齐的实时事件，下次切回时需再拉一次补齐 */
        live?: boolean
      }
    >()
  )

  /**
   * 步骤事件的去重签名。
   *
   * 后端每次建立 SSE 连接都会从头回放全部事件，实时写入与数据库加载
   * 必然存在重叠，必须按内容判等才能幂等合并。
   *
   * 选型说明：
   * - 用 type + round + tool + content 前 32 字定位「同一条步骤」；
   * - result 前 32 字也纳入签名，避免同一轮内两次相同工具调用被误合并；
   * - 不用整个 content：长文本（如 write_file 的 content 参数）会让签名
   *   比较成本急剧上升，而前 32 字已足够区分同一轮内的不同步骤。
   */
  function stepSignature(s: AgentStepEvent): string {
    return `${s.type}|${s.round ?? ''}|${s.tool ?? ''}|${(s.content ?? '').slice(0, 32)}|${(s.result ?? '').slice(0, 32)}`
  }

  /**
   * 合并两组步骤事件：以 base（数据库，顺序权威）为骨架，
   * 追加 extra（内存实时，可能领先于落库）中 base 还没有的条目。
   *
   * 同一事件两处都有时保留 extra 版本——实时事件的 result 到得更早、
   * 字段更全（数据库里 result 可能因截断而缺失尾部）。
   */
  function mergeStepEvents(base: AgentStepEvent[], extra: AgentStepEvent[]): AgentStepEvent[] {
    const merged = base.slice()
    const index = new Map<string, number>()
    merged.forEach((e, i) => index.set(stepSignature(e), i))

    for (const e of extra) {
      const sig = stepSignature(e)
      const at = index.get(sig)
      if (at == null) {
        index.set(sig, merged.length)
        merged.push(e)
        continue
      }
      // 已存在：优先补充实时版本里更完整的字段
      const cur = merged[at]
      if (!cur.result && e.result) merged[at] = { ...cur, result: e.result }
    }
    return merged
  }

  /** 读取某条消息的执行日志明细（供模板渲染） */
  function getMessageLogs(messageId?: number) {
    if (messageId == null) return undefined
    return messageLogs.get(messageId)
  }

  async function loadMessageLogs(messageId: number) {
    // 负数 id 是运行中任务的占位助手消息，实时步骤由 SSE 写入，不请求后端历史日志
    if (messageId < 0) return
    const existing = messageLogs.get(messageId)
    if (existing?.loading) return

    // 【关键】只有「真正从数据库完整加载过」的条目才短路。
    //
    // 历史缺陷：pushStepToMessageLogs 写入实时步骤时也把 loaded 置为 true，
    // 于是运行中的任务一旦被实时写过哪怕一条，loadMessageLogs 就直接 return，
    // 数据库里更早的、SSE 尚未回放到的步骤永远不会被补齐 —— 用户切走再切回
    // 运行中任务时看到的步骤是残缺的（只有切走之后推送的那几条）。
    //
    // 现在实时写入的条目标记为 loaded=false + live=true，允许再次拉库；
    // 拉回来的数据库事件与内存中已有的实时事件按签名合并去重。
    if (existing?.loaded && !existing?.live) return

    // 保留旧事件可见（避免加载期间 UI 闪烁），API 返回后与旧事件合并
    const oldEvents = existing?.events || []
    messageLogs.set(messageId, { events: oldEvents, loading: true, loaded: false, live: existing?.live })
    try {
      const logs = await api.getMessageLogs(currentSessionId.value, messageId)
      const finalTextLog = logs.find((l: any) => l.eventType === 'final_text')
      if (finalTextLog?.content) {
        const target = displayMessages.value.find((m) => m.id === messageId)
        if (target && !target.content) target.content = finalTextLog.content
      }
      const fromDb: AgentStepEvent[] = logs
        .filter((l: any) => l.eventType !== 'final_text')
        .map((l: any) => ({
          type: l.eventType,
          round: l.round,
          content: l.content,
          tool: l.toolName,
          args: parseToolArgs(l.toolArgs),
          description: l.description,
          result: l.result,
          error: l.error,
          totalRounds: l.totalRounds,
        }))

      // 合并策略：以数据库事件为骨架（顺序权威），再追加内存中数据库还没有的
      // 实时事件（SSE 领先于落库的部分）。同一事件的实时版本优先——它的
      // result 字段比数据库更早到齐。
      const events = mergeStepEvents(fromDb, oldEvents)
      messageLogs.set(messageId, {
        events,
        loading: false,
        // 只有「没有实时增量」时才标记为完整加载，否则下次切回还要再补一次
        loaded: !existing?.live,
        live: false,
      })
    } catch (e) {
      console.error('[History] 加载执行日志失败:', e)
      // 失败时不能清空已有事件，否则实时步骤会凭空消失
      messageLogs.set(messageId, {
        events: oldEvents,
        loading: false,
        loaded: false,
        live: existing?.live,
      })
      message.error('加载推理过程失败')
    }
  }

  /** loadHistory 检测到的「后端任务仍在运行」标志，由调用方在加载完步骤历史后再重建 SSE */
  const pendingIncompleteTask = ref(false)

  /**
   * 当前选中用户输入应展示的完整执行步骤（实时 + 历史统一数据源）。
   *
   * 【为什么必须收敛到数据层】
   * 原实现把这段判定写在视图层（AiChat.vue 的 compactSteps），且有两处硬伤：
   *
   *  1. 索引错位：`filteredDisplayMessages[selectedUserIndex]`。
   *     filteredDisplayMessages 只含「助手消息」（长度恒为 0 或 1），
   *     却用「用户消息列表」的下标去索引它。selectedUserIndex=0 时侥幸取到
   *     唯一元素，>=1 时必然 undefined —— 编辑器右侧步骤区随之空白。
   *
   *  2. 数据源串台：`if (agentEvents.length > 0) return agentEvents`。
   *     agentEvents 是「当前活跃任务」的流式缓冲，与用户选中的是哪一条
   *     毫无关系。用户切到历史消息 B，只要任务 A 还在跑、agentEvents 非空，
   *     步骤区显示的就是 A 的步骤。这正是「点走再点回来，加载不出历史步骤」
   *     的直接原因。
   *
   * 【现在的判定】
   *  - 选中的用户消息 == 当前活跃运行中任务 → 用实时缓冲（最新最全，避免
   *    落库延迟导致尾部步骤缺失）；
   *  - 否则一律用 messageLogs（即该消息对应的历史步骤）。
   *    实时事件本来就同步写入了 messageLogs（pushStepToMessageLogs），
   *    所以「运行中」与「已结束」读的是同一份存储，不存在两套数据。
   */
  const selectedSteps = computed<AgentStepEvent[]>(() => {
    // 兜底候选：assistantMessageId 缺失时，从 displayMessages 找紧随用户消息的助手消息
    const fallbackAssistantId = (userId: number | undefined): number | undefined => {
      if (userId == null) return undefined
      const userIdx = displayMessages.value.findIndex(
        (m) => m.role === 'user' && m.id != null && m.id === userId
      )
      if (userIdx < 0) return undefined
      const next = displayMessages.value[userIdx + 1]
      return next?.role === 'assistant' && next.id != null ? next.id : undefined
    }

    const idx = selectedUserIndex.value
    const selected =
      idx != null && idx >= 0 && idx < userMessages.value.length
        ? userMessages.value[idx]
        : undefined

    // 场景 A：还没有任何用户消息（首条提问刚发出、列表尚未刷新）
    if (!selected) {
      return agentEvents.value.slice()
    }

    // 场景 B：选中的正好是当前活跃的运行中任务 → 实时缓冲最新
    const runningUserId = activeMessageId.value
      ? taskToUserMsgId.get(activeMessageId.value)
      : undefined
    if (runningUserId != null && runningUserId === selected.id && agentEvents.value.length > 0) {
      return agentEvents.value.slice()
    }

    // 场景 C：历史步骤（含已结束任务、以及运行中但当前未被选中的任务）
    const aid = selected.assistantMessageId ?? fallbackAssistantId(selected.id)
    if (aid == null) return []
    const logs = messageLogs.get(aid)
    return logs?.events?.length ? logs.events.slice() : []
  })

  /**
   * 加载当前选中用户输入对应的执行步骤历史。
   * 侧边栏点击某条输入、或进入页面自动选中最新一条时调用。
   */
  async function loadSelectedSteps() {
    const idx = selectedUserIndex.value
    if (idx === null || idx >= userMessages.value.length) return
    const item = userMessages.value[idx]
    if (!item) return
    // 优先用用户消息上记录的 assistantMessageId；缺失时回退到 displayMessages 里紧随其后的助手消息
    let assistantId = item.assistantMessageId
    if (assistantId == null) {
      const userIdx = displayMessages.value.findIndex(
        (m) => m.role === 'user' && m.id != null && m.id === item.id
      )
      if (userIdx >= 0) {
        const next = displayMessages.value[userIdx + 1]
        if (next?.role === 'assistant') assistantId = next.id
      }
    }
    if (assistantId == null) return
    // 负数 id 是「运行中任务尚未落库」的占位助手消息。
    //
    // 服务重启恢复场景下，前端可能尚未建立 SSE 订阅（live 快照 404 后回退轮询），
    // 此时若直接 return，步骤区会一直空白。因此先尝试在 displayMessages 里查找
    // 该用户消息紧邻的真实助手消息（id > 0）作为兜底；确实找不到才放弃。
    if (assistantId < 0) {
      const userIdx = displayMessages.value.findIndex(
        (m) => m.role === 'user' && m.id != null && m.id === item.id
      )
      const next = userIdx >= 0 ? displayMessages.value[userIdx + 1] : undefined
      if (next?.role !== 'assistant' || next.id == null || next.id <= 0) return
      assistantId = next.id
    }
    await loadMessageLogs(assistantId)
  }



  // ====== 附件 ======
  /** 判断文件是否为图片 */
  function isImage(file: File): boolean {
    return file.type.startsWith('image/')
  }

  /** 格式化文件大小 */
  function formatSize(bytes: number): string {
    if (bytes < 1024) return bytes + 'B'
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + 'KB'
    return (bytes / (1024 * 1024)).toFixed(1) + 'MB'
  }

  /** a-upload before-upload 回调：校验大小后加入待发送列表，返回 false 阻止自动上传 */
  function handleFileSelect(file: File): boolean {
    if (file.size > 10 * 1024 * 1024) {
      message.warning(`文件 ${file.name} 超过 10MB 限制`)
      return false
    }
    pendingFiles.value.push(file)
    return false
  }

  /** 移除待发送附件 */
  function removePendingFile(index: number) {
    pendingFiles.value.splice(index, 1)
  }

  /** 快捷提问：填入输入框并直接发送 */
  function quickAsk(text: string) {
    inputText.value = text
    handleSend()
  }

  // ====== 发送 ======
  async function handleSend() {
    const text = inputText.value.trim()
    if (!text && pendingFiles.value.length === 0) return

    const files = [...pendingFiles.value]
    inputText.value = ''
    pendingFiles.value = []

    // 不再在前端判断 streaming —— 由后端 LLM 评估决定是否排队
    await doSend(text, files)
  }

  /**
   * 把待发送的 File[] 转成队列附件载荷。
   *
   * - 图片：读成 base64（不含 data URL 前缀），带 mimeType，让后端能还原成
   *   多模态 image_url 交给视觉模型；单张上限 8MB，超限仅保留元数据并提示。
   * - 文本类文件：读成原文（限制 1MB），后端会作为附件正文注入对话。
   * - 其它二进制：仅保留元数据（后端无法还原，模型也读不出内容）。
   */
  async function buildAttachmentPayloads(files: File[]): Promise<Array<{ name: string; type: string; size: number; mimeType?: string; content?: string }>> {
    const out: Array<{ name: string; type: string; size: number; mimeType?: string; content?: string }> = []
    const MAX_IMAGE_BYTES = 8 * 1024 * 1024
    const MAX_TEXT_BYTES = 1024 * 1024

    const readAsBase64 = (file: File): Promise<string> =>
      new Promise((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => {
          const result = String(reader.result || '')
          const comma = result.indexOf(',')
          resolve(comma >= 0 ? result.slice(comma + 1) : result)
        }
        reader.onerror = () => reject(reader.error)
        reader.readAsDataURL(file)
      })

    const readAsText = (file: File): Promise<string> =>
      new Promise((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => resolve(String(reader.result || ''))
        reader.onerror = () => reject(reader.error)
        reader.readAsText(file)
      })

    for (const f of files) {
      const isImage = (f.type || '').startsWith('image/')
      const base = { name: f.name, type: isImage ? 'image' : 'file', size: f.size, mimeType: f.type }
      try {
        if (isImage) {
          if (f.size > MAX_IMAGE_BYTES) {
            message.warning(`图片「${f.name}」超过 8MB，已跳过内容上传（模型无法读取该图）`)
            out.push(base)
            continue
          }
          const content = await readAsBase64(f)
          out.push({ ...base, content })
        } else if (f.size <= MAX_TEXT_BYTES) {
          const content = await readAsText(f)
          out.push({ ...base, content })
        } else {
          out.push(base)
        }
      } catch (e: any) {
        console.warn('[Queue] 读取附件失败:', f.name, e)
        out.push(base)
      }
    }
    return out
  }

  /** 执行实际的发送：POST 到队列 API，由后端监控线程处理 */
  async function doSend(text: string, files: File[]) {
    const sessionId = currentSessionId.value
    if (!sessionId) {
      message.error('会话未初始化')
      return
    }

    // 1. 添加到前端队列展示（乐观更新）
    // 默认设置为 running，因为无运行中任务时后端会直接执行
    const localId = Date.now()
    const newItem: QueuedMessage = {
      id: localId,
      text,
      files,
      state: 'running',
      createdAt: new Date().toISOString(),
    }
    messageQueue.value.push(newItem)

    // 2. POST 到后端队列 API
    // 关键修复：调度器执行任务时看不到图片，根因是这里只传了 name/type/size 三个元数据，
    // 图片二进制从未离开浏览器。下面把图片/文本文件读成 base64（图片）或原文（文本），
    // 随队列一起上传；后端会落盘并在执行时还原成多模态 image_url 交给模型。
    const attachments = await buildAttachmentPayloads(files)
    try {
      const result = await api.addMessageQueueItem(sessionId, text, attachments)
      // 用后端返回的真实 ID 替换本地 ID
      const item = messageQueue.value.find(q => q.id === localId)
      if (item) {
        item.id = result.id
      }
      console.log('[Queue] 消息已加入队列:', result.id)
      // 确保 SSE 订阅已建立（实时接收 queue_item_running 等状态变更事件）
      subscribeQueueEvents(sessionId)
      // 确保队列轮询已启动（兜底，每 2 秒从 DB 同步状态）
      startQueuePolling()
      // 立即同步一次队列状态（避免 2 秒轮询间隔内快速完成的任务状态丢失）
      await loadMessageQueue()
      // 刷新侧边栏用户消息列表 + 对话区（用户消息已写入数据库）
      await loadUserMessages()
      await loadHistory()
      // 自动选中最新一条
      if (allUserMessages.value.length > 0 && selectedUserIndex.value === null) {
        selectedUserIndex.value = 0
      }
      await loadSelectedSteps()
      scrollToBottom()
    } catch (e: any) {
      const serverMsg = e.response?.data?.error || e.message || '未知错误'
      console.error('[Queue] 加入队列失败:', serverMsg, e)
      message.error(`加入队列失败: ${serverMsg}`)
      messageQueue.value = messageQueue.value.filter(q => q.id !== localId)
    }
  }

  function handleKeyDown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      handleSend()
    }
  }

  /** 手动删除队列中的某条消息（本地 + DB） */
  function removeQueueItem(index: number) {
    const item = messageQueue.value[index]
    if (!item) return
    messageQueue.value.splice(index, 1)
    if (item.id != null) {
      api.deleteMessageQueueItem(item.id).catch((e: any) => {
        console.warn('[Queue] 删除队列条目失败:', e)
      })
    }
  }

  async function handleClear() {
    if (currentSessionId.value) {
      try {
        await api.deleteHistory(currentSessionId.value)
      } catch (e) {
        console.warn('[Clear] 删除历史会话失败:', e)
      }
    }
    clearStreamState()

    clearMessageQueueLocalAndDb()
    messages.value = []
    displayMessages.value = []
    messageLogs.clear()
    allUserMessages.value = []
    selectedUserIndex.value = null
    streaming.value = false
    streamingText.value = ''
    retrievalInfo.value = null
    activeToolCalls.value = []
    agentEvents.value = []
    messageQueue.value = []
    clearMdCache()

    const newSid = `session-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    currentSessionId.value = newSid
    sessionId = newSid
    localStorage.setItem(SESSION_KEY, newSid)

    await loadSessionList()
    message.success('对话已清空')
  }

  function handleStopStreaming() {
    if (streamController) {
      streamController.abort()
      streamController = null
    }
    // 停止当前活跃任务（按 messageId 精确停止，不波及同一会话的其他并行任务）
    const stopMessageId = activeMessageId.value || currentMessageId.value
    let stopPromise: Promise<unknown> = Promise.resolve()
    if (stopMessageId) {
      stopPromise = api.stopTask(stopMessageId).catch((e) => {
        console.warn('[Stop] 停止任务失败:', e)
      })
      // 仅停止当前活跃任务的 SSE 订阅，不影响其他并行任务
      unsubscribeLive(String(stopMessageId))
    } else {
      // 没有可停止的活跃任务：不做任何后端停止操作，避免误停其他并行任务
      console.warn('[Stop] 没有活跃任务可停止，跳过后端 API 调用')
    }
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
    streamingSessionId = null
    scheduleStreamFlush(true)
    const partial = streamingTextRaw
    const partialEvents = agentEventsRaw.slice()
    if (partial || partialEvents.length > 0) {
      const interruptedContent = partial ? partial + '\n\n⚠️ [执行已中断]' : '⚠️ [执行已中断]'
      displayMessages.value.push({
        role: 'assistant',
        content: interruptedContent,
        agentEvents: partialEvents.length > 0 ? partialEvents : undefined,
      })
      messages.value.push({ role: 'assistant', content: interruptedContent })
      // 注意：不调用 saveHistory。assistant 消息由后端 ChatStream 创建，
      // 前端的中断提示只是临时 UI 状态。
    }
    // 清理活跃任务的按任务状态
    if (stopMessageId) {
      cleanupTaskState(stopMessageId, true)
    }
    activeMessageId.value = 0
    streaming.value = false
    setLiteMarkdownMode(false)
    streamingText.value = ''
    activeToolCalls.value = []
    agentEvents.value = []
    retrievalInfo.value = null
    resetStreamBuffers()
    scrollToBottom()
    if (stopMessageId) {
      message.info('已中断执行')
    }
    // 停止时只从前端队列移除运行中的项，不清空整个队列（保留等待中的任务）
    messageQueue.value = messageQueue.value.filter(item => item.state !== 'running' && item.state !== 'evaluating')
    // UI 已在上方同步停妥；后端结果异步回收，仅用于校正数据库真值（带超时、失败静默）
    syncAfterStop(stopPromise)
  }

  /**
   * 按用户消息 id 查找对应的 messageId，停止该特定任务。
   * 用于侧边栏每个运行中任务独立的停止按钮。
   */
  function handleStopTaskByUserMessage(item: UserMessageItem) {
    // 查找该用户消息对应的 messageId
    let targetMessageId = 0
    for (const [messageId, ts] of taskStreamStates) {
      if (ts.userMessageId === item.id) {
        targetMessageId = messageId
        break
      }
    }
    if (!targetMessageId) {
      for (const [messageId, uid] of taskToUserMsgId) {
        if (uid === item.id) {
          targetMessageId = messageId
          break
        }
      }
    }
    if (!targetMessageId) {
      // 第三级回退：用用户消息 id 作为任务标识。
      // 后端 TaskManager 的任务 map 以【用户消息 ID】(messageId) 为 key，
      // 而 item.id 正是用户消息 ID、item.assistantMessageId 是助手消息 ID。
      // 旧实现误用 assistantMessageId 作为停止目标，会导致 DELETE /tasks/{助手消息ID}
      // 查不到任务（StopTask 返回 false），点停止毫无反应。
      if (item.id && item.id > 0) {
        targetMessageId = item.id
      }
    }
    if (!targetMessageId) {
      // 无法确定要停止的任务：只清理前端相关状态，不调用后端 API 避免误停其他任务
      console.warn('[Stop] 无法找到对应的 messageId，跳过后端 API 调用', item)
      message.warning('无法确定要停止的任务，请刷新页面后重试')
      return
    }

    const isActive = activeMessageId.value === targetMessageId

    // 停止后端任务（等待完成以确保 stopped 状态已写入数据库）
    const stopPromise = api.stopTask(targetMessageId).catch((e) => {
      console.warn('[Stop] 停止任务失败:', e)
    })

    if (isActive) {
      // 停止的是当前活跃任务：需要清理流式 UI
      if (streamController) {
        streamController.abort()
        streamController = null
      }
      // 仅关闭该任务的 SSE 订阅，不影响其他活跃任务
      unsubscribeLive(String(targetMessageId))
      if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
      streamingSessionId = null
      scheduleStreamFlush(true)
      const partial = streamingTextRaw
      const partialEvents = agentEventsRaw.slice()
      if (partial || partialEvents.length > 0) {
        const interruptedContent = partial ? partial + '\n\n⚠️ [执行已中断]' : '⚠️ [执行已中断]'
        displayMessages.value.push({
          role: 'assistant',
          content: interruptedContent,
          agentEvents: partialEvents.length > 0 ? partialEvents : undefined,
        })
        messages.value.push({ role: 'assistant', content: interruptedContent })
        // assistant 消息由后端 ChatStream 持久化，前端中断提示只是临时 UI 状态，
        // stopPromise 完成后 loadHistory 会从数据库重建。
      }
      activeMessageId.value = 0
      streaming.value = false
      setLiteMarkdownMode(false)
      streamingText.value = ''
      activeToolCalls.value = []
      agentEvents.value = []
      retrievalInfo.value = null
      resetStreamBuffers()
      // 停止时只从前端队列移除运行中的项，不清空整个队列（保留等待中的任务）
      messageQueue.value = messageQueue.value.filter(item => item.state !== 'running' && item.state !== 'evaluating')
    }

    // 清理该任务的按任务状态
    cleanupTaskState(targetMessageId, false)
    scrollToBottom()
    message.info('已中断执行')

    // UI 已在上方同步停妥；这里只把后端结果异步接回来做一次数据校正。
    // 不阻塞、不弹错，后端慢或失败都不影响「已停止」的界面状态。
    syncAfterStop(stopPromise)
  }

  /**
   * 停止后的异步收尾：等待后端停止结果，然后校正一次前端数据。
   *
   * 【为什么需要它】
   * 点「停止」时前端已经乐观地把界面切到「已停止」——这是用户的直接诉求：
   * 点了就该立刻停，不能等着后端 HTTP 往返。但数据库里的 stopped 标记、
   * 会话消息的最终归属仍需以后端为准，因此这里在结果回来后补一次刷新。
   *
   * 【约束】
   *  - 带超时上限：后端若长时间无响应，也要把刷新放出去，避免界面永远停在
   *    「乐观停止但数据未校正」的中间态；
   *  - 失败静默：停止请求失败不影响用户已看到的停止结果，只在控制台留痕，
   *    不弹错误提示打断操作。
   */
  function syncAfterStop(stopPromise: Promise<unknown>) {
    const timeout = new Promise<void>((resolve) => setTimeout(resolve, 5000))
    // race：任一先到即继续，保证最迟 5s 后校正一次
    Promise.race([stopPromise.catch(() => {}), timeout]).then(() => {
      loadHistory().then(() => loadUserMessages()).catch((e) => {
        console.warn('[Stop] 停止后刷新历史失败:', e)
      })
    })
  }

  /** 清理指定 messageId 的按任务状态 */
  function cleanupTaskState(messageId: number, isFullReset: boolean) {
    unsubscribeLive(String(messageId))
    taskStreamStates.delete(messageId)
    taskToUserMsgId.delete(messageId)
    runningTasks.value = runningTasks.value.filter(t => t.messageId !== messageId)
    if (isFullReset) {
      taskToAssistantMsgId.delete(messageId)
    }
  }

  // ====== 工具函数 ======
  function formatAgentArgs(args: Record<string, unknown>): string {
    const entries = Object.entries(args)
    if (entries.length === 0) return ''
    return entries
      .map(([k, v]) => {
        const val = typeof v === 'string' ? v : JSON.stringify(v)
        return `${k}: ${val}`
      })
      .join(', ')
  }

  async function copyMessage(content: string) {
    try {
      await navigator.clipboard.writeText(content)
      message.success('已复制')
    } catch (e) {
      message.error('复制失败')
    }
  }

  // ====== 工具调用统计 ======
  const toolStatsVisible = ref(false)
  const toolStatsLoading = ref(false)
  const toolStatsData = ref<ToolStatsData | null>(null)

  async function showToolStats(item: UserMessageItem) {
    toolStatsVisible.value = true
    toolStatsLoading.value = true
    toolStatsData.value = null
    try {
      toolStatsData.value = await api.getToolStatsBySession(
        currentSessionId.value,
        item.assistantMessageId
      )
    } catch (e: any) {
      message.error('加载工具统计失败: ' + (e.message || '未知错误'))
    } finally {
      toolStatsLoading.value = false
    }
  }

  // ====== 初始化（修复：首页进入时加载历史会话）======
  /**
   * 页面挂载时初始化：
   *  1. 加载会话列表
   *  2. 校验 localStorage 里的 sessionId 是否仍存在于后端，不存在则回退到最近更新的会话
   *  3. 加载该会话的历史消息与用户输入列表
   */
  async function initChat() {
    await loadSessionList()
    if (sessionList.value.length > 0) {
      const exists = sessionList.value.some((s) => s.id === currentSessionId.value)
      if (!exists) {
        const latest = sessionList.value[0]
        currentSessionId.value = latest.id
        sessionId = latest.id
        localStorage.setItem(SESSION_KEY, latest.id)
      }
    }
    await loadHistory()
    await loadUserMessages()
    // 进入页面：先加载最上面（最新）一条用户输入的历史步骤，再重建 SSE 连接。
    // 顺序很重要——先有历史步骤，SSE 回放的事件才能无缝接续，不会出现步骤重复或空白。
    if (selectedUserIndex.value === null && userMessages.value.length > 0) {
      selectedUserIndex.value = 0
    }
    await loadSelectedSteps()
    await loadMessageQueue()
    await loadRunningTasks()  // 页面刷新后恢复运行中/排队任务列表

    // 如果队列里有未完成的项，启动轮询同步状态
    const hasActiveItems = messageQueue.value.some(q =>
      q.state === 'waiting' || q.state === 'evaluating' || q.state === 'running'
    )
    if (hasActiveItems) {
      startQueuePolling()
    }

    // 建立队列事件 SSE 订阅，确保能实时收到 queue_item_running 等状态变更事件
    subscribeQueueEvents(currentSessionId.value)

    // 为队列中正在运行的任务建立 SSE 订阅（用于接收流式输出）
    const runningQueueItems = messageQueue.value.filter(item => item.state === 'running' && item.messageId)
    if (runningQueueItems.length > 0) {
      for (const item of runningQueueItems) {
        if (item.messageId) {
          // 确保 taskToUserMsgId 和 taskStreamStates 已初始化
          if (!taskToUserMsgId.has(item.messageId)) {
            const uid = allUserMessages.value.find(m => m.id === item.messageId)?.id ?? allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id ?? Date.now()
            taskToUserMsgId.set(item.messageId, uid)
            const ts = createEmptyTaskState(uid)
            ts.streaming = true
            taskStreamStates.set(item.messageId, ts)
          }
          attachLiveTaskByMessageId(item.messageId)
        }
      }
    } else if (pendingIncompleteTask.value) {
      // 回退：按 sessionID 订阅
      const activeRunningTasks = runningTasks.value.filter(t => t.state === 'running')
      if (activeRunningTasks.length > 0) {
        for (const rt of activeRunningTasks) {
          // 确保 taskToUserMsgId 和 taskStreamStates 已初始化
          if (!taskToUserMsgId.has(rt.messageId)) {
            const uid = allUserMessages.value.find(m => m.id === rt.messageId)?.id ?? allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id
            if (uid) {
              taskToUserMsgId.set(rt.messageId, uid)
              const ts = createEmptyTaskState(uid)
              ts.streaming = false  // 刷新后重连，由 attachLiveTaskByMessageId 设为 true
              taskStreamStates.set(rt.messageId, ts)
            }
          }
          attachLiveTaskByMessageId(rt.messageId)
        }
      } else {
        // 回退：按 sessionID 订阅
        attachLiveTaskBySessionId(currentSessionId.value)
      }
    }
  }

  onUnmounted(() => {
    if (streamController) {
      streamController.abort()
      streamController = null
    }
    if (pollTimer) {
      clearInterval(pollTimer)
      pollTimer = null
    }
    for (const [, close] of liveSubs) close()
    liveSubs.clear()
    removeVisibilityHandler()
    // 停止队列轮询
    stopQueuePolling()
    unsubscribeQueueEvents()
  })

  return {
    // AI 配置
    aiConfig,
    setActiveProvider,
    useKnowledge,
    useMCP,
    // 对话状态
    messages,
    displayMessages,
    inputText,
    streaming,
    streamingText,
    pendingFiles,
    retrievalInfo,
    activeToolCalls,
    agentEvents,
    streamParts,
    // 步骤展开
    eventExpanded,
    isEventExpanded,
    toggleEventExpand,
    // DOM & 流控制
    messagesRef,
    inputRef,
    taskRunning,
    runningUserMessageId,
    runningUserMessageIds,
    scrollToBottom,
    clearStreamState,
    // 会话
    currentSessionId,
    historyLoading,
    sessionList,
    messageQueue,
    // 任务跟踪
    currentMessageId,
    runningTasks,
    taskStreamStates,
    activeMessageId,
    loadSessionList,
    handleSessionChange,
    handleDeleteSession,
    handleDeleteUserMessage,
    handleNewChat,
    formatTime,
    loadHistory,
    loadMessageLogs,
    loadSelectedSteps,
    getMessageLogs,
    selectedSteps,
    // 用户消息分页
    allUserMessages,
    userMessages,
    hasMoreUserMessages,
    userLoadingMore,
    selectedUserIndex,
    filteredDisplayMessages,
    selectUserMessage,
    loadMoreUserMessages,
    onSidebarScroll,
    loadUserMessages,
    sidebarRef,
    // 附件
    isImage,
    formatSize,
    handleFileSelect,
    removePendingFile,
    quickAsk,
    // 发送 / 中断 / 清空
    handleSend,
    handleKeyDown,
    handleClear,
    handleStopStreaming,
    handleStopTaskByUserMessage,
    removeQueueItem,
    // 工具
    formatAgentArgs,
    copyMessage,
    toolStatsVisible,
    toolStatsLoading,
    toolStatsData,
    showToolStats,
    // 初始化
    initChat,
  }
}