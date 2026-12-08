import { createApp } from 'vue'
import { createPinia } from 'pinia'
import Antd, { message } from 'ant-design-vue'
import 'ant-design-vue/dist/reset.css'
import App from './App.vue'
import router from './router'
import { disablePageZoom } from './utils/disableZoom'

// ── 桌面版检测 ──
// Go 端（desktop/main.go onDomReady）导航时会在 URL 上带 ?desktop=1，
// 前端据此启用自绘标题栏（TitleBar.vue：菜单栏 + 最小化/最大化/关闭）。
// 兜底：WebView2 宿主环境（window.chrome.webview）也视为桌面版，
// 防止 URL 参数在某种跳转路径下丢失导致标题栏不渲染、窗口又无边框无法操作。
const isDesktop =
  new URLSearchParams(window.location.search).has('desktop') ||
  !!(window as any).chrome?.webview

;(window as any).__ACM_DESKTOP__ = isDesktop

if (isDesktop) {
  document.documentElement.classList.add('acm-desktop')
}

// ── 全局 message 层级修复 ──
// 桌面版自绘标题栏 TitleBar 为 position:fixed; z-index:9999，
// 而 ant-design-vue 的 message 默认 z-index 仅 1010，且默认 top:8px，
// 导致「测试连接成功」等提示被顶部菜单栏遮挡。
// 这里：1) 把 message 的 top 下移到标题栏(40px)下方；2) 用全局样式抬高 z-index。
if (isDesktop) {
  message.config({ top: '48px' })
}

const style = document.createElement('style')
style.textContent = '.ant-message { z-index: 10000 !important; }'
document.head.appendChild(style)

// ── 禁止页面缩放（双指捏合 / Ctrl+滚轮 / Ctrl+加减）──
// 桌面端主开关在 Go 侧 windows.Options（DisablePinchZoom + IsZoomControlEnabled + ZoomFactor），
// 这里是前端兜底，同时覆盖浏览器直接访问（服务端模式）的场景。
// 必须在 mount 之前调用，保证首屏渲染前就生效。
disablePageZoom()

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.use(Antd)
app.mount('#app')