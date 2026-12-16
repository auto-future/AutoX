<template>
  <div class="settings-page">
    <a-page-header title="设置" sub-title="AI 提供商 / 工作目录 / 数据与索引存储" />

    <div class="settings-layout">
      <!-- 顶部 Tab 导航 -->
      <div class="settings-tabs" role="tablist" aria-label="设置分类">
        <button
          v-for="item in tabs"
          :key="item.key"
          type="button"
          role="tab"
          class="tab-item"
          :class="{ active: activeTab === item.key }"
          :aria-selected="activeTab === item.key"
          @click="activeTab = item.key"
        >
          <component :is="item.icon" class="tab-icon" />
          <span>{{ item.label }}</span>
        </button>
      </div>

      <div class="settings-content">
        <!-- ==================== AI 提供商 ==================== -->
        <section v-show="activeTab === 'ai'" class="settings-section">
          <div class="section-header">
            <div>
              <h3 class="section-title">AI 提供商</h3>
              <div class="section-desc">配置兼容 OpenAI 格式的模型服务，可添加多个并随时切换。</div>
            </div>
            <a-space>
              <a-button @click="handleReset">
                <template #icon><UndoOutlined /></template>
                重置默认
              </a-button>
              <a-button type="primary" @click="openAdd">
                <template #icon><PlusOutlined /></template>
                添加提供商
              </a-button>
            </a-space>
          </div>

          <a-table
            :columns="columns"
            :data-source="config.providers"
            :pagination="false"
            row-key="id"
            size="middle"
            :row-class-name="(record: any) => (record.id === config.activeProviderId ? 'row-active' : '')"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'name'">
                <div class="provider-name-cell">
                  <span class="provider-name">{{ record.name }}</span>
                  <a-tag v-if="record.id === config.activeProviderId" color="blue">当前</a-tag>
                </div>
              </template>

              <template v-else-if="column.key === 'apiUrl'">
                <span class="mono-text">{{ record.apiUrl || '—' }}</span>
              </template>

              <template v-else-if="column.key === 'model'">
                <span class="mono-text">{{ record.model || '—' }}</span>
              </template>

              <template v-else-if="column.key === 'apiKey'">
                <a-tag v-if="record.apiKey" color="green">已配 Key</a-tag>
                <a-tag v-else color="default">未配 Key</a-tag>
              </template>

              <template v-else-if="column.key === 'price'">
                <span v-if="record.inputPrice || record.outputPrice" class="mono-text">
                  {{ record.inputPrice || 0 }} / {{ record.outputPrice || 0 }}
                </span>
                <span v-else class="price-unset">未配置</span>
              </template>

              <template v-else-if="column.key === 'actions'">
                <a-space :size="4">
                  <a-button
                    type="link"
                    size="small"
                    :disabled="record.id === config.activeProviderId"
                    @click="setActiveProvider(record.id)"
                  >
                    设为当前
                  </a-button>
                  <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                  <a-button type="link" size="small" :loading="testingId === record.id" @click="handleTest(record)">
                    测试
                  </a-button>
                  <a-popconfirm
                    title="确定删除此提供商？"
                    :disabled="config.providers.length <= 1"
                    @confirm="removeProvider(record.id)"
                  >
                    <a-button type="link" size="small" danger :disabled="config.providers.length <= 1">
                      删除
                    </a-button>
                  </a-popconfirm>
                </a-space>
              </template>
            </template>
          </a-table>

          <div class="quick-add-section">
            <div class="quick-add-title">快捷添加</div>
            <div class="quick-add-buttons">
              <a-button size="small" @click="quickAdd('OpenAI', 'https://api.openai.com/v1', 'gpt-4o')">+ OpenAI</a-button>
              <a-button size="small" @click="quickAdd('DeepSeek', 'https://api.deepseek.com/v1', 'deepseek-chat')">+ DeepSeek</a-button>
              <a-button size="small" @click="quickAdd('Ollama', 'http://localhost:11434/v1', 'qwen2.5:7b')">+ Ollama</a-button>
              <a-button size="small" @click="quickAdd('硅基流动', 'https://api.siliconflow.cn/v1', 'Qwen/Qwen2.5-7B-Instruct')">+ 硅基流动</a-button>
              <a-button size="small" @click="quickAdd('通义千问', 'https://dashscope.aliyuncs.com/compatible-mode/v1', 'qwen-max')">+ 通义千问</a-button>
            </div>
          </div>
        </section>


        <!-- ==================== 工作区默认目录 / 数据目录 / 数据库存储 ==================== -->
        <template v-if="activeTab === 'storage'">
          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">工作区默认目录</h3>
                <div class="section-desc">AI 助手左侧「工作区」面板默认打开的目录，仅影响文件树的初始浏览位置。</div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <a-input
                v-model:value="form.defaultWorkspace"
                placeholder="例如 D:\projects\my-app 或 /home/user/projects"
                allow-clear
                class="mono-input"
              >
                <template #prefix><FolderOpenOutlined style="color: #bfbfbf" /></template>
              </a-input>
              <div class="sys-hint">留空表示不预设，AI 助手工作区保持上次打开的目录。</div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">数据存储默认根目录</h3>
                <div class="section-desc">文件读写工具在未指定路径时的默认根目录，AI 读写文件、列目录都以此为基准。</div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <a-input
                v-model:value="form.dataRoot"
                placeholder="例如 D:\data\my-project 或 /home/user/data"
                allow-clear
                class="mono-input"
              >
                <template #prefix><ProfileOutlined style="color: #bfbfbf" /></template>
              </a-input>
              <div class="sys-hint">留空表示回退到「工作区默认目录」，再回退到应用目录。</div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">数据库存储位置</h3>
                <div class="section-desc">存放 app.db（对话历史、项目、变更记录）等核心用户数据。</div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <a-alert
                v-if="sys.dataDirFromEnv"
                type="warning"
                show-icon
                class="sys-alert"
                message="当前数据目录来自环境变量 ACM_DATA_DIR"
                description="尚未在界面配置「数据库存储位置」，因此使用了环境变量 ACM_DATA_DIR。在此处保存配置后将优先使用界面配置的路径，环境变量会被忽略。"
              />
              <a-alert
                v-if="sys.dataDirNeedRestart"
                type="info"
                show-icon
                class="sys-alert"
                message="数据库存储位置已修改，重启后生效"
                description="数据目录在进程启动时确定，修改后需重启服务（桌面版请关闭后重新打开）。重启后新位置若为空目录，需要重新扫描/分析项目。"
              />
              <a-input
                v-model:value="form.dataDir"
                placeholder="留空使用默认位置（应用目录下的 .data）"
                allow-clear
                :disabled="sys.dataDirFromEnv"
                class="mono-input"
              >
                <template #prefix><DatabaseOutlined style="color: #bfbfbf" /></template>
              </a-input>
              <div class="sys-hint">修改后需重启服务生效。目录必须可写，保存时会自动校验。</div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">工具结果识别（tool_result）</h3>
                <div class="section-desc">
                  工具调用结束后，把原始返回封装成结构化的 <code>tool_result</code> 步骤（关键词 / 状态 / 涉及文件 / 文件类型 / 操作类型 / 是否存储）。
                  开启后由 LLM 做识别，准确度更高；关闭后退化为规则识别（零成本、零延迟）。
                </div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <div class="switch-row">
                <div class="switch-info">
                  <div class="switch-title">启用 LLM 识别</div>
                  <div class="switch-desc">
                    仅对「有实质内容」的结果调用模型（跳过 think / finish_task / wait_for，以及 200 字符内的短结果），避免每轮都打模型。
                    单次识别超时 20 秒，超时或失败自动降级到规则层。
                  </div>
                </div>
                <a-switch v-model:checked="form.toolResultLLM" />
              </div>
              <div class="sys-hint">
                关闭后 <code>tool_result</code> 仍会生成，但摘要与关键词由规则提取（不消耗模型调用）。
                无论开关如何，工具原始结果都会完整落库，可随时通过 searchMemory 检索全文。
                <code>tool_result</code> 仅用于检索与上下文，不会在对话步骤区单独展示。
              </div>
            </a-spin>
          </section>
        </template>

        <!-- ==================== 索引文件位置 / 当前路径 ==================== -->
        <template v-if="activeTab === 'system'">
          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">索引文件位置</h3>
                <div class="section-desc">向量索引与链路图数据均存放在数据目录下，随「数据库存储位置」变化。</div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <div class="info-list">
                <div class="info-row">
                  <span class="info-label">Skills 索引</span>
                  <span class="info-value mono-text">{{ sys.indexFiles?.skillsIndex || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">工具索引</span>
                  <span class="info-value mono-text">{{ sys.indexFiles?.toolIndex || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">链路图</span>
                  <span class="info-value mono-text">{{ sys.indexFiles?.chainGraph || '—' }}</span>
                </div>
              </div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">当前路径</h3>
                <div class="section-desc">运行时实际生效的目录与配置文件位置。</div>
              </div>
            </div>
            <a-spin :spinning="sysLoading">
              <div class="info-list">
                <div class="info-row">
                  <span class="info-label">应用目录</span>
                  <span class="info-value mono-text">{{ sys.appDir || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">数据目录</span>
                  <span class="info-value mono-text">{{ sys.dataDir || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">数据库文件</span>
                  <span class="info-value mono-text">{{ sys.dbPath || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">引导配置</span>
                  <span class="info-value mono-text">{{ sys.bootstrapPath || '—' }}</span>
                </div>
              </div>
            </a-spin>
          </section>
        </template>

        <!-- ==================== Embedding 配置 ==================== -->
        <template v-if="activeTab === 'embedding'">
          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">Embedding 服务</h3>
                <div class="section-desc">配置语义向量服务，用于工具语义搜索和知识库检索。内置模型为 multilingual-e5-small（384 维，支持中英文）。</div>
              </div>
            </div>
            <a-spin :spinning="bgeLoading">
              <div class="bge-form">
                <div class="bge-field">
                  <label class="bge-label">Endpoint</label>
                  <a-input v-model:value="bgeForm.endpoint" placeholder="留空则使用本地内置服务" class="mono-input" />
                  <div class="sys-hint">兼容 OpenAI /v1/embeddings 格式的接口地址。留空使用本地内置服务（需下载模型）。</div>
                </div>
                <div class="bge-field">
                  <label class="bge-label">模型名称</label>
                  <a-input v-model:value="bgeForm.model" placeholder="根据服务填写模型名称" class="mono-input" />
                </div>
                <div class="bge-field">
                  <label class="bge-label">API Key <span style="color:#9ca3af;font-weight:400">（可选）</span></label>
                  <a-input-password v-model:value="bgeForm.apiKey" placeholder="留空表示无需认证" class="mono-input" />
                </div>
              </div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">状态与测试</h3>
                <div class="section-desc">查看当前 Embedding 服务状态，或测试连通性。</div>
              </div>
            </div>
            <a-spin :spinning="bgeLoading">
              <div class="info-list">
                <div class="info-row">
                  <span class="info-label">服务状态</span>
                  <span class="info-value">
                    <a-tag v-if="bgeStatus.available" color="success">可用</a-tag>
                    <a-tag v-else color="default">不可用</a-tag>
                  </span>
                </div>
                <div class="info-row">
                  <span class="info-label">向量维度</span>
                  <span class="info-value mono-text">{{ bgeStatus.dimension || '—' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">模型目录</span>
                  <span class="info-value mono-text">{{ bgeStatus.modelsDir || '—' }}</span>
                </div>
              </div>
              <div style="margin-top: 12px">
                <a-button :loading="bgeTesting" @click="handleTestBge">
                  <template #icon><ApiOutlined /></template>
                  测试连通性
                </a-button>
              </div>
            </a-spin>
          </section>

          <section class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">内置模型</h3>
                <div class="section-desc">multilingual-e5-small — intfloat 出品，384 维，支持中英文语义嵌入。约 470 MB。</div>
              </div>
            </div>
            <div class="info-list">
              <div class="info-row">
                <span class="info-label">模型</span>
                <span class="info-value">
                  <span class="mono-text">multilingual-e5-small</span>
                  <a-tag v-if="bgeStatus.hasModel" color="success" style="margin-left:8px">已下载</a-tag>
                  <a-tag v-else color="warning" style="margin-left:8px">未下载</a-tag>
                </span>
              </div>
              <div v-if="bgeDownload.running" class="info-row">
                <span class="info-label">下载进度</span>
                <span class="info-value">
                  <div style="font-size:12px;color:#6b7280;margin-bottom:4px">{{ bgeDownload.file }}</div>
                  <a-progress
                    :percent="bgeDownload.total > 0 ? Math.round(bgeDownload.current / bgeDownload.total * 100) : -1"
                    size="small"
                    :status="bgeDownload.error ? 'exception' : 'active'"
                  />
                  <div style="font-size:11px;color:#9ca3af;margin-top:2px">
                    {{ formatBytes(bgeDownload.current) }} / {{ formatBytes(bgeDownload.total) }}
                  </div>
                </span>
              </div>
              <div v-if="bgeDownload.error" class="info-row">
                <span class="info-label">错误</span>
                <span class="info-value" style="color:#ef4444">{{ bgeDownload.error }}</span>
              </div>
              <div v-if="bgeDownload.done" class="info-row">
                <span class="info-label">结果</span>
                <span class="info-value" style="color:#10b981">下载完成</span>
              </div>
            </div>
            <div style="margin-top: 12px">
              <a-button
                v-if="!bgeStatus.hasModel"
                type="primary"
                :loading="bgeDownload.running"
                @click="handleDownloadModel"
              >
                <template #icon><DownloadOutlined /></template>
                下载模型
              </a-button>
            </div>
          </section>

          <!-- 桌面版：重新进入初始配置向导 -->
          <section v-if="isDesktop" class="settings-section">
            <div class="section-header">
              <div>
                <h3 class="section-title">初始配置向导</h3>
                <div class="section-desc">重新进入首次启动时的配置页面，可重新设置数据目录和下载 Embedding 模型。</div>
              </div>
            </div>
            <a-button :loading="reSetupLoading" @click="handleReSetup">
              <template #icon><SettingOutlined /></template>
              重新进入配置向导
            </a-button>
          </section>

          <div class="settings-actions">
            <a-button @click="loadBgeConfig">重新读取</a-button>
            <a-button type="primary" :loading="bgeSaving" @click="handleSaveBge">保存配置</a-button>
          </div>
        </template>

        <!-- 系统设置保存栏：只在目录/存储 Tab 显示 -->
        <div v-if="activeTab === 'storage'" class="settings-actions">
          <a-button @click="loadSystemConfig">重新读取</a-button>
          <a-button type="primary" :loading="sysSaving" @click="saveSystemConfig">保存设置</a-button>
        </div>
      </div>
    </div>

    <!-- 新增 / 编辑抽屉 -->
    <a-drawer
      v-model:open="drawerVisible"
      :title="editingId ? `编辑 — ${editing.name}` : '添加提供商'"
      :width="480"
      destroy-on-close
    >
      <a-form layout="vertical">
        <a-form-item label="名称" extra="显示名称，如 OpenAI、DeepSeek、Ollama 等">
          <a-input v-model:value="editing.name" placeholder="OpenAI" />
        </a-form-item>
        <a-form-item label="API 地址" extra="兼容 OpenAI 格式的 API 端点">
          <a-input v-model:value="editing.apiUrl" placeholder="https://api.openai.com/v1" />
        </a-form-item>
        <a-form-item label="模型名称">
          <a-input v-model:value="editing.model" placeholder="gpt-4o" />
        </a-form-item>
        <a-form-item label="API Key">
          <a-input-password v-model:value="editing.apiKey" placeholder="sk-..." />
        </a-form-item>
        <a-form-item
          label="输入单价（可选）"
          extra="每百万 input token 的价格，用于费用估算；留空或 0 表示不计费"
        >
          <a-input-number
            v-model:value="editing.inputPrice"
            :min="0"
            :step="0.1"
            placeholder="例如 2"
            style="width: 100%"
          />
        </a-form-item>
        <a-form-item
          label="输出单价（可选）"
          extra="每百万 output token 的价格，用于费用估算；留空或 0 表示不计费"
        >
          <a-input-number
            v-model:value="editing.outputPrice"
            :min="0"
            :step="0.1"
            placeholder="例如 8"
            style="width: 100%"
          />
        </a-form-item>
      </a-form>
      <template #footer>
        <a-space>
          <a-button @click="drawerVisible = false">取消</a-button>
          <a-button type="primary" @click="saveEdit">保存</a-button>
        </a-space>
      </template>
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import {
  UndoOutlined,
  PlusOutlined,
  FolderOpenOutlined,
  DatabaseOutlined,
  RobotOutlined,
  ProfileOutlined,
  DeploymentUnitOutlined,
  InfoCircleOutlined,
  ApiOutlined,
  DownloadOutlined,
  SettingOutlined,
} from '@ant-design/icons-vue'
import { useAiConfig, type AiProvider } from '@/composables/useAiConfig'
import { api, type SystemConfigState, type BgeConfig } from '@/api/client'

const {
  config,
  setActiveProvider,
  addProvider,
  updateProvider,
  removeProvider,
  resetConfig,
} = useAiConfig()

// ── 设置分类 Tab ──
const tabs = [
  { key: 'ai', label: 'AI 提供商', icon: RobotOutlined },
  { key: 'storage', label: '目录与存储', icon: FolderOpenOutlined },
  { key: 'embedding', label: 'Embedding', icon: ApiOutlined },
  { key: 'system', label: '系统信息', icon: InfoCircleOutlined },
]

const activeTab = ref('ai')

const columns = [
  { title: '名称', key: 'name', width: 200 },
  { title: 'API 地址', key: 'apiUrl' },
  { title: '模型', key: 'model', width: 180 },
  { title: 'Key 状态', key: 'apiKey', width: 100 },
  { title: '单价(输入/输出)', key: 'price', width: 150 },
  { title: '操作', key: 'actions', width: 240 },
]

// ── 新增 / 编辑 ──
interface ProviderDraft {
  name: string
  apiUrl: string
  model: string
  apiKey: string
  inputPrice: number | null
  outputPrice: number | null
}

const drawerVisible = ref(false)
const editingId = ref<string | null>(null)
const editing = ref<ProviderDraft>({
  name: '',
  apiUrl: '',
  model: '',
  apiKey: '',
  inputPrice: null,
  outputPrice: null,
})

function openAdd() {
  editingId.value = null
  editing.value = {
    name: '新提供商',
    apiUrl: 'https://api.openai.com/v1',
    model: 'gpt-4o',
    apiKey: '',
    inputPrice: null,
    outputPrice: null,
  }
  drawerVisible.value = true
}

function openEdit(p: AiProvider) {
  editingId.value = p.id
  editing.value = {
    name: p.name,
    apiUrl: p.apiUrl,
    model: p.model,
    apiKey: p.apiKey,
    inputPrice: p.inputPrice ?? null,
    outputPrice: p.outputPrice ?? null,
  }
  drawerVisible.value = true
}

function saveEdit() {
  const data = {
    name: editing.value.name.trim() || '未命名',
    apiUrl: editing.value.apiUrl.trim(),
    model: editing.value.model.trim(),
    apiKey: editing.value.apiKey,
    inputPrice: editing.value.inputPrice ?? 0,
    outputPrice: editing.value.outputPrice ?? 0,
  }
  if (editingId.value) {
    updateProvider(editingId.value, data)
    message.success('已保存')
  } else {
    addProvider(data)
    message.success('已添加新提供商')
  }
  drawerVisible.value = false
}

function quickAdd(name: string, apiUrl: string, model: string) {
  addProvider({ name, apiUrl, model })
  message.success(`已添加 ${name}`)
}

// ── 测试连接 ──
const testingId = ref<string | null>(null)

async function handleTest(p: AiProvider) {
  if (!p.apiUrl || !p.apiKey) {
    message.warning('请先填写 API 地址和 Key')
    return
  }
  testingId.value = p.id
  try {
    const res = await fetch('/api/ai/test-connection', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ apiUrl: p.apiUrl, apiKey: p.apiKey, model: p.model }),
    })
    const data = await res.json()
    if (data.ok) {
      if (data.status === 401 || data.status === 403) {
        message.warning(`${p.name} 服务可达，但 API Key 无效 (HTTP ${data.status})`)
      } else {
        message.success(`${p.name} 连接成功 (HTTP ${data.status})`)
      }
    } else if (data.status) {
      const detail = data.error || (typeof data.body === 'string' ? data.body : JSON.stringify(data.body))
      message.warning(`${p.name} 服务可达，但返回异常: HTTP ${data.status} — ${detail}`)
    } else {
      message.error(`${p.name} 连接失败: ${data.error || '未知错误'}`)
    }
  } catch (e: any) {
    message.error(`${p.name} 连接失败: ${e.message}`)
  } finally {
    testingId.value = null
  }
}

function handleReset() {
  resetConfig()
  message.info('已重置为默认配置')
}


const sysLoading = ref(false)
const sysSaving = ref(false)
const sys = reactive<SystemConfigState>({
  appDir: '',
  dataDir: '',
  dbPath: '',
  defaultWorkspace: '',
  dataRoot: '',
  bootstrapPath: '',
  dataDirFromEnv: false,
  dataDirNeedRestart: false,
  indexFiles: { skillsIndex: '', toolIndex: '', chainGraph: '' },
})

const form = reactive({
  defaultWorkspace: '',
  dataRoot: '',
  dataDir: '',
  toolResultLLM: true,
})

async function loadSystemConfig() {
  sysLoading.value = true
  try {
    const data = await api.getSystemConfig()
    Object.assign(sys, data)
    form.defaultWorkspace = data.defaultWorkspace || ''
    form.dataRoot = data.dataRoot || ''
    form.dataDir = data.dataDir || ''
    // 未配置时默认开启（与后端 config.ToolResultLLM 默认值保持一致）
    form.toolResultLLM = data.toolResultLLM !== false
  } catch (e: any) {
    message.error('读取系统设置失败: ' + (e?.message || e))
  } finally {
    sysLoading.value = false
  }
}

async function saveSystemConfig() {
  sysSaving.value = true
  try {
    const res = await api.saveSystemConfig({
      defaultWorkspace: form.defaultWorkspace.trim(),
      dataRoot: form.dataRoot.trim(),
      dataDir: form.dataDir.trim(),
      toolResultLLM: form.toolResultLLM,
    })
    Object.assign(sys, res.config)
    sys.dataDirNeedRestart = res.needRestart
    if (res.config.defaultWorkspace) {
      localStorage.setItem('ai-chat-workspace-path', res.config.defaultWorkspace)
    }
    if (res.needRestart) {
      message.warning('已保存，数据库存储位置将在重启后生效')
    } else {
      message.success('设置已保存')
    }
  } catch (e: any) {
    const detail = e?.response?.data?.error || e?.message || String(e)
    message.error('保存失败: ' + detail)
  } finally {
    sysSaving.value = false
  }
}

// ── Embedding 配置 ──
const bgeLoading = ref(false)
const bgeSaving = ref(false)
const bgeTesting = ref(false)
const bgeForm = reactive({ endpoint: '', model: '', apiKey: '' })
const bgeStatus = reactive({
  available: false, dimension: 0, modelsDir: '',
  hasModel: false, models: {} as Record<string, { downloaded: boolean }>,
})
const bgeDownload = reactive({
  running: false, done: false, model: '', file: '',
  total: 0, current: 0, error: '',
})

const isDesktop = !!(window as any).__ACM_DESKTOP__
const reSetupLoading = ref(false)

async function handleReSetup() {
  reSetupLoading.value = true
  try {
    await api.resetDesktopSetup()
    message.info('已重置配置标记，重启后将进入配置向导')
    setTimeout(() => { window.location.href = '/setup?desktop=1' }, 800)
  } catch (e: any) {
    message.error('重置失败: ' + (e?.message || e))
  } finally {
    reSetupLoading.value = false
  }
}

async function loadBgeConfig() {
  bgeLoading.value = true
  try {
    const cfg = await api.getEmbeddingConfig()
    bgeForm.endpoint = cfg.endpoint || ''
    bgeForm.model = cfg.model || ''
    bgeForm.apiKey = cfg.apiKey || ''
    bgeStatus.available = !!cfg.available
    bgeStatus.dimension = cfg.dimension || 0
    bgeStatus.modelsDir = cfg.modelsDir || ''
    bgeStatus.hasModel = !!cfg.hasModel
    bgeStatus.models = cfg.models || {}
  } catch (e: any) {
    message.error('读取 Embedding 配置失败: ' + (e?.message || e))
  } finally {
    bgeLoading.value = false
  }
}

async function handleSaveBge() {
  bgeSaving.value = true
  try {
    await api.saveEmbeddingConfig({
      endpoint: bgeForm.endpoint.trim(),
      model: bgeForm.model.trim(),
      apiKey: bgeForm.apiKey,
    })
    message.success('Embedding 配置已保存')
    await loadBgeConfig()
  } catch (e: any) {
    message.error('保存失败: ' + (e?.message || e))
  } finally {
    bgeSaving.value = false
  }
}

async function handleTestBge() {
  bgeTesting.value = true
  try {
    const res = await api.testEmbedding({
      endpoint: bgeForm.endpoint.trim(),
      model: bgeForm.model.trim(),
      apiKey: bgeForm.apiKey,
    })
    if (res.ok) {
      message.success(`Embedding 服务正常 (HTTP ${res.status}, ${res.elapsedMs}ms, ${res.dimension} 维)`)
      // 直接用测试结果更新状态显示
      bgeStatus.available = true
      bgeStatus.dimension = res.dimension || 0
      await loadBgeConfig()
    } else {
      message.warning(`Embedding 服务异常: ${res.error || '未知错误'}`)
    }
  } catch (e: any) {
    message.error('测试失败: ' + (e?.message || e))
  } finally {
    bgeTesting.value = false
  }
}

let downloadTimer: ReturnType<typeof setInterval> | null = null

async function handleDownloadModel() {
  try {
    const res = await api.downloadBgeModel('multilingual-e5-small')
    if (res.ok || res.running) {
      message.info(res.running ? '下载已在进行中' : '开始下载 multilingual-e5-small')
      bgeDownload.running = true
      bgeDownload.done = false
      bgeDownload.error = ''
      startPollDownload()
    } else {
      message.error(res.error || '触发下载失败')
    }
  } catch (e: any) {
    message.error('触发下载失败: ' + (e?.message || e))
  }
}

function startPollDownload() {
  if (downloadTimer) return
  downloadTimer = setInterval(async () => {
    try {
      const s = await api.getBgeDownloadStatus()
      Object.assign(bgeDownload, s)
      if (s.done || s.error || !s.running) {
        clearInterval(downloadTimer!)
        downloadTimer = null
        if (s.done) {
          message.success('模型下载完成')
          await loadBgeConfig()
        }
      }
    } catch { /* ignore poll errors */ }
  }, 1500)
}

function formatBytes(b: number): string {
  if (!b || b <= 0) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB']
  const i = Math.min(Math.floor(Math.log(b) / Math.log(1024)), u.length - 1)
  return (b / Math.pow(1024, i)).toFixed(1) + ' ' + u[i]
}

onMounted(() => {
  loadSystemConfig()
  loadBgeConfig()
})
</script>

<style scoped>
.settings-page {
  width: 100%;
  min-height: 100%;
  padding: 4px 4px 16px;
  box-sizing: border-box;
}

.settings-page :deep(.ant-page-header) {
  padding: 10px 12px 12px;
}

.settings-layout {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 0;
}

/* ── 顶部 Tab ── */
.settings-tabs {
  position: sticky;
  top: 0;
  z-index: 5;
  display: flex;
  gap: 6px;
  padding: 6px;
  border: 1px solid #e3e8e5;
  border-radius: 10px;
  background: #fff;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04);
  overflow-x: auto;
  scrollbar-width: thin;
}
.settings-tabs::-webkit-scrollbar,
.settings-content::-webkit-scrollbar {
  width: 8px;
  height: 8px;
}
.settings-tabs::-webkit-scrollbar-thumb,
.settings-content::-webkit-scrollbar-thumb {
  background: #c9d0cc;
  border-radius: 999px;
}
.settings-tabs::-webkit-scrollbar-track,
.settings-content::-webkit-scrollbar-track {
  background: transparent;
}
.tab-item {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: #6b7280;
  font-size: 13px;
  line-height: 1;
  cursor: pointer;
  transition: background 0.15s, color 0.15s, box-shadow 0.15s;
}
.tab-item:hover {
  background: #f3f5f4;
  color: #1f2937;
}
.tab-item.active {
  background: #eef2ff;
  color: #4f46e5;
  font-weight: 500;
  box-shadow: inset 0 0 0 1px rgba(79, 70, 229, 0.12);
}
.tab-icon {
  font-size: 14px;
  opacity: 0.9;
}

/* ── 内容区：独立滚动，避免底部内容被裁掉 ── */
.settings-content {
  min-width: 0;
  flex: 1 1 auto;
  min-height: 0;
  max-height: calc(100vh - 160px);
  overflow-y: scroll;
  overflow-x: hidden;
  overscroll-behavior: contain;
  padding-right: 8px;
  padding-bottom: 24px;
  box-sizing: border-box;
  scrollbar-width: thin;
  scrollbar-color: #c9d0cc transparent;
}
.settings-section {
  position: relative;
  border: 1px solid #e3e8e5;
  border-radius: 10px;
  padding: 20px 22px;
  margin-bottom: 14px;
  background: #fff;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04);
  transition: box-shadow 0.18s, border-color 0.18s;
}
.settings-section:hover {
  border-color: #d5dcd8;
  box-shadow: 0 2px 8px rgba(16, 24, 40, 0.06);
}
.section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 16px;
  padding-left: 12px;
}
.section-header::before {
  content: '';
  position: absolute;
  left: 22px;
  width: 3px;
  height: 17px;
  margin-top: 2px;
  border-radius: 2px;
  background: #4f46e5;
}
.section-title {
  margin: 0 0 5px;
  font-size: 16px;
  font-weight: 600;
  letter-spacing: 0.1px;
  color: #1f2937;
}
.section-desc {
  font-size: 12.5px;
  color: #6b7280;
  line-height: 1.65;
}

.settings-page :deep(.ant-btn-primary) {
  background: #4f46e5;
  border-color: #4f46e5;
  box-shadow: 0 1px 2px rgba(79, 70, 229, 0.2);
}
.settings-page :deep(.ant-btn-primary:hover) {
  background: #4338ca;
  border-color: #4338ca;
}

/* ── 表格 ── */
.provider-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}
.provider-name {
  font-weight: 500;
  color: #1f2937;
}
.mono-text {
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
  font-size: 12px;
  color: #4b5563;
  word-break: break-all;
}
:deep(.row-active) {
  background: #f5f7ff;
}
:deep(.row-active:hover > td) {
  background: #eef2ff !important;
}
.settings-page :deep(.ant-table-thead > tr > th) {
  background: #fafbfa;
  color: #6b7280;
  font-weight: 500;
  font-size: 12.5px;
  border-bottom: 1px solid #eef1ef;
}
.settings-page :deep(.ant-table-tbody > tr > td) {
  border-bottom: 1px solid #f4f6f5;
}

/* ── 快捷添加 ── */
.quick-add-section {
  margin-top: 18px;
  padding-top: 14px;
  border-top: 1px solid #f1f3f2;
}
.quick-add-title {
  font-size: 12px;
  font-weight: 500;
  color: #6b7280;
  margin-bottom: 9px;
  letter-spacing: 0.2px;
}
.quick-add-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.quick-add-buttons :deep(.ant-btn) {
  height: 28px;
  padding: 0 12px;
  border-radius: 14px;
  border-color: #e3e8e5;
  background: #fafbfa;
  color: #4b5563;
  font-size: 12.5px;
  transition: all 0.15s;
}
.quick-add-buttons :deep(.ant-btn:hover) {
  border-color: #4f46e5;
  background: #eef2ff;
  color: #4f46e5;
}

/* ── 信息列表 ── */
.sys-alert {
  margin-bottom: 12px;
}
.mono-input :deep(input) {
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
  font-size: 12.5px;
}
.sys-hint {
  margin-top: 7px;
  font-size: 12px;
  color: #9ca3af;
  line-height: 1.6;
}
/* tool_result 开关行 */
.switch-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  padding: 14px 16px;
  border: 1px solid #eef0f3;
  border-radius: 10px;
  background: #fafbfc;
}
.switch-info {
  flex: 1;
  min-width: 0;
}
.switch-title {
  font-size: 13.5px;
  font-weight: 600;
  color: #1f2937;
  margin-bottom: 4px;
}
.switch-desc {
  font-size: 12px;
  color: #6b7280;
  line-height: 1.65;
}
.info-list {
  border: 1px solid #eef1ef;
  border-radius: 8px;
  background: #fafbfa;
  padding: 2px 14px;
}
.info-row {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 9px 0;
  font-size: 12.5px;
  border-bottom: 1px solid #f1f3f2;
}
.info-row:last-child {
  border-bottom: none;
}
.info-label {
  flex: 0 0 88px;
  color: #6b7280;
}
.info-value {
  flex: 1 1 auto;
  color: #1f2937;
}

/* ── Embedding 表单 ── */
.bge-form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.bge-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.bge-label {
  font-size: 13px;
  font-weight: 500;
  color: #374151;
}

/* ── 底部操作栏 ── */
.settings-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  padding: 16px 0 28px;
  margin-top: 4px;
  border-top: 1px solid #eef1ef;
}


@media (max-width: 720px) {
  .tab-item {
    padding: 10px 12px;
  }
  .section-header {
    flex-direction: column;
  }
  .info-row {
    flex-direction: column;
    gap: 4px;
  }
  .info-label {
    flex-basis: auto;
  }
}
</style>