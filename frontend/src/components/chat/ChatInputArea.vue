<template>
  <div class="chat-input-area">
    <!-- 预览附件 -->
    <div v-if="pendingFiles.length > 0" class="pending-files">
      <a-tag
        v-for="(file, idx) in pendingFiles"
        :key="idx"
        closable
        @close="emit('remove-file', idx)"
        :color="isImage(file) ? 'purple' : 'blue'"
      >
        {{ isImage(file) ? '🖼️' : '📄' }} {{ file.name }} ({{ formatSize(file.size) }})
      </a-tag>
    </div>

    <!-- 消息队列（含 LLM 评估的任务信息） -->
    <div v-if="messageQueue.length > 0 || runningTasks.length > 0" class="message-queue">
      <!-- 运行中的任务 -->
      <div v-if="runningTasks.length > 0" class="queue-section">
        <div class="queue-header">
          <span class="queue-title running-title">运行中任务 ({{ runningTasks.length }})</span>
        </div>
        <div v-for="task in runningTasks" :key="task.taskId" class="queue-item running-item">
          <span class="running-indicator">▶</span>
          <span class="queue-item-text" :title="task.userInput">{{ task.userInput }}</span>
          <span v-if="task.evaluation" class="queue-item-eval">{{ task.evaluation }}</span>
        </div>
      </div>
      <!-- 排队中的任务 -->
      <div v-if="messageQueue.length > 0" class="queue-section">
        <div class="queue-header">
          <span class="queue-title">排队等待 ({{ messageQueue.length }})</span>
        </div>
        <div class="queue-list">
          <div v-for="(item, idx) in messageQueue" :key="idx" class="queue-item">
            <span class="queue-item-index">{{ idx + 1 }}.</span>
            <span class="queue-item-text" :title="item.text">{{ item.text }}</span>
            <span v-if="item.evaluation" class="queue-item-eval">{{ item.evaluation }}</span>
            <span v-if="item.dependsOnTask" class="queue-item-dep">等待: {{ item.dependsOnTask.slice(-8) }}</span>
            <a-button
              type="text"
              size="small"
              danger
              class="queue-item-delete"
              @click="emit('remove-queue-item', idx)"
            >
              <template #icon><CloseOutlined /></template>
            </a-button>
          </div>
        </div>
      </div>
    </div>

    <!-- 输入框容器：将工具栏和输入框整合为一个视觉单元 -->
    <div class="input-container">
      <!-- 内嵌工具栏 -->
      <div class="inline-toolbar">
        <div class="toolbar-left">
          <a-tooltip title="新建对话">
            <a-button type="text" size="small" @click="emit('new-chat')" class="toolbar-icon-btn">
              <template #icon><PlusOutlined /></template>
            </a-button>
          </a-tooltip>
          <a-select
            :value="currentSessionId"
            size="small"
            style="width: 140px"
            placeholder="选择会话"
            @change="(v: any) => emit('session-change', String(v))"
            class="session-select"
          >
            <a-select-option v-for="session in sessionList" :key="session.id" :value="session.id">
              {{ session.title || session.id }}
            </a-select-option>
          </a-select>
          <a-tooltip title="删除当前会话">
            <a-button
              type="text"
              size="small"
              danger
              @click="emit('delete-session')"
              :disabled="sessionList.length === 0"
              class="toolbar-icon-btn"
            >
              <template #icon><DeleteOutlined /></template>
            </a-button>
          </a-tooltip>
        </div>
        <div class="toolbar-right">
          <a-select
            :value="activeProviderId"
            @change="(v: any) => emit('provider-change', String(v))"
            size="small"
            style="width: 140px"
            class="model-select"
          >
            <a-select-option v-for="p in providers" :key="p.id" :value="p.id">
              {{ p.name }} ({{ p.model }})
            </a-select-option>
          </a-select>
          <a-tooltip title="清空对话">
            <a-button type="text" size="small" danger @click="emit('clear')" class="toolbar-icon-btn">
              <template #icon><ClearOutlined /></template>
            </a-button>
          </a-tooltip>
        </div>
      </div>

      <!-- 输入行 -->
      <div class="input-row">
        <div class="input-actions-left">
          <a-upload :before-upload="onBeforeUpload" :show-upload-list="false" :multiple="true" accept="*/*">
            <a-tooltip title="上传文件">
              <a-button type="text" size="small" class="attach-btn">
                <template #icon><PaperClipOutlined /></template>
              </a-button>
            </a-tooltip>
          </a-upload>
          <a-upload :before-upload="onBeforeUpload" :show-upload-list="false" accept="image/*">
            <a-tooltip title="上传图片">
              <a-button type="text" size="small" class="attach-btn">
                <template #icon><PictureOutlined /></template>
              </a-button>
            </a-tooltip>
          </a-upload>
        </div>
        <a-textarea
          :value="inputText"
          placeholder="输入你的问题... (Enter 发送, Shift+Enter 换行)"
          :auto-size="{ minRows: 2, maxRows: 8 }"
          class="chat-input"
          @update:value="(v: string) => emit('update:inputText', v)"
          @keydown="(e: KeyboardEvent) => emit('keydown', e)"
        />
        <a-button
          type="primary"
          shape="circle"
          :disabled="!inputText.trim() && pendingFiles.length === 0"
          @click="emit('send')"
          class="send-btn"
        >
          <template #icon><SendOutlined /></template>
        </a-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import {
  ClearOutlined,
  CloseOutlined,
  DeleteOutlined,
  PaperClipOutlined,
  PictureOutlined,
  PlusOutlined,
  SendOutlined,
} from '@ant-design/icons-vue'
import type { SessionListItem } from '@/types/chat'

defineProps<{
  inputText: string
  pendingFiles: File[]
  streaming: boolean
  currentSessionId: string
  sessionList: SessionListItem[]
  activeProviderId: string
  providers: Array<{ id: string; name: string; model: string }>
  messageQueue: Array<{ id?: number; text: string; files: File[]; taskId?: string; dependsOnTask?: string; evaluation?: string }>
  runningTasks: Array<{ taskId: string; userInput: string; state: string; dependsOnTask?: string; evaluation?: string }>
  currentTaskId: string
  isImage: (f: File) => boolean
  formatSize: (n: number) => string
}>()

const emit = defineEmits<{
  (e: 'update:inputText', v: string): void
  (e: 'send'): void
  (e: 'keydown', ev: KeyboardEvent): void
  (e: 'new-chat'): void
  (e: 'session-change', id: string): void
  (e: 'delete-session'): void
  (e: 'provider-change', id: string): void
  (e: 'clear'): void
  (e: 'file-select', f: File): boolean | void
  (e: 'remove-file', idx: number): void
  (e: 'remove-queue-item', idx: number): void
}>()

/**
 * a-upload before-upload：把文件交给父组件校验并加入待发送列表，
 * 始终返回 false 阻止组件自动上传（文件随对话请求一起发送）。
 */
function onBeforeUpload(file: File): boolean {
  emit('file-select', file)
  return false
}
</script>

<style scoped>
/* ====== 底部输入区域 ====== */
.chat-input-area {
  flex-shrink: 0;
  padding: 0 4px;
  /* 输入区整体再往下挪一点，与上方对话区拉开距离 */
  padding-top: 6px;
}

.pending-files {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 6px;
  padding: 0 4px;
}

/* 消息队列 */
.message-queue {
  margin-bottom: 6px;
  padding: 6px 8px;
  background: #fffbe6;
  border: 1px solid #ffe58f;
  border-radius: 8px;
}

.queue-section + .queue-section {
  margin-top: 4px;
  padding-top: 4px;
  border-top: 1px solid #ffe58f;
}

.queue-header {
  margin-bottom: 4px;
}

.queue-title {
  font-size: 12px;
  color: #8c6d1f;
  font-weight: 500;
}

.running-title {
  color: #1890ff;
}

.running-item {
  background: rgba(24, 144, 255, 0.06);
  border-radius: 4px;
}

.running-indicator {
  color: #1890ff;
  font-size: 10px;
  flex-shrink: 0;
  animation: pulse 1.5s infinite;
}

@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.4; }
}

.queue-item-eval {
  flex-shrink: 0;
  font-size: 11px;
  color: #8c8c8c;
  background: rgba(0, 0, 0, 0.04);
  padding: 1px 6px;
  border-radius: 3px;
  max-width: 150px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.queue-item-dep {
  flex-shrink: 0;
  font-size: 11px;
  color: #fa8c16;
  font-family: monospace;
}

.queue-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.queue-item {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 3px 4px;
  border-radius: 4px;
  font-size: 13px;
  line-height: 1.4;
  transition: background 0.15s;
}

.queue-item:hover {
  background: rgba(0, 0, 0, 0.04);
}

.queue-item-index {
  flex-shrink: 0;
  color: #8c6d1f;
  font-weight: 500;
  min-width: 18px;
}

.queue-item-text {
  flex: 1;
  color: #595959;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}

.queue-item-delete {
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  padding: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  opacity: 0;
  transition: opacity 0.15s;
}

.queue-item:hover .queue-item-delete {
  opacity: 1;
}

/* 输入容器：整合工具栏和输入框为一个视觉单元 */
.input-container {
  background: #fff;
  border: 1px solid #d9d9d9;
  border-radius: 12px;
  overflow: hidden;
  transition: border-color 0.3s, box-shadow 0.3s;
}

.input-container:focus-within {
  border-color: #1890ff;
  box-shadow: 0 0 0 2px rgba(24, 144, 255, 0.15);
}

/* 内嵌工具栏 */
.inline-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px;
  border-bottom: 1px solid #f0f0f0;
  background: #fafbfc;
}

.toolbar-left,
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 4px;
}

.toolbar-icon-btn {
  width: 28px;
  height: 28px;
  padding: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 6px;
  color: #595959;
  transition: all 0.2s;
}

.toolbar-icon-btn:hover {
  background: #e6f7ff;
  color: #1890ff;
}

.session-select :deep(.ant-select-selector),
.model-select :deep(.ant-select-selector) {
  height: 28px !important;
  min-height: 28px !important;
  border-radius: 6px !important;
  font-size: 12px !important;
}

.session-select :deep(.ant-select-selection-item),
.model-select :deep(.ant-select-selection-item) {
  line-height: 26px !important;
  font-size: 12px !important;
}

/* 输入行 */
.input-row {
  display: flex;
  align-items: flex-end;
  gap: 4px;
  padding: 8px 10px 10px;
}

.input-actions-left {
  display: flex;
  align-items: center;
  gap: 0;
  flex-shrink: 0;
  padding-bottom: 2px;
}

.attach-btn {
  width: 32px;
  height: 32px;
  padding: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 8px;
  color: #8c8c8c;
  font-size: 16px;
  transition: all 0.2s;
}

.attach-btn:hover {
  background: #f0f5ff;
  color: #1890ff;
}

.chat-input {
  flex: 1;
  resize: none !important;
  border: none !important;
  box-shadow: none !important;
  background: transparent !important;
  font-size: 14px;
  line-height: 1.6;
  padding: 4px 8px;
  min-height: 44px;
}

.chat-input:focus {
  box-shadow: none !important;
}

.send-btn {
  flex-shrink: 0;
  width: 36px;
  height: 36px;
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 2px;
}
</style>