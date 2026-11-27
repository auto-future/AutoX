<template>
  <div class="server-management">
    <div class="page-header">
      <h2>
        <CloudServerOutlined /> 服务器管理
      </h2>
      <a-button type="primary" @click="showAddModal">
        <template #icon><PlusOutlined /></template>
        添加服务器
      </a-button>
    </div>

    <!-- 服务器列表 -->
    <a-table
      :columns="columns"
      :data-source="servers"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <a @click="showDetail(record)">{{ record.name }}</a>
        </template>
        <template v-if="column.key === 'host'">
          <a-tag color="blue">{{ record.host }}:{{ record.port }}</a-tag>
        </template>
        <template v-if="column.key === 'authType'">
          <a-tag :color="record.authType === 'password' ? 'green' : 'purple'">
            {{ record.authType === 'password' ? '密码' : '密钥' }}
          </a-tag>
        </template>
        <template v-if="column.key === 'action'">
          <a-space>
            <a-button size="small" type="link" @click="openTerminal(record)">
              终端
            </a-button>
            <a-button size="small" type="link" @click="testConnection(record)" :loading="testingId === record.id">
              测试连接
            </a-button>
            <a-button size="small" type="link" @click="showEditModal(record)">
              编辑
            </a-button>
            <a-button size="small" type="link" danger @click="deleteServer(record)">
              删除
            </a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- 添加/编辑服务器弹窗 -->
    <a-modal
      v-model:open="modalVisible"
      :title="editingServer ? '编辑服务器' : '添加服务器'"
      @ok="saveServer"
      :confirm-loading="saving"
      width="600px"
    >
      <a-form :model="formData" :label-col="{ span: 6 }" :wrapper-col="{ span: 16 }">
        <a-form-item label="服务器名称" required>
          <a-input v-model:value="formData.name" placeholder="例如：生产服务器" />
        </a-form-item>
        <a-form-item label="主机地址" required>
          <a-input v-model:value="formData.host" placeholder="IP地址或域名" />
        </a-form-item>
        <a-form-item label="SSH端口">
          <a-input-number v-model:value="formData.port" :min="1" :max="65535" style="width: 100%" />
        </a-form-item>
        <a-form-item label="用户名" required>
          <a-input v-model:value="formData.username" placeholder="SSH登录用户名" />
        </a-form-item>
        <a-form-item label="认证方式">
          <a-radio-group v-model:value="formData.authType">
            <a-radio value="password">密码</a-radio>
            <a-radio value="key">密钥</a-radio>
          </a-radio-group>
        </a-form-item>
        <a-form-item v-if="formData.authType === 'password'" label="密码">
          <a-input-password v-model:value="formData.password" placeholder="SSH登录密码" />
        </a-form-item>
        <a-form-item v-if="formData.authType === 'key'" label="私钥">
          <a-textarea
            v-model:value="formData.privateKey"
            placeholder="粘贴私钥内容（PEM格式）"
            :rows="4"
          />
        </a-form-item>
        <a-form-item v-if="formData.authType === 'key'" label="私钥密码">
          <a-input-password v-model:value="formData.passphrase" placeholder="私钥密码（可选）" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model:value="formData.description" placeholder="服务器描述（可选）" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 服务器详情/执行历史弹窗 -->
    <a-modal
      v-model:open="detailVisible"
      :title="`服务器详情 - ${selectedServer?.name}`"
      :footer="null"
      width="800px"
    >
      <a-descriptions :column="2" bordered size="small">
        <a-descriptions-item label="名称">{{ selectedServer?.name }}</a-descriptions-item>
        <a-descriptions-item label="地址">{{ selectedServer?.host }}:{{ selectedServer?.port }}</a-descriptions-item>
        <a-descriptions-item label="用户名">{{ selectedServer?.username }}</a-descriptions-item>
        <a-descriptions-item label="认证方式">{{ selectedServer?.authType === 'password' ? '密码' : '密钥' }}</a-descriptions-item>
        <a-descriptions-item label="描述" :span="2">{{ selectedServer?.description || '-' }}</a-descriptions-item>
      </a-descriptions>

      <a-divider>执行历史</a-divider>

      <a-table
        :columns="execColumns"
        :data-source="executions"
        :loading="loadingExecutions"
        row-key="id"
        size="small"
        :pagination="{ pageSize: 10 }"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'exitCode'">
            <a-tag :color="record.exitCode === 0 ? 'green' : 'red'">
              {{ record.exitCode ?? '-' }}
            </a-tag>
          </template>
          <template v-if="column.key === 'command'">
            <code style="font-size: 12px">{{ record.command }}</code>
          </template>
          <template v-if="column.key === 'output'">
            <a-typography-paragraph
              :ellipsis="{ rows: 2, expandable: true }"
              :content="record.output || record.error || '-'"
              style="font-size: 12px; margin: 0"
            />
          </template>
        </template>
      </a-table>
    </a-modal>

    <!-- 快速执行命令弹窗 -->
    <a-modal
      v-model:open="execModalVisible"
      title="执行 SSH 命令"
      @ok="executeCommand"
      :confirm-loading="executing"
      width="600px"
    >
      <a-form layout="vertical">
        <a-form-item label="服务器">
          <a-select v-model:value="execServerId" placeholder="选择服务器">
            <a-select-option v-for="s in servers" :key="s.id" :value="s.id">
              {{ s.name }} ({{ s.host }})
            </a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="命令">
          <a-textarea
            v-model:value="execCommand"
            placeholder="输入要执行的命令"
            :rows="4"
          />
        </a-form-item>
        <a-form-item v-if="execResult" label="执行结果">
          <pre class="exec-result" :class="{ error: execResult.exitCode !== 0 }">{{ execResult.output || execResult.error }}</pre>
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 交互式终端弹窗 -->
    <a-modal
      v-model:open="terminalVisible"
      :title="`终端 - ${terminalServer?.name || ''}`"
      :footer="null"
      width="900px"
      :destroy-on-close="true"
      @cancel="closeTerminal"
      @after-open-change="onTerminalOpenChange"
    >
      <div class="xterm-wrapper">
        <div ref="terminalContainer" class="xterm-container"></div>
      </div>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { message, Modal } from 'ant-design-vue'
import { CloudServerOutlined, PlusOutlined } from '@ant-design/icons-vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { api } from '../api/client'

interface Server {
  id: number
  name: string
  host: string
  port: number
  username: string
  authType: 'password' | 'key'
  description?: string
  createdAt: string
  updatedAt: string
}

const servers = ref<Server[]>([])
const loading = ref(false)
const modalVisible = ref(false)
const detailVisible = ref(false)
const execModalVisible = ref(false)
const saving = ref(false)
const testingId = ref<number | null>(null)
const editingServer = ref<Server | null>(null)
const selectedServer = ref<Server | null>(null)
const executions = ref<any[]>([])
const loadingExecutions = ref(false)

// ── 交互式终端状态 ──
const terminalVisible = ref(false)
const terminalServer = ref<Server | null>(null)
const terminalContainer = ref<HTMLElement | null>(null)
let term: Terminal | null = null
let fitAddon: FitAddon | null = null
let termWs: WebSocket | null = null
let termResizeObserver: ResizeObserver | null = null
let termContextMenuHandler: ((e: MouseEvent) => void) | null = null


const formData = ref({
  name: '',
  host: '',
  port: 22,
  username: '',
  authType: 'password' as 'password' | 'key',
  password: '',
  privateKey: '',
  passphrase: '',
  description: ''
})

const execServerId = ref<number | null>(null)
const execCommand = ref('')
const execResult = ref<any>(null)
const executing = ref(false)

const columns = [
  { title: '名称', key: 'name', dataIndex: 'name' },
  { title: '地址', key: 'host', dataIndex: 'host' },
  { title: '用户名', key: 'username', dataIndex: 'username' },
  { title: '认证', key: 'authType', dataIndex: 'authType' },
  { title: '描述', key: 'description', dataIndex: 'description', ellipsis: true },
  { title: '操作', key: 'action', width: 200 }
]

const execColumns = [
  { title: '时间', key: 'executedAt', dataIndex: 'executedAt', width: 160 },
  { title: '命令', key: 'command', dataIndex: 'command', width: 200 },
  { title: '退出码', key: 'exitCode', dataIndex: 'exitCode', width: 80 },
  { title: '输出', key: 'output', dataIndex: 'output' }
]

onMounted(() => {
  loadServers()
})

async function loadServers() {
  loading.value = true
  try {
    servers.value = await api.getServers()
  } catch (e: any) {
    message.error('加载服务器列表失败: ' + (e.message || '未知错误'))
  } finally {
    loading.value = false
  }
}

function showAddModal() {
  editingServer.value = null
  formData.value = {
    name: '',
    host: '',
    port: 22,
    username: '',
    authType: 'password',
    password: '',
    privateKey: '',
    passphrase: '',
    description: ''
  }
  modalVisible.value = true
}

function showEditModal(server: Server) {
  editingServer.value = server
  formData.value = {
    name: server.name,
    host: server.host,
    port: server.port,
    username: server.username,
    authType: server.authType,
    password: '',
    privateKey: '',
    passphrase: '',
    description: server.description || ''
  }
  modalVisible.value = true
}

async function saveServer() {
  if (!formData.value.name || !formData.value.host || !formData.value.username) {
    message.error('请填写必要信息')
    return
  }

  saving.value = true
  try {
    if (editingServer.value) {
      await api.updateServer(editingServer.value.id, formData.value)
      message.success('服务器已更新')
    } else {
      await api.createServer(formData.value)
      message.success('服务器已添加')
    }
    modalVisible.value = false
    await loadServers()
  } catch (e: any) {
    message.error('保存失败: ' + (e.message || '未知错误'))
  } finally {
    saving.value = false
  }
}

async function deleteServer(server: Server) {
  Modal.confirm({
    title: '确认删除',
    content: `确定要删除服务器 "${server.name}" 吗？`,
    okText: '删除',
    okType: 'danger',
    cancelText: '取消',
    async onOk() {
      try {
        await api.deleteServer(server.id)
        message.success('服务器已删除')
        await loadServers()
      } catch (e: any) {
        message.error('删除失败: ' + (e.message || '未知错误'))
      }
    }
  })
}

async function testConnection(server: Server) {
  testingId.value = server.id
  try {
    const result = await api.testServerConnection(server.id)
    if (result.success) {
      message.success('连接成功')
    } else {
      message.error('连接失败: ' + result.message)
    }
  } catch (e: any) {
    message.error('测试失败: ' + (e.message || '未知错误'))
  } finally {
    testingId.value = null
  }
}

async function showDetail(server: Server) {
  selectedServer.value = server
  detailVisible.value = true
  await loadExecutions(server.id)
}

async function loadExecutions(serverId: number) {
  loadingExecutions.value = true
  try {
    executions.value = await api.getServerExecutions(serverId)
  } catch (e: any) {
    console.error('加载执行历史失败:', e)
  } finally {
    loadingExecutions.value = false
  }
}

function showExecModal() {
  execServerId.value = null
  execCommand.value = ''
  execResult.value = null
  execModalVisible.value = true
}

async function executeCommand() {
  if (!execServerId.value || !execCommand.value) {
    message.error('请选择服务器并输入命令')
    return
  }

  executing.value = true
  try {
    execResult.value = await api.executeSSHCommand(execServerId.value, execCommand.value)
    message.success('命令执行完成')
    // 刷新执行历史
    if (selectedServer.value) {
      await loadExecutions(selectedServer.value.id)
    }
  } catch (e: any) {
    message.error('执行失败: ' + (e.message || '未知错误'))
  } finally {
    executing.value = false
  }
}

// ── 交互式终端 ──
async function openTerminal(server: Server) {
  terminalServer.value = server
  terminalVisible.value = true
  await nextTick()
  // 兜底初始化；正常情况下由 onTerminalOpenChange(true) 在弹窗 DOM 稳定后初始化
  if (!term) initTerminal(server)
}

function initTerminal(server: Server) {
  if (!terminalContainer.value) return

  // 清理旧实例
  disposeTerminal()

  term = new Terminal({
    cursorBlink: true,
    fontSize: 13,
    fontFamily: 'Consolas, Menlo, Monaco, "Courier New", monospace',
    theme: { background: '#1e1e1e', foreground: '#d4d4d4' },
    scrollback: 5000,
  })
  fitAddon = new FitAddon()
  term.loadAddon(fitAddon)
  term.open(terminalContainer.value)

  // 弹窗动画/布局尚未稳定时 fit 会算错行数，导致最后一行被裁掉。
  // 用 rAF 延迟一次，并监听容器尺寸变化持续校正。
  requestAnimationFrame(() => safeFit())
  if (typeof ResizeObserver !== 'undefined') {
    termResizeObserver = new ResizeObserver(() => safeFit())
    termResizeObserver.observe(terminalContainer.value)
  }

  // 建立 WebSocket 连接
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const wsUrl = `${proto}://${location.host}/api/server/${server.id}/terminal`
  termWs = new WebSocket(wsUrl)

  termWs.onopen = () => {
    // 连接建立后同步一次尺寸
    sendResize()
  }

  termWs.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data)
      if (msg.type === 'output' && typeof msg.data === 'string') {
        term?.write(msg.data)
      } else if (msg.type === 'error') {
        term?.write(`\r\n\x1b[31m${msg.data}\x1b[0m\r\n`)
      }
    } catch { /* ignore */ }
  }

  termWs.onclose = () => {
    term?.write('\r\n\x1b[33m[连接已断开]\x1b[0m\r\n')
  }

  termWs.onerror = () => {
    term?.write('\r\n\x1b[31m[连接出错]\x1b[0m\r\n')
  }

  // 用户输入 -> 发送到后端
  term.onData((data) => {
    if (termWs && termWs.readyState === WebSocket.OPEN) {
      termWs.send(JSON.stringify({ type: 'input', data }))
    }
  })

  // 尺寸变化
  term.onResize(() => sendResize())


  // ── 复制粘贴支持 ──

  // 1. 自定义键盘事件：Ctrl+C 复制选中文本，Ctrl+V 粘贴剪贴板内容
  term.attachCustomKeyEventHandler((e: KeyboardEvent) => {
    const ctrlOrCmd = (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey

    // Ctrl+C：复制终端选中文本
    if (ctrlOrCmd && e.key === 'c' && term?.hasSelection()) {
      const selected = term?.getSelection()
      if (selected) {
        navigator.clipboard.writeText(selected).catch(() => { /* ignore */ })
      }
      return false
    }

    // Ctrl+V：粘贴剪贴板到终端
    if (ctrlOrCmd && e.key === 'v') {
      navigator.clipboard.readText()
        .then((text) => {
          if (termWs && termWs.readyState === WebSocket.OPEN) {
            termWs.send(JSON.stringify({ type: 'input', data: text }))
          }
        })
        .catch(() => { /* ignore */ })
      return false
    }

    return true
  })

  // 2. 右键粘贴：点击右键时复制选中文本（如有），然后粘贴剪贴板内容
  termContextMenuHandler = async (e: MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()

    // 如果有选中文本，先复制到剪贴板
    if (term?.hasSelection()) {
      const selected = term?.getSelection()
      if (selected) {
        await navigator.clipboard.writeText(selected).catch(() => { /* ignore */ })
      }
    }

    // 粘贴剪贴板内容到终端
    try {
      const text = await navigator.clipboard.readText()
      if (text && termWs && termWs.readyState === WebSocket.OPEN) {
        termWs.send(JSON.stringify({ type: 'input', data: text }))
      }
    } catch { /* 剪贴板读取失败，忽略 */ }
  }
  terminalContainer.value.addEventListener('contextmenu', termContextMenuHandler)
  // 容器尺寸变化时自适应
  window.addEventListener('resize', handleTermResize)
}

function sendResize() {
  if (term && termWs && termWs.readyState === WebSocket.OPEN) {
    termWs.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
  }
}

function safeFit() {
  if (!term || !fitAddon || !terminalContainer.value) return
  const el = terminalContainer.value
  // 容器不可见（宽高为 0）时 fit 会算出 0 行，跳过
  if (el.clientWidth === 0 || el.clientHeight === 0) return
  try {
    fitAddon.fit()
  } catch { return }

  // 兜底校验：若渲染出的 screen 实际高度超出容器，说明 rows 偏大（字体/行高测量偏差），
  // 手动减一行重排，避免最后一行（输入行）溢出到容器外被裁掉。
  const screen = el.querySelector('.xterm-screen') as HTMLElement | null
  if (screen && screen.offsetHeight > el.clientHeight && term.rows > 1) {
    try { term.resize(term.cols, term.rows - 1) } catch { /* ignore */ }
  }

  // xterm 的渲染是异步的，延迟一帧再滚到底部并重绘最后一行，
  // 否则初始 scrollTop=0 时输入行会落在可视区下方（表现为被底边覆盖），直到用户输入才恢复。
  requestAnimationFrame(() => {
    try {
      term?.scrollToBottom()
      term?.refresh(0, (term?.rows || 1) - 1)
    } catch { /* ignore */ }
  })
}

function handleTermResize() {
  safeFit()
}

// 弹窗完全展开后再校正一次尺寸，避免底部输入行被裁切
function onTerminalOpenChange(open: boolean) {
  if (open) {
    // 弹窗 DOM 已挂载，若尚未初始化则在此初始化（此时容器尺寸稳定）
    if (!term && terminalServer.value) initTerminal(terminalServer.value)
    // 弹窗展开动画期间容器尺寸会变化，多时点校正，确保最终 rows 与可视区一致
    requestAnimationFrame(() => safeFit())
    ;[50, 120, 200, 300, 500, 800].forEach((ms) => setTimeout(() => safeFit(), ms))
    // 字体加载完成后重新测量，避免行高测量偏差导致 rows 偏大、最后一行溢出
    if (document.fonts && document.fonts.ready) {
      document.fonts.ready.then(() => safeFit())
    }
  }
}

function disposeTerminal() {
  window.removeEventListener('resize', handleTermResize)
  // 移除右键粘贴事件监听
  if (termContextMenuHandler && terminalContainer.value) {
    try { terminalContainer.value.removeEventListener('contextmenu', termContextMenuHandler) } catch { /* ignore */ }
  }
  termContextMenuHandler = null
  if (termResizeObserver) {
    try { termResizeObserver.disconnect() } catch { /* ignore */ }
    termResizeObserver = null
  }
  if (termWs) {
    try { termWs.close() } catch { /* ignore */ }
    termWs = null
  }
  if (term) {
    try { term.dispose() } catch { /* ignore */ }
    term = null
  }
  fitAddon = null
}

function closeTerminal() {
  disposeTerminal()
  terminalVisible.value = false
  terminalServer.value = null
}

onBeforeUnmount(() => {
  disposeTerminal()
})
</script>

<style scoped>
.server-management {
  width: 100%;
  padding: 4px;
  box-sizing: border-box;
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;
}

.page-header h2 {
  margin: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}

.exec-result {
  background: #f5f5f5;
  padding: 12px;
  border-radius: 4px;
  max-height: 200px;
  overflow-y: auto;
  font-size: 12px;
  margin: 0;
}

.exec-result.error {
  background: #fff2f0;
  color: #ff4d4f;
}

.xterm-wrapper {
  background: #1e1e1e;
  border-radius: 4px;
  padding: 8px;
  box-sizing: border-box;
}

/* 容器不设 padding，避免 FitAddon 用父元素 computed height 计算行数时产生偏差，
   导致最后一行（输入行）溢出到容器外被裁掉 */
.xterm-container {
  position: relative;
  width: 100%;
  height: 464px;
  box-sizing: border-box;
  overflow: hidden;
}

.xterm-container :deep(.xterm) {
  position: absolute;
  inset: 0;
  height: 100%;
  padding: 0;
}

.xterm-container :deep(.xterm-viewport) {
  overflow-y: auto !important;
  /* xterm.css 默认给 viewport 设了纯黑 #000，会与 theme.background(#1e1e1e) 不一致，
     导致终端内容区比外层 wrapper 更黑。这里统一成与终端主题相同的背景色 */
  background-color: #1e1e1e !important;
}

.xterm-container :deep(.xterm-screen) {
  overflow: visible;
  /* 同上，覆盖 xterm.css 的 #000 兜底，保持与主题背景一致 */
  background-color: #1e1e1e !important;
}
</style>