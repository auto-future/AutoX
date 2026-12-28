<template>
  <div class="ai-chat">
    <div class="chat-top">
      <!-- 工作区面板：展开时宽度可拖拽，折叠时固定 40px -->
      <WorkspacePanel
        :style="treeCollapsed ? undefined : { width: workspaceWidth + 'px' }"
        :collapsed="treeCollapsed"
        :editor-visible="editorVisible"
        :loading="treeLoading"
        :tree-data="treeData"
        :expanded-keys="treeExpandedKeys"
        :loaded-keys="treeLoadedKeys"
        :path="workspacePath"
        :path-input="workspacePathInput"
        :load-data="loadTreeNode"
        :context-menu="contextMenu"
        :clipboard="clipboard"
        @update:collapsed="(v) => (treeCollapsed = v)"
        @update:pathInput="(v) => (workspacePathInput = v)"
        @confirm-path="handleWorkspacePathConfirm"
        @refresh="refreshWorkspace"
        @expand="onTreeExpand"
        @context-menu="onTreeContextMenu"
        @file-dblclick="handleFileDblClick"
        @toggle-editor="toggleCodeEditor"
        @open-in-editor="openInCodeEditor"
        @copy-tree-path="copyTreePath"
        @copy-node="copyNode"
        @paste-node="pasteNode"
        @delete-node="deleteNode"
        @rename-node="renameNode"
        @create-folder="createFolder"
        @close-context-menu="closeContextMenu"
      />
      <!-- 工作区 ↔ 对话记录 栅栏 -->
      <ResizeHandle
        v-if="!treeCollapsed"
        :current-size="workspaceWidth"
        :min="180"
        :max="520"
        @resize="workspaceWidth = $event"
        @resize-end="persistLayoutWidths"
      />

      <template v-if="!editorVisible">
        <FilePreviewModal
          :open="filePreviewVisible"
          :file-name="filePreviewFileName"
          :path="filePreviewPath"
          :content="filePreviewContent"
          @update:open="(v) => (filePreviewVisible = v)"
          @copy-path="copyPreviewPath"
        />

        <ToolStatsModal
          :open="toolStatsVisible"
          :loading="toolStatsLoading"
          :data="toolStatsData"
          :format-time="formatTime"
          @update:open="(v) => (toolStatsVisible = v)"
        />

        <!-- 对话记录：宽度可拖拽 -->
        <TaskSidebar
          :style="{ width: sidebarWidth + 'px' }"
          :user-messages="userMessages"
          :all-user-messages="allUserMessages"
          :loading="historyLoading"
          :loading-more="userLoadingMore"
          :has-more="hasMoreUserMessages"
          :selected-index="selectedUserIndex"
          :sidebar-ref="sidebarRef"
          :format-time="formatTime"
          :running-ids="runningUserMessageIds"
          @select="selectUserMessage"
          @stop="handleStopTaskByUserMessage"
          @scroll="onSidebarScroll"
          @load-more="loadMoreUserMessages"
          @copy="copyMessage"
          @show-tool-stats="showToolStats"
          @delete="handleDeleteUserMessage"
        />
        <!-- 对话记录 ↔ 消息区 栅栏 -->
        <ResizeHandle
          :current-size="sidebarWidth"
          :min="200"
          :max="560"
          @resize="sidebarWidth = $event"
          @resize-end="persistLayoutWidths"
        />

        <ChatMessageList
          :filtered-display-messages="filteredDisplayMessages"
          :streaming="streaming"
          :agent-events="agentEvents"
          :active-tool-calls="activeToolCalls"
          :stream-parts="streamParts"
          :streaming-text="streamingText"
          :render-markdown="renderMarkdown"
          :format-agent-args="formatAgentArgs"
          :is-event-expanded="isEventExpanded"
          :toggle-event-expand="toggleEventExpand"
          :load-message-logs="loadMessageLogs"
          :get-message-logs="getMessageLogs"
          :messages-ref="messagesRef"
          @messages-ref="onMessagesRef"
          @stop="handleStopStreaming"
          @quick-ask="quickAsk"
        />
      </template>

      <template v-else>
        <CodeEditorPanel
          :path="editorPath"
          :content="editorContent"
          :loading="editorLoading"
          :saving="editorSaving"
          :dirty="editorDirty"
          @close="closeCodeEditor"
          @save="saveEditorContent"
          @copy-path="copyEditorPath"
          @change="handleEditorChange"
        />
        <!-- 编辑器 ↔ 执行步骤 栅栏 -->
        <!-- 手柄位于编辑器与步骤区之间：向右拖 = 编辑器变宽 = 步骤区变窄，故 reverse -->
        <ResizeHandle
          :current-size="stepsWidth"
          :min="200"
          :max="600"
          reverse
          @resize="stepsWidth = $event"
          @resize-end="persistLayoutWidths"
        />

        <aside class="editor-steps-panel" :style="{ width: stepsWidth + 'px' }">
          <div class="editor-steps-header">
            <span>执行步骤</span>
            <a-button type="text" size="small" @click="toggleCodeEditor" title="返回对话视图">
              返回对话
            </a-button>
          </div>
          <div ref="editorStepsRef" class="editor-steps-body" @scroll.passive="onStepsScroll">
            <!-- 内容包裹层：ResizeObserver 必须观察它，而不是滚动容器本身。
                 滚动容器高度固定（flex 撑满），尺寸永远不变；
                 而 v-for 产生的多个兄弟节点中任一个也不代表「总内容高度」。
                 只有包裹层的高度会随步骤条数变化，观察它才能拿到真实的「内容变高」信号。 -->
            <div ref="editorStepsInnerRef" class="editor-steps-inner">
              <div v-if="compactSteps.length === 0" class="editor-steps-empty">暂无执行步骤</div>
              <div v-for="(ev, i) in compactSteps" :key="`editor-step-${i}`" class="editor-step-row">
                <span class="editor-step-round">{{ ev.round ? `R${ev.round}` : '·' }}</span>
                <span :class="['editor-step-type', ev.type]">{{ stepTypeLabel(ev.type) }}</span>
                <span class="editor-step-content" :title="stepContent(ev)">{{ stepContent(ev) }}</span>
              </div>
            </div>
          </div>
        </aside>
      </template>
    </div>

    <ChatInputArea
      :input-text="inputText"
      :pending-files="pendingFiles"
      :streaming="streaming"
      :active-provider-id="aiConfig.activeProviderId"
      :providers="aiConfig.providers"
      :message-queue="messageQueue"
      :current-message-id="currentMessageId"
      :is-image="isImage"
      :format-size="formatSize"
      @update:inputText="(v) => (inputText = v)"
      @send="handleSend"
      @keydown="handleKeyDown"
      @provider-change="setActiveProvider"
      @clear="handleClear"
      @file-select="handleFileSelect"
      @paste-file="handlePasteFile"
      @remove-file="removePendingFile"
      @remove-queue-item="removeQueueItem"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import WorkspacePanel from '@/components/chat/WorkspacePanel.vue'
import FilePreviewModal from '@/components/chat/FilePreviewModal.vue'
import CodeEditorPanel from '@/components/chat/CodeEditorPanel.vue'
import ToolStatsModal from '@/components/chat/ToolStatsModal.vue'
import TaskSidebar from '@/components/chat/TaskSidebar.vue'
import ChatMessageList from '@/components/chat/ChatMessageList.vue'
import ChatInputArea from '@/components/chat/ChatInputArea.vue'
import ResizeHandle from '@/components/chat/ResizeHandle.vue'
import { useWorkspace } from '@/composables/useWorkspace'
import { useChatTask } from '@/composables/useChatTask'
import { renderMarkdown } from '@/composables/useMarkdown'
import { message } from 'ant-design-vue'

const {
  treeCollapsed,
  treeLoading,
  treeData,
  treeExpandedKeys,
  treeLoadedKeys,
  workspacePath,
  workspacePathInput,
  loadTreeNode,
  handleWorkspacePathConfirm,
  refreshWorkspace,
  onTreeExpand,
  filePreviewVisible,
  filePreviewPath,
  filePreviewContent,
  filePreviewFileName,
  handleFileDblClick,
  copyPreviewPath,
  contextMenu,
  clipboard,
  onTreeContextMenu,
  closeContextMenu,
  copyTreePath,
  copyNode,
  pasteNode,
  deleteNode,
  renameNode,
  createFolder,
  editorVisible,
  editorPath,
  editorContent,
  editorDirty,
  editorLoading,
  editorSaving,
  openInCodeEditor,
  handleEditorChange,
  saveEditorContent,
  closeCodeEditor,
  toggleCodeEditor,
} = useWorkspace()

const {
  aiConfig,
  setActiveProvider,
  displayMessages,
  inputText,
  streaming,
  streamingText,
  pendingFiles,
  activeToolCalls,
  agentEvents,
  streamParts,
  messagesRef,
  historyLoading,
  messageQueue,
  currentMessageId,
  formatTime,
  handleDeleteUserMessage,
  userMessages,
  allUserMessages,
  hasMoreUserMessages,
  userLoadingMore,
  selectedUserIndex,
  filteredDisplayMessages,
  selectUserMessage,
  loadMoreUserMessages,
  loadMessageLogs,
  getMessageLogs,
  selectedSteps,
  onSidebarScroll,
  sidebarRef,
  isImage,
  formatSize,
  handleFileSelect,
  removePendingFile,
  quickAsk,
  handleSend,
  handleKeyDown,
  handleClear,
  handleStopStreaming,
  handleStopTaskByUserMessage,
  removeQueueItem,
  runningUserMessageIds,
  formatAgentArgs,
  copyMessage,
  toolStatsVisible,
  toolStatsLoading,
  toolStatsData,
  showToolStats,
  isEventExpanded,
  toggleEventExpand,
  initChat,
} = useChatTask()

void displayMessages

// ====== 可拖拽栅栏布局：各面板宽度（持久化到 localStorage） ======
const LAYOUT_KEY = 'autox-chat-layout'
interface LayoutWidths {
  workspace: number
  sidebar: number
  steps: number
}
const DEFAULT_LAYOUT: LayoutWidths = { workspace: 260, sidebar: 300, steps: 280 }

function loadLayoutWidths(): LayoutWidths {
  try {
    const raw = localStorage.getItem(LAYOUT_KEY)
    if (!raw) return { ...DEFAULT_LAYOUT }
    const parsed = JSON.parse(raw) as Partial<LayoutWidths>
    return {
      workspace: clampWidth(parsed.workspace, 180, 520, DEFAULT_LAYOUT.workspace),
      sidebar: clampWidth(parsed.sidebar, 200, 560, DEFAULT_LAYOUT.sidebar),
      steps: clampWidth(parsed.steps, 200, 600, DEFAULT_LAYOUT.steps),
    }
  } catch {
    return { ...DEFAULT_LAYOUT }
  }
}

function clampWidth(v: unknown, min: number, max: number, fallback: number): number {
  const n = typeof v === 'number' ? v : Number(v)
  if (!Number.isFinite(n)) return fallback
  return Math.min(max, Math.max(min, Math.round(n)))
}

const savedLayout = loadLayoutWidths()
const workspaceWidth = ref(savedLayout.workspace)
const sidebarWidth = ref(savedLayout.sidebar)
const stepsWidth = ref(savedLayout.steps)

/** 拖拽结束：把三栏宽度写入 localStorage */
function persistLayoutWidths() {
  try {
    localStorage.setItem(
      LAYOUT_KEY,
      JSON.stringify({
        workspace: workspaceWidth.value,
        sidebar: sidebarWidth.value,
        steps: stepsWidth.value,
      }),
    )
  } catch {
    /* localStorage 不可用时静默忽略 */
  }
}

const editorStepsRef = ref<HTMLElement | null>(null)
/** 步骤内容包裹层，ResizeObserver 观察它才能拿到真实的「内容总高度」信号 */
const editorStepsInnerRef = ref<HTMLElement | null>(null)

/**
 * 编辑器右侧步骤区「贴底」控制。
 *
 * 【为什么不再只用 watch + rAF】
 * 原实现靠 `watch(compactStepsSignature)` 触发贴底，但存在两个时序盲区：
 *
 *  1. 打开编辑器那一刻，如果该消息的步骤早已加载完（messageLogs 命中），
 *     签名前后没有变化 → watch 不触发，只有 watch(editorVisible) 跑一次。
 *     而首次渲染时容器高度尚未稳定（字体未就绪 / 滚动条刚出现），
 *     scrollHeight 偏小，滚动位置停在半途。
 *
 *  2. 历史日志是异步加载的，数据到达 → DOM 更新 → 行高变化这条链路上，
 *     任何一环错过 rAF 回调，就会永远停在旧位置。
 *
 * 【现在的方案】ResizeObserver 直接监听「内容容器」的尺寸变化：
 * 只要内容变高（新步骤插入、字体撑开、宽度变化导致换行），就贴底。
 * 这是对「结果」的监听，而不是对「原因」的猜测，不存在时序盲区。
 *
 * 附带体验保护：用户手动向上滚动后暂停自动贴底，回到底部区域自动恢复。
 */
let stepsObserver: ResizeObserver | null = null
/** 用户是否手动离开了底部（向上翻看历史步骤） */
let stepsUserScrolledAway = false

/** 判断容器当前是否处于（或接近）底部 */
function isStepsNearBottom(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight < 32
}

/**
 * 程序滚动抑制标志。
 *
 * `el.scrollTop = ...` 会异步派发一次 scroll 事件。若在内容仍在变高的瞬间派发，
 * `isStepsNearBottom()` 可能因亚像素/尚未回流而算出「没到底」，于是 onStepsScroll 把
 * `stepsUserScrolledAway` 误置为 true —— 之后所有自动贴底就全部失效。
 * 这是上一版「打开编辑器后步骤区不跟到底」的第二个隐藏原因。
 */
let suppressScrollEvent = false

/** 立即把步骤区滚到底（同步，不做任何等待） */
function pinStepsToBottom() {
  const el = editorStepsRef.value
  if (!el) return
  // 距离底部已不足 1px：无需再设，也避免产生无谓的 scroll 事件
  if (el.scrollHeight - el.scrollTop - el.clientHeight < 1) return
  suppressScrollEvent = true
  el.scrollTop = el.scrollHeight
  // scroll 事件在下一帧派发，下一帧结束后解除抑制
  requestAnimationFrame(() => {
    suppressScrollEvent = false
  })
}

/** 用户手动滚动：记录是否离开了底部 */
function onStepsScroll() {
  if (suppressScrollEvent) return
  const el = editorStepsRef.value
  if (!el) return
  stepsUserScrolledAway = !isStepsNearBottom(el)
}

/**
 * 挂载 ResizeObserver（编辑器面板出现时调用）。
 *
 * 【上一版为什么没生效】
 * 原代码观察的是 `el`（滚动容器）和 `el.firstElementChild`（第一个步骤行）。
 *   · 滚动容器是 `flex:1; min-height:0; overflow-y:auto`，高度恒定，尺寸永不变化；
 *   · 第一个步骤行在「新增第 N 条步骤」时尺寸也不变（它只是列表首项）。
 * 两个观察目标都不会因为内容变多而改变尺寸 → 回调一次都不触发 → 步骤区不跟到底。
 *
 * 【现在的做法】
 * 观察内容包裹层 `editorStepsInnerRef`：它的高度 = 所有步骤行总高度，
 * 新增一条就必然变高，回调必定触发。同时仍观察滚动容器，用于捕获
 * 窗口缩放 / 栅栏拖拽导致的宽度变化（宽度变窄 → 文字换行 → 也需要贴底）。
 */
function attachStepsObserver() {
  detachStepsObserver()
  const el = editorStepsRef.value
  if (!el || typeof ResizeObserver === 'undefined') return
  stepsUserScrolledAway = false
  stepsObserver = new ResizeObserver(() => {
    if (stepsUserScrolledAway) return
    pinStepsToBottom()
  })
  // 1) 内容包裹层：高度随步骤条数变化，这是「新步骤到达」的核心信号
  const inner = editorStepsInnerRef.value
  if (inner) stepsObserver.observe(inner)
  // 2) 滚动容器：捕获宽度变化（窗口/栅栏拖拽 → 换行 → 内容实际变高）
  stepsObserver.observe(el)
}

/** 卸载 ResizeObserver */
function detachStepsObserver() {
  if (stepsObserver) {
    stepsObserver.disconnect()
    stepsObserver = null
  }
}

/**
 * 将编辑器右侧步骤区域滚动到底部。
 * 多时机兜底：nextTick → rAF → 二次 rAF（字体/滚动条高度最终稳定）。
 * ResizeObserver 会在内容真正变高时再补一次，这里只负责「首次进入」。
 */
function scrollEditorStepsToBottom() {
  nextTick(() => {
    pinStepsToBottom()
    requestAnimationFrame(() => {
      pinStepsToBottom()
      requestAnimationFrame(pinStepsToBottom)
    })
  })
}

/**
 * 编辑器右侧的精简步骤列表。
 *
 * 数据源完全来自 useChatTask 的 selectedSteps —— 「实时步骤还是历史步骤」
 * 的判定收敛在数据层（依据是：选中的用户消息是否正是当前活跃的运行中任务）。
 *
 * 【原实现的两个缺陷，已在此一并消除】
 *  1. `filteredDisplayMessages[selectedUserIndex]` 索引错位：前者只含助手消息
 *     （长度 0/1），却用用户消息的下标去索引，selectedUserIndex >= 1 时
 *     恒为 undefined，步骤区空白。
 *  2. `if (agentEvents.length > 0) return agentEvents` 数据源串台：
 *     agentEvents 是「当前活跃任务」的缓冲，与用户选中哪条无关，
 *     切到历史消息时仍显示另一条运行中任务的步骤。
 *
 * 这里只做展示层裁剪：
 *  - 过滤 tool_result：它只服务于后端结构化识别与 searchMemory 检索，
 *    其结果已由 observation 承载，展示出来会造成重复且破坏阅读顺序；
 *  - 只保留最后 80 条：侧边面板是「快速扫一眼」的定位工具，不是完整回放。
 */
const compactSteps = computed(() =>
  selectedSteps.value.filter((e) => e.type !== 'tool_result').slice(-80),
)

/**
 * 步骤内容签名：仅用「条数」判定会漏掉场景——
 * 切换不同用户输入时，两条输入的步骤条数恰好相同，但内容完全不同。
 * 用 type+round+内容片段组合成签名，任何变化都能触发贴底。
 */
const compactStepsSignature = computed(() =>
  compactSteps.value
    .map((e) => `${e.type}:${e.round ?? ''}:${(e.content || e.result || e.tool || '').slice(0, 24)}`)
    .join('|'),
)

// 编辑器打开 / 关闭：挂载或卸载 ResizeObserver，并在打开瞬间强制贴底。
// flush:'post' 保证 v-else 分支的 DOM 已经插入，editorStepsRef 才有值。
watch(
  editorVisible,
  (visible) => {
    if (visible) {
      scrollEditorStepsToBottom()
      // DOM 插入后再挂观察器（此时 editorStepsRef 才指向真实元素）
      nextTick(() => {
        attachStepsObserver()
        pinStepsToBottom()
      })
    } else {
      detachStepsObserver()
    }
  },
  { flush: 'post' },
)

// 编辑器打开期间步骤内容变化（新增 / 切换选中项 / 历史日志异步加载完成）。
// 这里是「双保险」：ResizeObserver 监听尺寸变化，watch 监听数据变化。
// 内容变多但容器高度恰好不变（例如替换了等长文本）时，只有 watch 能捕获。
watch(
  compactStepsSignature,
  () => {
    if (!editorVisible.value) return
    // 用户主动向上翻看时不打断
    if (stepsUserScrolledAway) return
    scrollEditorStepsToBottom()
  },
  { flush: 'post' },
)

function stepTypeLabel(type: string): string {
  const map: Record<string, string> = {
    think: '思考', action: '行动', observation: '结果', plain: '文本', error: '错误', done: '完成',
  }
  return map[type] || type || '步骤'
}

function stepContent(ev: any): string {
  if (ev.type === 'action') return ev.tool || ev.description || '工具调用'
  if (ev.type === 'error') return ev.error || ev.tool || '执行失败'
  if (ev.type === 'done') {
    const base = `共 ${ev.totalRounds || 0} 轮`
    const u = ev.usage
    if (u && (typeof u.total_tokens === 'number' || typeof u.prompt_tokens === 'number')) {
      const t = Number(u.total_tokens) || 0
      const tokenText = t >= 1000 ? `${(t / 1000).toFixed(1)}K` : `${t}`
      const cost = Number(u.cost)
      const costText = Number.isFinite(cost) && cost > 0 ? ` · ¥${cost >= 1 ? cost.toFixed(2) : cost.toFixed(4)}` : ''
      return `${base} · ${tokenText} tokens${costText}`
    }
    return base
  }
  return ev.content || ev.result || ev.description || ''
}

async function copyEditorPath() {
  if (!editorPath.value) return
  try {
    await navigator.clipboard.writeText(editorPath.value)
    message.success('已复制路径')
  } catch {
    message.error('复制失败')
  }
}

function onGlobalKeydown(e: KeyboardEvent) {
  if (!editorVisible.value) return
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
    e.preventDefault()
    saveEditorContent()
  } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'w') {
    e.preventDefault()
    closeCodeEditor()
  }
}

function onMessagesRef(el: HTMLElement | null) {
  messagesRef.value = el as any
}

function handlePasteFile(file: File) {
  handleFileSelect(file)
}

onMounted(() => {
  initChat()
  document.addEventListener('keydown', onGlobalKeydown)
})

onUnmounted(() => {
  document.removeEventListener('keydown', onGlobalKeydown)
  detachStepsObserver()
})
</script>

<style scoped>
.ai-chat {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 48px);
  gap: 8px;
  padding: 4px 8px 0;
  box-sizing: border-box;
}

.chat-top {
  display: flex;
  flex-direction: row;
  flex: 1;
  /* gap 必须为 0：面板之间的视觉间隙由 ResizeHandle 自身 8px 宽度提供。
     若保留 gap，手柄两侧会各留 8px 空白，鼠标落在空白处无法触发拖拽。 */
  gap: 0;
  min-height: 0;
}

.editor-steps-panel {
  width: 260px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  overflow: hidden;
}

.editor-steps-header {
  height: 40px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 6px 0 12px;
  border-bottom: 1px solid #f0f0f0;
  background: #fafafa;
  font-size: 13px;
  font-weight: 600;
  color: #333;
}

.editor-steps-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 6px;
}

.editor-steps-empty {
  padding: 24px 8px;
  text-align: center;
  color: #999;
  font-size: 12px;
}

.editor-step-row {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  padding: 6px 6px;
  margin-bottom: 4px;
  border: 1px solid #f0f0f0;
  border-radius: 6px;
  background: #fff;
  font-size: 11px;
  line-height: 1.45;
}

.editor-step-round {
  flex-shrink: 0;
  color: #8c8c8c;
  font-family: Consolas, Monaco, monospace;
}

.editor-step-type {
  flex-shrink: 0;
  padding: 0 4px;
  border-radius: 4px;
  background: #f5f5f5;
  color: #595959;
}

.editor-step-type.think {
  color: #722ed1;
  background: #f9f0ff;
}

.editor-step-type.action {
  color: #1890ff;
  background: #e6f7ff;
}

.editor-step-type.error {
  color: #ff4d4f;
  background: #fff1f0;
}

.editor-step-type.done {
  color: #52c41a;
  background: #f6ffed;
}

.editor-step-content {
  flex: 1;
  min-width: 0;
  color: #444;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>