/**
 * 后端时间字符串统一解析与格式化。
 *
 * 【为什么需要这个模块】
 * 后端 SQLite 表结构使用 `DEFAULT (datetime('now'))`，而 SQLite 的
 * `datetime('now')` 返回的是 **UTC** 时间，且格式为 `YYYY-MM-DD HH:mm:ss`
 * —— 既没有 `T` 分隔符，也没有时区标记。
 *
 * 直接 `new Date('2026-12-03 02:09:35')` 的后果：
 *   - Chrome/Edge：按**本地时区**解析 → 时间比真实值偏移时区差（东八区差 8 小时）
 *   - Safari：直接得到 Invalid Date
 *
 * 因此必须显式区分「带时区的 ISO 串」和「无时区的裸时间串」，
 * 后者一律按 UTC 解析，再交由浏览器转换为本地时间显示。
 */

/**
 * 解析后端返回的时间字符串为 Date 对象。
 *
 * 规则：
 * 1. 已带时区标记（`Z` / `+08:00` / `-0500`）或含 `T` 的 ISO 串 → 直接解析，信任其时区。
 * 2. `YYYY-MM-DD HH:mm:ss` / `YYYY-MM-DD HH:mm` 等无时区格式 → 补 `T` 并视为 UTC。
 * 3. 空串 / 无法解析 → 返回 Invalid Date（调用方负责兜底）。
 */
export function parseBackendTime(timeStr: string | null | undefined): Date {
  if (!timeStr) return new Date(NaN)
  const raw = String(timeStr).trim()
  if (!raw) return new Date(NaN)

  // 已含时区信息或 ISO 的 T 分隔符：交给 Date 自己处理
  if (/[zZ]$|[+-]\d{2}:?\d{2}$/.test(raw) || raw.includes('T')) {
    return new Date(raw)
  }

  // 无时区的裸时间：规范化为 ISO 并按 UTC 解析
  const normalized = raw.replace(' ', 'T')
  const withSeconds = /T\d{2}:\d{2}$/.test(normalized) ? `${normalized}:00` : normalized
  return new Date(`${withSeconds}Z`)
}

const pad2 = (n: number) => String(n).padStart(2, '0')

/**
 * 绝对时间显示：`MM-DD HH:mm`，跨年时带年份 `YYYY-MM-DD HH:mm`。
 * 直接展示绝对时间，避免「昨天 / N 天前」在长列表中难以横向比较。
 */
export function formatAbsoluteTime(timeStr: string | null | undefined): string {
  const d = parseBackendTime(timeStr)
  if (isNaN(d.getTime())) return timeStr ? String(timeStr) : ''
  const now = new Date()
  const sameYear = d.getFullYear() === now.getFullYear()
  const datePart = sameYear
    ? `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
    : `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
  return `${datePart} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

/**
 * 相对时间显示：今天显示 `HH:mm`，昨天显示「昨天」，一周内显示「N天前」，
 * 更早显示 `MM-DD`。用于对时间精度要求不高的辅助展示场景。
 */
export function formatRelativeTime(timeStr: string | null | undefined): string {
  const d = parseBackendTime(timeStr)
  if (isNaN(d.getTime())) return timeStr ? String(timeStr) : ''

  const now = new Date()
  const diff = now.getTime() - d.getTime()

  if (diff < 0) {
    // 未来时间（服务器时钟偏差）：直接展示绝对时间，避免显示「-1天前」这类荒谬文本
    return formatAbsoluteTime(timeStr)
  }
  if (diff < 24 * 60 * 60 * 1000) {
    return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  }
  if (diff < 2 * 24 * 60 * 60 * 1000) return '昨天'
  if (diff < 7 * 24 * 60 * 60 * 1000) {
    return `${Math.floor(diff / (24 * 60 * 60 * 1000))}天前`
  }
  const sameYear = d.getFullYear() === now.getFullYear()
  return sameYear
    ? `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
    : `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}
