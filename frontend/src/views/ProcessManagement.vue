<template>
  <div class="process-management">
    <div class="page-header">
      <h2>
        <DeploymentUnitOutlined /> 项目进程管理
      </h2>
      <a-space>
        <a-button @click="loadProcesses" :loading="loading">
          <template #icon><ReloadOutlined /></template>
          刷新
        </a-button>
        <a-button type="primary" @click="showAddModal">
          <template #icon><PlusOutlined /></template>
          新增项目
        </a-button>
      </a-space>
    </div>

    <a-alert
      type="info"
      show-icon
      style="margin-bottom: 16px"
      message="保存项目的启动命令与工作目录，可随时手动启动或停止"
      description="停止时会终止整棵进程树（含 npm/mvn 等包装命令拉起的子进程）。AI 也可通过 project_process_save / project_process_start / project_process_stop 工具操作。"
    />

    <a-table
      :columns="columns"
      :data-source="processes"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <strong>{{ record.name }}</strong>
          <div v-if="record.description" class="desc">{{ record.description }}</div>
        </template>
        <template v-if="column.key === 'command'">
          <a-typography-text code copyable class="cmd-text">{{ record.command }}</a-typography-text>
        </template>
        <template v-if="column.key === 'workDir'">
          <a-typography-text code copyable class="dir-text">{{ record.workDir }}</a-typography-text>
        </template>
        <template v-if="column.key === 'status'">
          <a-tag :color="record.status === 'running' ? 'green' : 'default'">
            {{ record.status === 'running' ? '运行中' : '已停止' }}
          </a-tag>
          <span v-if="record.pid" class="pid">PID {{ record.pid }}</span>
        </template>
        <template v-if="column.key === 'action'">
          <a-space>
            <a-button
              v-if="record.status !== 'running'"
              size="small"
              type="primary"
              ghost
              :loading="actingId === record.id"
              @click="startProc(record)"
            >
              <template #icon><PlayCircleOutlined /></template>
              启动
            </a-button>
            <a-button
              v-else
              size="small"
              danger
              :loading="actingId === record.id"
              @click="stopProc(record)"
            >
              <template #icon><StopOutlined /></template>
              停止
            </a-button>
            <a-button size="small" type="link" @click="showLogs(record)">日志</a-button>
            <a-button size="small" type="link" @click="showEditModal(record)">编辑</a-button>
            <a-button size="small" type="link" danger @click="deleteProc(record)">删除</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- 新增/编辑弹窗 -->
    <a-modal
      v-model:open="modalOpen"
      :title="editing ? '编辑项目进程' : '新增项目进程'"
      :confirm-loading="saving"
      @ok="saveProcess"
      width="640px"
    >
      <a-form :model="form" layout="vertical">
        <a-form-item label="项目名称" required>
          <a-input v-model:value="form.name" placeholder="如 AutoX" />
        </a-form-item>
        <a-form-item label="启动命令" required>
          <a-textarea
            v-model:value="form.command"
            :rows="2"
            placeholder="如 npm run dev 或 mvn spring-boot:run"
          />
        </a-form-item>
        <a-form-item label="工作目录" required>
          <a-input v-model:value="form.workDir" placeholder="如 D:\\项目\\AutoX" />
        </a-form-item>
        <a-form-item label="描述">
          <a-input v-model:value="form.description" placeholder="可选" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 日志抽屉 -->
    <a-drawer
      v-model:open="logsOpen"
      :title="`运行日志 - ${logsName}`"
      width="720"
      placement="right"
    >
      <div class="log-toolbar">
        <a-button size="small" @click="refreshLogs" :loading="logsLoading">
          <template #icon><ReloadOutlined /></template>
          刷新
        </a-button>
        <span class="log-hint">仅保留最近 300 行，且仅在服务运行期间有效</span>
      </div>
      <pre class="log-view">{{ logsText || '(暂无输出)' }}</pre>
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import {
  DeploymentUnitOutlined,
  PlusOutlined,
  ReloadOutlined,
  PlayCircleOutlined,
  StopOutlined,
} from '@ant-design/icons-vue'
import { api, type ProjectProcessRecord } from '@/api/client'

const processes = ref<ProjectProcessRecord[]>([])
const loading = ref(false)
const actingId = ref<string>('')

const modalOpen = ref(false)
const editing = ref<ProjectProcessRecord | null>(null)
const saving = ref(false)
const form = ref({ name: '', command: '', workDir: '', description: '' })

const logsOpen = ref(false)
const logsName = ref('')
const logsId = ref('')
const logsText = ref('')
const logsLoading = ref(false)

const columns = [
  { title: '项目名称', key: 'name', width: 180 },
  { title: '启动命令', key: 'command', width: 240 },
  { title: '工作目录', key: 'workDir', width: 260 },
  { title: '状态', key: 'status', width: 140 },
  { title: '操作', key: 'action', width: 300 },
]

async function loadProcesses() {
  loading.value = true
  try {
    processes.value = await api.listProcesses()
  } catch (e: any) {
    message.error('加载失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    loading.value = false
  }
}

function showAddModal() {
  editing.value = null
  form.value = { name: '', command: '', workDir: '', description: '' }
  modalOpen.value = true
}

function showEditModal(rec: ProjectProcessRecord) {
  editing.value = rec
  form.value = {
    name: rec.name,
    command: rec.command,
    workDir: rec.workDir,
    description: rec.description || '',
  }
  modalOpen.value = true
}

async function saveProcess() {
  if (!form.value.name.trim()) return message.warning('请填写项目名称')
  if (!form.value.command.trim()) return message.warning('请填写启动命令')
  if (!form.value.workDir.trim()) return message.warning('请填写工作目录')

  saving.value = true
  try {
    if (editing.value) {
      await api.updateProcess(editing.value.id, form.value)
      message.success('已更新')
    } else {
      await api.createProcess(form.value)
      message.success('已新增')
    }
    modalOpen.value = false
    await loadProcesses()
  } catch (e: any) {
    message.error('保存失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    saving.value = false
  }
}

async function startProc(rec: ProjectProcessRecord) {
  actingId.value = rec.id
  try {
    const res = await api.startProcess(rec.id)
    message.success(`已启动${res.pid ? `（PID ${res.pid}）` : ''}`)
    await loadProcesses()
  } catch (e: any) {
    message.error('启动失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    actingId.value = ''
  }
}

async function stopProc(rec: ProjectProcessRecord) {
  actingId.value = rec.id
  try {
    await api.stopProcess(rec.id)
    message.success('已停止')
    await loadProcesses()
  } catch (e: any) {
    message.error('停止失败: ' + (e?.response?.data?.error || e.message))
  } finally {
    actingId.value = ''
  }
}

function deleteProc(rec: ProjectProcessRecord) {
  Modal.confirm({
    title: '确认删除',
    content: `确定删除项目「${rec.name}」的进程配置吗？${rec.status === 'running' ? '该进程正在运行，删除前会先停止。' : ''}`,
    okType: 'danger',
    async onOk() {
      try {
        await api.deleteProcess(rec.id)
        message.success('已删除')
        await loadProcesses()
      } catch (e: any) {
        message.error('删除失败: ' + (e?.response?.data?.error || e.message))
      }
    },
  })
}

async function showLogs(rec: ProjectProcessRecord) {
  logsId.value = rec.id
  logsName.value = rec.name
  logsOpen.value = true
  await refreshLogs()
}

async function refreshLogs() {
  if (!logsId.value) return
  logsLoading.value = true
  try {
    const res = await api.getProcessLogs(logsId.value)
    logsText.value = res.logs.join('\n')
  } catch (e: any) {
    logsText.value = '获取日志失败: ' + (e?.response?.data?.error || e.message)
  } finally {
    logsLoading.value = false
  }
}

// 运行中时定时刷新状态
let timer: number | null = null
onMounted(() => {
  loadProcesses()
  timer = window.setInterval(() => {
    if (processes.value.some(p => p.status === 'running')) {
      loadProcesses()
    }
  }, 5000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})
</script>

<style scoped>
.process-management {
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

.desc {
  font-size: 12px;
  color: #8c8c8c;
  margin-top: 2px;
}

.cmd-text,
.dir-text {
  font-size: 12px;
  word-break: break-all;
}

.pid {
  margin-left: 8px;
  font-size: 12px;
  color: #8c8c8c;
}

.log-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}

.log-hint {
  font-size: 12px;
  color: #8c8c8c;
}

.log-view {
  background: #1f2430;
  color: #d6deeb;
  padding: 12px;
  border-radius: 6px;
  font-family: 'SF Mono', Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.6;
  max-height: calc(100vh - 180px);
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
  margin: 0;
}
</style>
