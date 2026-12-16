import { reactive, computed, watch } from 'vue'
import { api } from '../api/client'

const STORAGE_KEY = 'AutoX-ai-config'

export interface AiProvider {
  id: string
  name: string
  apiUrl: string
  apiKey: string
  model: string
  /** 输入 token 单价（每百万 token，可选；0/未填表示不计费） */
  inputPrice?: number
  /** 输出 token 单价（每百万 token，可选；0/未填表示不计费） */
  outputPrice?: number
}

export interface AiConfigState {
  providers: AiProvider[]
  activeProviderId: string
  useKnowledge: boolean
  useMCP: boolean               // 是否启用 MCP 工具调用
  generalMode: boolean          // 通用模式（不限制文件读写路径）
  selectedProjectId?: string  // 关联的代码工程 ID
}

function genId(): string {
  return 'p_' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
}

const defaultProviders: AiProvider[] = [
  {
    id: 'default',
    name: 'OpenAI',
    apiUrl: 'https://api.openai.com/v1',
    apiKey: '',
    model: 'gpt-4o',
  },
]

const defaultConfig: AiConfigState = {
  providers: defaultProviders,
  activeProviderId: 'default',
  useKnowledge: true,
  useMCP: true,
  generalMode: false,
}

/** 从 localStorage 读取缓存配置 */
function loadLocalConfig(): AiConfigState {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return { ...defaultConfig, providers: [...defaultProviders] }
    const parsed = JSON.parse(raw)

    // 兼容旧版单配置格式：自动迁移
    if (parsed.apiUrl !== undefined && !parsed.providers) {
      const migrated: AiProvider = {
        id: 'migrated',
        name: parsed.apiUrl.includes('deepseek') ? 'DeepSeek' : parsed.apiUrl.includes('ollama') ? 'Ollama' : 'OpenAI',
        apiUrl: parsed.apiUrl || 'https://api.openai.com/v1',
        apiKey: parsed.apiKey || '',
        model: parsed.model || 'gpt-4o',
      }
      return {
        providers: [migrated],
        activeProviderId: migrated.id,
        useKnowledge: parsed.useKnowledge ?? true,
        useMCP: parsed.useMCP ?? true,
        generalMode: parsed.generalMode ?? false,
      }
    }
    return { ...defaultConfig, ...parsed }
  } catch (e) {
    console.warn('读取本地 AI 配置缓存失败:', e)
  }
  return { ...defaultConfig, providers: [...defaultProviders] }
}

/** 写入 localStorage 缓存 */
function saveLocalConfig(config: AiConfigState) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(config))
  } catch (e) {
    console.warn('保存本地 AI 配置缓存失败:', e)
  }
}

/** 同步到后端 API */
async function syncToBackend(config: AiConfigState): Promise<void> {
  try {
    await api.saveAiConfig(config)
  } catch (e) {
    console.warn('同步 AI 配置到后端失败:', e)
  }
}

/** 从后端 API 加载配置（source of truth） */
async function loadFromBackend(): Promise<AiConfigState | null> {
  try {
    const remote = await api.getAiConfig()
    if (remote && remote.providers) {
      return { ...defaultConfig, ...remote }
    }
  } catch (e) {
    console.warn('从后端加载 AI 配置失败（使用本地缓存）:', e)
  }
  return null
}

// 全局单例 reactive 对象（先用本地缓存初始化，保证界面即时渲染）
const config = reactive<AiConfigState>(loadLocalConfig())

// 标记是否已从后端加载过，避免初始化时重复同步
let _backendLoaded = false

// 从后端拉取最新配置（异步，不阻塞渲染）
loadFromBackend().then(remote => {
  if (remote) {
    _backendLoaded = true
    // 后端数据覆盖本地
    config.providers = remote.providers
    config.activeProviderId = remote.activeProviderId
    config.useKnowledge = remote.useKnowledge
    config.useMCP = remote.useMCP
    config.generalMode = remote.generalMode
    if (remote.selectedProjectId !== undefined) {
      config.selectedProjectId = remote.selectedProjectId
    }
    // 同步更新本地缓存
    saveLocalConfig(config)
  } else {
    _backendLoaded = true
    // 后端为空或出错，把本地缓存同步到后端
    syncToBackend(config)
  }
})

// 监听变化 → 写 localStorage 缓存 + 同步后端
let _syncTimer: ReturnType<typeof setTimeout> | null = null
watch(config, () => {
  // 始终立即更新本地缓存
  saveLocalConfig(config)

  // 防抖同步到后端（300ms）
  if (!_backendLoaded) return
  if (_syncTimer) clearTimeout(_syncTimer)
  _syncTimer = setTimeout(() => {
    syncToBackend(config)
  }, 300)
}, { deep: true })

export function useAiConfig() {
  /** 当前激活的提供商 */
  const activeProvider = computed<AiProvider | undefined>(() => {
    return config.providers.find(p => p.id === config.activeProviderId) || config.providers[0]
  })

  /** 当前激活的提供商是否已配置 API Key */
  function isConfigured(): boolean {
    const p = activeProvider.value
    return !!p && !!p.apiKey.trim()
  }

  /** 获取当前激活提供商的 API 参数（空值转 undefined） */
  function getApiParams(): { apiKey?: string; apiUrl?: string; model?: string } {
    const p = activeProvider.value
    if (!p) return {}
    return {
      apiKey: p.apiKey || undefined,
      apiUrl: p.apiUrl || undefined,
      model: p.model || undefined,
    }
  }

  /** 切换激活的提供商 */
  function setActiveProvider(id: string) {
    if (config.providers.some(p => p.id === id)) {
      config.activeProviderId = id
    }
  }

  /** 添加新提供商 */
  function addProvider(data?: Partial<AiProvider>): AiProvider {
    const provider: AiProvider = {
      id: genId(),
      name: data?.name || '新提供商',
      apiUrl: data?.apiUrl || 'https://api.openai.com/v1',
      apiKey: data?.apiKey || '',
      model: data?.model || 'gpt-4o',
      inputPrice: data?.inputPrice ?? 0,
      outputPrice: data?.outputPrice ?? 0,
    }
    config.providers.push(provider)
    config.activeProviderId = provider.id
    return provider
  }

  /** 更新指定提供商 */
  function updateProvider(id: string, updates: Partial<AiProvider>) {
    const idx = config.providers.findIndex(p => p.id === id)
    if (idx !== -1) {
      Object.assign(config.providers[idx], updates)
    }
  }

  /** 删除提供商 */
  function removeProvider(id: string) {
    if (config.providers.length <= 1) return
    const idx = config.providers.findIndex(p => p.id === id)
    if (idx === -1) return
    config.providers.splice(idx, 1)
    if (config.activeProviderId === id) {
      config.activeProviderId = config.providers[0].id
    }
  }

  /** 重置为默认配置 */
  function resetConfig() {
    config.providers = [...defaultProviders.map(p => ({ ...p }))]
    config.activeProviderId = 'default'
    config.useKnowledge = true
  }

  /** 手动从后端重新加载 */
  async function reload() {
    const remote = await loadFromBackend()
    if (remote) {
      config.providers = remote.providers
      config.activeProviderId = remote.activeProviderId
      config.useKnowledge = remote.useKnowledge
      config.useMCP = remote.useMCP
      config.generalMode = remote.generalMode
      if (remote.selectedProjectId !== undefined) {
        config.selectedProjectId = remote.selectedProjectId
      }
      saveLocalConfig(config)
    }
  }

  return {
    config,
    activeProvider,
    isConfigured,
    getApiParams,
    setActiveProvider,
    addProvider,
    updateProvider,
    removeProvider,
    resetConfig,
    reload,
  }
}