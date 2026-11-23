/**
 * Markdown 渲染（含代码高亮 + mermaid 图表）
 *
 * 从 AiChat.vue 抽离，供对话页与子组件共用。
 * 关键性能设计：
 *  - 流式期间走「轻量模式」（liteMarkdownMode=true），跳过 hljs.highlightAuto（最慢的一步）
 *  - 渲染结果按原文缓存（mdCache），历史消息重渲染时直接命中
 */
import { marked } from 'marked'
import { markedHighlight } from 'marked-highlight'
import hljs from 'highlight.js'
import 'highlight.js/styles/github-dark.css'
import mermaid from 'mermaid'

/** HTML 转义（轻量模式下代替代码高亮） */
export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

/**
 * 轻量 markdown 模式：流式过程中为 true，跳过代码高亮。
 * 用模块级变量而非 ref，避免每次 chunk 触发响应式更新。
 */
let liteMarkdownMode = false

export function setLiteMarkdownMode(v: boolean) {
  liteMarkdownMode = v
}

export function isLiteMarkdownMode(): boolean {
  return liteMarkdownMode
}

marked.use(
  markedHighlight({
    langPrefix: 'hljs language-',
    highlight(code: string, lang: string) {
      if (lang === 'mermaid') return code
      // 流式轻量模式：跳过代码高亮。
      // hljs.highlightAuto 会尝试所有语言做打分，是整条渲染链路里最慢的一步，
      // 流式过程中文本每 80ms 就变一次，反复高亮会把主线程占满。
      if (liteMarkdownMode) return escapeHtml(code)
      if (lang && hljs.getLanguage(lang)) {
        return hljs.highlight(code, { language: lang }).value
      }
      return hljs.highlightAuto(code).value
    },
  })
)
marked.use({ breaks: true, gfm: true })

mermaid.initialize({
  startOnLoad: false,
  theme: 'default',
  securityLevel: 'loose',
})

let mermaidCounter = 0

/** markdown 渲染缓存：同一段文本只解析一次（历史消息滚动/重渲染时避免重复 marked.parse） */
const mdCache = new Map<string, string>()

/** 清空 markdown 缓存（切换会话 / 清空对话时调用，避免旧内容串到新会话） */
export function clearMdCache() {
  mdCache.clear()
}

/**
 * 渲染 markdown 为 HTML。
 * - 先把 ```mermaid 代码块替换为占位符，marked 解析后再还原为 <pre class="mermaid">，
 *   由 renderMermaidDiagrams 异步渲染成 SVG。
 * - 流式过程中未闭合的代码围栏自动补全，避免渲染错乱。
 * - 结果按原文缓存，重复渲染同一段文本直接命中缓存。
 */
export function renderMarkdown(text: string): string {
  if (!text) return ''
  const cached = mdCache.get(text)
  if (cached !== undefined) return cached

  const mermaidBlocks: string[] = []
  let processed = text.replace(/```mermaid\n([\s\S]*?)```/g, (_match, code) => {
    const idx = mermaidBlocks.length
    mermaidBlocks.push(code.trim())
    return `<div class="mermaid-placeholder" data-mermaid-idx="${idx}"></div>`
  })
  // 流式过程中代码围栏可能未闭合，补一个结尾避免解析错乱
  const openBackticks = (processed.match(/```/g) || []).length
  if (openBackticks % 2 !== 0) {
    processed += '\n```'
  }
  let html: string
  try {
    html = marked.parse(processed, { async: false }) as string
    mermaidBlocks.forEach((code, idx) => {
      html = html.replace(
        `<div class="mermaid-placeholder" data-mermaid-idx="${idx}"></div>`,
        `<pre class="mermaid">${code}</pre>`
      )
    })
  } catch {
    html = text.replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\n/g, '<br>')
  }
  // 缓存（限制缓存条目数，避免长对话无限增长）
  if (mdCache.size > 200) mdCache.clear()
  mdCache.set(text, html)
  return html
}

/** 把已渲染到 DOM 的 <pre class="mermaid"> 异步渲染成 SVG 图表 */
export async function renderMermaidDiagrams() {
  const els = document.querySelectorAll('.msg-text pre.mermaid:not([data-processed])')
  for (const el of els) {
    const code = el.textContent || ''
    if (!code.trim()) continue
    try {
      const id = `mermaid-${Date.now()}-${mermaidCounter++}`
      const { svg } = await mermaid.render(id, code)
      el.innerHTML = svg
      el.setAttribute('data-processed', 'true')
    } catch (e) {
      console.warn('[Mermaid] 渲染失败:', e)
      el.innerHTML = `<code style="color:#f66">图表渲染失败: ${code.substring(0, 100)}</code>`
      el.setAttribute('data-processed', 'true')
    }
  }
}

/**
 * 按「代码块外的空行」把 markdown 切成块。
 * 返回 { stable, tail }：stable 是除最后一块外的全部文本，tail 是最后一块。
 * 代码块（``` / ~~~ 围栏）内部的空行不切分，避免把代码块切碎导致渲染错乱。
 */
export function splitMarkdownBlocks(text: string): { stable: string; tail: string } {
  const blocks: string[] = []
  let blockStart = 0
  let inFence = false
  let fenceMarker = ''
  const len = text.length

  /** 检查 pos 处（行首，已跳过空白）是否是围栏标记，是则翻转围栏状态 */
  const checkFence = (pos: number) => {
    let j = pos
    while (j < len && (text[j] === ' ' || text[j] === '\t')) j++
    if (text.startsWith('```', j) || text.startsWith('~~~', j)) {
      const marker = text.slice(j, j + 3)
      if (!inFence) {
        inFence = true
        fenceMarker = marker
      } else if (marker === fenceMarker) {
        inFence = false
        fenceMarker = ''
      }
    }
  }

  // 文本开头就是围栏行的情况
  checkFence(0)

  let i = 0
  while (i < len) {
    if (text[i] === '\n') {
      // 每遇到换行，检查下一行是否以围栏标记开头（围栏行本身不是空行，必须在这里检测）
      checkFence(i + 1)
      // 代码块外的空行（连续两个换行）作为块分隔
      if (!inFence && i + 1 < len && text[i + 1] === '\n') {
        blocks.push(text.slice(blockStart, i))
        // 跳过后续所有换行
        let k = i + 1
        while (k < len && text[k] === '\n') k++
        blockStart = k
        i = k
        continue
      }
    }
    i++
  }
  blocks.push(text.slice(blockStart))
  if (blocks.length <= 1) {
    return { stable: '', tail: text }
  }
  const tail = blocks.pop() as string
  return { stable: blocks.join('\n\n'), tail }
}
