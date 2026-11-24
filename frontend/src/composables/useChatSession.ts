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

const SESSION_KEY = 'ai-chat-session-id'
const USER_PAGE_SIZE = 20
const STREAM_FLUSH_INTERVAL = 150 // ms，流式文本/事件刷新间隔（约 6-7fps，降低步骤区跳动频率，避免刷新过快）
const STREAM_RENDER_MAX_CHARS = 30000 // 流式期间最多渲染的字符数，超出只渲染尾部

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
    taskId?: string         // 后端任务 ID
    dependsOnTask?: string  // 依赖的任务 ID
    evaluation?: string     // LLM 评估原因
  }
  const messageQueue = ref<QueuedMessage[]>([])

  // ====== 任务跟踪 ======
  const currentTaskId = ref<string>('')   // 当前占有流式 UI 的任务 ID
  const runningTasks = ref<Array<{        // 运行中 + 排队任务列表（用于多任务面板）
    taskId: string
    userInput: string
    state: string
    dependsOnTask?: string
    evaluation?: string
    evalNote?: string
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
  const taskStreamStates = new Map<string, TaskStreamState>()
  const taskToUserMsgId = new Map<string, number>()   // taskID → userMessage.id
  const taskToAssistantMsgId = new Map<string, number>() // taskID → assistantMessage.id
  const activeTaskId = ref<string>('')  // 当前占有流式 UI 的任务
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
      const uid = taskToUserMsgId.get(task.taskId)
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
    const tid = activeTaskId.value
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
  function restoreTaskState(taskId: string) {
    const ts = taskStreamStates.get(taskId)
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
    activeTaskId.value = taskId
    currentTaskId.value = taskId
  }

  /** 初始化新任务的流式状态并开始占用 UI */
  function setupTaskForStreaming(taskId: string, userMsgId: number) {
    if (!taskStreamStates.has(taskId)) {
      taskStreamStates.set(taskId, createEmptyTaskState(userMsgId))
    }
    taskToUserMsgId.set(taskId, userMsgId)
    // 保存当前活跃任务状态
    if (activeTaskId.value && activeTaskId.value !== taskId) {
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
    const ts = taskStreamStates.get(taskId)!
    ts.streaming = true
    activeTaskId.value = taskId
    currentTaskId.value = taskId
  }

  /** 从后端加载运行中/排队任务列表（页面刷新后恢复） */
  async function loadRunningTasks() {
    try {
      const tasks = await api.getTasks(50)
      runningTasks.value = tasks
        .filter(t => t.state === 'running' || t.state === 'queued' || t.state === 'pending')
        .map(t => ({
          taskId: t.id,
          userInput: t.userInput,
          state: t.state,
          dependsOnTask: t.dependsOnTask,
          evaluation: t.evalNote || '',
          evalNote: t.evalNote || '',
        }))
      // 构建 taskID → messageID 映射
      for (const t of tasks) {
        if (t.messageId) {
          taskToAssistantMsgId.set(t.id, t.messageId)
        }
      }
      // 为运行中/排队任务建立 taskToUserMsgId 和 taskStreamStates 映射（用于侧边栏运行状态指示器）
      const activeTasks = runningTasks.value.filter(
        t => t.state === 'running' || t.state === 'queued' || t.state === 'pending'
      )
      if (activeTasks.length > 0 && allUserMessages.value.length > 0) {
        // 收集已有映射的 taskId，避免覆盖活跃的流式状态
        const mappedTaskIds = new Set<string>()
        for (const [tid] of taskToUserMsgId) mappedTaskIds.add(tid)

        // 优先按 assistantMessageId 精确匹配：任务的 messageId 对应助手消息，
        // 助手消息前面的用户消息就是该任务的用户输入
        for (const task of activeTasks) {
          if (mappedTaskIds.has(task.taskId)) continue
          const assistantMsgId = taskToAssistantMsgId.get(task.taskId)
          if (assistantMsgId) {
            const userMsg = allUserMessages.value.find(
              m => m.assistantMessageId === assistantMsgId
            )
            if (userMsg) {
              taskToUserMsgId.set(task.taskId, userMsg.id)
              if (!taskStreamStates.has(task.taskId)) {
                const ts = createEmptyTaskState(userMsg.id)
                ts.streaming = task.state === 'running'
                taskStreamStates.set(task.taskId, ts)
              }
              mappedTaskIds.add(task.taskId)
            }
          }
        }

        // 回退：按顺序分配未匹配的用户消息（!hasExecution && !hasStopped）
        const unassignedUserMsgs = allUserMessages.value.filter(
          m => !m.hasExecution && !m.hasStopped
        )
        let userIdx = 0
        for (const task of activeTasks) {
          if (mappedTaskIds.has(task.taskId)) continue
          if (userIdx < unassignedUserMsgs.length) {
            const uid = unassignedUserMsgs[userIdx].id
            taskToUserMsgId.set(task.taskId, uid)
            if (!taskStreamStates.has(task.taskId)) {
              const ts = createEmptyTaskState(uid)
              ts.streaming = task.state === 'running'
              taskStreamStates.set(task.taskId, ts)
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
        text: item.text,
        files: [],
      }))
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
    // 超长文本保护：流式过程中只渲染尾部，避免 marked.parse 处理几十万字把主线程占满
    if (text.length > STREAM_RENDER_MAX_CHARS) {
      const tailText = text.slice(-STREAM_RENDER_MAX_CHARS)
      const hint = `<div class="stream-truncated-hint">（正文较长，流式过程中仅显示最后 ${STREAM_RENDER_MAX_CHARS} 字符，完成后显示全文）</div>`
      return { stable: hint, tail: renderMarkdown(tailText), truncated: true }
    }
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
  const liveSubs = new Map<string, () => void>() // 多任务 SSE 订阅（taskId → closeFn，session 回退用 '__session__'）
  const taskRunning = ref(false) // 后端智能体是否仍在后台执行

  /** 当前正在运行的用户消息 id（流式中或后台任务轮询中），用于侧边栏展示「运行中」状态与停止按钮 */
  const runningUserMessageId = computed<number | null>(() => {
    // 优先从按任务隔离的状态中查找当前活跃任务
    if (activeTaskId.value) {
      const uid = taskToUserMsgId.get(activeTaskId.value)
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
          attachLiveTaskByTaskId(key)
        }
      }
    }
    document.addEventListener('visibilitychange', visibilityHandlerFn)
  }

  /**
   * 按 taskID 订阅后端活跃任务的实时事件（GET SSE，支持刷新后重连回放）。
   * 每个任务独立订阅，互不干扰；任务不存在（404）时退回轮询。
   */
  function attachLiveTaskByTaskId(taskId: string) {
    // 仅清理轮询和该任务的旧订阅，不影响其他活跃任务的订阅
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
    unsubscribeLive(taskId)
    taskRunning.value = true
    console.log('[Live] 按 taskID 订阅任务:', taskId)

    const ts = taskStreamStates.get(taskId)
    if (!ts) {
      console.warn('[Live] 任务状态不存在:', taskId)
      return
    }

    // 主动监控该任务：设置 streaming = true，事件写入独立缓冲而非 messageLogs
    ts.streaming = true
    // 如果当前没有其他活跃任务，同步到全局响应式状态
    if (!activeTaskId.value) {
      restoreTaskState(taskId)
    }

    // 确定该任务对应的助手消息 id（用于写入步骤历史）
    const resolveAssistantId = (): number | undefined => {
      const aid = taskToAssistantMsgId.get(taskId)
      if (aid) return aid
      const uid = ts.userMessageId
      if (uid != null) {
        const userMsg = userMessages.value.find(m => m.id === uid)
        if (userMsg?.assistantMessageId != null) {
          taskToAssistantMsgId.set(taskId, userMsg.assistantMessageId)
          return userMsg.assistantMessageId
        }
        return -uid // 占位 id
      }
      return undefined
    }

    liveSubs.set(taskId, api.subscribeTaskLive(taskId, {
      onOpen: () => {
        if (currentSessionId.value !== sessionId) return
        // 后端每次连接从头回放全部事件，清空缓冲避免重复
        if (ts.streaming) {
          ts._eventsRaw = []
          taskFlushState(ts, true)
        } else {
          const aid = resolveAssistantId()
          if (aid != null) {
            messageLogs.set(aid, { events: [], loading: false, loaded: true })
          }
        }
      },
      onAgent: (event) => {
        if (currentSessionId.value !== sessionId) return
        if (event.type === 'final_text') return
        const step: AgentStepEvent = {
          type: event.type as any,
          round: event.round,
          content: event.content,
          tool: event.tool,
          args: event.args,
          result: event.result,
          error: event.error,
          description: (event as any).description,
        }
        if (!ts.streaming) {
          // 刷新后重连 / 后台任务：写入该任务的步骤历史
          const aid = resolveAssistantId()
          if (aid != null) {
            const cur = messageLogs.get(aid)
            const events = cur ? cur.events.slice() : []
            events.push(step)
            messageLogs.set(aid, { events, loading: false, loaded: true })
          }
          scrollToBottom()
          return
        }
        // 事件写入该任务的独立缓冲
        ts._eventsRaw.push(step)
        taskFlushState(ts, false)
        // 如果该任务是当前活跃任务，同步更新全局响应式状态
        if (activeTaskId.value === taskId) {
          agentEventsRaw = ts._eventsRaw
          scheduleStreamFlush()
        }
        scrollToBottom()
      },
      onDone: async () => {
        if (currentSessionId.value !== sessionId) return
        console.log('[Live] 任务完成:', taskId)
        unsubscribeLive(taskId)
        // 清理该任务的流式状态
        ts.streaming = false
        taskStreamStates.delete(taskId)
        taskToUserMsgId.delete(taskId)
        if (activeTaskId.value === taskId) {
          activeTaskId.value = ''
          currentTaskId.value = ''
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
        await loadUserMessages()
        await loadSelectedSteps()
        await loadRunningTasks()
        scrollToBottom()
      },
      onUnavailable: () => {
        console.log('[Live] 任务不存在，退回轮询:', taskId)
        unsubscribeLive(taskId)
        if (liveSubs.size === 0) startPolling(sessionId)
      },
      onError: (err) => {
        console.warn('[Live] 订阅出错:', taskId, err)
      },
    }))

    ensureVisibilityHandler()
  }

  /** 任务级别的节流刷新 */
  const taskFlushTimers = new Map<string, ReturnType<typeof setTimeout>>()
  function taskFlushState(ts: TaskStreamState, immediate: boolean) {
    const taskId = [...taskStreamStates.entries()].find(([_, v]) => v === ts)?.[0]
    if (!taskId) return
    const doFlush = () => {
      taskFlushTimers.delete(taskId)
      if (ts.streamingText !== ts._textRaw) ts.streamingText = ts._textRaw
      if (ts.agentEvents.length !== ts._eventsRaw.length) ts.agentEvents = ts._eventsRaw.slice()
    }
    if (immediate) {
      const t = taskFlushTimers.get(taskId)
      if (t) clearTimeout(t)
      doFlush()
      return
    }
    if (taskFlushTimers.has(taskId)) return
    taskFlushTimers.set(taskId, setTimeout(doFlush, STREAM_FLUSH_INTERVAL))
  }

  /**
   * 回退方案：按 sessionID 订阅任务实时事件（用于无法确定 taskID 的场景）。
   * 注意：多任务并行时应优先使用 attachLiveTaskByTaskId。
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
        const step: AgentStepEvent = {
          type: event.type as any,
          round: event.round,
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
          scrollToBottom()
          return
        }
        agentEventsRaw.push(step)
        scheduleStreamFlush()
        scrollToBottom()
      },
      onDone: async () => {
        if (currentSessionId.value !== targetSessionId) return
        console.log('[Live] 任务完成，刷新历史')
        stopPolling()
        await loadHistory()
        await loadUserMessages()
        await loadSelectedSteps()
        scrollToBottom()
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
        const msgs = session.messages
        const lastMsg = msgs[msgs.length - 1]
        // 完成判定必须基于 done / final_text 事件。
        // 不能用 content 非空判断：流式过程中后端会持续写入助手消息内容，
        // 会导致任务还在运行时就被判定为完成、停止轮询，页面从此不再刷新。
        const lastSummary = session.logSummary?.[lastMsg.id]
        if (
          lastMsg.role === 'assistant' &&
          (lastSummary?.hasDone || lastSummary?.hasFinalText || lastSummary?.hasStopped)
        ) {
          console.log('[Polling] 检测到任务完成')
          stopPolling()
          await loadHistory()
          await loadUserMessages()
          await loadSelectedSteps()
          scrollToBottom()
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

  // 记录已保存的消息数量，用于增量保存
  let savedMessagesCount = 0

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

    // 如有未保存的消息（非流式场景），先保存
    if (!streaming.value && messages.value.length > savedMessagesCount) {
      await saveHistory(true)
    }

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
    savedMessagesCount = 0
    clearMdCache()

    await loadHistory()
    await loadUserMessages()
    await loadMessageQueue()
    // 切换会话：同样先加载最新一条用户输入的步骤历史，再重建 SSE 连接
    if (selectedUserIndex.value === null && userMessages.value.length > 0) {
      selectedUserIndex.value = 0
    }
    await loadSelectedSteps()
    if (pendingIncompleteTask.value) {
      pendingIncompleteTask.value = false
      // 为所有运行中的任务建立 SSE 订阅（多任务并行）
      const activeRunningTasks = runningTasks.value.filter(t => t.state === 'running')
      if (activeRunningTasks.length > 0) {
        for (const rt of activeRunningTasks) {
          if (!taskToUserMsgId.has(rt.taskId)) {
            const uid = allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id
            if (uid) {
              taskToUserMsgId.set(rt.taskId, uid)
              const ts = createEmptyTaskState(uid)
              ts.streaming = false
              taskStreamStates.set(rt.taskId, ts)
            }
          }
          attachLiveTaskByTaskId(rt.taskId)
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
          savedMessagesCount = 0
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
          } else {
            const keepIdx = prevSelectedId
              ? allUserMessages.value.findIndex((m) => m.id === prevSelectedId)
              : -1
            selectedUserIndex.value = keepIdx >= 0 ? keepIdx : 0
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
      userIdx = displayMessages.value.findIndex(
        (m) => m.role === 'user' && m.content === selectedUser.content
      )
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
    if (selectedUserIndex.value !== index) resetRowHeights()

    // ── 1. 取消当前 SSE 订阅，保存活跃任务状态 ──
    // 多任务模式下不关闭所有订阅，仅保存当前活跃任务状态
    if (activeTaskId.value) {
      saveActiveTaskState()
    }

    selectedUserIndex.value = index
    scrollToBottom()

    // ── 2. 检查选中的用户输入是否对应一个正在运行的任务 ──
    const selectedItem = userMessages.value[index]
    let targetTaskId = ''
    if (selectedItem) {
      for (const [taskId, ts] of taskStreamStates) {
        if (ts.streaming && ts.userMessageId === selectedItem.id) {
          targetTaskId = taskId
          break
        }
      }
    }

    if (targetTaskId) {
      // ── 3a. 切换到运行中的任务：先恢复状态 + 加载历史，再重新订阅 SSE ──
      restoreTaskState(targetTaskId)
      await loadSelectedSteps()
      // 历史加载完毕，重新建立 SSE 订阅（服务端会回放已有事件，onOpen 清空缓冲后重新接收）
      attachLiveTaskByTaskId(targetTaskId)
    } else {
      // ── 3b. 切换到非运行中的任务：清空流式 UI + 加载历史 ──
      streaming.value = false
      streamingText.value = ''
      agentEvents.value = []
      activeToolCalls.value = []
      activeTaskId.value = ''
      currentTaskId.value = ''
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

  async function loadUserMessages() {
    historyLoading.value = true
    try {
      const session = await api.getHistory(currentSessionId.value)
      if (session && session.messages) {
        allUserMessages.value = session.messages
          .filter((m: any) => m.role === 'user')
          .map((m: any) => {
            const nextAssistant = session.messages.find(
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
      historyLoading.value = false
    }
  }

  async function handleNewChat() {
    if (!streaming.value && messages.value.length > savedMessagesCount) {
      await saveHistory(true)
    }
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
    savedMessagesCount = 0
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

  function formatTime(timeStr: string): string {
    if (!timeStr) return ''
    const date = new Date(timeStr)
    const now = new Date()
    const diff = now.getTime() - date.getTime()
    if (diff < 24 * 60 * 60 * 1000) {
      return date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
    }
    if (diff < 2 * 24 * 60 * 60 * 1000) return '昨天'
    if (diff < 7 * 24 * 60 * 60 * 1000) {
      return `${Math.floor(diff / (24 * 60 * 60 * 1000))}天前`
    }
    return date.toLocaleDateString('zh-CN', { month: '2-digit', day: '2-digit' })
  }

  let saveTimer: ReturnType<typeof setTimeout> | null = null

  /** 增量保存：只发送上次保存后新增的消息，大幅减少网络传输 */
  function saveHistory(immediate = false): Promise<void> {
    const doSave = async () => {
      try {
        const newMessages = messages.value.slice(savedMessagesCount)
        const newDisplay = displayMessages.value.slice(savedMessagesCount)
        if (newMessages.length === 0 && newDisplay.length === 0) {
          // 无新增消息，只刷新列表
          await loadUserMessages()
          await loadSessionList()
          return
        }
        await api.saveHistory(currentSessionId.value, newMessages, newDisplay)
        savedMessagesCount = messages.value.length
        await loadUserMessages()
        await loadSessionList()
      } catch (e: any) {
        console.error('[History] ✗ 保存失败:', e.message, e.response?.data)
      }
    }
    if (immediate) {
      if (saveTimer) {
        clearTimeout(saveTimer)
        saveTimer = null
      }
      return doSave()
    } else {
      if (saveTimer) clearTimeout(saveTimer)
      saveTimer = setTimeout(doSave, 1000)
      return Promise.resolve()
    }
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
        savedMessagesCount = messages.value.length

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

        // 修复中间部分的孤立用户消息（非末尾，属于历史异常）
        for (let i = 0; i < displayMessages.value.length - 1; i++) {
          const curr = displayMessages.value[i]
          const next = displayMessages.value[i + 1]
          if (curr.role === 'user' && next?.role === 'user') {
            const errMsg = '⚠️ **请求失败**: 历史消息丢失，请重新提问'
            displayMessages.value.splice(i + 1, 0, { role: 'assistant', content: errMsg })
            messages.value.splice(i + 1, 0, { role: 'assistant', content: errMsg })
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
      return { '(参数过长已截断)': raw.slice(0, 200) + (raw.length > 200 ? '…' : '') }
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
    new Map<number, { events: AgentStepEvent[]; loading: boolean; loaded: boolean }>()
  )

  /** 读取某条消息的执行日志明细（供模板渲染） */
  function getMessageLogs(messageId?: number) {
    if (messageId == null) return undefined
    return messageLogs.get(messageId)
  }

  async function loadMessageLogs(messageId: number) {
    // 负数 id 是运行中任务的占位助手消息，实时步骤由 SSE 写入，不请求后端历史日志
    if (messageId < 0) return
    const existing = messageLogs.get(messageId)
    if (existing?.loaded || existing?.loading) return

    // 保留旧事件可见（避免加载期间 UI 闪烁），API 返回后再替换
    const oldEvents = existing?.events || []
    messageLogs.set(messageId, { events: oldEvents, loading: true, loaded: false })
    try {
      const logs = await api.getMessageLogs(currentSessionId.value, messageId)
      const finalTextLog = logs.find((l: any) => l.eventType === 'final_text')
      if (finalTextLog?.content) {
        const target = displayMessages.value.find((m) => m.id === messageId)
        if (target && !target.content) target.content = finalTextLog.content
      }
      const events: AgentStepEvent[] = logs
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
      messageLogs.set(messageId, { events, loading: false, loaded: true })
    } catch (e) {
      console.error('[History] 加载执行日志失败:', e)
      messageLogs.set(messageId, { events: [], loading: false, loaded: true })
      message.error('加载推理过程失败')
    }
  }

  /** loadHistory 检测到的「后端任务仍在运行」标志，由调用方在加载完步骤历史后再重建 SSE */
  const pendingIncompleteTask = ref(false)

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
    // 负数 id 是「运行中任务尚未落库」的占位助手消息，实时步骤由 SSE 直接写入 messageLogs，
    // 不需要也不应该向后端请求历史日志。
    if (assistantId < 0) return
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

  /** 执行实际的流式发送（内部使用，由 handleSend 和 processQueue 调用） */
  async function doSend(text: string, files: File[]) {
    // 若上一条是失败提示且与本次输入相同，先移除，避免重复提问
    const lastDisplay = displayMessages.value[displayMessages.value.length - 1]
    if (lastDisplay?.role === 'assistant' && lastDisplay.content?.startsWith('⚠️')) {
      const prevDisplay = displayMessages.value[displayMessages.value.length - 2]
      if (prevDisplay?.role === 'user' && prevDisplay.content === text) {
        displayMessages.value.splice(-2, 2)
        messages.value.splice(-2, 2)
      }
    }

    const now = new Date().toISOString()
    allUserMessages.value.unshift({
      id: Date.now(),
      content: text,
      createdAt: now,
      hasExecution: false,
      assistantMessageId: undefined,
    })
    selectedUserIndex.value = 0

    const userDisplay: DisplayMessage = {
      role: 'user',
      content: text,
      attachments: files.map((f) => ({
        name: f.name,
        type: f.type.startsWith('image/') ? 'image' : 'file',
      })),
    }
    displayMessages.value.push(userDisplay)
    messages.value.push({ role: 'user', content: text })

    await saveHistory(true)

    const userMsgId = allUserMessages.value[0]?.id ?? Date.now()
    initialSseAborted = false

    // 初始流式状态设置（等 onTaskInfo 返回 taskID 后再完善）
    streaming.value = true
    streamingSessionId = sessionId
    streamingText.value = ''
    retrievalInfo.value = null
    activeToolCalls.value = []
    agentEvents.value = []
    resetStreamBuffers()
    setLiteMarkdownMode(true)
    scrollToBottom()

    try {
      streamController = await api.chatStream({
        messages: [{ role: 'user' as const, content: text }],
        files: files.length > 0 ? files : undefined,
        ...getApiParams(),
        useKnowledge: useKnowledge.value,
        useMCP: useMCP.value,
        sessionId,
        onTaskInfo: (info) => {
          if (info.taskId) {
            // 设置按任务隔离的流式状态
            setupTaskForStreaming(info.taskId, userMsgId)
            // 切换到按 taskID 订阅，中止初始 SSE（避免多任务事件混合）
            initialSseAborted = true
            if (streamController) {
              streamController.abort()
              streamController = null
            }
            attachLiveTaskByTaskId(info.taskId)
          }
        },
        onTaskQueued: (info) => {
          // 后端评估为同项目任务，已排队
          message.warning(info.message || '任务已排队')
          // 添加到前端队列（用于 UI 展示）
          messageQueue.value.push({
            text,
            files,
            taskId: currentTaskId.value || undefined,
            evaluation: info.reason,
          })
          // 清理流状态（后端已关闭 SSE 连接）
          streaming.value = false
          streamingSessionId = null
          streamingText.value = ''
          resetStreamBuffers()
          streamController = null
          // 移除刚添加的用户消息（因为还没开始执行）
          if (displayMessages.value.length > 0) {
            const last = displayMessages.value[displayMessages.value.length - 1]
            if (last.role === 'user' && last.content === text) {
              displayMessages.value.pop()
              messages.value.pop()
            }
          }
          // 移除 allUserMessages 中刚添加的条目
          if (allUserMessages.value.length > 0 && allUserMessages.value[0].content === text) {
            allUserMessages.value.shift()
          }
          // 刷新任务列表（后端已加入队列）
          loadRunningTasks()
        },
        onText: (chunk: string) => {
          if (initialSseAborted) return  // 初始 SSE 已让位给按任务订阅
          streamingTextRaw += chunk
          scheduleStreamFlush()
          scrollToBottom()
        },
        onRetrieval: (info) => {
          if (initialSseAborted) return
          retrievalInfo.value = info
        },
        onTool: (event) => {
          if (initialSseAborted) return
          if (event.type === 'call') {
            activeToolCalls.value.push({ tool: event.tool, status: 'calling', args: event.args })
          } else if (event.type === 'result') {
            const tc = activeToolCalls.value.find(
              (t) => t.tool === event.tool && t.status === 'calling'
            )
            if (tc) {
              tc.status = 'done'
              tc.result = event.result
            }
          } else if (event.type === 'error') {
            const tc = activeToolCalls.value.find(
              (t) => t.tool === event.tool && t.status === 'calling'
            )
            if (tc) {
              tc.status = 'error'
              tc.error = event.error
            }
          }
          scrollToBottom()
        },
        onAgent: (event) => {
          if (initialSseAborted) return  // 初始 SSE 已让位，事件由按任务订阅处理
          if (streamingSessionId !== sessionId) return
          if (event.type === 'final_text') return
          agentEventsRaw.push({
            type: event.type as any,
            round: event.round,
            content: event.content,
            tool: event.tool,
            args: event.args,
            result: event.result,
            error: event.error,
            description: (event as any).description,
          })
          scheduleStreamFlush()
          scrollToBottom()
        },
        onDone: async () => {
          if (initialSseAborted) return  // 初始 SSE 已让位
          if (streamingSessionId !== sessionId) return
          if (!streaming.value) return
          scheduleStreamFlush(true)
          // 清理按任务状态
          const completedTaskId = activeTaskId.value || currentTaskId.value
          if (completedTaskId) {
            const ts = taskStreamStates.get(completedTaskId)
            if (ts) {
              ts.streaming = false
              ts._textRaw = streamingTextRaw
              taskFlushState(ts, true)
            }
            taskStreamStates.delete(completedTaskId)
            taskToUserMsgId.delete(completedTaskId)
            runningTasks.value = runningTasks.value.filter(t => t.taskId !== completedTaskId)
          }
          activeTaskId.value = ''
          streamingSessionId = null
          streaming.value = false
          currentTaskId.value = ''
          setLiteMarkdownMode(false)
          streamingText.value = ''
          activeToolCalls.value = []
          agentEvents.value = []
          resetStreamBuffers()
          streamController = null
          await loadHistory()
          await loadUserMessages()
          await loadSelectedSteps()
          await loadRunningTasks()
          scrollToBottom()
          processQueue()
        },
        onError: (err: string) => {
          if (initialSseAborted) return  // 初始 SSE 已让位
          if (streamingSessionId !== sessionId) return
          message.error(`AI 回复失败: ${err}`)
          scheduleStreamFlush(true)
          const partial = streamingTextRaw
          const errorContent = partial ? partial + '\n\n⚠️ [回复中断]' : `⚠️ **请求失败**: ${err}`
          displayMessages.value.push({
            role: 'assistant',
            content: errorContent,
            agentEvents: agentEventsRaw.length > 0 ? agentEventsRaw.slice() : undefined,
          })
          messages.value.push({ role: 'assistant', content: errorContent })
          saveHistory(true)
          const failedTaskId = activeTaskId.value || currentTaskId.value
          if (failedTaskId) {
            taskStreamStates.delete(failedTaskId)
            taskToUserMsgId.delete(failedTaskId)
            runningTasks.value = runningTasks.value.filter(t => t.taskId !== failedTaskId)
          }
          activeTaskId.value = ''
          streamingSessionId = null
          streaming.value = false
          currentTaskId.value = ''
          setLiteMarkdownMode(false)
          streamingText.value = ''
          resetStreamBuffers()
          streamController = null
          scrollToBottom()
          loadRunningTasks()
          processQueue()
        },
      })
    } catch (e: any) {
      message.error(e.message || '发送失败')
      streaming.value = false
    }
  }

  function handleKeyDown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      handleSend()
    }
  }

  /** 处理消息队列：流式完成后自动取出下一条发送 */
  function processQueue() {
    if (streaming.value || messageQueue.value.length === 0) return
    const next = messageQueue.value.shift()!
    // 从数据库删除已取出的队列条目
    if (next.id != null) {
      api.deleteMessageQueueItem(next.id).catch((e: any) => {
        console.warn('[Queue] 删除队列条目失败:', e)
      })
    }
    doSend(next.text, next.files)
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
    savedMessagesCount = 0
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
    // 停止当前活跃任务（按 taskID 停止）
    const stopTaskId = activeTaskId.value || currentTaskId.value
    const stopPromise = stopTaskId
      ? api.stopTask(stopTaskId).catch((e) => {
          console.warn('[Stop] 停止任务失败:', e)
        })
      : api.stopChat(currentSessionId.value).catch((e) => {
          console.warn('[Stop] 停止后台任务失败:', e)
        })
    // 仅停止当前活跃任务的 SSE 订阅，不影响其他并行任务
    if (stopTaskId) {
      unsubscribeLive(stopTaskId)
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
      saveHistory(true)
    }
    // 清理活跃任务的按任务状态
    if (stopTaskId) {
      cleanupTaskState(stopTaskId, true)
    }
    activeTaskId.value = ''
    streaming.value = false
    setLiteMarkdownMode(false)
    streamingText.value = ''
    activeToolCalls.value = []
    agentEvents.value = []
    retrievalInfo.value = null
    resetStreamBuffers()
    scrollToBottom()
    message.info('已中断执行')
    clearMessageQueueLocalAndDb()
    // 等待后端停止完成后再刷新历史（确保 stopped 状态已写入数据库）
    stopPromise.then(() => {
      loadHistory().then(() => loadUserMessages())
    })
  }

  /**
   * 按用户消息 id 查找对应的 taskId，停止该特定任务。
   * 用于侧边栏每个运行中任务独立的停止按钮。
   */
  function handleStopTaskByUserMessage(item: UserMessageItem) {
    // 查找该用户消息对应的 taskId
    let targetTaskId = ''
    for (const [taskId, ts] of taskStreamStates) {
      if (ts.userMessageId === item.id) {
        targetTaskId = taskId
        break
      }
    }
    if (!targetTaskId) {
      for (const [taskId, uid] of taskToUserMsgId) {
        if (uid === item.id) {
          targetTaskId = taskId
          break
        }
      }
    }
    if (!targetTaskId) {
      // 找不到 taskID，回退到通用停止
      handleStopStreaming()
      return
    }

    const isActive = activeTaskId.value === targetTaskId

    // 停止后端任务（等待完成以确保 stopped 状态已写入数据库）
    const stopPromise = api.stopTask(targetTaskId).catch((e) => {
      console.warn('[Stop] 停止任务失败:', e)
    })

    if (isActive) {
      // 停止的是当前活跃任务：需要清理流式 UI
      if (streamController) {
        streamController.abort()
        streamController = null
      }
      // 仅关闭该任务的 SSE 订阅，不影响其他活跃任务
      unsubscribeLive(targetTaskId)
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
        saveHistory(true)
      }
      activeTaskId.value = ''
      streaming.value = false
      setLiteMarkdownMode(false)
      streamingText.value = ''
      activeToolCalls.value = []
      agentEvents.value = []
      retrievalInfo.value = null
      resetStreamBuffers()
      clearMessageQueueLocalAndDb()
    }

    // 清理该任务的按任务状态
    cleanupTaskState(targetTaskId, false)
    scrollToBottom()
    message.info('已中断执行')

    // 等待后端停止完成后再刷新历史（确保 stopped 状态已写入数据库）
    stopPromise.then(() => {
      loadHistory().then(() => loadUserMessages())
    })
  }

  /** 清理指定 taskID 的按任务状态 */
  function cleanupTaskState(taskId: string, isFullReset: boolean) {
    unsubscribeLive(taskId)
    taskStreamStates.delete(taskId)
    taskToUserMsgId.delete(taskId)
    runningTasks.value = runningTasks.value.filter(t => t.taskId !== taskId)
    if (isFullReset) {
      taskToAssistantMsgId.delete(taskId)
    }
  }

  // ====== 工具函数 ======
  function formatAgentArgs(args: Record<string, unknown>): string {
    const entries = Object.entries(args)
    if (entries.length === 0) return ''
    return entries
      .map(([k, v]) => {
        const val = typeof v === 'string' ? (v.length > 40 ? v.slice(0, 40) + '…' : v) : JSON.stringify(v)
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
    if (pendingIncompleteTask.value) {
      pendingIncompleteTask.value = false
      // 为所有运行中的任务建立 SSE 订阅（多任务并行）
      const activeRunningTasks = runningTasks.value.filter(t => t.state === 'running')
      if (activeRunningTasks.length > 0) {
        for (const rt of activeRunningTasks) {
          // 确保 taskToUserMsgId 和 taskStreamStates 已初始化
          if (!taskToUserMsgId.has(rt.taskId)) {
            const uid = allUserMessages.value.find(m => !m.hasExecution && !m.hasStopped)?.id
            if (uid) {
              taskToUserMsgId.set(rt.taskId, uid)
              const ts = createEmptyTaskState(uid)
              ts.streaming = false  // 刷新后重连，由 attachLiveTaskByTaskId 设为 true
              taskStreamStates.set(rt.taskId, ts)
            }
          }
          attachLiveTaskByTaskId(rt.taskId)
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
    if (saveTimer) {
      clearTimeout(saveTimer)
      saveTimer = null
    }
    for (const [, close] of liveSubs) close()
    liveSubs.clear()
    removeVisibilityHandler()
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
    currentTaskId,
    runningTasks,
    taskStreamStates,
    activeTaskId,
    loadSessionList,
    handleSessionChange,
    handleDeleteSession,
    handleDeleteUserMessage,
    handleNewChat,
    formatTime,
    saveHistory,
    loadHistory,
    loadMessageLogs,
    loadSelectedSteps,
    getMessageLogs,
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
