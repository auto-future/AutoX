<template>
  <div class="chat-main">
    <div class="chat-messages" :ref="setMessagesRef" @click="handleLinkClick">
      <!-- 欢迎消息 -->
      <div v-if="filteredDisplayMessages.length === 0 && !streaming" class="welcome-message">
        <RobotOutlined style="font-size: 48px; color: #1890ff; margin-bottom: 16px" />
        <h2>你好，我是 AutoX</h2>
        <p style="color: #666; max-width: 500px; text-align: center">
          我可以帮你分析代码、解释配置文件、排查问题、提供优化建议。支持上传文件和图片进行分析。
        </p>
        <div class="quick-actions">
          <a-button @click="emit('quick-ask', '帮我分析当前工程的目录结构')">分析工程结构</a-button>
          <a-button @click="emit('quick-ask', '列出工程中的核心模块及其职责')">核心模块梳理</a-button>
          <a-button @click="emit('quick-ask', '帮我检查配置文件中的潜在问题')">配置检查</a-button>
          <a-button @click="emit('quick-ask', '概述工程的架构设计')">架构概述</a-button>
        </div>
      </div>

      <!-- 选中的用户消息和执行步骤：一个用户输入对应一个助手的全部详细步骤，居中展示 -->
      <div v-for="(msg, idx) in filteredDisplayMessages" :key="msg.id ?? `idx-${idx}`" :class="['message-row', msg.role]">
        <div class="message-content">
          <!-- 附件标签 -->
          <div v-if="msg.attachments && msg.attachments.length > 0" class="msg-attachments">
            <a-tag v-for="(att, ai) in msg.attachments" :key="ai" :color="att.type === 'image' ? 'purple' : 'blue'">
              {{ att.type === 'image' ? '🖼️' : '📄' }} {{ att.name }}
            </a-tag>
          </div>
          <!-- 历史智能体执行步骤：明细按需加载，独立 Map 存储，不受消息对象重建影响。
               历史任务（已完成）默认折叠全部步骤，只突出展示 finish_task 的最终结果。 -->
          <template v-if="!isActiveStreaming(msg)">
            <!-- 有执行步骤时：折叠条 + （折叠态只显示 finish_task / 展开态显示全部） -->
            <div v-if="getHistoryEvents(msg).total > 0" class="agent-reasoning">
              <!-- 折叠/展开控制条 -->
              <div
                class="history-steps-bar"
                :class="{ collapsed: getHistoryEvents(msg).collapsed }"
                @click="toggleHistoryCollapse(getHistoryEvents(msg).key)"
              >
                <span class="history-steps-bar-label">
                  <ClockCircleOutlined class="history-steps-bar-ico" />
                  执行步骤 · {{ getHistoryEvents(msg).total }}
                </span>
                <button type="button" class="history-steps-bar-btn">
                  <template v-if="getHistoryEvents(msg).collapsed">展开步骤<DownOutlined class="btn-ico" /></template>
                  <template v-else>收起步骤<UpOutlined class="btn-ico" /></template>
                </button>
              </div>
              <!-- 展开态：显示全部步骤 -->
              <div v-if="!getHistoryEvents(msg).collapsed" class="agent-event-list">
                <div v-for="(ev, ei) in getHistoryEvents(msg).merged" :key="ei" class="agent-event-row">
                  <AgentEventItem
                    :ev="ev"
                    :event-key="`h-${msg.id ?? idx}-${ei}`"
                    :render-markdown="renderMarkdown"
                    :format-args="formatAgentArgs"
                    :is-expanded="isEventExpanded"
                    :toggle-expand="toggleEventExpand"
                  />
                </div>
              </div>
              <!-- 折叠态：只突出显示 finish_task 结果 -->
              <div v-else class="agent-event-list">
                <div v-for="(ev, ei) in getHistoryEvents(msg).finish" :key="ei" class="agent-event-row">
                  <AgentEventItem
                    :ev="ev"
                    :event-key="`h-${msg.id ?? idx}-f-${ei}`"
                    :render-markdown="renderMarkdown"
                    :format-args="formatAgentArgs"
                    :is-expanded="isEventExpanded"
                    :toggle-expand="toggleEventExpand"
                    :default-expand-result="true"
                  />
                </div>
                <div v-if="getHistoryEvents(msg).finish.length === 0" class="agent-reasoning-collapsed">
                  <span class="no-logs-hint">共 {{ getHistoryEvents(msg).total }} 个执行步骤，点击「展开步骤」查看</span>
                </div>
              </div>
            </div>
            <!-- 无执行记录 -->
            <div v-else-if="getMessageLogs(msg.id)?.loaded" class="agent-reasoning-collapsed">
              <span class="no-logs-hint">（无执行记录）</span>
            </div>
          </template>
          <!-- Markdown 渲染 -->
          <div class="msg-text" v-html="renderMarkdown(msg.content)" />
        </div>
      </div>

      <!-- 正在输入指示器 -->
      <div v-if="streaming" class="message-row assistant">
        <div class="message-content">
          <!-- 智能体执行步骤（全部直接渲染，不做懒加载）。
               仅当当前展示的就是活跃流式任务（或尚无助手消息）时才渲染，
               否则历史区的消息本身已经在渲染步骤，会出现两份。 -->
          <div v-if="agentEvents.length > 0 && showLivePanel" class="agent-reasoning">
            <div class="agent-event-list">
              <div v-for="(ev, ei) in mergedLiveEvents" :key="ei" class="agent-event-row">
                <AgentEventItem
                  :ev="ev"
                  :event-key="`live-${ei}`"
                  :render-markdown="renderMarkdown"
                  :format-args="formatAgentArgs"
                  :is-expanded="isEventExpanded"
                  :toggle-expand="toggleEventExpand"
                />
              </div>
            </div>
          </div>
          <!-- 兼容旧工具调用 -->
          <div v-if="activeToolCalls.length > 0 && agentEvents.length === 0" class="tool-calls">
            <div v-for="(tc, i) in activeToolCalls" :key="i" class="tool-call-item">
              <span class="tool-icon">🔧</span>
              <span class="tool-name">{{ tc.tool }}</span>
              <span v-if="tc.status === 'calling'" class="tool-status calling">调用中...</span>
              <span v-else-if="tc.status === 'done'" class="tool-status done">✓ 完成</span>
              <span v-else-if="tc.status === 'error'" class="tool-status error">✗ 失败</span>
            </div>
          </div>
          <!-- 流式正文：stable 部分（已定型，v-memo 保护不重建）+ tail 部分（每帧只重建这一小块） -->
          <div class="msg-text">
            <template v-if="streamParts.stable">
              <div v-memo="[streamParts.stable]" v-html="streamParts.stable" />
            </template>
            <div v-html="streamParts.tail" />
          </div>
          <span v-if="!streamingText" class="typing-cursor">|</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ClockCircleOutlined, DownOutlined, UpOutlined, RobotOutlined } from '@ant-design/icons-vue'
import AgentEventItem from '@/components/AgentEventItem.vue'
import type { AgentStepEvent, DisplayMessage, ToolCallDisplay } from '@/types/chat'

const props = defineProps<{
  filteredDisplayMessages: DisplayMessage[]
  streaming: boolean
  agentEvents: AgentStepEvent[]
  activeToolCalls: ToolCallDisplay[]
  streamParts: { stable: string; tail: string; truncated: boolean }
  streamingText: string
  renderMarkdown: (text: string) => string
  formatAgentArgs: (args: Record<string, unknown>) => string
  isEventExpanded: (key: string) => boolean
  toggleEventExpand: (key: string) => void
  loadMessageLogs: (messageId: number) => void
  getMessageLogs: (messageId?: number) =>
    | { events: AgentStepEvent[]; loading: boolean; loaded: boolean }
    | undefined

  messagesRef: HTMLElement | undefined
}>()

const emit = defineEmits<{
  (e: 'stop'): void
  (e: 'quick-ask', text: string): void
  (e: 'messages-ref', el: HTMLElement | null): void
}>()

/** 把内部 DOM 元素回传给父组件（父组件 scrollToBottom 依赖它） */
function setMessagesRef(el: any) {
  emit('messages-ref', el || null)
}

/**
 * 事件委托：拦截消息区内的超链接点击。
 * 桌面端（Wails WebView2）下通过后端 API 在系统默认浏览器中打开，
 * 避免链接在 WebView2 内部导航导致应用页面被替换。
 *
 * 注：前端页面加载自 http://127.0.0.1:port 而非 Wails AssetServer，
 * 拿不到 Wails 注入的 window.runtime.BrowserOpenURL，
 * 因此通过 /api/desktop/window/open-browser 中转。
 */
function handleLinkClick(e: MouseEvent) {
  // 向上查找最近的 <a> 元素（点击的可能是 <a> 内的子元素如 <code>、<strong>）
  let anchor: HTMLAnchorElement | null = null
  let el: HTMLElement | null = e.target as HTMLElement
  while (el && el !== e.currentTarget) {
    if (el.tagName === 'A') {
      anchor = el as HTMLAnchorElement
      break
    }
    el = el.parentElement
  }
  if (!anchor) return

  const href = anchor.href || ''
  // 只拦截 http/https 协议（忽略 mailto:、tel:、javascript:、锚点 # 等）
  if (!/^https?:\/\//i.test(href)) return

  // 桌面端：通过后端 API 在系统浏览器中打开
  if ((window as any).__ACM_DESKTOP__) {
    e.preventDefault()
    fetch('/api/desktop/window/open-browser', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ url: href }),
    }).catch(() => {})
  }
}

/** 系统类 observation 的 tool 名（这些不是工具执行结果，按普通文本行展示） */
const SYSTEM_OBS_TOOLS = new Set([
  'stop',
  'context_archive',
  'context_truncate',
  'empty_response',
  'format_correction',
  'no_step',
])

function isSystemObservation(tool?: string): boolean {
  if (!tool) return true
  if (SYSTEM_OBS_TOOLS.has(tool)) return true
  if (tool.startsWith('mailbox:')) return true
  return false
}

/**
 * 合并事件：把工具类 observation 的结果并入前一条 action 卡片，
 * 系统类 observation 转为 plain 普通文本行，think 的 observation 直接丢弃。
 * 这样「工具调用 + 结果」是一张卡片，非工具结果按行展示普通文本。
 */
function mergeEvents(events: AgentStepEvent[]): AgentStepEvent[] {
  const out: AgentStepEvent[] = []
  for (const ev of events) {
    // tool_result 是后端为「结构化识别 / searchMemory 检索」生成的步骤，
    // 其信息已由 observation 的原始结果并入 action 卡片统一展示，
    // 前端不再单独渲染，避免步骤区出现多余的「工具结果」横条。
    if (ev.type === 'tool_result') continue
    if (ev.type === 'observation') {
      const tool = ev.tool || ''
      // think 的 observation（“思考已记录”）无展示价值，丢弃
      if (tool === 'think') continue
      // 系统类通知：转普通文本行
      if (isSystemObservation(tool)) {
        const text = (ev.result || '').trim()
        if (text) {
          out.push({ type: 'plain' as any, round: ev.round, content: text })
        }
        continue
      }
      // 工具类结果：并入最近一条同 tool 的 action
      let merged = false
      for (let i = out.length - 1; i >= 0; i--) {
        const prev = out[i]
        if (prev.type === 'action' && prev.tool === tool) {
          out[i] = { ...prev, result: ev.result }
          merged = true
          break
        }
      }
      if (!merged) {
        // 找不到对应 action（如历史数据缺失），退化为普通文本行
        const text = (ev.result || '').trim()
        if (text) {
          out.push({ type: 'plain' as any, round: ev.round, content: text })
        }
      }
      continue
    }
    // think 事件若内容为空（trim 后）则丢弃，避免渲染出空白思考卡片
    if (ev.type === 'think' && !(ev.content || '').trim()) continue
    out.push(ev)
  }
  return out
}

/** 判断事件是否为 finish_task（任务的最终结果） */
function isFinishTask(ev: AgentStepEvent): boolean {
  if (ev.type !== 'action') return false
  const tool = ev.tool || ''
  return tool === 'finish_task' || tool === 'finish'
}

// ====== 历史任务步骤折叠状态 ======
// 历史（已完成）任务默认折叠全部执行步骤，只突出显示 finish_task 的最终结果。
// key 使用消息 id（`h-${msg.id}`），未显式记录即视为折叠（默认折叠）。
const historyCollapsed = ref<Record<string, boolean>>({})
function isHistoryCollapsed(key: string): boolean {
  // 默认折叠：只有用户显式展开过（记录为 false）才视为展开
  return historyCollapsed.value[key] !== false
}
function toggleHistoryCollapse(key: string) {
  historyCollapsed.value[key] = !isHistoryCollapsed(key)
}

/**
 * 计算单条历史消息的步骤展示数据：
 *  - merged: 合并后的全部事件（展开态渲染用）
 *  - finish: finish_task 事件（折叠态突出展示用）
 *  - total: 步骤总数
 *  - key: 折叠状态 key
 *  - collapsed: 是否处于折叠态
 * 数据源优先取 msg.agentEvents（内存态），否则取 getMessageLogs 的 events（已加载历史）。
 */
function getHistoryEvents(msg: DisplayMessage) {
  const src = msg.agentEvents && msg.agentEvents.length > 0
    ? msg.agentEvents
    : (props.getMessageLogs(msg.id)?.events || [])
  const merged = mergeEvents(src)
  const key = `h-${msg.id ?? 'anon'}`
  const collapsed = isHistoryCollapsed(key)
  return {
    merged,
    finish: merged.filter(isFinishTask),
    total: merged.length,
    key,
    collapsed,
  }
}


/** 实时事件合并结果（缓存，避免每帧重算） */
const mergedLiveEvents = computed(() => mergeEvents(props.agentEvents))

const activeStreamMessageId = computed(() => {
  for (const ev of props.agentEvents) {
    if (ev.messageId != null && ev.messageId > 0) return ev.messageId
  }
  return undefined
})

/** 该消息是否正处于「正在运行的步骤区」接管展示（避免上下两份同样的步骤列表） */
function isActiveStreaming(msg: { id?: number | null }): boolean {
  return props.streaming && msg.id != null && msg.id > 0 && msg.id === activeStreamMessageId.value
}

/**
 * 是否允许渲染「正在输入」实时步骤区（仅控制步骤列表，流式正文不受影响）。
 *
 * 重复展示的根因：流式区之前只看 streaming 标志，不看「当前选中的消息是不是
 * 正在运行的那个任务」。于是：
 *   1. 用户选中一条历史消息时，只要后台还有任务在跑（streaming=true），
 *      历史区会渲染该历史消息的步骤，流式区又渲染一遍活跃任务的步骤 → 两份；
 *   2. 首个提问的占位助手消息 id 为负，isActiveStreaming 的 `msg.id > 0` 不成立，
 *      历史区（messageLogs 负 id 桶）照样渲染，流式区又渲染一份 → 两份。
 *
 * 现在收口：只有「当前选中的过滤结果中没有助手消息」（首条提问、助手消息尚未
 * 插入）或「其中的助手消息正是活跃流式任务」时，才由流式区接管渲染；
 * 其它情况说明历史区已经在展示当前任务的步骤，流式区必须让位。
 */
const showLivePanel = computed(() => {
  if (!props.streaming) return false
  const assistants = props.filteredDisplayMessages.filter((m) => m.role === 'assistant')
  if (assistants.length === 0) return true
  return assistants.some((m) => isActiveStreaming(m))
})
</script>

<style scoped>
/* 主内容区 */
.chat-main {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  overflow: hidden;
}

.chat-messages {
  flex: 1;
  overflow-y: auto;
  padding: 16px 0;
  scroll-behavior: smooth;
  min-height: 0;
  /* 滚动条默认隐藏，鼠标悬浮时才显示 */
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}
.chat-messages:hover {
  scrollbar-color: rgba(0, 0, 0, 0.25) transparent;
}
.chat-messages::-webkit-scrollbar {
  width: 8px;
}
.chat-messages::-webkit-scrollbar-track {
  background: transparent;
}
.chat-messages::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 4px;
  border: 2px solid transparent;
  background-clip: content-box;
}
.chat-messages:hover::-webkit-scrollbar-thumb {
  background: rgba(0, 0, 0, 0.22);
  background-clip: content-box;
}
.chat-messages::-webkit-scrollbar-thumb:hover {
  background: rgba(0, 0, 0, 0.38);
  background-clip: content-box;
}

.welcome-message {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  gap: 8px;
}
.quick-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 16px;
  justify-content: center;
}

/* 消息行：不再有头像，一个用户输入对应一个助手的全部步骤，整体居中展示 */
.message-row {
  display: flex;
  flex-direction: column;
  padding: 8px 0;
  /* 居中容器：宽度撑满可用空间，但限制最大阅读宽度并水平居中 */
  width: 100%;
  max-width: 1180px;
  margin: 0 auto;
  box-sizing: border-box;
  padding-left: 24px;
  padding-right: 24px;
}
.message-row.user {
  align-items: flex-end;
}
.message-row.user .message-content {
  align-items: flex-end;
  /* 用户气泡保持按内容收缩，不撑满整行 */
  flex: 0 1 auto;
  width: auto;
  max-width: 100%;
}
.message-row.user .msg-text {
  background: #e6f7ff;
  border-radius: 16px 4px 16px 16px;
}
.message-row.assistant .msg-text {
  /* 底色由 #f6f8fa 提亮到 #fafbfc：原色偏灰，叠加浅色文字时整块发灰；
     提亮后与深色正文形成更清晰的对比，同时仍与用户蓝气泡区分 */
  background: #fafbfc;
  border: 1px solid #eef0f3;
  border-radius: 8px;
  max-width: 100%;
}

.message-content {
  display: flex;
  flex-direction: column;
  gap: 4px;
  /* 关键：内容区必须撑满整行（width:100%），否则流式接收时宽度由内容 shrink-to-fit 决定，
     内容还短时整块会收缩变窄；历史消息内容长所以看起来正常。 */
  flex: 1 1 auto;
  width: 100%;
  max-width: 100%;
  min-width: 0;
}

.msg-attachments {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 4px;
}

/* 流式超长文本截断提示 */
.stream-truncated-hint {
  margin-bottom: 8px;
  padding: 6px 10px;
  background: #fffbe6;
  border: 1px solid #ffe58f;
  border-radius: 6px;
  font-size: 12px;
  color: #ad6800;
}

.msg-text {
  padding: 12px 16px;
  font-size: 14px;
  line-height: 1.6;
  word-break: break-word;
  /* 显式指定正文颜色：不依赖继承。桌面端 WebView2 下若继承到 ant-design
     的次级灰（rgba(0,0,0,.45)），在 #f6f8fa 浅灰底上会发灰、看不清 */
  color: #1f2937;
}

.msg-text :deep(pre) {
  background: #1e1e2e;
  color: #cdd6f4;
  padding: 14px 16px;
  border-radius: 8px;
  overflow-x: auto;
  margin: 8px 0;
  font-size: 13px;
}
.msg-text :deep(code) {
  background: rgba(0, 0, 0, 0.06);
  padding: 2px 5px;
  border-radius: 3px;
  font-size: 13px;
}
.msg-text :deep(pre code) {
  background: none;
  padding: 0;
  font-size: 13px;
}

.msg-text :deep(h1),
.msg-text :deep(h2),
.msg-text :deep(h3),
.msg-text :deep(h4),
.msg-text :deep(h5),
.msg-text :deep(h6) {
  margin: 12px 0 6px;
  font-weight: 600;
}
.msg-text :deep(h1) {
  font-size: 20px;
}
.msg-text :deep(h2) {
  font-size: 17px;
}
.msg-text :deep(h3) {
  font-size: 15px;
}

.msg-text :deep(ul),
.msg-text :deep(ol) {
  padding-left: 24px;
  margin: 6px 0;
}
.msg-text :deep(li) {
  margin: 2px 0;
}

.msg-text :deep(table) {
  border-collapse: collapse;
  width: 100%;
  margin: 8px 0;
  font-size: 13px;
}
.msg-text :deep(th),
.msg-text :deep(td) {
  border: 1px solid #d9d9d9;
  padding: 6px 10px;
  text-align: left;
}
.msg-text :deep(th) {
  background: #fafafa;
  font-weight: 600;
}
.msg-text :deep(tr:nth-child(even)) {
  background: rgba(0, 0, 0, 0.02);
}

.msg-text :deep(blockquote) {
  border-left: 4px solid #d9d9d9;
  margin: 8px 0;
  padding: 4px 12px;
  color: #666;
  background: rgba(0, 0, 0, 0.02);
  border-radius: 0 4px 4px 0;
}

.msg-text :deep(hr) {
  border: none;
  border-top: 1px solid #e8e8e8;
  margin: 12px 0;
}

.msg-text :deep(a) {
  color: #1890ff;
  text-decoration: none;
}
.msg-text :deep(a:hover) {
  text-decoration: underline;
}

.msg-text :deep(pre.mermaid) {
  background: #fff;
  text-align: center;
  padding: 16px;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
}
.msg-text :deep(pre.mermaid svg) {
  max-width: 100%;
}

.tool-calls {
  margin-bottom: 8px;
}
.tool-call-item {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  background: #fafafa;
  border: 1px solid #e8e8e8;
  border-radius: 6px;
  margin-bottom: 4px;
  font-size: 13px;
}
.tool-icon {
  flex-shrink: 0;
}
.tool-name {
  font-weight: 500;
  color: #333;
}
.tool-status {
  margin-left: auto;
  font-size: 12px;
}
.tool-status.calling {
  color: #faad14;
}
.tool-status.done {
  color: #52c41a;
}
.tool-status.error {
  color: #ff4d4f;
}

/* 执行步骤容器：直接铺满消息内容区，不再有左侧缩进边框和折叠头部 */
.agent-reasoning {
  margin-bottom: 10px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  /* 撑满消息内容区，避免流式期间宽度随内容抖动 */
  width: 100%;
  box-sizing: border-box;
}

/* 历史消息的推理过程折叠入口：明细按需加载 */
.agent-reasoning-collapsed {
  margin-bottom: 8px;
}
.no-logs-hint {
  font-size: 12px;
  color: #bfbfbf;
}


/* ====== 历史任务步骤折叠条 ====== */
.history-steps-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  background: #f7f9fc;
  border: 1px solid #edf0f5;
  border-radius: 8px;
  cursor: pointer;
  transition: background 0.15s ease, border-color 0.15s ease;
  user-select: none;
}
.history-steps-bar:hover {
  background: #f0f4fa;
  border-color: #e0e6ef;
}
.history-steps-bar-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 500;
  color: #475569;
}
.history-steps-bar-ico {
  color: #94a3b8;
  font-size: 13px;
}
.history-steps-bar-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11.5px;
  color: #64748b;
  border: none;
  background: transparent;
  cursor: pointer;
  padding: 2px 6px;
  border-radius: 6px;
  transition: all 0.15s ease;
}
.history-steps-bar-btn:hover {
  background: #e9eef5;
  color: #334155;
}
.history-steps-bar-btn .btn-ico {
  font-size: 9px;
  opacity: 0.7;
}


/* 步骤列表：普通模式走文档流 */
.agent-event-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  /* 撑满父容器，保证步骤行左右宽度稳定 */
  width: 100%;
  box-sizing: border-box;
}

.typing-cursor {
  animation: blink 1s step-end infinite;
  color: #1890ff;
  font-weight: bold;
}
@keyframes blink {
  50% {
    opacity: 0;
  }
}
</style>