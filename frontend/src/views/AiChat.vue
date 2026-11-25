<template>
  <div class="ai-chat">
    <!-- 上半部分：工作区 + 会话列表 + 对话区 -->
    <div class="chat-top">
      <!-- 最左侧：工作区 -->
      <WorkspacePanel
        :collapsed="treeCollapsed"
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
        @copy-tree-path="copyTreePath"
        @copy-node="copyNode"
        @paste-node="pasteNode"
        @delete-node="deleteNode"
        @rename-node="renameNode"
        @create-folder="createFolder"
      />

      <!-- 文件预览弹窗 -->
      <FilePreviewModal
        :open="filePreviewVisible"
        :file-name="filePreviewFileName"
        :path="filePreviewPath"
        :content="filePreviewContent"
        @update:open="(v) => (filePreviewVisible = v)"
        @copy-path="copyPreviewPath"
      />

      <!-- 工具调用统计弹窗 -->
      <ToolStatsModal
        :open="toolStatsVisible"
        :loading="toolStatsLoading"
        :data="toolStatsData"
        :format-time="formatTime"
        @update:open="(v) => (toolStatsVisible = v)"
      />

      <!-- 中间：用户输入列表（分页加载） -->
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

      <!-- 右侧主内容区：消息列表 -->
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
    </div><!-- end chat-top -->

    <!-- 下半部分：输入区域 -->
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
import { onMounted } from 'vue'
import WorkspacePanel from '@/components/chat/WorkspacePanel.vue'
import FilePreviewModal from '@/components/chat/FilePreviewModal.vue'
import ToolStatsModal from '@/components/chat/ToolStatsModal.vue'
import SessionSidebar from '@/components/chat/SessionSidebar.vue'
import ChatMessageList from '@/components/chat/ChatMessageList.vue'
import ChatInputArea from '@/components/chat/ChatInputArea.vue'
import { useWorkspace } from '@/composables/useWorkspace'
import { useChatSession } from '@/composables/useChatSession'
import { renderMarkdown } from '@/composables/useMarkdown'

// ====== 工作区（文件树 / 文件预览 / 右键菜单）======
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
} = useWorkspace()

// ====== 会话 + 流式执行 ======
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
  runningTasks,
  handleSessionChange,
  handleDeleteSession,
  handleDeleteUserMessage,
  handleNewChat,
  formatTime,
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
  runningUserMessageId,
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

// displayMessages 在模板中未直接使用（由 filteredDisplayMessages 派生），保留引用避免 lint 报未使用
void displayMessages

/** 子组件把消息滚动容器回传，供 scrollToBottom 使用 */
function onMessagesRef(el: HTMLElement | null) {
  messagesRef.value = el as any
}

/** 处理粘贴图片事件：将图片加入待发送附件列表 */
function handlePasteFile(file: File) {
  handleFileSelect(file)
}

// ====== 初始化：加载会话列表 + 历史消息（修复首页进入不加载历史会话的问题）======
onMounted(() => {
  initChat()
})
</script>

<style scoped>
.ai-chat {
  display: flex;
  flex-direction: column;
  /* 尽量占满可视高度：桌面版顶部只有 40px 自绘标题栏，浏览器版是 48px 顶栏 + 少量外边距。
     这里统一按 48px 扣减，让工作区 / 对话列表 / 步骤区域都更高，减少内部滚动。 */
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
</style>