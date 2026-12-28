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
        <div ref="resultBoxRef" class="result-content msg-text" v-html="renderedResult"></div>
        <!-- 超长结果分页：仅渲染当前页，避免一次性渲染全文导致页面卡死 -->
        <div v-if="needPaging" class="result-pager">
          <button type="button" class="pager-btn" :disabled="currentPage <= 1" @click="gotoPage(1)">首页</button>
          <button type="button" class="pager-btn" :disabled="currentPage <= 1" @click="gotoPage(currentPage - 1)">上一页</button>
          <span class="pager-info">
            第 <b>{{ currentPage }}</b> / {{ totalPages }} 页
            <span class="pager-sub">（共 {{ totalLines }} 行，每页 {{ PAGE_LINES }} 行）</span>
          </span>
          <button type="button" class="pager-btn" :disabled="currentPage >= totalPages" @click="gotoPage(currentPage + 1)">下一页</button>
          <button type="button" class="pager-btn" :disabled="currentPage >= totalPages" @click="gotoPage(totalPages)">末页</button>
        </div>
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
      <span class="agent-error-text">{{ ev.error || '' }}</span>
    </div>

    <!-- 完成 -->
    <div v-else-if="ev.type === 'done'" class="agent-done">
      <span class="agent-icon done-ico">✓</span>
      <span class="agent-label done-label">智能体完成，共 {{ ev.totalRounds }} 轮</span>
      <!-- token 计费：本次对话消耗的 token 与折算费用 -->
      <span v-if="usageInfo" class="done-usage" :title="usageTitle">
        <span class="usage-tokens">{{ formatTokens(usageInfo.total_tokens) }}</span>
        <span v-if="usageCostText" class="usage-cost">· {{ usageCostText }}</span>
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { DownOutlined, UpOutlined } from '@ant-design/icons-vue'

const props = defineProps<{
  ev: any
  eventKey: string
  renderMarkdown: (text: string) => string
  formatArgs: (args: Record<string, unknown>) => string
  isExpanded: (key: string) => boolean
  toggleExpand: (key: string) => void
  /** 历史任务折叠态下，是否默认展开工具结果（用于突出 finish_task 结果） */
  defaultExpandResult?: boolean
}>()

/** think 工具调用会同时产生 action(tool='think') 和 think 两条事件，
 *  行动卡片与思考卡片内容重复，这里直接不渲染 action+think。 */
const isThinkAction = computed(() => props.ev.type === 'action' && props.ev.tool === 'think')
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
/** 结果展开状态：折叠态下默认展开（除非用户手动切换过）；用户手动切换后以手动状态为准 */
const _resultUserToggled = ref(false)
const resultExpanded = computed(() => {
  if (props.defaultExpandResult && !_resultUserToggled.value) return true
  return props.isExpanded(props.eventKey + ':result')
})
function toggleResult() {
  _resultUserToggled.value = true
  props.toggleExpand(props.eventKey + ':result')
}

// ====== 超长结果分页：只渲染当前页，避免一次性渲染全文卡死页面 ======
/** 每页行数 */
const PAGE_LINES = 120
/** 小结果阈值（字符数）：小于该值且不超过一页时，不分页，直接完整渲染 */
const SMALL_RESULT_CHARS = 6000
/** 单页最大字符数：单行超长内容（如无换行的大 JSON）按该长度硬切，保证分页仍生效 */
const MAX_CHARS_PER_PAGE = 8000

const resultBoxRef = ref<HTMLElement | null>(null)

/** 结果按行切分（去掉末尾空行，避免出现空白页） */
const resultLines = computed<string[]>(() => {
  const raw: string = props.ev.result || ''
  if (!raw) return []
  // 先按换行切分；超长单行（无换行的巨量内容）再按字符数硬切，保证分页一定生效
  const NL = String.fromCharCode(10)
  const lines = raw.split(NL)
  // 去掉末尾连续空行，避免出现空白页
  while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  return lines.flatMap((line) => {
    if (line.length <= MAX_CHARS_PER_PAGE) return [line]
    const chunks: string[] = []
    for (let i = 0; i < line.length; i += MAX_CHARS_PER_PAGE) {
      chunks.push(line.slice(i, i + MAX_CHARS_PER_PAGE))
    }
    return chunks
  })
})

const totalLines = computed(() => resultLines.value.length)

/** 是否需要分页：行数超一页 或 字符数超阈值 */
const needPaging = computed(
  () => totalLines.value > PAGE_LINES || resultLength.value > SMALL_RESULT_CHARS,
)

/** 总页数 */
const totalPages = computed(() =>
  needPaging.value ? Math.max(1, Math.ceil(totalLines.value / PAGE_LINES)) : 1,
)

/** 当前页码（1 起） */
const currentPage = ref(1)

// 切换事件（组件复用）时重置页码
watch(
  () => props.eventKey,
  () => {
    currentPage.value = 1
  },
)
// 结果变化（流式更新）时保证页码不越界
watch(totalPages, (tp) => {
  if (currentPage.value > tp) currentPage.value = tp
  if (currentPage.value < 1) currentPage.value = 1
})

function gotoPage(p: number) {
  const tp = totalPages.value
  const next = Math.min(Math.max(1, Math.floor(p) || 1), tp)
  if (next === currentPage.value) return
  currentPage.value = next
  // 翻页后把结果区滚回顶部
  nextTick(() => {
    if (resultBoxRef.value) resultBoxRef.value.scrollTop = 0
  })
}

/** 当前页文本：分页时只取当前页片段，不分页时取全文 */
const pagedResultText = computed(() => {
  if (!needPaging.value) return props.ev.result || ''
  const start = (currentPage.value - 1) * PAGE_LINES
  return resultLines.value.slice(start, start + PAGE_LINES).join(String.fromCharCode(10))
})

/** 仅对当前页文本做 markdown 渲染 */
const renderedResult = computed(() => {
  const raw = pagedResultText.value
  if (!raw) return ''
  return props.renderMarkdown(raw)
})


function formatLen(len: number): string {
  if (len < 1024) return `${len}`
  return `${(len / 1024).toFixed(1)}K`
}

// ====== token 计费展示（done 事件携带） ======
const usageInfo = computed<any>(() => {
  const u = props.ev?.usage
  if (!u || typeof u !== 'object') return null
  if (typeof u.total_tokens !== 'number' && typeof u.prompt_tokens !== 'number') return null
  return u
})

function formatTokens(n: number): string {
  if (!Number.isFinite(n)) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M tokens`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}K tokens`
  return `${n} tokens`
}

/** 费用文本：模型未配置单价时 cost 为 0/缺失，此时不展示 */
const usageCostText = computed<string>(() => {
  const u = usageInfo.value
  if (!u) return ''
  const cost = Number(u.cost)
  if (!Number.isFinite(cost) || cost <= 0) return ''
  if (cost >= 1) return `¥${cost.toFixed(2)}`
  return `¥${cost.toFixed(4)}`
})

const usageTitle = computed<string>(() => {
  const u = usageInfo.value
  if (!u) return ''
  const p = Number(u.prompt_tokens) || 0
  const c = Number(u.completion_tokens) || 0
  const t = Number(u.total_tokens) || p + c
  return `输入 ${p} tokens / 输出 ${c} tokens / 合计 ${t} tokens`
})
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


.done-usage {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  font-weight: 400;
  color: #6b7280;
  white-space: nowrap;
  flex-shrink: 0;
}

.usage-cost {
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
/* ====== 超长结果分页条 ====== */
.result-pager {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-top: 8px;
  padding: 6px 4px 0;
  border-top: 1px dashed #eef1f5;
  font-size: 12px;
  color: #64748b;
}
.pager-btn {
  height: 24px;
  padding: 0 9px;
  font-size: 12px;
  line-height: 1;
  color: #475569;
  background: #f8fafc;
  border: 1px solid #e5eaf1;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.15s ease;
  white-space: nowrap;
}
.pager-btn:hover:not(:disabled) {
  color: #1f2937;
  background: #eef2f7;
  border-color: #d8e0ea;
}
.pager-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.pager-info {
  flex: 1 1 auto;
  min-width: 140px;
  text-align: center;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}
.pager-info b {
  color: #334155;
  font-weight: 600;
}
.pager-sub {
  color: #a3aebd;
  font-size: 11px;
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
/* 单行超长内容（如无换行的大 JSON）也不会把卡片撑爆 */
.result-content {
  max-height: 60vh;
  overflow-y: auto;
  overflow-x: hidden;
}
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
</style>