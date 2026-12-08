/**
 * 全局禁止页面缩放。
 *
 * 背景：桌面版（Wails + WebView2）与浏览器版都需要「页面尺寸恒定」，
 * 任何缩放都会让栅栏分隔条、步骤区滚动位置等基于像素的布局错位。
 *
 * 桌面端主要在 Go 侧通过 WebView2 官方设置 API 关闭（见
go-server/desktop/main.go
 * 的 windows.Options：DisablePinchZoom / IsZoomControlEnabled / ZoomFactor）。
 *
 * 本模块是**前端兜底**，覆盖 Wails API 在个别 WebView2 版本上未生效的情况，
 * 以及浏览器直接访问（服务端模式）的场景。两边一起上，形成双保险。
 *
 * 拦截的四类缩放入口：
 *   1. Ctrl/⌘ + 滚轮          —— Windows 触摸板双指捏合在 Chromium 里走这条路径
 *   2. Ctrl/⌘ + 加号/减号      —— 键盘缩放
 *   3. 双指 touch（触屏）      —— 触摸屏捏合
 *   4. gesturestart 系列       —— Safari / WKWebView 体系
 *
 * 不拦截：
 *   - Ctrl/⌘ + 0      —— 复位到 100%。这是善意的恢复手段，
 *                        万一用户已在旧版本里把页面缩放过，可以用它救回来
 *   - 双击             —— 桌面端是正常操作（双击标题栏最大化等）
 *   - 普通滚轮/单指     —— 不影响任何滚动与点击
 */

const GUARD_FLAG = '__autoxZoomGuardInstalled__'

/** 允许局部放行的标记属性：给需要自定义 Ctrl+滚轮 的组件留后门 */
const ALLOW_ATTR = 'data-allow-zoom'

function isInAllowRegion(target: EventTarget | null): boolean {
  let el = target as HTMLElement | null
  while (el && el !== document.body) {
    if (el.hasAttribute?.(ALLOW_ATTR)) return true
    el = el.parentElement
  }
  return false
}

/** 1. Ctrl/⌘ + 滚轮 → 阻止浏览器页面缩放 */
function onWheel(e: WheelEvent) {
  if (!e.ctrlKey && !e.metaKey) return
  if (isInAllowRegion(e.target)) return
  // 只阻止默认的「缩放」行为，不 stopPropagation，
  // 内层组件自己的 wheel 逻辑仍能正常收到事件。
  e.preventDefault()
}

/** 2. Ctrl/⌘ + 加号/减号 → 阻止键盘缩放（放行 0 用于复位） */
function onKeyDown(e: KeyboardEvent) {
  if (!e.ctrlKey && !e.metaKey) return
  if (e.altKey) return // AltGr 组合键不拦
  const k = e.key
  if (k === '+' || k === '-' || k === '=' || k === '_') {
    e.preventDefault()
  }
}

/** 3. 触摸屏双指 → 阻止捏合缩放（单指滚动完全不受影响） */
function onTouch(e: TouchEvent) {
  if (e.touches.length > 1) {
    e.preventDefault()
  }
}

/** 4. Safari / WKWebView 的捏合手势事件 */
function onGesture(e: Event) {
  e.preventDefault()
}

/** 注入 touch-action 样式，从 CSS 层面声明页面不支持 pinch-zoom */
function injectTouchActionStyle() {
  if (document.getElementById('autox-no-zoom-style')) return
  const style = document.createElement('style')
  style.id = 'autox-no-zoom-style'
  // pan-x pan-y：允许平移，禁止 pinch-zoom 与 double-tap-zoom。
  // 设在 html/body 上即可——浏览器判定手势时会取「手势起点到根元素」的 touch-action 交集，
  // 子元素即使保持默认 auto，交集结果仍是 pan-x pan-y。
  style.textContent = `html,body{touch-action:pan-x pan-y;-ms-touch-action:pan-x pan-y;}`
  document.head.appendChild(style)
}

/**
 * 安装全局缩放松鼠/触控拦截。可重复调用，内部幂等。
 *
 * 建议在 app.mount() 之前调用，确保首屏渲染前就已生效。
 */
export function disablePageZoom(): void {
  const w = window as unknown as Record<string, unknown>
  if (w[GUARD_FLAG]) return
  w[GUARD_FLAG] = true

  injectTouchActionStyle()

  // 必须 passive: false 才能 preventDefault；capture: true 保证优先拿到事件
  document.addEventListener('wheel', onWheel as EventListener, {
    passive: false,
    capture: true,
  })
  document.addEventListener('keydown', onKeyDown as EventListener, true)

  // 触摸事件同样需要 passive: false
  document.addEventListener('touchstart', onTouch as EventListener, {
    passive: false,
    capture: true,
  })
  document.addEventListener('touchmove', onTouch as EventListener, {
    passive: false,
    capture: true,
  })

  // Safari / 旧版 WebKit 捏合手势（非标准事件，需按普通事件绑定）
  for (const name of ['gesturestart', 'gesturechange', 'gestureend']) {
    document.addEventListener(name, onGesture, { passive: false })
  }
}

export default disablePageZoom
