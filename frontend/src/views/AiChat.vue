<template>
  <div class="ai-chat">
    <div class="chat-top">
      <WorkspacePanel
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

        <SessionSidebar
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

        <aside class="editor-steps-panel">
          <div class="editor-steps-header">
            <span>执行步骤</span>
            <a-button type="text" size="small" @click="toggleCodeEditor" title="返回对话视图">
              返回对话
            </a-button>
          </div>
          <div ref="editorStepsRef" class="editor-steps-body">
            <div v-if="compactSteps.length === 0" class="editor-steps-empty">暂无执行步骤</div>
            <div v-for="(ev, i) in compactSteps" :key="`editor-step-${i}`" class="editor-step-row">
              <span class="editor-step-round">{{ ev.round ? `R${ev.round}` : '·' }}</span>
              <span :class="['editor-step-type', ev.type]">{{ stepTypeLabel(ev.type) }}</span>
              <span class="editor-step-content" :title="stepContent(ev)">{{ stepContent(ev) }}</span>
            </div>
          </div>
        </aside>
      </template>
    </div>

    <ChatInputArea
      :input-text="inputText"
      :pending-files="pendingFiles"
      :streaming="streaming"
      :current-session-id="currentSessionId"
      :session-list="sessionList"
      :active-provider-id="aiConfig.activeProviderId"
      :providers="aiConfig.providers"
      :message-queue="messageQueue"
      :current-message-id="currentMessageId"
      :is-image="isImage"
      :format-size="formatSize"
      @update:inputText="(v) => (inputText = v)"
      @send="handleSend"
      @keydown="handleKeyDown"
      @new-chat="handleNewChat"
      @session-change="handleSessionChange"
      @delete-session="handleDeleteSession"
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
import SessionSidebar from '@/components/chat/SessionSidebar.vue'
import ChatMessageList from '@/components/chat/ChatMessageList.vue'
import ChatInputArea from '@/components/chat/ChatInputArea.vue'
import { useWorkspace } from '@/composables/useWorkspace'
import { useChatSession } from '@/composables/useChatSession'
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
  currentSessionId,
  historyLoading,
  sessionList,
  messageQueue,
  currentMessageId,
  formatTime,
  handleDeleteUserMessage,
  handleNewChat,
  handleSessionChange,
  handleDeleteSession,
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
} = useChatSession()

void displayMessages

const editorStepsRef = ref<HTMLElement | null>(null)

/** 将编辑器右侧步骤区域滚动到底部（等待 DOM 渲染完成后执行） */
function scrollEditorStepsToBottom() {
  nextTick(() => {
    // 双帧保障：v-else 分支刚挂载时，首帧 scrollHeight 可能尚未稳定
    requestAnimationFrame(() => {
      const el = editorStepsRef.value
      if (!el) return
      el.scrollTop = el.scrollHeight
    })
  })
}

// 需求：代码编辑器打开时，步骤区域自动滚动到最下面
watch(editorVisible, (visible) => {
  if (visible) scrollEditorStepsToBottom()
})

/** 编辑器模式下的精简步骤：优先流式步骤，其次当前选中消息历史日志 */
const compactSteps = computed(() => {
  if (agentEvents.value.length > 0) return agentEvents.value.slice(-80)
  const index = selectedUserIndex.value
  if (typeof index !== 'number' || index < 0) return []
  const selected = filteredDisplayMessages.value[index]
  const logs = selected?.id ? getMessageLogs(selected.id) : undefined
  return (logs?.events || []).slice(-80)
})

// 编辑器打开期间步骤有新增时，保持滚动条贴底（不影响对话视图）
watch(
  () => compactSteps.value.length,
  () => {
    if (editorVisible.value) scrollEditorStepsToBottom()
  },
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
  if (ev.type === 'done') return `共 ${ev.totalRounds || 0} 轮`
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
  gap: 8px;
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