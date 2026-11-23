<template>
  <div class="log-management">
    <div class="page-header">
      <h2>
        <FileTextOutlined /> 日志管理
      </h2>
      <a-space>
        <a-button @click="refreshAll" :loading="anyLoading">
          <template #icon><ReloadOutlined /></template>
          刷新
        </a-button>
      </a-space>
    </div>

    <a-tabs v-model:activeKey="activeTab">
      <!-- ═══════════ 执行日志 Tab ═══════════ -->
      <a-tab-pane key="execution" tab="执行日志">
        <div class="filter-bar">
          <a-space wrap>
            <a-select
              v-model:value="execFilter.eventType"
              placeholder="事件类型"
              allow-clear
              style="width: 130px"
              :options="toOptions(execOptions.eventTypes)"
            />
            <a-select
              v-model:value="execFilter.toolName"
              placeholder="工具名"
              allow-clear
              show-search
              style="width: 150px"
              :options="toOptions(execOptions.toolNames)"
            />
            <a-select
              v-model:value="execFilter.status"
              placeholder="状态"
              allow-clear
              style="width: 110px"
              :options="[
                { label: '成功', value: 'success' },
                { label: '失败', value: 'error' },
                { label: '运行中', value: 'running' },
              ]"
            />
            <a-input
              v-model:value="execFilter.keyword"
              placeholder="关键词搜索"
              allow-clear
              style="width: 180px"
              @pressEnter="loadExecutionLogs(1)"
            />
            <a-range-picker v-model:value="execDateRange" style="width: 240px" />
            <a-checkbox v-model:checked="execFilter.onlyError">只看错误</a-checkbox>
            <a-button type="primary" @click="loadExecutionLogs(1)">
              <template #icon><SearchOutlined /></template>
              查询
            </a-button>
            <a-button @click="resetExecFilter">重置</a-button>
          </a-space>
        </div>

        <div v-if="execStats" class="stats-cards">
          <a-card size="small" class="stat-card">
            <div class="stat-label">总日志</div>
            <div class="stat-value">{{ execStats.total || 0 }}</div>
          </a-card>
          <a-card size="small" class="stat-card error-card">
            <div class="stat-label">错误数</div>
            <div class="stat-value">{{ execStats.errorCount || 0 }}</div>
          </a-card>
          <a-card size="small" class="stat-card">
            <div class="stat-label">事件类型</div>
            <div class="stat-value small">{{ Object.keys(execStats.byEvent || {}).length }}</div>
          </a-card>
          <a-card size="small" class="stat-card">
            <div class="stat-label">使用工具</div>
            <div class="stat-value small">{{ Object.keys(execStats.byTool || {}).length }}</div>
          </a-card>
        </div>

        <a-table
          :columns="execColumns"
          :data-source="execLogs"
          :loading="execLoading"
          row-key="id"
          :pagination="{
            current: execPage,
            pageSize: execPageSize,
            total: execTotal,
            showSizeChanger: true,
            showTotal: (t: number) => `共 ${t} 条`,
            onChange: (p: number, ps: number) => { execPage = p; execPageSize = ps; loadExecutionLogs() },
          }"
          size="small"
          :scroll="{ x: 1200 }"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'eventType'">
              <a-tag :color="eventTypeColor(record.eventType)">{{ record.eventType }}</a-tag>
            </template>
            <template v-if="column.key === 'toolName'">
              <span v-if="record.toolName">{{ record.toolName }}</span>
              <span v-else class="muted">—</span>
            </template>
            <template v-if="column.key === 'status'">
              <a-tag v-if="record.error" color="red">失败</a-tag>
              <a-tag v-else-if="record.status === 'running'" color="processing">运行中</a-tag>
              <a-tag v-else color="green">成功</a-tag>
            </template>
            <template v-if="column.key === 'description'">
              <div class="desc-cell" :title="record.description || ''">{{ record.description || '—' }}</div>
            </template>
            <template v-if="column.key === 'sessionId'">
              <span class="mono" :title="record.sessionId">{{ shortId(record.sessionId) }}</span>
            </template>
            <template v-if="column.key === 'createdAt'">
              <span class="mono">{{ formatTime(record.createdAt) }}</span>
            </template>
            <template v-if="column.key === 'action'">
              <a-button size="small" type="link" @click="showExecDetail(record)">详情</a-button>
            </template>
          </template>
        </a-table>
      </a-tab-pane>

      <!-- ═══════════ 变更日志 Tab ═══════════ -->
      <a-tab-pane key="change" tab="变更日志">
        <div class="filter-bar">
          <a-space wrap>
            <a-input
              v-model:value="changeFilter.keyword"
              placeholder="搜索文件名/描述/路径"
              allow-clear
              style="width: 220px"
              @pressEnter="loadChangeLogs(1)"
            />
            <a-select
              v-model:value="changeFilter.changeType"
              placeholder="变更类型"
              allow-clear
              style="width: 130px"
              :options="[
                { label: '新建', value: 'create' },
                { label: '修改', value: 'modify' },
                { label: '删除', value: 'delete' },
              ]"
            />
            <a-select
              v-model:value="changeFilter.fileType"
              placeholder="文件类型"
              allow-clear
              style="width: 120px"
              :options="[
                { label: '代码', value: 'code' },
                { label: '配置', value: 'config' },
                { label: '文档', value: 'doc' },
                { label: '图片', value: 'image' },
                { label: '其他', value: 'other' },
              ]"
            />
            <a-range-picker v-model:value="changeDateRange" style="width: 240px" />
            <a-button type="primary" @click="loadChangeLogs(1)">
              <template #icon><SearchOutlined /></template>
              查询
            </a-button>
            <a-button @click="resetChangeFilter">重置</a-button>
            <a-button danger @click="clearAllChangeLogs">
              <template #icon><DeleteOutlined /></template>
              清空全部
            </a-button>
          </a-space>
        </div>

        <a-table
          :columns="changeColumns"
          :data-source="changeLogs"
          :loading="changeLoading"
          row-key="id"
          :pagination="{
            current: changePage,
            pageSize: changePageSize,
            total: changeTotal,
            showSizeChanger: true,
            showTotal: (t: number) => `共 ${t} 条`,
            onChange: (p: number, ps: number) => { changePage = p; changePageSize = ps; loadChangeLogs() },
          }"
          size="small"
          :scroll="{ x: 1100 }"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'fileName'">
              <a-button type="link" size="small" style="padding:0" @click="showChangeDetail(record.id)">
                <FileOutlined /> {{ record.fileName }}
              </a-button>
            </template>
            <template v-if="column.key === 'fileType'">
              <a-tag>{{ record.fileType || 'other' }}</a-tag>
            </template>
            <template v-if="column.key === 'changeType'">
              <a-tag :color="changeTypeColor(record.changeType)">{{ changeTypeLabel(record.changeType) }}</a-tag>
            </template>
            <template v-if="column.key === 'description'">
              <div class="desc-cell" :title="record.description || ''">{{ record.description || '—' }}</div>
            </template>
            <template v-if="column.key === 'projectName'">
              <span v-if="record.projectName">{{ record.projectName }}</span>
              <span v-else class="muted">—</span>
            </template>
            <template v-if="column.key === 'relativePath'">
              <span class="mono small-text" :title="record.relativePath">{{ record.relativePath || '—' }}</span>
            </template>
            <template v-if="column.key === 'createdAt'">
              <span class="mono">{{ formatTime(record.createdAt) }}</span>
            </template>
            <template v-if="column.key === 'action'">
              <a-space>
                <a-button size="small" type="link" @click="showChangeDetail(record.id)">详情</a-button>
                <a-button size="small" type="link" danger @click="deleteChangeLog(record.id)">删除</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
      </a-tab-pane>

      <!-- ═══════════ 进程日志 Tab ═══════════ -->
      <a-tab-pane key="process" tab="进程日志">
        <div class="filter-bar">
          <a-space wrap>
            <a-select
              v-model:value="procFilter.processId"
              placeholder="选择进程"
              allow-clear
              show-search
              option-filter-prop="label"
              style="width: 200px"
              :options="procFilterOptions"
            />
            <a-select
              v-model:value="procFilter.stream"
              placeholder="输出流"
              allow-clear
              style="width: 120px"
              :options="[
                { label: '标准输出', value: 'stdout' },
                { label: '标准错误', value: 'stderr' },
                { label: '系统', value: 'system' },
              ]"
            />
            <a-input
              v-model:value="procFilter.keyword"
              placeholder="关键词"
              allow-clear
              style="width: 180px"
              @pressEnter="loadProcessLogs(1)"
            />
            <a-range-picker v-model:value="procDateRange" style="width: 240px" />
            <a-button type="primary" @click="loadProcessLogs(1)">
              <template #icon><SearchOutlined /></template>
              查询
            </a-button>
            <a-button @click="resetProcFilter">重置</a-button>
            <a-button danger @click="clearProcessLogs">
              <template #icon><DeleteOutlined /></template>
              清空日志
            </a-button>
          </a-space>
        </div>

        <a-table
          :columns="procColumns"
          :data-source="procLogs"
          :loading="procLoading"
          row-key="id"
          :pagination="{
            current: procPage,
            pageSize: procPageSize,
            total: procTotal,
            showSizeChanger: true,
            showTotal: (t: number) => `共 ${t} 条`,
            onChange: (p: number, ps: number) => { procPage = p; procPageSize = ps; loadProcessLogs() },
          }"
          size="small"
          :scroll="{ x: 900 }"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'stream'">
              <a-tag :color="streamColor(record.stream)">{{ streamLabel(record.stream) }}</a-tag>
            </template>
            <template v-if="column.key === 'processName'">
              <span>{{ record.processName || `#${record.processId}` }}</span>
            </template>
            <template v-if="column.key === 'line'">
              <div class="log-line mono" :title="record.line">{{ record.line }}</div>
            </template>
            <template v-if="column.key === 'createdAt'">
              <span class="mono">{{ formatTime(record.createdAt) }}</span>
            </template>
          </template>
        </a-table>
      </a-tab-pane>
    </a-tabs>

    <!-- 执行日志详情抽屉 -->
    <a-drawer
      v-model:open="execDetailOpen"
      title="执行日志详情"
      width="760"
      placement="right"
    >
      <a-descriptions v-if="execDetail" bordered :column="1" size="small">
        <a-descriptions-item label="ID">{{ execDetail.id }}</a-descriptions-item>
        <a-descriptions-item label="事件类型">
          <a-tag :color="eventTypeColor(execDetail.eventType)">{{ execDetail.eventType }}</a-tag>
        </a-descriptions-item>
        <a-descriptions-item label="会话 ID">{{ execDetail.sessionId || '—' }}</a-descriptions-item>
        <a-descriptions-item label="消息 ID">{{ execDetail.messageId || '—' }}</a-descriptions-item>
        <a-descriptions-item label="轮次">{{ execDetail.round || '—' }}</a-descriptions-item>
        <a-descriptions-item label="工具名">{{ execDetail.toolName || '—' }}</a-descriptions-item>
        <a-descriptions-item label="描述">{{ execDetail.description || '—' }}</a-descriptions-item>
        <a-descriptions-item label="状态">
          <a-tag v-if="execDetail.error" color="red">失败</a-tag>
          <a-tag v-else-if="execDetail.status === 'running'" color="processing">运行中</a-tag>
          <a-tag v-else color="green">成功</a-tag>
        </a-descriptions-item>
        <a-descriptions-item label="创建时间">{{ formatTime(execDetail.createdAt) }}</a-descriptions-item>
        <a-descriptions-item label="开始时间">{{ execDetail.startedAt ? formatTime(execDetail.startedAt) : '—' }}</a-descriptions-item>
        <a-descriptions-item label="完成时间">{{ execDetail.completedAt ? formatTime(execDetail.completedAt) : '—' }}</a-descriptions-item>
        <a-descriptions-item v-if="execDetail.toolArgs" label="工具参数">
          <pre class="detail-code">{{ stringify(execDetail.toolArgs) }}</pre>
        </a-descriptions-item>
        <a-descriptions-item v-if="execDetail.result" label="结果">
          <pre class="detail-code">{{ stringify(execDetail.result) }}</pre>
        </a-descriptions-item>
        <a-descriptions-item v-if="execDetail.error" label="错误信息">
          <pre class="detail-code error-text">{{ stringify(execDetail.error) }}</pre>
        </a-descriptions-item>
        <a-descriptions-item v-if="execDetail.content" label="内容">
          <pre class="detail-code">{{ stringify(execDetail.content) }}</pre>
        </a-descriptions-item>
      </a-descriptions>
    </a-drawer>

    <!-- 变更日志详情抽屉 -->
    <a-drawer
      v-model:open="changeDetailOpen"
      title="变更日志详情"
      width="900"
      placement="right"
    >
      <template v-if="changeDetail">
        <a-descriptions bordered :column="1" size="small" style="margin-bottom:16px">
          <a-descriptions-item label="文件名">{{ changeDetail.fileName }}</a-descriptions-item>
          <a-descriptions-item label="文件路径">{{ changeDetail.relativePath || changeDetail.filePath }}</a-descriptions-item>
          <a-descriptions-item label="变更类型">
            <a-tag :color="changeTypeColor(changeDetail.changeType)">{{ changeTypeLabel(changeDetail.changeType) }}</a-tag>
          </a-descriptions-item>
          <a-descriptions-item label="文件类型">{{ changeDetail.fileType || 'other' }}</a-descriptions-item>
          <a-descriptions-item label="项目">{{ changeDetail.projectName || changeDetail.projectId || '—' }}</a-descriptions-item>
          <a-descriptions-item label="描述">{{ changeDetail.description || '—' }}</a-descriptions-item>
          <a-descriptions-item label="操作者">{{ changeDetail.operatorName || changeDetail.operator || '—' }}</a-descriptions-item>
          <a-descriptions-item label="创建时间">{{ formatTime(changeDetail.createdAt) }}</a-descriptions-item>
        </a-descriptions>
        <a-tabs v-if="changeDetail.oldCode || changeDetail.newCode" size="small">
          <a-tab-pane v-if="changeDetail.oldCode" key="old" tab="旧代码">
            <pre class="diff-code">{{ changeDetail.oldCode }}</pre>
          </a-tab-pane>
          <a-tab-pane v-if="changeDetail.newCode" key="new" tab="新代码">
            <pre class="diff-code">{{ changeDetail.newCode }}</pre>
          </a-tab-pane>
        </a-tabs>
        <a-empty v-else description="无代码变更内容" />
      </template>
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted, computed, watch } from 'vue'
import { message, Modal } from 'ant-design-vue'
import {
  FileTextOutlined,
  ReloadOutlined,
  SearchOutlined,
  DeleteOutlined,
  FileOutlined,
} from '@ant-design/icons-vue'
import { api } from '@/api/client'

// ==================== 状态 ====================
const activeTab = ref('execution')

// 执行日志
const execLogs = ref<any[]>([])
const execTotal = ref(0)
const execPage = ref(1)
const execPageSize = ref(20)
const execLoading = ref(false)
const execOptions = ref<any>({})
const execStats = ref<any>(null)
const execDetail = ref<any>(null)
const execDetailOpen = ref(false)
const execFilter = reactive({
  eventType: undefined as string | undefined,
  toolName: undefined as string | undefined,
  status: undefined as string | undefined,
  keyword: '',
  onlyError: false,
})
const execDateRange = ref<any>(null)

// 变更日志
const changeLogs = ref<any[]>([])
const changeTotal = ref(0)
const changePage = ref(1)
const changePageSize = ref(20)
const changeLoading = ref(false)
const changeFilter = reactive({
  keyword: '',
  changeType: undefined as string | undefined,
  fileType: undefined as string | undefined,
})
const changeDateRange = ref<any>(null)
const changeDetail = ref<any>(null)
const changeDetailOpen = ref(false)

// 进程日志
const procLogs = ref<any[]>([])
const procTotal = ref(0)
const procPage = ref(1)
const procPageSize = ref(50)
const procLoading = ref(false)
const procFilter = reactive({
  processId: undefined as number | undefined,
  stream: undefined as string | undefined,
  keyword: '',
})
const procDateRange = ref<any>(null)
const procFilterOptions = ref<Array<{ label: string; value: number }>>([])

const anyLoading = computed(() => execLoading.value || changeLoading.value || procLoading.value)

// ==================== 表格列定义 ====================
const execColumns = [
  { title: 'ID', key: 'id', width: 70, dataIndex: 'id' },
  { title: '事件类型', key: 'eventType', width: 110 },
  { title: '工具名', key: 'toolName', width: 130 },
  { title: '状态', key: 'status', width: 80 },
  { title: '描述', key: 'description', width: 240, ellipsis: true },
  { title: '会话', key: 'sessionId', width: 100 },
  { title: '时间', key: 'createdAt', width: 160 },
  { title: '操作', key: 'action', width: 70, fixed: 'right' },
]

const changeColumns = [
  { title: '文件名', key: 'fileName', width: 200, ellipsis: true },
  { title: '类型', key: 'fileType', width: 80 },
  { title: '变更', key: 'changeType', width: 80 },
  { title: '描述', key: 'description', width: 260, ellipsis: true },
  { title: '项目', key: 'projectName', width: 110 },
  { title: '路径', key: 'relativePath', width: 220, ellipsis: true },
  { title: '时间', key: 'createdAt', width: 160 },
  { title: '操作', key: 'action', width: 110, fixed: 'right' },
]

const procColumns = [
  { title: 'ID', key: 'id', width: 70, dataIndex: 'id' },
  { title: '进程', key: 'processName', width: 120 },
  { title: '流', key: 'stream', width: 90 },
  { title: '内容', key: 'line', width: 500, ellipsis: true },
  { title: '时间', key: 'createdAt', width: 160 },
]

// ==================== 格式化辅助 ====================
function formatTime(t: string | null | undefined): string {
  if (!t) return '—'
  try {
    const d = new Date(t)
    if (isNaN(d.getTime())) return t
    return d.toLocaleString('zh-CN', { hour12: false })
  } catch { return t }
}

function shortId(id: string | null | undefined): string {
  if (!id) return '—'
  return id.length > 12 ? id.slice(0, 12) + '…' : id
}

function stringify(v: any): string {
  if (v === null || v === undefined) return ''
  if (typeof v === 'string') return v
  try { return JSON.stringify(v, null, 2) } catch { return String(v) }
}

function eventTypeColor(t: string): string {
  const map: Record<string, string> = {
    'ai_chat': 'blue',
    'tool_call': 'purple',
    'tool_response': 'green',
    'tool_error': 'red',
    'file_change': 'orange',
    'autonomous_reason': 'cyan',
  }
  return map[t] || 'default'
}

function changeTypeColor(t: string): string {
  const map: Record<string, string> = {
    'create': 'green',
    'modify': 'blue',
    'delete': 'red',
  }
  return map[t] || 'default'
}

function changeTypeLabel(t: string): string {
  const map: Record<string, string> = {
    'create': '新建',
    'modify': '修改',
    'delete': '删除',
  }
  return map[t] || t
}

function streamColor(s: string): string {
  const map: Record<string, string> = {
    'stdout': 'blue',
    'stderr': 'red',
    'system': 'orange',
  }
  return map[s] || 'default'
}

function streamLabel(s: string): string {
  const map: Record<string, string> = {
    'stdout': '标准输出',
    'stderr': '标准错误',
    'system': '系统',
  }
  return map[s] || s
}

function dateRangeToParams(range: any): { startTime?: string; endTime?: string } {
  if (!range || range.length !== 2) return {}
  const start = range[0] ? range[0].format('YYYY-MM-DDTHH:mm:ss') : undefined
  const end = range[1] ? range[1].format('YYYY-MM-DDTHH:mm:ss') : undefined
  return { startTime: start, endTime: end }
}

function toOptions(items: any[] | undefined): Array<{ label: string; value: string }> {
  if (!items) return []
  return items.map(t => ({ label: String(t), value: String(t) }))
}


// ==================== 执行日志 ====================
async function loadExecutionLogs(page?: number) {
  if (page) execPage.value = page
  execLoading.value = true
  try {
    const rangeParams = dateRangeToParams(execDateRange.value)
    const res = await api.listExecutionLogs({
      page: execPage.value,
      pageSize: execPageSize.value,
      eventType: execFilter.eventType,
      toolName: execFilter.toolName,
      status: execFilter.status,
      keyword: execFilter.keyword || undefined,
      onlyError: execFilter.onlyError || undefined,
      ...rangeParams,
    })
    execLogs.value = res.list || []
    execTotal.value = res.total || 0
    // 同时加载统计
    const stats = await api.getExecutionLogsStats({
      eventType: execFilter.eventType,
      toolName: execFilter.toolName,
      status: execFilter.status,
      keyword: execFilter.keyword || undefined,
      onlyError: execFilter.onlyError || undefined,
      ...rangeParams,
    })
    execStats.value = stats
  } catch (e: any) {
    message.error('加载执行日志失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    execLoading.value = false
  }
}

async function loadExecOptions() {
  try {
    execOptions.value = await api.getExecutionLogsOptions()
  } catch (e: any) {
    console.warn('加载筛选选项失败', e)
  }
}

async function showExecDetail(record: any) {
  try {
    execDetail.value = await api.getExecutionLogDetail(record.id)
    execDetailOpen.value = true
  } catch (e: any) {
    message.error('获取详情失败: ' + (e?.response?.data?.error || e.message))
  }
}

function resetExecFilter() {
  execFilter.eventType = undefined
  execFilter.toolName = undefined
  execFilter.status = undefined
  execFilter.keyword = ''
  execFilter.onlyError = false
  execDateRange.value = null
  loadExecutionLogs(1)
}

// ==================== 变更日志 ====================
async function loadChangeLogs(page?: number) {
  if (page) changePage.value = page
  changeLoading.value = true
  try {
    const rangeParams = dateRangeToParams(changeDateRange.value)
    // 有搜索关键词时使用 search 接口
    if (changeFilter.keyword) {
      // 先把当前关键词清除，搜索需要单独的API
      message.info('使用搜索模式...')
      const results = await api.searchChangeLogs(
        changeFilter.keyword,
        changePageSize.value
      )
      // search返回数组，手动分页
      changeLogs.value = results.slice(0, changePageSize.value)
      changeTotal.value = results.length
    } else {
      const results = await api.listChangeLogs({
        changeType: changeFilter.changeType,
        fileType: changeFilter.fileType,
        ...rangeParams,
        limit: changePageSize.value,
        offset: (changePage.value - 1) * changePageSize.value,
      })
      changeLogs.value = results
      // listChangeLogs不返回total，用len作为近似值
      changeTotal.value = results.length < changePageSize.value ? results.length + (changePage.value - 1) * changePageSize.value : results.length + changePageSize.value
    }
  } catch (e: any) {
    message.error('加载变更日志失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    changeLoading.value = false
  }
}

async function showChangeDetail(id: number) {
  try {
    changeDetail.value = await api.getChangeLogDetail(id)
    changeDetailOpen.value = true
  } catch (e: any) {
    message.error('获取详情失败: ' + (e?.response?.data?.error || e.message))
  }
}

async function deleteChangeLog(id: number) {
  Modal.confirm({
    title: '确认删除',
    content: '确定删除这条变更日志吗？该操作不可恢复。',
    okType: 'danger',
    async onOk() {
      try {
        await api.deleteChangeLog(id)
        message.success('已删除')
        loadChangeLogs()
      } catch (e: any) {
        message.error('删除失败: ' + (e?.response?.data?.error || e.message))
      }
    },
  })
}

async function clearAllChangeLogs() {
  Modal.confirm({
    title: '清空全部变更日志',
    content: '确定清空所有变更日志吗？该操作不可恢复！',
    okType: 'danger',
    async onOk() {
      try {
        await api.clearChangeLogs()
        message.success('已清空')
        loadChangeLogs()
      } catch (e: any) {
        message.error('清空失败: ' + (e?.response?.data?.error || e.message))
      }
    },
  })
}

function resetChangeFilter() {
  changeFilter.keyword = ''
  changeFilter.changeType = undefined
  changeFilter.fileType = undefined
  changeDateRange.value = null
  loadChangeLogs(1)
}

// ==================== 进程日志 ====================
async function loadProcessLogs(page?: number) {
  if (page) procPage.value = page
  procLoading.value = true
  try {
    const rangeParams = dateRangeToParams(procDateRange.value)
    const res = await api.listProcessLogs({
      page: procPage.value,
      pageSize: procPageSize.value,
      processId: procFilter.processId,
      stream: procFilter.stream as 'stdout' | 'stderr' | 'system' | undefined,
      keyword: procFilter.keyword || undefined,
      ...rangeParams,
    })
    procLogs.value = res.items || []
    procTotal.value = res.total || 0
  } catch (e: any) {
    message.error('加载进程日志失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    procLoading.value = false
  }
}

async function loadProcOptions() {
  try {
    const opts = await api.getProcessLogsOptions()
    procFilterOptions.value = (opts || []).map((p: any) => ({
      label: `${p.processName || p.name || `进程#${p.processId}`} (#${p.processId})`,
      value: p.processId,
    }))
  } catch (e: any) {
    console.warn('加载进程选项失败', e)
  }
}

async function clearProcessLogs() {
  Modal.confirm({
    title: '清空进程日志',
    content: procFilter.processId 
      ? `确定清空该进程的所有日志吗？` 
      : '确定清空所有进程日志吗？该操作不可恢复！',
    okType: 'danger',
    async onOk() {
      try {
        const res = await api.clearProcessLogs(procFilter.processId)
        if (res.ok) {
          message.success('已清空')
          loadProcessLogs()
        }
      } catch (e: any) {
        message.error('清空失败: ' + (e?.response?.data?.error || e.message))
      }
    },
  })
}

function resetProcFilter() {
  procFilter.processId = undefined
  procFilter.stream = undefined
  procFilter.keyword = ''
  procDateRange.value = null
  loadProcessLogs(1)
}

function refreshAll() {
  if (activeTab.value === 'execution') loadExecutionLogs()
  else if (activeTab.value === 'change') loadChangeLogs()
  else loadProcessLogs()
}

// 切换Tab时加载对应数据
watch(activeTab, (tab) => {
  if (tab === 'execution' && execLogs.value.length === 0) {
    loadExecutionLogs()
    loadExecOptions()
  } else if (tab === 'change' && changeLogs.value.length === 0) {
    loadChangeLogs()
  } else if (tab === 'process' && procLogs.value.length === 0) {
    loadProcessLogs()
    loadProcOptions()
  }
})

// ==================== 初始化 ====================
onMounted(() => {
  loadExecutionLogs()
  loadExecOptions()
  loadChangeLogs()
  loadProcessLogs()
  loadProcOptions()
})
</script>

<style scoped>
.log-management {
  padding: 4px;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
}

.page-header h2 {
  margin: 0;
  font-size: 18px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.filter-bar {
  margin-bottom: 16px;
}

.stats-cards {
  display: flex;
  gap: 12px;
  margin-bottom: 16px;
}

.stat-card {
  flex: 1;
  text-align: center;
  min-width: 120px;
}

.stat-card .ant-card-body {
  padding: 12px;
}

.stat-label {
  font-size: 12px;
  color: #8c8c8c;
  margin-bottom: 4px;
}

.stat-value {
  font-size: 22px;
  font-weight: 600;
  color: #1677ff;
}

.stat-value.small {
  font-size: 16px;
}

.error-card .stat-value {
  color: #ff4d4f;
}

.muted {
  color: #bbb;
}

.mono {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
}

.small-text {
  font-size: 11px;
}

.desc-cell {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}

.log-line {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}

.detail-code {
  background: #f6f8fa;
  border: 1px solid #e5e7eb;
  border-radius: 4px;
  padding: 8px;
  font-size: 12px;
  line-height: 1.6;
  max-height: 400px;
  overflow: auto;
  margin: 0;
  white-space: pre-wrap;
  word-break: break-all;
}

.diff-code {
  background: #1f2430;
  color: #d6deeb;
  padding: 12px;
  border-radius: 6px;
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.6;
  max-height: 500px;
  overflow: auto;
  margin: 0;
  white-space: pre-wrap;
  word-break: break-all;
}

.error-text {
  color: #d4380d;
}
</style>