<template>
  <header class="titlebar" @mousedown="onTitleMouseDown">
    <div class="tb-brand">
      <RobotOutlined class="tb-logo" />
    </div>

    <nav class="tb-menu">
      <button
        v-for="m in menus"
        :key="m.key"
        class="tb-menu-item"
        :class="{ active: currentRoute === m.key }"
        @click="navigate(m.key)"
      >
        <component :is="m.icon" class="tb-menu-icon" />
        <span>{{ m.label }}</span>
      </button>
    </nav>

    <div class="tb-right">
      <span class="tb-version">{{ version }}</span>
    </div>
    <div class="tb-controls">
      <button class="tb-btn" title="最小化" @click="winAction('minimize')">
        <MinusOutlined />
      </button>
      <button class="tb-btn" :title="maximized ? '向下还原' : '最大化'" @click="toggleMaximize">
        <CompressOutlined v-if="maximized" />
        <BorderOutlined v-else />
      </button>
      <button class="tb-btn tb-btn-close" title="关闭" @click="winAction('close')">
        <CloseOutlined />
      </button>
    </div>
  </header>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import {
  RobotOutlined,
  MessageOutlined,
  SettingOutlined,
  CloudServerOutlined,
  ApiOutlined,
  ThunderboltOutlined,
  DeploymentUnitOutlined,
  DatabaseOutlined,
  FileTextOutlined,
  MinusOutlined,
  BorderOutlined,
  CompressOutlined,
  CloseOutlined,
} from '@ant-design/icons-vue'
import { api } from '@/api/client'

const router = useRouter()
const route = useRoute()

const version = ref('V1.0.0')
const maximized = ref(false)

const menus = [
  { key: 'ai-chat', label: 'AutoX', icon: MessageOutlined },
  { key: 'settings', label: '设置', icon: SettingOutlined },
  { key: 'processes', label: '进程管理', icon: DeploymentUnitOutlined },
  { key: 'databases', label: '数据库管理', icon: DatabaseOutlined },
  { key: 'servers', label: '服务器管理', icon: CloudServerOutlined },
  { key: 'mcp-servers', label: 'MCP Server', icon: ApiOutlined },
  { key: 'skills', label: 'Skills', icon: ThunderboltOutlined },
  { key: 'logs', label: '日志管理', icon: FileTextOutlined },
]

const currentRoute = computed(() => route.name as string)

function navigate(key: string) {
  if (route.name !== key) router.push({ name: key })
}

async function winAction(action: string) {
  try {
    await fetch(`/api/desktop/window/${action}`, { method: 'POST' })
    if (action === 'maximize') setTimeout(refreshState, 120)
  } catch (e) {
    console.warn('[TitleBar] 窗口操作失败', action, e)
  }
}

function toggleMaximize() {
  winAction('maximize')
}

// 标题栏拖拽。
//
// 【重要】这里刻意不使用 CSS 的 `app-region: drag`。
// Chromium/WebView2 会把 `app-region: drag` 区域当作非客户区，鼠标事件不再派发给
// DOM（JS 收不到 mousedown），而是否把 WM_NCLBUTTONDOWN + HTCAPTION 转发给宿主
// 窗口取决于 WebView2 运行时版本 —— 实测当前运行时并不转发，结果就是
// 「DOM 事件被吞 + 系统拖动没触发」两头落空，表现正是「标题栏拖不动」。
//
// 因此统一走 JS 方案：mousedown 时通知 Go 侧开始拖动。
// Go 侧不依赖鼠标捕获，也不依赖 WM_MOUSEMOVE，而是主动轮询 GetCursorPos()
// 并用 SetWindowPos 跟随鼠标（详见 window.go 的 startManualDrag 注释），
// 因此不需要传任何坐标 —— e.screenX 是 CSS 逻辑像素，高 DPI 下与 Win32
// 物理像素相差 1.25~1.5 倍，传过去反而会让窗口跳位。
//
// 菜单项 / 品牌区 / 空白处都允许拖拽：Go 侧有 5px 拖动阈值，鼠标位移不足阈值时
// 窗口不动，所以「单击菜单项」的 click 事件不受影响。
function onTitleMouseDown(e: MouseEvent) {
  if (e.button !== 0) return
  const el = e.target as HTMLElement | null
  // 窗口控制按钮（最小化 / 最大化 / 关闭）不参与拖拽
  if (el && el.closest('.tb-controls')) return
  // 阻止默认行为：避免拖动时触发文本选择 / 图片拖拽，干扰窗口跟随
  e.preventDefault()
  fetch('/api/desktop/window/drag', { method: 'POST' }).catch(() => {
    /* 非桌面模式忽略 */
  })
}

async function refreshState() {
  try {
    const res = await fetch('/api/desktop/window/state')
    const data = await res.json()
    maximized.value = !!data.maximized
  } catch {
    /* ignore */
  }
}

let stateTimer: number | undefined

onMounted(async () => {
  refreshState()
  stateTimer = window.setInterval(refreshState, 800)
  try {
    const res = await api.getVersionInfo()
    version.value = res.version
  } catch (e) {
    console.warn('获取版本信息失败', e)
  }
})

onBeforeUnmount(() => {
  if (stateTimer) window.clearInterval(stateTimer)
})
</script>

<style scoped>
.titlebar {
  height: 40px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  background: #0f121a;
  color: #cbd5e1;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
  user-select: none;
  -webkit-user-select: none;
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 9999;
  /* 注意：这里不能用 `app-region: drag`。
     Chromium 会把该区域当非客户区，DOM 收不到 mousedown，而 WebView2 又不一定
     把 WM_NCLBUTTONDOWN 转发给宿主窗口，会导致标题栏完全拖不动。
     拖拽统一由 onTitleMouseDown → /api/desktop/window/drag 处理。 */
  cursor: default;
}

.tb-brand {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 14px 0 18px;
  flex-shrink: 0;
  height: 100%;
}

.tb-logo {
  font-size: 16px;
  color: #4f9cf9;
}

.tb-name {
  font-size: 12.5px;
  font-weight: 600;
  letter-spacing: 0.3px;
  color: #e2e8f0;
  white-space: nowrap;
}

.tb-menu {
  display: flex;
  align-items: center;
  gap: 2px;
  height: 100%;
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
}

.tb-menu-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border: none;
  border-radius: 5px;
  background: transparent;
  color: #94a3b8;
  font-size: 12.5px;
  font-family: inherit;
  cursor: pointer;
  white-space: nowrap;
  transition: background 0.15s, color 0.15s;
}

.tb-menu-item:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #e2e8f0;
}

.tb-menu-item.active {
  background: rgba(79, 156, 249, 0.16);
  color: #6cb0ff;
}

.tb-menu-icon {
  font-size: 13px;
}

.tb-right {
  display: flex;
  align-items: center;
  padding: 0 8px;
  flex-shrink: 0;
}

.tb-version {
  font-size: 10.5px;
  color: #64748b;
  background: rgba(255, 255, 255, 0.06);
  padding: 1px 6px;
  border-radius: 8px;
  white-space: nowrap;
}

.tb-controls {
  display: flex;
  align-items: stretch;
  height: 100%;
  flex-shrink: 0;
}

.tb-btn {
  width: 46px;
  height: 100%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: none;
  background: transparent;
  color: #94a3b8;
  font-size: 13px;
  cursor: pointer;
  transition: background 0.12s, color 0.12s;
}

.tb-btn:hover {
  background: rgba(255, 255, 255, 0.1);
  color: #f1f5f9;
}

.tb-btn-close:hover {
  background: #e81123;
  color: #fff;
}
</style>