<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import {
  DatabaseOutlined,
  ReloadOutlined,
  PlusOutlined,
  ConsoleSqlOutlined,
  PlayCircleOutlined,
  ApiOutlined,
} from '@ant-design/icons-vue'
import { api, type DbConnectionRecord, type DbType, type DbQueryResult } from '../api/client'

const DEFAULT_PORTS: Record<DbType, number> = { mysql: 3306, postgres: 5432, dm: 5236 }

const connections = ref<DbConnectionRecord[]>([])
const loading = ref(false)
const keyword = ref('')

const modalOpen = ref(false)
const editing = ref<DbConnectionRecord | null>(null)
const saving = ref(false)
const testingForm = ref(false)
const testResult = ref<{ ok: boolean; message: string; durationMs: number } | null>(null)

const form = ref({
  name: '',
  type: 'mysql' as DbType,
  host: '',
  port: 3306,
  username: '',
  password: '',
  database: '',
  schema: '',
  description: '',
})

const testingId = ref('')

const queryOpen = ref(false)
const queryConn = ref<DbConnectionRecord | null>(null)
const sqlText = ref('')
const querying = ref(false)
const queryResult = ref<DbQueryResult | null>(null)
const queryError = ref('')
const queryMeta = ref('')

const columns = [
  { title: '连接名称', key: 'name', width: 180 },
  { title: '类型', key: 'type', width: 110 },
  { title: '地址', key: 'address', width: 180 },
  { title: '数据库', key: 'database', width: 160 },
  { title: '操作', key: 'action', width: 260 },
]

const resultColumns = computed(() =>
  (queryResult.value?.columns || []).map(c => ({
    title: c,
    dataIndex: c,
    key: c,
    ellipsis: true,
    width: 160,
  })),
)

const resultRows = computed(() =>
  (queryResult.value?.rows || []).map((r, i) => ({ ...r, __idx: i })),
)

function typeLabel(t: DbType) {
  return t === 'mysql' ? 'MySQL' : t === 'postgres' ? 'PostgreSQL' : '达梦 DM'
}

function typeColor(t: DbType) {
  return t === 'mysql' ? 'blue' : t === 'postgres' ? 'geekblue' : 'orange'
}

async function loadConnections() {
  loading.value = true
  try {
    connections.value = await api.listDatabases(keyword.value)
  } catch (e: any) {
    message.error('加载失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    loading.value = false
  }
}

function showAddModal() {
  editing.value = null
  testResult.value = null
  form.value = {
    name: '', type: 'mysql', host: '', port: 3306,
    username: '', password: '', database: '', schema: '', description: '',
  }
  modalOpen.value = true
}

function showEditModal(rec: DbConnectionRecord) {
  editing.value = rec
  testResult.value = null
  form.value = {
    name: rec.name,
    type: rec.type,
    host: rec.host,
    port: rec.port,
    username: rec.username,
    password: '',
    database: rec.database,
    schema: rec.schema || '',
    description: rec.description || '',
  }
  modalOpen.value = true
}

function onTypeChange(t: DbType) {
  form.value.port = DEFAULT_PORTS[t]
}

async function testForm() {
  if (!form.value.host.trim()) return message.warning('请填写主机地址')
  testingForm.value = true
  testResult.value = null
  try {
    const payload: any = { ...form.value }
    // 编辑时密码留空表示沿用原密码
    if (editing.value && !payload.password) {
      payload.password = '******'
    }
    testResult.value = await api.testDatabaseConfig(payload)
  } catch (e: any) {
    testResult.value = { ok: false, message: e?.response?.data?.error || e.message, durationMs: 0 }
  } finally {
    testingForm.value = false
  }
}

async function saveConnection() {
  if (!form.value.name.trim()) return message.warning('请填写连接名称')
  if (!form.value.host.trim()) return message.warning('请填写主机地址')

  saving.value = true
  try {
    const payload: any = { ...form.value }
    if (editing.value) {
      if (!payload.password) delete payload.password
      await api.updateDatabase(editing.value.id, payload)
      message.success('已更新')
    } else {
      await api.createDatabase(payload)
      message.success('已新增')
    }
    modalOpen.value = false
    await loadConnections()
  } catch (e: any) {
    message.error('保存失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    saving.value = false
  }
}

async function testConn(rec: DbConnectionRecord) {
  testingId.value = rec.id
  try {
    const r = await api.testDatabase(rec.id)
    if (r.ok) message.success(`连接成功（${r.durationMs}ms）`)
    else message.error('连接失败: ' + r.message)
  } catch (e: any) {
    message.error('测试失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    testingId.value = ''
  }
}

function deleteConn(rec: DbConnectionRecord) {
  Modal.confirm({
    title: '确认删除',
    content: `确定删除数据库连接「${rec.name}」吗？`,
    okType: 'danger',
    async onOk() {
      try {
        await api.deleteDatabase(rec.id)
        message.success('已删除')
        await loadConnections()
      } catch (e: any) {
        message.error('删除失败: ' + (e?.response?.data?.error || e.message))
      }
    },
  })
}

function openQuery(rec: DbConnectionRecord) {
  queryConn.value = rec
  queryResult.value = null
  queryError.value = ''
  queryMeta.value = ''
  queryOpen.value = true
}

function clearQuery() {
  sqlText.value = ''
  queryResult.value = null
  queryError.value = ''
  queryMeta.value = ''
}

async function runQuery() {
  if (!queryConn.value) return
  if (!sqlText.value.trim()) return message.warning('请输入 SQL')

  querying.value = true
  queryError.value = ''
  queryResult.value = null
  queryMeta.value = ''
  try {
    const r = await api.queryDatabase(queryConn.value.id, sqlText.value)
    queryResult.value = r
    queryMeta.value = r.columns.length
      ? `${r.rowCount} 行 · ${r.durationMs}ms`
      : `影响 ${r.affectedRows ?? 0} 行 · ${r.durationMs}ms`
  } catch (e: any) {
    queryError.value = e?.response?.data?.error || e.message
  } finally {
    querying.value = false
  }
}

function onSqlKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    runQuery()
  }
}

onMounted(loadConnections)
</script>


<template>
  <div class="database-management">
    <div class="page-header">
      <h2>
        <DatabaseOutlined /> 数据库管理
      </h2>
      <a-space>
        <a-input-search
          v-model:value="keyword"
          placeholder="检索连接名称 / 主机 / 库名 / 描述"
          style="width: 300px"
          allow-clear
          @search="loadConnections"
        />
        <a-button @click="loadConnections" :loading="loading">
          <template #icon><ReloadOutlined /></template>
          刷新
        </a-button>
        <a-button type="primary" @click="showAddModal">
          <template #icon><PlusOutlined /></template>
          新增连接
        </a-button>
      </a-space>
    </div>

    <a-alert
      type="info"
      show-icon
      style="margin-bottom: 16px"
      message="支持 MySQL、PostgreSQL、达梦（DM）数据库"
      description="保存连接后可测试连通性并执行 SQL 查询。查询结果最多返回 1000 行，一次只能执行一条语句。"
    />

    <a-table
      :columns="columns"
      :data-source="connections"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <strong>{{ record.name }}</strong>
          <div v-if="record.description" class="desc">{{ record.description }}</div>
        </template>
        <template v-if="column.key === 'type'">
          <a-tag :color="typeColor(record.type)">{{ typeLabel(record.type) }}</a-tag>
        </template>
        <template v-if="column.key === 'address'">
          <a-typography-text code>{{ record.host }}:{{ record.port }}</a-typography-text>
        </template>
        <template v-if="column.key === 'database'">
          <span>{{ record.database || '-' }}</span>
          <div v-if="record.schema" class="desc">schema: {{ record.schema }}</div>
        </template>
        <template v-if="column.key === 'action'">
          <a-space>
            <a-button size="small" type="primary" ghost @click="openQuery(record)">
              <template #icon><ConsoleSqlOutlined /></template>
              查询
            </a-button>
            <a-button size="small" :loading="testingId === record.id" @click="testConn(record)">
              测试
            </a-button>
            <a-button size="small" type="link" @click="showEditModal(record)">编辑</a-button>
            <a-button size="small" type="link" danger @click="deleteConn(record)">删除</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- 新增/编辑弹窗 -->
    <a-modal
      v-model:open="modalOpen"
      :title="editing ? '编辑数据库连接' : '新增数据库连接'"
      :confirm-loading="saving"
      @ok="saveConnection"
      width="680px"
    >
      <a-form :model="form" layout="vertical">
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="连接名称" required>
              <a-input v-model:value="form.name" placeholder="如 生产订单库" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="数据库类型" required>
              <a-select v-model:value="form.type" @change="onTypeChange">
                <a-select-option value="mysql">MySQL</a-select-option>
                <a-select-option value="postgres">PostgreSQL</a-select-option>
                <a-select-option value="dm">达梦 DM</a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="16">
            <a-form-item label="主机地址" required>
              <a-input v-model:value="form.host" placeholder="如 127.0.0.1" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item label="端口" required>
              <a-input-number v-model:value="form.port" :min="1" :max="65535" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="用户名">
              <a-input v-model:value="form.username" placeholder="如 root" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="密码">
              <a-input-password v-model:value="form.password" placeholder="编辑时留空表示不修改" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="数据库名">
              <a-input v-model:value="form.database" placeholder="如 order_db" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="Schema（可选）">
              <a-input v-model:value="form.schema" placeholder="PostgreSQL / 达梦 可指定" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="描述">
          <a-input v-model:value="form.description" placeholder="可选" />
        </a-form-item>
        <a-form-item>
          <a-space>
            <a-button :loading="testingForm" @click="testForm">
              <template #icon><ApiOutlined /></template>
              测试连接
            </a-button>
            <span v-if="testResult" :class="testResult.ok ? 'test-ok' : 'test-err'">
              {{ testResult.ok ? '✓' : '✗' }} {{ testResult.message }}
              <span v-if="testResult.ok">（{{ testResult.durationMs }}ms）</span>
            </span>
          </a-space>
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 查询抽屉 -->
    <a-drawer
      v-model:open="queryOpen"
      :title="`SQL 查询 - ${queryConn?.name || ''}`"
      width="900"
      placement="right"
    >
      <div class="query-toolbar">
        <a-space>
          <a-button type="primary" :loading="querying" @click="runQuery">
            <template #icon><PlayCircleOutlined /></template>
            执行 (Ctrl+Enter)
          </a-button>
          <a-button @click="clearQuery">清空</a-button>
        </a-space>
        <span v-if="queryMeta" class="query-meta">{{ queryMeta }}</span>
      </div>

      <a-textarea
        v-model:value="sqlText"
        :rows="8"
        class="sql-editor"
        placeholder="输入 SQL，例如：SELECT * FROM users LIMIT 10"
        @keydown="onSqlKeydown"
      />

      <a-alert v-if="queryError" type="error" show-icon :message="queryError" style="margin-top: 12px" />

      <div v-if="queryResult" class="result-area">
        <a-alert
          v-if="queryResult.truncated"
          type="warning"
          show-icon
          message="结果超过 1000 行，已截断显示"
          style="margin-bottom: 8px"
        />
        <a-table
          v-if="queryResult.columns.length"
          :columns="resultColumns"
          :data-source="resultRows"
          size="small"
          bordered
          :pagination="{ pageSize: 20, showSizeChanger: false }"
          :scroll="{ x: 'max-content' }"
          row-key="__idx"
        />
        <a-empty v-else description="执行成功，无返回结果集" />
      </div>
    </a-drawer>
  </div>
</template>

<style scoped>
.database-management {
  padding: 20px 24px;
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
  font-weight: 600;
  display: flex;
  align-items: center;
  gap: 8px;
}
.desc {
  font-size: 12px;
  color: #8c8c8c;
  margin-top: 2px;
}
.test-ok {
  color: #16a34a;
  font-size: 13px;
}
.test-err {
  color: #dc2626;
  font-size: 13px;
}
.query-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.query-meta {
  font-size: 12px;
  color: #6b7280;
}
.sql-editor {
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 13px;
  line-height: 1.6;
}
.result-area {
  margin-top: 16px;
}
</style>