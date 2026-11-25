<template>
  <div class="chat-sidebar">
    <div class="sidebar-header">
      <span class="sidebar-title">对话记录</span>
      <span class="sidebar-count">{{ userMessages.length }} / {{ allUserMessages.length }}</span>
    </div>
    <div class="sidebar-content" ref="sidebarRef" @scroll="(e: Event) => emit('scroll', e)">
      <div v-if="allUserMessages.length === 0" style="text-align: center; color: #999; padding: 20px">
        暂无对话记录
      </div>
      <a-list :data-source="userMessages" :loading="loading" size="small">
        <template #renderItem="{ item, index }">
          <a-list-item
            :class="{ 'active-item': selectedIndex === index }"
            @click="emit('select', index)"
          >
            <a-list-item-meta>
              <template #title>
                <div class="user-message-title">
                  <span class="user-message-text">{{ item.content.slice(0, 40) || '新对话' }}</span>
                  <a-button type="text" size="small" class="copy-btn" @click.stop="emit('show-tool-stats', item)" title="工具统计">
                    <template #icon><BarChartOutlined /></template>
                  </a-button>
                  <a-button type="text" size="small" class="copy-btn" @click.stop="emit('copy', item.content)">
                    <template #icon><CopyOutlined /></template>
                  </a-button>
                  <a-button
                    v-if="!isRunning(item.id)"
                    type="text"
                    size="small"
                    class="copy-btn delete-btn"
                    title="删除该对话"
                    @click.stop="emit('delete', item)"
                  >
                    <template #icon><DeleteOutlined /></template>
                  </a-button>
                </div>
              </template>
              <template #description>
                <span class="user-message-time">{{ formatTime(item.createdAt) }}</span>
                <a-tag v-if="item.state === 'running'" color="processing" size="small">运行中</a-tag>
                <a-tag v-else-if="item.state === 'evaluating'" color="blue" size="small">评估中</a-tag>
                <a-tag v-else-if="item.state === 'waiting'" color="orange" size="small">等待中</a-tag>
                <a-tag v-else-if="item.state === 'failed'" color="error" size="small">失败</a-tag>
                <a-tag v-else-if="item.hasStopped" color="default" size="small">已停止</a-tag>
                <a-tag v-else-if="item.hasExecution || item.state === 'done'" color="green" size="small">已执行</a-tag>
                <a-button
                  v-if="item.state === 'running' || isRunning(item.id)"
                  type="link"
                  danger
                  size="small"
                  class="stop-btn"
                  @click.stop="emit('stop', item)"
                >
                  停止
                </a-button>
              </template>
            </a-list-item-meta>
          </a-list-item>
        </template>
      </a-list>
      <!-- 分页：加载更多 -->
      <div v-if="hasMore" class="load-more-wrap">
        <a-button type="link" size="small" :loading="loadingMore" @click="emit('load-more')">
          加载更多（剩余 {{ allUserMessages.length - userMessages.length }} 条）
        </a-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { BarChartOutlined, CopyOutlined, DeleteOutlined } from '@ant-design/icons-vue'
import type { UserMessageItem } from '@/types/chat'

const props = defineProps<{
  userMessages: UserMessageItem[]
  allUserMessages: UserMessageItem[]
  loading: boolean
  loadingMore: boolean
  hasMore: boolean
  selectedIndex: number | null
  sidebarRef: HTMLElement | undefined
  formatTime: (t: string) => string
  /** 正在运行的用户消息 id 列表，用于展示「运行中」状态与停止按钮 */
  runningIds?: number[]
}>()

const emit = defineEmits<{
  (e: 'select', index: number): void
  (e: 'scroll', ev: Event): void
  (e: 'load-more'): void
  (e: 'copy', content: string): void
  (e: 'show-tool-stats', item: UserMessageItem): void
  (e: 'stop', item: UserMessageItem): void
  (e: 'delete', item: UserMessageItem): void
}>()

function isRunning(id: number): boolean {
  return props.runningIds?.includes(id) ?? false
}
</script>

<style scoped>
/* ====== 会话列表侧边栏 ====== */
.chat-sidebar {
  width: 260px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  overflow: hidden;
  min-height: 0;
}

/* 侧边栏头部：标题 + 已加载/总数 */
.sidebar-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 12px;
  border-bottom: 1px solid #f0f0f0;
  background: #fafafa;
  flex-shrink: 0;
  min-height: 40px;
}
.sidebar-title {
  font-size: 13px;
  font-weight: 600;
  color: #333;
}
.sidebar-count {
  font-size: 11px;
  color: #999;
}

/* 分页加载更多 */
.load-more-wrap {
  text-align: center;
  padding: 6px 0 2px;
}

.sidebar-content {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  min-height: 0;
  /* 滚动条默认隐藏，鼠标悬浮时才显示 */
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}
.sidebar-content:hover {
  scrollbar-color: rgba(0, 0, 0, 0.25) transparent;
}
.sidebar-content::-webkit-scrollbar {
  width: 8px;
}
.sidebar-content::-webkit-scrollbar-track {
  background: transparent;
}
.sidebar-content::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 4px;
  border: 2px solid transparent;
  background-clip: content-box;
}
.sidebar-content:hover::-webkit-scrollbar-thumb {
  background: rgba(0, 0, 0, 0.22);
  background-clip: content-box;
}
.sidebar-content::-webkit-scrollbar-thumb:hover {
  background: rgba(0, 0, 0, 0.38);
  background-clip: content-box;
}

.sidebar-content :deep(.ant-list-item) {
  cursor: pointer;
  padding: 10px 12px;
  border-radius: 6px;
  margin-bottom: 4px;
  transition: all 0.2s;
}

.sidebar-content :deep(.ant-list-item:hover) {
  background: #f5f5f5;
}

.sidebar-content :deep(.ant-list-item.active-item) {
  background: #e6f7ff;
  border: 1px solid #91d5ff;
}

.user-message-title {
  display: flex;
  align-items: center;
  gap: 8px;
}

.user-message-text {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.copy-btn {
  flex-shrink: 0;
  padding: 0 4px;
  color: #999;
  opacity: 0;
  transition: opacity 0.2s;
}
.sidebar-content :deep(.ant-list-item:hover) .copy-btn {
  opacity: 1;
}

.stop-btn {
  padding: 0 4px;
  height: 20px;
  font-size: 12px;
  margin-left: 6px;
}

.user-message-time {
  font-size: 12px;
  color: #999;
}
</style>