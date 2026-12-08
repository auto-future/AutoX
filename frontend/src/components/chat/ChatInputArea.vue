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

    <!-- 任务队列（按状态分组展示） -->
    <div v-if="messageQueue.length > 0" class="message-queue">
      <!-- 运行中 -->
      <div v-if="runningItems.length > 0" class="queue-section">
        <div class="queue-header running">
          <LoadingOutlined spin />
          <span class="queue-title">运行中 ({{ runningItems.length }})</span>
        </div>
        <div class="queue-list">
          <div v-for="item in runningItems" :key="item.id" class="queue-item running">
            <span class="queue-item-text">{{ item.text }}</span>
            <span v-if="item.remark" class="queue-item-eval" title="用户输入备注">备注: {{ item.remark }}</span>
            <span v-if="item.project" class="queue-item-eval" title="所属项目">归属: {{ item.project }}</span>
          </div>
        </div>
      </div>

      <!-- 评估中 -->
      <div v-if="evaluatingItems.length > 0" class="queue-section">
        <div class="queue-header evaluating">
          <SyncOutlined spin />
          <span class="queue-title">评估中 ({{ evaluatingItems.length }})</span>
        </div>
        <div class="queue-list">
          <div v-for="item in evaluatingItems" :key="item.id" class="queue-item evaluating">
            <span class="queue-item-text">{{ item.text }}</span>
            <span v-if="item.project" class="queue-item-eval" :title="item.project">归属: {{ item.project }}</span>
            <span v-if="item.remark" class="queue-item-eval" :title="item.remark">备注: {{ item.remark }}</span>
          </div>
        </div>
      </div>

      <!-- 等待中 -->
      <div v-if="waitingItems.length > 0" class="queue-section">
        <div class="queue-header waiting">
          <ClockCircleOutlined />
          <span class="queue-title">等待中 ({{ waitingItems.length }})</span>
        </div>
        <div class="queue-list">
          <div v-for="item in waitingItems" :key="item.id" class="queue-item waiting">
            <span class="queue-item-text" :title="item.text">{{ item.text }}</span>
            <span v-if="item.dependsOn" class="queue-item-dep">等待: #{{ item.dependsOn }}</span>
            <span v-if="item.project" class="queue-item-eval" :title="item.project">归属: {{ item.project }}</span>
            <span v-if="item.remark" class="queue-item-eval" :title="item.remark">备注: {{ item.remark }}</span>
            <a-button
              type="text"
              size="small"
              danger
              class="queue-item-delete"
              @click="emit('remove-queue-item', messageQueue.indexOf(item))"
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
          ref="textareaRef"
          :value="inputText"
          placeholder="输入你的问题... (Enter 发送, Shift+Enter 换行, Ctrl+V 粘贴图片)"
          :auto-size="{ minRows: 2, maxRows: 8 }"
          class="chat-input"
          @update:value="(v: string) => emit('update:inputText', v)"
          @keydown="(e: KeyboardEvent) => emit('keydown', e)"
          @paste="handlePaste"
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
import { ref, computed } from 'vue'
import {
  ClearOutlined,
  CloseOutlined,
  ClockCircleOutlined,
  DeleteOutlined,
  LoadingOutlined,
  PaperClipOutlined,
  PictureOutlined,
  PlusOutlined,
  SendOutlined,
  SyncOutlined,
} from '@ant-design/icons-vue'
import type { SessionListItem } from '@/types/chat'

const textareaRef = ref<any>(null)

interface QueueItem {
  id?: number
  text: string
  files: File[]
  state?: 'waiting' | 'evaluating' | 'running' | 'done' | 'failed'
  messageId?: number
  dependsOn?: number
  evaluation?: string
  createdAt?: string
  project?: string
  remark?: string
}

const props = defineProps<{
  inputText: string
  pendingFiles: File[]
  streaming: boolean
  currentSessionId: string
  sessionList: SessionListItem[]
  activeProviderId: string
  providers: Array<{ id: string; name: string; model: string }>
  messageQueue: QueueItem[]
  currentMessageId: number
  isImage: (f: File) => boolean
  formatSize: (n: number) => string
}>()

// 按状态分组
const runningItems = computed(() => props.messageQueue.filter(item => item.state === 'running'))
const evaluatingItems = computed(() => props.messageQueue.filter(item => item.state === 'evaluating'))
const waitingItems = computed(() => props.messageQueue.filter(item => item.state === 'waiting' || !item.state))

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
  (e: 'paste-file', f: File): void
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

/**
 * 处理粘贴事件：支持 Ctrl+V 粘贴图片到输入框。
 * 从剪贴板提取图片文件，通过 paste-file 事件交给父组件处理。
 */
function handlePaste(e: ClipboardEvent) {
  const items = e.clipboardData?.items
  if (!items) return

  for (let i = 0; i < items.length; i++) {
    const item = items[i]
    if (item.type.startsWith('image/')) {
      e.preventDefault()
      const file = item.getAsFile()
      if (file) {
        // 为粘贴的图片生成一个有意义的文件名
        const timestamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
        const ext = file.type.split('/')[1] || 'png'
        const namedFile = new File([file], `paste-${timestamp}.${ext}`, { type: file.type })
        emit('paste-file', namedFile)
      }
      break // 只处理第一张图片
    }
  }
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

/* 运行中状态 */
.queue-header.running {
  color: #1890ff;
}
.queue-header.running .queue-title {
  color: #1890ff;
}
.queue-item.running {
  background: #e6f7ff;
}
.queue-item.running .queue-item-text {
  color: #1890ff;
  font-weight: 500;
}

/* 评估中状态 */
.queue-header.evaluating {
  color: #722ed1;
}
.queue-header.evaluating .queue-title {
  color: #722ed1;
}
.queue-item.evaluating {
  background: #f9f0ff;
}
.queue-item.evaluating .queue-item-text {
  color: #722ed1;
}

/* 等待中状态 */
.queue-header.waiting {
  color: #fa8c16;
}
.queue-header.waiting .queue-title {
  color: #fa8c16;
}
.queue-item.waiting .queue-item-text {
  color: #595959;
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
