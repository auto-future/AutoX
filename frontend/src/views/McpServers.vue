<template>
  <div class="mcp-servers">
    <div class="page-header">
      <h2>
        <ApiOutlined /> MCP Server 管理
      </h2>
      <a-space>
        <a-button @click="reloadAll" :loading="reloading">
          <template #icon><ReloadOutlined /></template>
          重新加载
        </a-button>
        <a-button type="primary" @click="showAddModal">
          <template #icon><PlusOutlined /></template>
          注册 MCP Server
        </a-button>
      </a-space>
    </div>

    <a-alert
      type="info"
      show-icon
      style="margin-bottom: 16px"
      message="支持 Streamable HTTP 与 SSE 两种传输方式"
      description="Streamable HTTP 是 MCP 新版推荐传输方式（单一端点，POST/GET 均可）；SSE 为旧版传输方式（GET 建立事件流）。注册后其工具会自动并入工具库并参与语义检索。"
    />

    <a-table
      :columns="columns"
      :data-source="servers"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <strong>{{ record.name }}</strong>
          <div v-if="record.description" class="desc">{{ record.description }}</div>
        </template>
        <template v-if="column.key === 'transport'">
          <a-tag :color="record.transport === 'streamable' ? 'blue' : 'orange'">
            {{ record.transport === 'streamable' ? 'Streamable HTTP' : 'SSE' }}
          </a-tag>
        </template>
        <template v-if="column.key === 'url'">
          <a-typography-text code copyable>{{ record.url }}</a-typography-text>
        </template>
        <template v-if="column.key === 'enabled'">
          <a-switch
            :checked="record.enabled"
            @change="(v: boolean) => toggleEnabled(record, v)"
          />
        </template>
        <template v-if="column.key === 'action'">
          <a-space>
            <a-button size="small" type="link" @click="testServer(record)" :loading="testingId === record.id">
              测试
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

    <!-- 添加/编辑弹窗 -->
    <a-modal
      v-model:open="modalVisible"
      :title="editingServer ? '编辑 MCP Server' : '注册 MCP Server'"
      @ok="saveServer"
      :confirm-loading="saving"
      width="640px"
    >
      <a-form :model="formData" :label-col="{ span: 5 }" :wrapper-col="{ span: 18 }">
        <a-form-item label="名称" required>
          <a-input v-model:value="formData.name" placeholder="例如：github-mcp" />
        </a-form-item>
        <a-form-item label="传输方式" required>
          <a-radio-group v-model:value="formData.transport">
            <a-radio value="streamable">Streamable HTTP</a-radio>
            <a-radio value="sse">SSE</a-radio>
          </a-radio-group>
        </a-form-item>
        <a-form-item label="服务地址" required>
          <a-input
            v-model:value="formData.url"
            :placeholder="formData.transport === 'streamable' ? 'https://example.com/mcp' : 'https://example.com/sse'"
          />
        </a-form-item>
        <a-form-item label="请求头">
          <a-textarea
            v-model:value="headersText"
            placeholder='JSON 格式，例如：{"Authorization": "Bearer xxx"}'
            :rows="3"
          />
        </a-form-item>
        <a-form-item label="启用">
          <a-switch v-model:checked="formData.enabled" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model:value="formData.description" placeholder="可选" :rows="2" />
        </a-form-item>
      </a-form>
      <template #footer>
        <a-space>
          <a-button @click="testForm" :loading="testingForm">测试连接</a-button>
          <a-button @click="modalVisible = false">取消</a-button>
          <a-button type="primary" @click="saveServer" :loading="saving">保存</a-button>
        </a-space>
      </template>
    </a-modal>

    <!-- 测试结果弹窗 -->
    <a-modal v-model:open="testResultVisible" title="测试结果" :footer="null" width="560px">
      <a-result
        :status="testResult.ok ? 'success' : 'error'"
        :title="testResult.ok ? '连接成功' : '连接失败'"
        :sub-title="testResult.ok ? `发现 ${testResult.tools?.length || 0} 个工具` : testResult.error"
      >
        <template #extra>
          <div v-if="testResult.ok && testResult.tools?.length" class="tool-list">
            <a-tag v-for="t in testResult.tools" :key="t" color="green">{{ t }}</a-tag>
          </div>
        </template>
      </a-result>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import {
  ApiOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons-vue'
import { api, type McpServerRecord, type McpServerInput } from '@/api/client'

const servers = ref<McpServerRecord[]>([])
const loading = ref(false)
const reloading = ref(false)
const saving = ref(false)
const testingId = ref<string | null>(null)
const testingForm = ref(false)

const modalVisible = ref(false)
const editingServer = ref<McpServerRecord | null>(null)
const headersText = ref('')

const testResultVisible = ref(false)
const testResult = ref<{ ok: boolean; tools?: string[]; error?: string }>({ ok: false })

const formData = reactive<McpServerInput>({
  name: '',
  transport: 'streamable',
  url: '',
  headers: {},
  enabled: true,
  description: '',
})

const columns = [
  { title: '名称', key: 'name', width: 200 },
  { title: '传输方式', key: 'transport', width: 150 },
  { title: '服务地址', key: 'url' },
  { title: '启用', key: 'enabled', width: 80 },
  { title: '操作', key: 'action', width: 200 },
]

async function loadServers() {
  loading.value = true
  try {
    servers.value = await api.listMcpServers()
  } catch (e: any) {
    message.error('加载 MCP Server 列表失败: ' + (e?.message || e))
  } finally {
    loading.value = false
  }
}

function resetForm() {
  formData.name = ''
  formData.transport = 'streamable'
  formData.url = ''
  formData.headers = {}
  formData.enabled = true
  formData.description = ''
  headersText.value = ''
}

function showAddModal() {
  editingServer.value = null
  resetForm()
  modalVisible.value = true
}

function showEditModal(record: McpServerRecord) {
  editingServer.value = record
  formData.name = record.name
  formData.transport = record.transport
  formData.url = record.url
  formData.headers = { ...(record.headers || {}) }
  formData.enabled = record.enabled
  formData.description = record.description || ''
  headersText.value = Object.keys(record.headers || {}).length
    ? JSON.stringify(record.headers, null, 2)
    : ''
  modalVisible.value = true
}

function parseHeaders(): Record<string, string> | null {
  const text = headersText.value.trim()
  if (!text) return {}
  try {
    const obj = JSON.parse(text)
    if (typeof obj !== 'object' || Array.isArray(obj)) {
      message.error('请求头必须是 JSON 对象')
      return null
    }
    return obj as Record<string, string>
  } catch {
    message.error('请求头 JSON 格式错误')
    return null
  }
}

async function saveServer() {
  if (!formData.name.trim()) {
    message.warning('请填写名称')
    return
  }
  if (!formData.url.trim()) {
    message.warning('请填写服务地址')
    return
  }
  const headers = parseHeaders()
  if (headers === null) return

  saving.value = true
  try {
    const payload: McpServerInput = {
      name: formData.name.trim(),
      transport: formData.transport,
      url: formData.url.trim(),
      headers,
      enabled: formData.enabled,
      description: formData.description,
    }
    if (editingServer.value) {
      await api.updateMcpServer(editingServer.value.id, payload)
      message.success('已更新')
    } else {
      await api.createMcpServer(payload)
      message.success('已注册')
    }
    modalVisible.value = false
    await loadServers()
  } catch (e: any) {
    message.error('保存失败: ' + (e?.response?.data?.error || e?.message || e))
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(record: McpServerRecord, enabled: boolean) {
  try {
    await api.updateMcpServer(record.id, { enabled })
    record.enabled = enabled
    message.success(enabled ? '已启用' : '已禁用')
  } catch (e: any) {
    message.error('操作失败: ' + (e?.message || e))
  }
}

async function deleteServer(record: McpServerRecord) {
  Modal.confirm({
    title: '确认删除',
    content: `确定要删除 MCP Server「${record.name}」吗？`,
    okType: 'danger',
    async onOk() {
      try {
        await api.deleteMcpServer(record.id)
        message.success('已删除')
        await loadServers()
      } catch (e: any) {
        message.error('删除失败: ' + (e?.message || e))
      }
    },
  })
}

async function testServer(record: McpServerRecord) {
  testingId.value = record.id
  try {
    const res = await api.testSavedMcpServer(record.id)
    testResult.value = res
    testResultVisible.value = true
  } catch (e: any) {
    testResult.value = { ok: false, error: e?.response?.data?.error || e?.message || String(e) }
    testResultVisible.value = true
  } finally {
    testingId.value = null
  }
}

async function testForm() {
  if (!formData.url.trim()) {
    message.warning('请填写服务地址')
    return
  }
  const headers = parseHeaders()
  if (headers === null) return
  testingForm.value = true
  try {
    const res = await api.testMcpServer({
      transport: formData.transport,
      url: formData.url.trim(),
      headers,
    })
    testResult.value = res
    testResultVisible.value = true
  } catch (e: any) {
    testResult.value = { ok: false, error: e?.response?.data?.error || e?.message || String(e) }
    testResultVisible.value = true
  } finally {
    testingForm.value = false
  }
}

async function reloadAll() {
  reloading.value = true
  try {
    await api.reloadMcpServers()
    message.success('已重新加载所有 MCP Server')
    await loadServers()
  } catch (e: any) {
    message.error('重新加载失败: ' + (e?.message || e))
  } finally {
    reloading.value = false
  }
}

onMounted(loadServers)
</script>

<style scoped>
.mcp-servers {
  padding: 24px;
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
.desc {
  font-size: 12px;
  color: #999;
}
.tool-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  justify-content: center;
}
</style>
