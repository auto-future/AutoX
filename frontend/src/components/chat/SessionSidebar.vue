<template>
  <div class="chat-sidebar">
    <div class="sidebar-header">
      <span class="sidebar-title">对话记录</span>
      <span class="sidebar-count">{{ userMessages.length }} / {{ allUserMessages.length }}</span>
    </div>
    <div class="sidebar-content" ref="sidebarRef" @scroll="(e: Event) => emit('scroll', e)">
      <div v-if="allUserMessages.length === 0" class="sidebar-empty">暂无对话记录</div>
      <a-list :data-source="userMessages" :loading="loading" size="small" :split="false">
        <template #renderItem="{ item, index }">
          <a-list-item
            :class="['session-item', { 'active-item': selectedIndex === index, 'running-item': isRunning(item.id) }]"
            @click="emit('select', index)"
          >
            <!-- 操作按钮：绝对定位浮于右上角，不参与文本布局，彻底避免挤压 -->
            <div class="item-actions">
              <a-tooltip title="工具统计">
                <a-button type="text" size="small" class="icon-btn" @click.stop="emit('show-tool-stats', item)">
                  <template #icon><BarChartOutlined /></template>
                </a-button>
              </a-tooltip>
              <a-tooltip title="复制内容">
                <a-button type="text" size="small" class="icon-btn" @click.stop="emit('copy', item.content)">
                  <template #icon><CopyOutlined /></template>
                </a-button>
              </a-tooltip>
              <a-tooltip v-if="!isRunning(item.id)" title="删除该对话">
                <a-button type="text" danger size="small" class="icon-btn" @click.stop="emit('delete', item)">
                  <template #icon><DeleteOutlined /></template>
                </a-button>
              </a-tooltip>
            </div>

            <!-- 第一行：消息正文，独占整行宽度 -->
            <div class="user-message-text" :title="item.content">{{ item.content || '新对话' }}</div>

            <!-- 第二行：状态（左）+ 时间（右），两端对齐 -->
            <div class="item-meta">
              <span class="meta-left">
                <span class="meta-state">
                  <a-tag v-if="item.state === 'running'" color="processing" class="state-tag">运行中</a-tag>
                  <a-tag v-else-if="item.state === 'evaluating'" color="blue" class="state-tag">评估中</a-tag>
                  <a-tag v-else-if="item.state === 'waiting'" color="orange" class="state-tag">等待中</a-tag>
                  <a-tag v-else-if="item.state === 'failed'" color="error" class="state-tag">失败</a-tag>
                  <a-tag v-else-if="item.hasStopped" color="default" class="state-tag">已停止</a-tag>
                  <a-tag v-else-if="item.hasExecution || item.state === 'done'" color="green" class="state-tag">已执行</a-tag>
                </span>

                <!-- 归属 / 备注：收进一个说明图标，悬停或点击才展开 -->
                <a-popover
                  v-if="item.project || item.remark"
                  trigger="hover"
                  placement="bottomLeft"
                  overlay-class-name="session-tags-popover"
                >
                  <template #content>
                    <div class="session-tags-popover-content" @click.stop>
                      <div v-if="item.project" class="stp-row stp-project">
                        <span class="stp-label">📁 归属</span>
                        <span class="stp-value">{{ item.project }}</span>
                      </div>
                      <div v-if="item.remark" class="stp-row stp-remark">
                        <span class="stp-label">📝 备注</span>
                        <span class="stp-value">{{ item.remark }}</span>
                      </div>
                    </div>
                  </template>
                  <span class="meta-info-icon" title="归属 / 备注" @click.stop>
                    <InfoCircleOutlined />
                  </span>
                </a-popover>
              </span>
              <span class="user-message-time" :title="formatFullTime(item.createdAt)">{{ formatFullTime(item.createdAt) }}</span>
            </div>

            <!-- 停止按钮 -->
            <div v-if="item.state === 'running' || isRunning(item.id)" class="item-stop-row">
              <a-button type="link" danger size="small" class="stop-btn" @click.stop="emit('stop', item)">
                停止执行
              </a-button>
            </div>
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
import { BarChartOutlined, CopyOutlined, DeleteOutlined, InfoCircleOutlined } from '@ant-design/icons-vue'
import type { UserMessageItem } from '@/types/chat'
import { formatAbsoluteTime } from '@/utils/timeFormat'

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

/**
 * 卡片右上角的时间显示：`MM-DD HH:mm`（跨年带年份）。
 *
 * 时区解析统一委托给 @/utils/timeFormat 的 parseBackendTime：
 * 后端 SQLite 的 `datetime('now')` 是 UTC 且格式为 `YYYY-MM-DD HH:mm:ss`
 * （无 T、无时区），直接 `new Date()` 会被浏览器当成本地时间，
 * 导致列表时间整体偏移一个时区（东八区差 8 小时）。
 *
 * 这里选择「绝对时间」而非「昨天 / N天前」：长列表里相对时间无法横向比较，
 * 用户核对先后顺序时很别扭。
 */
function formatFullTime(timeStr: string): string {
  return formatAbsoluteTime(timeStr)
}
</script>

<style scoped>
/* ====== 会话列表侧边栏 ====== */
.chat-sidebar {
  width: 300px;
  min-width: 180px;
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

.sidebar-empty {
  text-align: center;
  color: #999;
  padding: 20px;
  font-size: 12px;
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
  padding: 0;
  margin-bottom: 6px;
  border-bottom: none;
}

/* 会话卡片 */
.session-item {
  display: block !important;
  border: 1px solid #f0f0f0;
  border-radius: 8px;
  padding: 8px 10px !important;
  transition: all 0.15s ease;
  background: #fff;
}
.session-item:hover {
  background: #f7faff;
  border-color: #d6e8ff;
}
.session-item.active-item {
  background: #e6f4ff;
  border-color: #91caff;
}

/* 第一行：文本 + 操作按钮 */
/* 会话卡片需为绝对定位的操作按钮提供定位上下文 */
.session-item {
  position: relative;
}

/* 正文：独占整行宽度（操作按钮已改为绝对定位，不再参与流式布局） */
.user-message-text {
  font-size: 13px;
  line-height: 1.45;
  color: #262626;
  /* 最多三行，超出省略 */
  display: -webkit-box;
  -webkit-line-clamp: 3;
  line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
  /* 悬停时给右上角按钮让出空间，避免文字被遮挡 */
  padding-right: 0;
  transition: padding-right 0.15s ease;
}
.session-item:hover .user-message-text,
.session-item.active-item .user-message-text {
  padding-right: 76px;
}

/* 操作按钮：绝对定位浮于右上角，不挤占正文与标签的横向空间 */
.item-actions {
  position: absolute;
  top: 4px;
  right: 4px;
  display: flex;
  align-items: center;
  gap: 0;
  padding: 0 2px;
  border-radius: 6px;
  background: linear-gradient(90deg, rgba(255, 255, 255, 0) 0%, #fff 24%);
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.15s ease;
  z-index: 2;
}
.session-item:hover .item-actions,
.session-item.active-item .item-actions {
  opacity: 1;
  pointer-events: auto;
}
.icon-btn {
  padding: 0 3px;
  height: 22px;
  min-width: 22px;
  color: #8c8c8c;
}
.icon-btn:hover {
  color: #1677ff;
}

/* 第二行：时间 + 状态标签 */
/* 第二行：状态（左） + 时间（右），两端对齐，不换行 */
.item-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-top: 5px;
  min-height: 18px;
}
.meta-state {
  display: inline-flex;
  align-items: center;
  min-width: 0;
  flex-shrink: 0;
}
.user-message-time {
  font-size: 11px;
  color: #bfbfbf;
  font-family: Consolas, Monaco, monospace;
  letter-spacing: 0.2px;
  flex-shrink: 0;
  white-space: nowrap;
}
.state-tag {
  margin: 0;
  font-size: 10px;
  line-height: 16px;
  padding: 0 6px;
}

/* 归属 / 备注：收进说明图标，内容在 popover 中展开 */
.meta-left {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  flex: 1 1 auto;
  overflow: hidden;
}
.meta-info-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 16px;
  height: 16px;
  font-size: 12px;
  line-height: 1;
  color: #bfbfbf;
  border-radius: 50%;
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
}
.meta-info-icon:hover {
  color: #1677ff;
  background: #e6f4ff;
}

/* popover 内容渲染到 body（脱离 scoped 作用域），必须用 :global 定义 */
:global(.session-tags-popover .ant-popover-inner-content) {
  padding: 8px 10px;
}
:global(.session-tags-popover-content) {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-width: 300px;
  font-size: 12px;
  line-height: 17px;
}
:global(.session-tags-popover-content .stp-row) {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 4px 8px;
  border-radius: 6px;
  white-space: normal;
  word-break: break-word;
  overflow-wrap: anywhere;
}
:global(.session-tags-popover-content .stp-label) {
  font-weight: 600;
  font-size: 11px;
  opacity: 0.9;
}
:global(.session-tags-popover-content .stp-value) {
  white-space: pre-wrap;
}
:global(.session-tags-popover-content .stp-project) {
  color: #1d39c4;
  background: #f0f5ff;
  border: 1px solid #adc6ff;
}
:global(.session-tags-popover-content .stp-remark) {
  color: #874d00;
  background: #fffbe6;
  border: 1px solid #ffe58f;
}

/* 停止按钮行 */
.item-stop-row {
  margin-top: 6px;
}
.stop-btn {
  padding: 0;
  height: 20px;
  font-size: 12px;
}
</style>