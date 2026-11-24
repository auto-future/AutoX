package main

// 桌面版窗口控制：无边框窗口的拖拽 / 边缘缩放 / 最小化 / 最大化 / 关闭。
//
// 背景：桌面版窗口是 Frameless（无原生标题栏），标题栏由前端 TitleBar.vue 自绘。
// 但前端页面是通过 http://127.0.0.1:port 加载的普通网页，拿不到 Wails 的 runtime JS
// （window.runtime.* 只在 AssetServer 加载的页面里注入），所以：
//   - 窗口按钮（最小化 / 最大化 / 关闭）走本文件暴露的 HTTP 接口
//   - 拖拽 / 双击最大化 / 边缘缩放 通过 Win32 子类化窗口过程处理 WM_NCHITTEST 实现，
//     完全交给系统原生处理，效果与普通窗口一致，前端无需任何额外代码
//
// 之所以不用 ReleaseCapture + WM_NCLBUTTONDOWN 模拟拖拽：HTTP handler 运行在 Go 的
// goroutine 里，不是 UI 线程，ReleaseCapture 释放的是调用线程的鼠标捕获，会失效。

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

var (
	// user32 已在 messagebox_windows.go 中声明（syscall.NewLazyDLL），此处复用
	comctl32 = windows.NewLazySystemDLL("comctl32.dll")

	procFindWindowW       = user32.NewProc("FindWindowW")
	procIsZoomed          = user32.NewProc("IsZoomed")
	procIsWindow          = user32.NewProc("IsWindow")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowSubclass = comctl32.NewProc("SetWindowSubclass")
	procDefSubclassProc   = comctl32.NewProc("DefSubclassProc")

	// 屏幕适配 / 拖拽
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procGetDpiForSystem       = user32.NewProc("GetDpiForSystem")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procGetAsyncKeyState      = user32.NewProc("GetAsyncKeyState")
)

const (
	wmNCHitTest = 0x0084

	htCaption     = 2
	htLeft        = 10
	htRight       = 11
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14
	htBottom      = 15
	htBottomLeft  = 16
	htBottomRight = 17

	// resizeBorder 边缘缩放热区宽度（像素）
	resizeBorder = 6
	// titleBarHeight 自绘标题栏高度（像素），与前端 TitleBar.vue 的 --tb-height 保持一致
	titleBarHeight = 40
	// windowButtonsWidth 标题栏右侧窗口按钮区宽度（3 个按钮 × 46px），该区域不参与拖拽
	windowButtonsWidth = 138

	// wmNCLButtonDown 非客户区左键按下，配合 HTCAPTION 触发系统原生拖动
	wmNCLButtonDown = 0x00A1
	// spiGetWorkArea SystemParametersInfo 取主显示器工作区
	spiGetWorkArea = 0x0030
	// vkLButton 鼠标左键虚拟键码，用于判断拖拽请求到达时左键是否仍按下
	vkLButton = 0x01

	// SetWindowPos 标志位
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
)

// winRect 对应 Win32 RECT
type winRect struct {
	Left, Top, Right, Bottom int32
}

var (
	subclassInstalled bool
	mainHwnd          uintptr
)

// findMainWindow 按窗口标题查找主窗口句柄。
// Wails 没有公开暴露 HWND 的 API，而窗口标题是固定的，用 FindWindowW 最直接。
func findMainWindow() uintptr {
	if mainHwnd != 0 {
		return mainHwnd
	}
	title, err := windows.UTF16PtrFromString("自主代码管理平台")
	if err != nil {
		return 0
	}
	h, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if h != 0 {
		mainHwnd = h
	}
	return h
}

// installWindowSubclass 子类化窗口过程，接管 WM_NCHITTEST。
//
// 作用：让无边框窗口恢复「拖动标题栏移动窗口」「双击标题栏最大化 / 还原」
// 「拖动窗口边缘缩放」这些原生行为。
//
// 可重复调用：窗口句柄尚未就绪时直接返回，下次再试。
func installWindowSubclass() {
	if subclassInstalled {
		return
	}
	hwnd := findMainWindow()
	if hwnd == 0 {
		return
	}
	// idSubclass 给一个非 0 值，refData 传 0
	procSetWindowSubclass.Call(hwnd, subclassProcCallback, 0xAC01, 0)
	subclassInstalled = true
}

// subclassProcCallback 是子类化回调，必须保持为包级变量，否则会被 GC 回收导致崩溃。
var subclassProcCallback = syscall.NewCallback(func(hwnd, msg, wParam, lParam, uIDSubclass, dwRefData uintptr) uintptr {
	if msg == wmNCHitTest {
		if hit := hitTest(hwnd, lParam); hit != 0 {
			return uintptr(hit)
		}
	}
	// 其余消息交回原窗口过程
	r, _, _ := procDefSubclassProc.Call(hwnd, msg, wParam, lParam)
	return r
})

// hitTest 根据鼠标屏幕坐标判断命中区域，返回 0 表示交给系统默认处理。
func hitTest(hwnd, lParam uintptr) int {
	// lParam 低 16 位为 x，高 16 位为 y（均为屏幕坐标，有符号）
	sx := int32(int16(lParam & 0xFFFF))
	sy := int32(int16((lParam >> 16) & 0xFFFF))

	var rc winRect
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ret == 0 {
		return 0
	}

	// 最大化状态下不处理边缘缩放（最大化窗口本身没有可拖动的边框）
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	maximized := zoomed != 0

	// 1) 边缘缩放热区
	if !maximized {
		onLeft := sx < rc.Left+resizeBorder
		onRight := sx >= rc.Right-resizeBorder
		onTop := sy < rc.Top+resizeBorder
		onBottom := sy >= rc.Bottom-resizeBorder

		switch {
		case onTop && onLeft:
			return htTopLeft
		case onTop && onRight:
			return htTopRight
		case onBottom && onLeft:
			return htBottomLeft
		case onBottom && onRight:
			return htBottomRight
		case onLeft:
			return htLeft
		case onRight:
			return htRight
		case onTop:
			return htTop
		case onBottom:
			return htBottom
		}
	}

	// 2) 自绘标题栏区域 → 交给系统当作标题栏处理（拖动 / 双击最大化）
	if sy >= rc.Top && sy < rc.Top+titleBarHeight {
		// 右侧窗口按钮区留给前端处理点击
		if sx < rc.Right-windowButtonsWidth {
			return htCaption
		}
	}

	return 0
}

// ── 拖拽实现说明 ──
//
// WebView2 是一个覆盖整个客户区的子窗口，鼠标落在页面上时 WM_NCHITTEST 发给的是
// WebView2 子窗口，主窗口的子类化过程根本收不到，所以 hitTest 对页面区域无效。
// 前端页面又是从 http://127.0.0.1 加载的普通网页，拿不到 Wails 注入的
// --wails-draggable 处理逻辑。
//
// 曾经尝试过两种方案，都不可靠：
//  1. 前端传 e.screenX/screenY 作为锚点 → CSS 逻辑像素 ≠ Win32 物理像素，
//     高 DPI 缩放下锚点错位，窗口跳到屏幕左上角（表现为"拖不动"）。
//  2. Go 侧 SendMessage(WM_NCLBUTTONDOWN + HTCAPTION) 走系统原生拖动 →
//     WebView2 的 Chromium 在 mousedown 后持有鼠标捕获，系统拖动循环
//     SetCapture 被覆盖后收不到 WM_MOUSEMOVE，窗口纹丝不动。
//
// 最终方案：完全自己实现拖动 —— 不依赖鼠标捕获、不依赖 WM_MOUSEMOVE，
// 而是主动轮询 GetCursorPos() 并用 SetWindowPos 跟随鼠标，直到左键松开。
// 这样无论鼠标捕获在谁手里都不影响，且天然支持高 DPI（都是物理像素）。

// dragging 标记当前是否已有拖动循环在跑，避免重复触发
var dragging int32

// startManualDrag 开始拖动窗口：记录鼠标与窗口左上角的偏移，然后轮询跟随。
//
// 参数 screenX / screenY 已废弃（保留签名兼容），锚点一律由 Go 侧取物理像素。
func startManualDrag(ctx context.Context, _ int, _ int) {
	hwnd := findMainWindow()
	if hwnd == 0 {
		log.Printf("[Desktop] 拖拽失败：未找到主窗口句柄")
		return
	}
	// 已有拖动循环在跑，忽略重复请求
	if !atomic.CompareAndSwapInt32(&dragging, 0, 1) {
		return
	}

	// 最大化时先还原，否则拖动无意义
	if z, _, _ := procIsZoomed.Call(hwnd); z != 0 {
		runtime.WindowUnmaximise(ctx)
		// 还原后窗口位置会变，稍等再取锚点
		time.Sleep(80 * time.Millisecond)
	}

	// 左键必须仍按下（VK_LBUTTON = 0x01），否则直接放弃
	if st, _, _ := procGetAsyncKeyState.Call(vkLButton); int16(st) >= 0 {
		atomic.StoreInt32(&dragging, 0)
		log.Printf("[Desktop] 拖拽跳过：鼠标左键已松开")
		return
	}

	// 记录起始鼠标位置与窗口位置，算出「鼠标相对窗口左上角」的偏移
	var startPt struct{ X, Y int32 }
	if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&startPt))); ret == 0 {
		atomic.StoreInt32(&dragging, 0)
		log.Printf("[Desktop] 拖拽失败：GetCursorPos 调用失败")
		return
	}
	var rc winRect
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ret == 0 {
		atomic.StoreInt32(&dragging, 0)
		log.Printf("[Desktop] 拖拽失败：GetWindowRect 调用失败")
		return
	}
	offsetX := startPt.X - rc.Left
	offsetY := startPt.Y - rc.Top
	winW := rc.Right - rc.Left
	winH := rc.Bottom - rc.Top

	log.Printf("[Desktop] 开始拖拽：鼠标 (%d,%d) 窗口 (%d,%d) 偏移 (%d,%d)",
		startPt.X, startPt.Y, rc.Left, rc.Top, offsetX, offsetY)

	// 轮询跟随：约 120Hz，左键松开即结束
	go func() {
		defer atomic.StoreInt32(&dragging, 0)
		ticker := time.NewTicker(8 * time.Millisecond)
		defer ticker.Stop()

		// 拖动阈值：鼠标移动超过 5 像素才真正移动窗口，
		// 避免「单击标题栏 / 单击菜单项」时因手抖导致窗口微移
		const dragThreshold = 5
		moved := false
		lastX, lastY := int(rc.Left), int(rc.Top)

		for range ticker.C {
			// 左键松开 → 结束拖动
			if st, _, _ := procGetAsyncKeyState.Call(vkLButton); int16(st) >= 0 {
				log.Printf("[Desktop] 拖拽结束：窗口 (%d,%d)", lastX, lastY)
				return
			}
			// 窗口已销毁 → 结束
			if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
				log.Printf("[Desktop] 拖拽结束：窗口已销毁")
				return
			}

			var pt struct{ X, Y int32 }
			if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ret == 0 {
				continue
			}
			if !moved {
				dx := int(pt.X - startPt.X)
				dy := int(pt.Y - startPt.Y)
				if dx < 0 {
					dx = -dx
				}
				if dy < 0 {
					dy = -dy
				}
				if dx < dragThreshold && dy < dragThreshold {
					continue
				}
				moved = true
				log.Printf("[Desktop] 拖拽开始移动：鼠标 (%d,%d)", pt.X, pt.Y)
			}
			newX := int(pt.X) - int(offsetX)
			newY := int(pt.Y) - int(offsetY)
			// 注意：SetWindowPos 的 X/Y 是 32 位有符号 int，多显示器下窗口可能落在
			// 负坐标区域。Go 的 uintptr 是 64 位无符号，直接 uintptr(负数) 会变成
			// 0xFFFF...FFxx 这样的巨大值，SetWindowPos 收到后直接失败（窗口卡住不动）。
			// 必须先转成 uint32 再转 uintptr，保证低 32 位是补码表示。
			procSetWindowPos.Call(hwnd, 0,
				uintptr(uint32(int32(newX))), uintptr(uint32(int32(newY))),
				uintptr(winW), uintptr(winH),
				swpNoZOrder|swpNoActivate)
			lastX, lastY = newX, newY
		}
	}()
}

// fitWindowToScreen 把窗口尺寸限制在屏幕工作区内，并居中显示。
//
// 背景：默认 1280×820 在 1366×768 笔记本或 150% 缩放的屏幕上会超出屏幕，
// 无边框窗口一旦超出就拉不回来（没有系统标题栏可拖）。
//
// 规则：
//   - 目标尺寸 = 工作区 88%，且绝不超过工作区
//   - 最小尺寸 1024×680 只在工作区放得下时才生效，否则以工作区为准
//     （否则小屏上强制 1024×680 会再次超出屏幕）
//   - 居中显示，保证窗口完整可见
func fitWindowToScreen(ctx context.Context) {
	hwnd := findMainWindow()
	if hwnd == 0 {
		return
	}

	// 取主显示器工作区（已排除任务栏）
	var rc winRect
	if ret, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0,
		uintptr(unsafe.Pointer(&rc)), 0); ret == 0 {
		return
	}
	workW := int(rc.Right - rc.Left)
	workH := int(rc.Bottom - rc.Top)
	if workW <= 0 || workH <= 0 {
		return
	}

	// 目标尺寸：工作区的 88%
	w := workW * 88 / 100
	h := workH * 88 / 100

	// 最小尺寸：仅在工作区放得下时生效
	const minW, minH = 1024, 680
	if w < minW && minW <= workW {
		w = minW
	}
	if h < minH && minH <= workH {
		h = minH
	}

	// 最终硬约束：绝不超过工作区
	if w > workW {
		w = workW
	}
	if h > workH {
		h = workH
	}
	if w < 320 {
		w = 320
	}
	if h < 240 {
		h = 240
	}

	// 居中
	x := rc.Left + int32((workW-w)/2)
	y := rc.Top + int32((workH-h)/2)

	procSetWindowPos.Call(hwnd, 0,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		swpNoZOrder|swpNoActivate)

	log.Printf("[Desktop] 窗口适配屏幕：工作区 %dx%d → 窗口 %dx%d @ (%d,%d)",
		workW, workH, w, h, x, y)
}

// handleWindow 处理 /api/desktop/window/{action}
//
// 支持的动作：
//
//	POST /api/desktop/window/minimize     最小化
//	POST /api/desktop/window/maximize     最大化 / 还原（切换）
//	POST /api/desktop/window/close        关闭窗口并退出
//	POST /api/desktop/window/drag         开始拖拽（兜底方案，前端 mousedown 时调用）
//	GET  /api/desktop/window/state        查询 {maximized: bool}
func (a *app) handleWindow(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/api/desktop/window/")
	action = strings.TrimSuffix(action, "/")

	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	if a.ctx == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "窗口尚未就绪"})
		return
	}

	switch action {
	case "minimize":
		runtime.WindowMinimise(a.ctx)
	case "maximize":
		runtime.WindowToggleMaximise(a.ctx)
	case "drag":
		// 前端标题栏 mousedown 时调用，触发系统原生拖动。
		// x / y 为鼠标屏幕坐标（query 参数），用于计算拖动锚点。
		q := r.URL.Query()
		sx, _ := strconv.Atoi(q.Get("x"))
		sy, _ := strconv.Atoi(q.Get("y"))
		startManualDrag(a.ctx, sx, sy)
	case "fit":
		// 把窗口尺寸限制在屏幕工作区内（启动时兜底，防止超出屏幕拉不回来）
		fitWindowToScreen(a.ctx)
	case "close":
		// 先返回响应再退出，避免前端 fetch 报网络错误
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		go func() {
			runtime.Quit(a.ctx)
		}()
		return
	case "open-browser":
		// POST /api/desktop/window/open-browser
		// Body: {"url": "https://..."}
		// 在系统默认浏览器中打开指定 URL。前端页面加载自 HTTP 服务而非 AssetServer，
		// 拿不到 Wails 注入的 window.runtime.BrowserOpenURL，所以通过此接口中转。
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "缺少 url 参数"})
			return
		}
		// 安全校验：只允许 http/https 协议，防止 file:// / javascript: 等被利用
		if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "不支持的协议，仅允许 http/https"})
			return
		}
		runtime.BrowserOpenURL(a.ctx, req.URL)

	case "state":
		maximized := false
		if hwnd := findMainWindow(); hwnd != 0 {
			if z, _, _ := procIsZoomed.Call(hwnd); z != 0 {
				maximized = true
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "maximized": maximized})
		return
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "未知的窗口动作: " + action})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}
