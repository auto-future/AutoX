<template>
  <div v-if="!isThinkAction" :class="['agent-event', ev.type]">
    <!-- 思考 -->
    <div v-if="ev.type === 'think'" class="agent-think">
      <div class="think-head">
        <span class="agent-icon think-ico">💭</span>
        <span class="agent-label think-label">Round {{ ev.round }} 思考</span>
      </div>
      <div class="agent-text msg-text" v-html="renderMarkdown(ev.content || '')"></div>
    </div>

    <!-- 行动：工具调用 + 结果合并为一张卡片 -->
    <div v-else-if="ev.type === 'action'" class="agent-action">
      <!-- 第一行：描述（做什么），放在工具名之前 -->
      <div v-if="hasDesc" class="action-desc">{{ actionDescription }}</div>

      <div class="action-head">
        <span class="agent-icon action-ico">⚡</span>
        <span class="agent-tool-name">
          <template v-if="innerToolName">
            <span class="tool-wrap">{{ ev.tool }}</span>
            <span class="tool-arrow">→</span>
            <span class="tool-inner">{{ innerToolName }}</span>
          </template>
          <template v-else>{{ ev.tool }}</template>
        </span>
        <span class="head-spacer"></span>
        <button
          v-if="hasArgs"
          type="button"
          :class="['ghost-btn', { active: argsExpanded }]"
          @click="toggleArgs"
        >
          参数
          <DownOutlined v-if="!argsExpanded" class="btn-ico" />
          <UpOutlined v-else class="btn-ico" />
        </button>
        <button
          v-if="hasResult"
          type="button"
          :class="['ghost-btn', { active: resultExpanded }]"
          @click="toggleResult"
        >
          结果<span v-if="resultLength > 0" class="btn-count">{{ formatLen(resultLength) }}</span>
          <DownOutlined v-if="!resultExpanded" class="btn-ico" />
          <UpOutlined v-else class="btn-ico" />
        </button>
      </div>
      <div v-if="hasArgs && argsExpanded" class="action-args">{{ formatArgs(ev.args) }}</div>

      <!-- 工具结果：与调用同卡片，默认折叠 -->
      <div v-if="hasResult && resultExpanded" class="action-result">
        <div class="result-content msg-text" v-html="renderedResult"></div>
      </div>
    </div>

    <!-- 普通文本行：系统通知等非工具结果 -->
    <div v-else-if="ev.type === 'plain'" class="agent-plain">
      <span class="plain-text">{{ ev.content }}</span>
    </div>

    <!-- 失败 -->
    <div v-else-if="ev.type === 'error'" class="agent-error">
      <span class="agent-icon err-ico">✗</span>
      <span class="agent-label err-label">失败</span>
      <span class="agent-tool-name err-tool">{{ ev.tool }}</span>
      <span class="agent-error-text">{{ truncate(ev.error || '', 500) }}</span>
    </div>

    <!-- 工具结果（结构化识别）：工具名 + 状态 + 操作类型 + 关键词 + 文件 + 存储状态 + 摘要 -->
    <div v-else-if="ev.type === 'tool_result'" class="agent-tool-result">
      <div class="tr-head">
        <span class="agent-icon tr-ico">📦</span>
        <span class="tr-label">工具结果</span>
        <span class="tr-tool">{{ trMeta?.toolName || ev.tool }}</span>
        <span v-if="trMeta" :class="['tr-status', 'tr-status-' + trMeta.status]">
          {{ statusLabel(trMeta.status) }}
        </span>
        <span v-if="trMeta" class="tr-op">{{ trMeta.operation }}</span>
        <span class="head-spacer"></span>
        <span
          v-if="trMeta"
          :class="['tr-stored', { 'tr-stored-off': !trMeta.stored }]"
          :title="trMeta.stored ? '原始结果已存储，可通过 searchMemory 检索' : '原始结果已丢弃，无法检索，需重新读取'"
        >
          {{ trMeta.stored ? '已存储' : '未存储' }}
          <template v-if="trMeta.rawSize > 0">· {{ formatLen(trMeta.rawSize) }}</template>
        </span>
      </div>

      <!-- 关键词 -->
      <div v-if="trMeta && trMeta.keywords.length" class="tr-keywords">
        <span v-for="(kw, i) in trMeta.keywords" :key="i" class="tr-kw">{{ kw }}</span>
      </div>

      <!-- 涉及文件 -->
      <div v-if="trMeta && trMeta.files.length" class="tr-files">
        <div v-for="(f, i) in trMeta.files" :key="i" class="tr-file">
          <span class="tr-file-op">{{ f.operation }}</span>
          <span class="tr-file-path">{{ f.path }}</span>
          <span class="tr-file-type">{{ f.fileType }}</span>
        </div>
      </div>

      <!-- 摘要 -->
      <div v-if="trMeta && trMeta.summary" class="tr-summary msg-text" v-html="renderMarkdown(trMeta.summary)"></div>
    </div>

    <!-- 完成 -->
    <div v-else-if="ev.type === 'done'" class="agent-done">
      <span class="agent-icon done-ico">✓</span>
      <span class="agent-label done-label">智能体完成，共 {{ ev.totalRounds }} 轮</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { DownOutlined, UpOutlined } from '@ant-design/icons-vue'
import type { ToolResultMeta } from '../types/chat'

const props = defineProps<{
  ev: any
  eventKey: string
  renderMarkdown: (text: string) => string
  formatArgs: (args: Record<string, unknown>) => string
  isExpanded: (key: string) => boolean
  toggleExpand: (key: string) => void
}>()

/** think 工具调用会同时产生 action(tool='think') 和 think 两条事件，
 *  行动卡片与思考卡片内容重复，这里直接不渲染 action+think。 */
const isThinkAction = computed(() => props.ev.type === 'action' && props.ev.tool === 'think')

// ====== 工具结果（tool_result）：结构化识别结果 ======
/** tool_result 载荷（后端 AnalyzeToolResult 的结构化输出） */
const trMeta = computed<ToolResultMeta | undefined>(() => props.ev.toolResult as ToolResultMeta | undefined)

/** 状态中文标签 */
function statusLabel(status?: string): string {
  switch (status) {
    case 'success':
      return '成功'
    case 'failure':
      return '失败'
    case 'partial':
      return '部分成功'
    case 'empty':
      return '无输出'
    default:
      return status || '未知'
  }
}

// ====== 行动卡片：真实工具名 + 人类可读描述 + 参数折叠 + 结果 ======
/** 行动参数（executeTool 时取 mcp_inputs，否则取 args 本身） */
const actionArgs = computed<Record<string, unknown>>(() => {
  const a = (props.ev.args || {}) as Record<string, unknown>
  if (props.ev.tool === 'executeTool' && a.mcp_inputs && typeof a.mcp_inputs === 'object') {
    return a.mcp_inputs as Record<string, unknown>
  }
  return a
})

/** 真实执行的底层工具名：executeTool 时取 mcp_tool_name，否则就是 ev.tool */
const innerToolName = computed<string>(() => {
  if (props.ev.tool === 'executeTool') {
    const n = (props.ev.args || {}).mcp_tool_name
    return typeof n === 'string' ? n : ''
  }
  return ''
})

/** 是否有可展示的参数 */
const hasArgs = computed(() => {
  const a = (props.ev.args || {}) as Record<string, unknown>
  return Object.keys(a).length > 0
})

/** 参数区展开状态（默认折叠） */
const argsExpanded = computed(() => props.isExpanded(props.eventKey + ':args'))
function toggleArgs() {
  props.toggleExpand(props.eventKey + ':args')
}

/** 行动描述：只使用后端 LLM 生成的 description（不允许回退硬编码动词）。
 *  description 为空时直接展示工具名本身，提示 LLM 未填写说明。 */
const actionDescription = computed<string>(() => {
  const desc = (props.ev.description || '').trim()
  if (desc) return desc
  const tool = innerToolName.value || props.ev.tool || ''
  return tool || '执行'
})

/** 是否有独立描述（非空且不等于工具名），有则作为第一行展示在工具名之前 */
const hasDesc = computed<boolean>(() => {
  const desc = (props.ev.description || '').trim()
  if (!desc) return false
  const tool = innerToolName.value || props.ev.tool || ''
  return desc !== tool
})


// ====== 工具结果（合并进 action 卡片） ======
const hasResult = computed(() => typeof props.ev.result === 'string' && props.ev.result.length > 0)
const resultLength = computed(() => (props.ev.result || '').length)
const resultExpanded = computed(() => props.isExpanded(props.eventKey + ':result'))
function toggleResult() {
  props.toggleExpand(props.eventKey + ':result')
}

/** 展开时才渲染全文 */
const renderedResult = computed(() => {
  const raw: string = props.ev.result || ''
  if (!raw) return ''
  return props.renderMarkdown(raw)
})

function truncate(text: string, max: number): string {
  return text.length > max ? text.slice(0, max) + '…' : text
}

function formatLen(len: number): string {
  if (len < 1024) return `${len}`
  return `${(len / 1024).toFixed(1)}K`
}
</script>

<style scoped>
/* ============ 设计语言 ============
   白底 + 细边框 + 极淡阴影，无左侧色条
   类型区分靠图标颜色，正文与按钮一律中性灰
   ==================================== */
.agent-event {
  animation: agentFadeIn 0.2s ease;
}
@keyframes agentFadeIn {
  from { opacity: 0; transform: translateY(2px); }
  to { opacity: 1; transform: translateY(0); }
}

/* 通用卡片基底 */
.agent-think {
  background: #fff;
  border: 1px solid #eceff3;
  border-radius: 10px;
  padding: 12px 14px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
}

/* 行动卡片 */
.agent-action {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  background: #fff;
  border: 1px solid #eceff3;
  border-radius: 10px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
  font-size: 13px;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}
.agent-action:hover {
  border-color: #e0e5ec;
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.05);
}

/* 行动头部：图标 + 工具名 + 右侧按钮组 */
.action-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.head-spacer {
  flex: 1 1 auto;
  min-width: 4px;
}

/* 行动描述：第一行，主视觉 */
.action-desc {
  font-size: 14px;
  font-weight: 500;
  color: #1f2937;
  line-height: 1.6;
  white-space: normal;
  word-break: break-word;
}

/* 工具名徽章：中性灰，monospace */
.agent-tool-name {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 11.5px;
  background: #f4f6f9;
  padding: 2px 8px;
  border-radius: 6px;
  color: #475569;
}

.tool-wrap {
  color: #94a3b8;
  font-weight: 500;
}
.tool-arrow {
  color: #cbd5e1;
  font-weight: 400;
}
.tool-inner {
  color: #334155;
  font-weight: 600;
}

/* ====== Ghost 按钮：参数 / 结果 统一风格 ====== */
.ghost-btn {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 24px;
  padding: 0 8px;
  font-size: 11.5px;
  line-height: 1;
  color: #64748b;
  background: transparent;
  border: 1px solid transparent;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.15s ease;
  white-space: nowrap;
}
.ghost-btn:hover {
  color: #334155;
  background: #f1f5f9;
}
.ghost-btn.active {
  color: #334155;
  background: #eef2f7;
}
.btn-ico {
  font-size: 9px;
  opacity: 0.6;
}
.btn-count {
  margin-left: 2px;
  padding: 0 4px;
  font-size: 10px;
  color: #94a3b8;
  background: #f1f5f9;
  border-radius: 5px;
  font-variant-numeric: tabular-nums;
}

/* 行动参数：独立成块，等宽字体 */
.action-args {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.55;
  color: #64748b;
  background: #f8fafc;
  border: 1px solid #eef1f5;
  border-radius: 8px;
  padding: 8px 11px;
  word-break: break-all;
  max-height: 220px;
  overflow-y: auto;
  white-space: pre-wrap;
}

/* ====== 工具结果区 ====== */
.action-result {
  margin-top: 0;
}

/* 普通文本行：系统通知等 */
.agent-plain {
  padding: 2px 12px;
  font-size: 12px;
  color: #94a3b8;
  line-height: 1.6;
  word-break: break-word;
}
.plain-text {
  white-space: pre-wrap;
}

/* 失败 */
.agent-error {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  padding: 9px 13px;
  background: #fef8f8;
  border: 1px solid #f7e2e2;
  border-radius: 10px;
  font-size: 13px;
}

/* 完成 */
.agent-done {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 13px;
  background: #f7fbf8;
  border: 1px solid #e2f0e7;
  border-radius: 10px;
  font-size: 13px;
  color: #15803d;
  font-weight: 500;
}

.agent-icon {
  flex-shrink: 0;
  font-size: 13px;
  opacity: 0.9;
}
.think-ico { color: #6366f1; }
.action-ico { color: #f59e0b; }
.err-ico { color: #ef4444; }
.done-ico { color: #22c55e; }

.agent-label {
  font-size: 11px;
  font-weight: 600;
  color: #94a3b8;
  text-transform: uppercase;
  letter-spacing: 0.4px;
}

/* 思考头部 */
.think-head {
  display: flex;
  align-items: center;
  gap: 6px;
}
.think-label {
  color: #6366f1;
}

/* 思考正文 */
.agent-text {
  margin-top: 10px;
  font-size: 14px;
  color: #1f2937;
  line-height: 1.75;
  letter-spacing: 0.1px;
}
.agent-text.msg-text :deep(p) { margin: 0 0 10px 0; }
.agent-text.msg-text :deep(p:last-child) { margin-bottom: 0; }
.agent-text.msg-text :deep(pre) {
  background: #1f2430;
  color: #d6deeb;
  padding: 10px 12px;
  border-radius: 6px;
  overflow-x: auto;
  font-size: 12px;
  line-height: 1.55;
  margin: 8px 0;
}
.agent-text.msg-text :deep(code) {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
}
.agent-text.msg-text :deep(ul),
.agent-text.msg-text :deep(ol) { margin: 4px 0; padding-left: 20px; }
.agent-text.msg-text :deep(li) { margin: 2px 0; }

/* 失败卡片里的工具名 */
.err-tool {
  font-weight: 600;
  color: #b91c1c;
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
  background: #fdecec;
  padding: 1px 7px;
  border-radius: 5px;
}

/* 结果正文 */
.result-content {
  padding: 11px 13px;
  background: #fbfcfd;
  border-radius: 8px;
  border: 1px solid #eef1f5;
  font-size: 13px;
  color: #1f2937;
  line-height: 1.65;
  word-break: break-word;
}
.result-content :deep(p) { margin: 0 0 8px 0; }
.result-content :deep(p:last-child) { margin-bottom: 0; }
.result-content :deep(pre) {
  background: #1f2430;
  color: #d6deeb;
  padding: 10px 12px;
  border-radius: 6px;
  overflow-x: auto;
  font-size: 12px;
  line-height: 1.55;
  margin: 8px 0;
}
.result-content :deep(code) {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
}
.result-content :deep(pre code) {
  background: none;
  padding: 0;
}

.agent-error-text {
  color: #b91c1c;
  font-size: 12px;
}

/* ====== 工具结果（tool_result）结构化卡片 ====== */
.agent-tool-result {
  border-left: 3px solid #8b5cf6;
  background: #faf8ff;
  border-radius: 8px;
  padding: 9px 12px;
  margin: 6px 0;
}
.tr-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.tr-ico {
  color: #8b5cf6;
  font-size: 13px;
}
.tr-label {
  font-weight: 600;
  font-size: 12.5px;
  color: #6d28d9;
}
.tr-tool {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
  color: #4c1d95;
  background: #f1ebff;
  padding: 1px 7px;
  border-radius: 5px;
}
.tr-status {
  font-size: 11.5px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 10px;
}
.tr-status-success { color: #15803d; background: #e8f7ee; }
.tr-status-failure { color: #b91c1c; background: #fdecec; }
.tr-status-partial { color: #b45309; background: #fef4e6; }
.tr-status-empty   { color: #6b7280; background: #f1f3f5; }
.tr-op {
  font-size: 11.5px;
  color: #6b7280;
  background: #f1f3f5;
  padding: 1px 7px;
  border-radius: 10px;
}
.head-spacer { flex: 1; }
.tr-stored {
  font-size: 11px;
  color: #15803d;
  background: #e8f7ee;
  padding: 1px 8px;
  border-radius: 10px;
  cursor: help;
}
.tr-stored-off {
  color: #b91c1c;
  background: #fdecec;
}
.tr-keywords {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 7px;
}
.tr-kw {
  font-size: 11px;
  color: #7c3aed;
  background: #f3efff;
  border: 1px solid #e5dbff;
  padding: 1px 8px;
  border-radius: 10px;
}
.tr-files {
  margin-top: 7px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.tr-file {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11.5px;
  padding: 3px 8px;
  background: #fff;
  border: 1px solid #ede9fe;
  border-radius: 6px;
}
.tr-file-op {
  font-weight: 600;
  color: #6d28d9;
  flex-shrink: 0;
}
.tr-file-path {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  color: #374151;
  word-break: break-all;
  flex: 1;
}
.tr-file-type {
  font-size: 10.5px;
  color: #9ca3af;
  flex-shrink: 0;
}
.tr-summary {
  margin-top: 7px;
  font-size: 12.5px;
  color: #374151;
  line-height: 1.6;
  word-break: break-word;
}
.tr-summary :deep(p) { margin: 0 0 6px 0; }
.tr-summary :deep(p:last-child) { margin-bottom: 0; }
.tr-summary :deep(pre) {
  background: #1f2430;
  color: #d6deeb;
  padding: 8px 10px;
  border-radius: 6px;
  overflow-x: auto;
  font-size: 11.5px;
  margin: 6px 0;
}
.tr-summary :deep(code) {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 11.5px;
}
</style>