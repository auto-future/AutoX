<template>
  <a-config-provider :locale="zhCN">
    <!-- ── 桌面版：自绘标题栏（含菜单栏 + 最小化/最大化/关闭）── -->
    <template v-if="isDesktop">
      <TitleBar />
      <main class="desktop-content">
        <router-view />
      </main>
    </template>

    <!-- ── 浏览器 / 服务端模式：保留原有顶部菜单 ── -->
    <a-layout v-else style="min-height: 100vh">
      <a-layout-header class="app-header">
        <div class="header-left">
          <div class="logo" @click="router.push({ name: 'ai-chat' })">
            <RobotOutlined class="logo-icon" />
          </div>
          <a-menu
            v-model:selectedKeys="selectedKeys"
            theme="dark"
            mode="horizontal"
            class="top-menu"
            @click="handleMenuClick"
          >
            <a-menu-item key="ai-chat">
              <template #icon><MessageOutlined /></template>
              <span>AutoX</span>
            </a-menu-item>
            <a-menu-item key="settings">
              <template #icon><SettingOutlined /></template>
              <span>设置</span>
            </a-menu-item>
            <a-menu-item key="servers">
              <template #icon><CloudServerOutlined /></template>
              <span>服务器管理</span>
            </a-menu-item>
            <a-menu-item key="mcp-servers">
              <template #icon><ApiOutlined /></template>
              <span>MCP Server</span>
            </a-menu-item>
            <a-menu-item key="processes">
              <template #icon><DeploymentUnitOutlined /></template>
              <span>进程管理</span>
            </a-menu-item>
            <a-menu-item key="databases">
              <template #icon><DatabaseOutlined /></template>
              <span>数据库管理</span>
            </a-menu-item>
            <a-menu-item key="logs">
              <template #icon><FileTextOutlined /></template>
              <span>日志管理</span>
            </a-menu-item>
            <a-menu-item key="skills">
              <template #icon><ThunderboltOutlined /></template>
              <span>Skills</span>
            </a-menu-item>
          </a-menu>
        </div>
        <div class="header-right">
          <span class="version-tag">{{ version }}</span>
        </div>
      </a-layout-header>

      <a-layout-content class="app-content">
        <router-view />
      </a-layout-content>
    </a-layout>
  </a-config-provider>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import zhCN from 'ant-design-vue/es/locale/zh_CN'
import {
  MessageOutlined,
  SettingOutlined,
  RobotOutlined,
  CloudServerOutlined,
  ApiOutlined,
  ThunderboltOutlined,
  DeploymentUnitOutlined,
  DatabaseOutlined,
  FileTextOutlined,
} from '@ant-design/icons-vue'
import { api } from './api/client'
import TitleBar from './components/TitleBar.vue'

const router = useRouter()
const route = useRoute()

// 桌面版标志由 main.ts 检测后挂在 window 上
const isDesktop = !!(window as any).__ACM_DESKTOP__

const selectedKeys = ref<string[]>(['ai-chat'])
const version = ref('V1.0.0')

function handleMenuClick({ key }: { key: string }) {
  router.push({ name: key })
}

router.afterEach((to) => {
  selectedKeys.value = [to.name as string]
})

onMounted(async () => {
  try {
    const res = await api.getVersionInfo()
    version.value = res.version
  } catch (e) {
    console.warn('获取版本信息失败', e)
  }
})
</script>

<style>
/* ── 全局根节点：禁止外层滚动，避免桌面版上下拉动时露出窗口底色 ── */
html,
body,
#app {
  height: 100%;
  margin: 0;
  overflow: hidden;
  /* 与内容区同色，即使发生 overscroll 露出的也是浅灰而非黑底 */
  background: #f5f6f8;
  /* 禁用根元素 overscroll 回弹（WebView2 触摸板双指滑动的橡皮筋效果） */
  overscroll-behavior: none;
}

body {
  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
}

/* ── 桌面版内容区：顶部让出 40px 给自绘标题栏 ── */
.desktop-content {
  position: absolute;
  top: 40px;
  left: 0;
  right: 0;
  bottom: 0;
  /* 只允许纵向滚动，禁止横向滚动（触摸板双指左右滑动不再拉跑页面） */
  overflow-y: auto;
  overflow-x: hidden;
  background: #f5f6f8;
  /* 完全禁用 overscroll 回弹与滚动链传递 */
  overscroll-behavior: none;
  /* 触摸板手势只允许纵向平移 */
  touch-action: pan-y;
}

/* 桌面版内所有直接子页面容器不得横向溢出 */
.desktop-content > * {
  max-width: 100%;
  box-sizing: border-box;
}

/* 覆盖 ant-design-vue a-layout-header 默认样式（height:64px, padding:0 50px） */
.app-header.ant-layout-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 12px 0 16px !important;
  background: #001529;
  height: 48px !important;
  line-height: 48px !important;
  position: sticky;
  top: 0;
  z-index: 100;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.1);
}

.header-left {
  display: flex;
  align-items: center;
  flex: 0 1 auto;
  min-width: 0;
}

.logo {
  display: flex;
  align-items: center;
  gap: 4px;
  color: #fff;
  font-size: 13px;
  font-weight: bold;
  margin-right: 12px;
  cursor: pointer;
  flex-shrink: 0;
  white-space: nowrap;
}

.logo-icon {
  font-size: 15px;
  flex-shrink: 0;
}

.logo-text {
  white-space: nowrap;
}

/* 覆盖 ant-design-vue a-menu 默认样式（flex:auto, line-height:64px） */
.top-menu.ant-menu-horizontal {
  background: transparent !important;
  border-bottom: none !important;
  line-height: 46px !important;
  flex: 0 1 auto !important;
  min-width: 0;
  width: auto !important;
  display: inline-flex !important;
}

.top-menu .ant-menu-item {
  color: rgba(255, 255, 255, 0.75) !important;
  border-radius: 0 !important;
  margin: 0 !important;
  padding: 0 8px !important;
  font-size: 12px !important;
  line-height: 46px !important;
  height: 46px !important;
}

.top-menu .ant-menu-item:hover {
  color: #fff !important;
}

.top-menu .ant-menu-item-selected {
  color: #fff !important;
  background: rgba(255, 255, 255, 0.1) !important;
}

.header-right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.version-tag {
  color: rgba(255, 255, 255, 0.5);
  font-size: 10px;
  background: rgba(255, 255, 255, 0.1);
  padding: 0 5px;
  border-radius: 6px;
}

.app-content {
  margin: 6px;
  padding: 10px;
  background: #fff;
  border-radius: 6px;
  min-height: calc(100vh - 60px);
  overflow-y: auto;
}
</style>