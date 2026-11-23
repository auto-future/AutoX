<template>
  <a-modal
    :open="open"
    title="MCP 工具调用统计"
    :width="560"
    :footer="null"
    @update:open="(v: boolean) => emit('update:open', v)"
  >
    <a-spin :spinning="loading">
      <template v-if="data">
        <!-- 汇总卡片 -->
        <div class="tool-stats-summary">
          <a-statistic title="总调用次数" :value="data.totalCalls" class="stat-item" />
          <a-statistic title="成功" :value="data.successCount" class="stat-item" value-style="color:#52c41a" />
          <a-statistic title="失败" :value="data.failCount" class="stat-item" value-style="color:#ff4d4f" />
          <a-statistic
            title="成功率"
            :value="data.successRate"
            suffix="%"
            class="stat-item"
            :value-style="{ color: data.successRate >= 80 ? '#52c41a' : data.successRate >= 50 ? '#faad14' : '#ff4d4f' }"
          />
          <a-statistic title="平均耗时" :value="data.avgDurationMs" suffix="ms" class="stat-item" />
        </div>
        <!-- 按工具聚合表格 -->
        <div v-if="data.tools.length > 0" class="tool-stats-table">
          <div class="tool-stats-section-title">各工具调用明细</div>
          <a-table
            :data-source="data.tools"
            :pagination="false"
            size="small"
            :scroll="{ y: 200 }"
            row-key="toolName"
          >
            <a-table-column title="工具名称" data-index="toolName">
              <template #default="{ text }">
                <span class="tool-name-tag">{{ text }}</span>
              </template>
            </a-table-column>
            <a-table-column title="次数" data-index="totalCalls" :width="60" align="center" />
            <a-table-column title="成功" data-index="successCount" :width="60" align="center">
              <template #default="{ text }"><span style="color:#52c41a">{{ text }}</span></template>
            </a-table-column>
            <a-table-column title="失败" data-index="failCount" :width="60" align="center">
              <template #default="{ text }"><span :style="{ color: text > 0 ? '#ff4d4f' : '#999' }">{{ text }}</span></template>
            </a-table-column>
            <a-table-column title="成功率" :width="80" align="center">
              <template #default="{ record }">
                <a-progress
                  :percent="Math.round(record.successRate * 100)"
                  :size="'small'"
                  :stroke-color="record.successRate >= 0.8 ? '#52c41a' : record.successRate >= 0.5 ? '#faad14' : '#ff4d4f'"
                />
              </template>
            </a-table-column>
            <a-table-column title="均耗时" data-index="avgDurationMs" :width="80" align="center">
              <template #default="{ text }">{{ text ? text + 'ms' : '-' }}</template>
            </a-table-column>
          </a-table>
        </div>
        <!-- 最近调用记录 -->
        <div v-if="data.recentCalls.length > 0" class="tool-stats-recent">
          <div class="tool-stats-section-title">最近调用记录</div>
          <div class="recent-calls-list">
            <div v-for="call in data.recentCalls" :key="call.id" :class="['recent-call-item', call.success ? 'success' : 'fail']">
              <span class="call-status-dot">{{ call.success ? '●' : '●' }}</span>
              <span class="call-tool-name">{{ call.toolName }}</span>
              <span class="call-duration">{{ call.durationMs != null ? call.durationMs + 'ms' : '-' }}</span>
              <span class="call-time">{{ formatTime(call.createdAt) }}</span>
              <a-tooltip v-if="call.errorMessage" :title="call.errorMessage">
                <span class="call-error-icon">⚠️</span>
              </a-tooltip>
            </div>
          </div>
        </div>
        <a-empty v-if="data.totalCalls === 0" description="该任务暂无工具调用记录" />
      </template>
    </a-spin>
  </a-modal>
</template>

<script setup lang="ts">
import type { ToolStatsData } from '@/types/chat'

defineProps<{
  open: boolean
  loading: boolean
  data: ToolStatsData | null
  formatTime: (t: string) => string
}>()

const emit = defineEmits<{
  (e: 'update:open', v: boolean): void
}>()
</script>

<style scoped>
.tool-stats-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 8px 0 16px;
  border-bottom: 1px solid #f0f0f0;
  margin-bottom: 12px;
}
.stat-item {
  flex: 1 1 90px;
}
.tool-stats-section-title {
  font-size: 13px;
  font-weight: 600;
  color: #333;
  margin: 12px 0 8px;
}
.tool-name-tag {
  font-family: Consolas, Monaco, monospace;
  font-size: 12px;
  color: #1890ff;
}
.recent-calls-list {
  max-height: 200px;
  overflow: auto;
}
.recent-call-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 6px;
  font-size: 12px;
  border-radius: 4px;
}
.recent-call-item:hover {
  background: #fafafa;
}
.call-status-dot {
  font-size: 8px;
}
.recent-call-item.success .call-status-dot {
  color: #52c41a;
}
.recent-call-item.fail .call-status-dot {
  color: #ff4d4f;
}
.call-tool-name {
  flex: 1;
  font-family: Consolas, Monaco, monospace;
  color: #333;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.call-duration {
  color: #888;
  width: 60px;
  text-align: right;
}
.call-time {
  color: #aaa;
  width: 70px;
  text-align: right;
}
.call-error-icon {
  cursor: help;
}
</style>
