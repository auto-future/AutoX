<template>
  <div class="code-editor-panel">
    <div class="editor-toolbar">
      <div class="editor-file-info">
        <CodeOutlined style="color:#1890ff;margin-right:6px" />
        <span class="editor-file-name" :title="path">{{ fileName }}</span>
        <span v-if="dirty" class="editor-dirty">●</span>
      </div>
      <div class="editor-path" :title="path">{{ path || '未打开文件' }}</div>
      <div class="editor-actions">
        <a-tooltip title="复制路径">
          <a-button type="text" size="small" :disabled="!path" @click="emit('copy-path')">
            <template #icon><CopyOutlined /></template>
          </a-button>
        </a-tooltip>
        <a-button type="text" size="small" :disabled="!path || !dirty || saving" @click="emit('save')">
          <template #icon><SaveOutlined /></template>
          {{ saving ? '保存中' : '保存' }}
        </a-button>
        <a-tooltip title="关闭编辑器">
          <a-button type="text" size="small" @click="emit('close')">
            <template #icon><CloseOutlined /></template>
          </a-button>
        </a-tooltip>
      </div>
    </div>
    <div class="editor-loading" v-if="loading">
      <a-spin size="small" />
      <span>正在加载文件…</span>
    </div>
    <div ref="editorHost" class="editor-host"></div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, nextTick } from 'vue'
import * as monaco from 'monaco-editor'
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import JsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import CssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import HtmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import TsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'
import { CodeOutlined, CopyOutlined, SaveOutlined, CloseOutlined } from '@ant-design/icons-vue'

const props = defineProps<{
  path: string
  content: string
  loading: boolean
  saving: boolean
  dirty: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'save'): void
  (e: 'copy-path'): void
  (e: 'change', value: string): void
}>()

const editorHost = ref<HTMLElement | undefined>()
let editor: monaco.editor.IStandaloneCodeEditor | null = null
let changeListener: monaco.IDisposable | undefined

Object.assign(globalThis, {
  MonacoEnvironment: {
    getWorker(_: string, label: string) {
      if (label === 'json') return new JsonWorker()
      if (label === 'css' || label === 'scss' || label === 'less') return new CssWorker()
      if (label === 'html' || label === 'handlebars' || label === 'razor') return new HtmlWorker()
      if (label === 'typescript' || label === 'javascript') return new TsWorker()
      return new EditorWorker()
    },
  },
})

const fileName = computed(() => {
  if (!props.path) return '代码编辑器'
  return props.path.replace(/[\\/]/g, '/').split('/').pop() || props.path
})

function inferLanguage(path: string): string {
  const ext = path.replace(/[\\/]/g, '/').split('.').pop()?.toLowerCase() || ''
  const map: Record<string, string> = {
    js: 'javascript', mjs: 'javascript', cjs: 'javascript', jsx: 'javascript',
    ts: 'typescript', tsx: 'typescript',
    json: 'json', jsonc: 'json',
    html: 'html', htm: 'html', vue: 'html',
    css: 'css', scss: 'scss', less: 'less',
    go: 'go', py: 'python', java: 'java', rb: 'ruby', php: 'php',
    sh: 'shell', bash: 'shell', ps1: 'powershell',
    sql: 'sql', yml: 'yaml', yaml: 'yaml', md: 'markdown', xml: 'xml',
    c: 'c', h: 'c', cpp: 'cpp', hpp: 'cpp', cs: 'csharp',
  }
  return map[ext] || 'plaintext'
}

function applyModel(value: string, language: string) {
  if (!editor) return
  const model = monaco.editor.createModel(value, language)
  editor.setModel(model)
  changeListener?.dispose()
  changeListener = model.onDidChangeContent(() => {
    emit('change', model.getValue())
  })
}

onMounted(async () => {
  await nextTick()
  if (!editorHost.value) return

  monaco.editor.defineTheme('autox-light', {
    base: 'vs',
    inherit: true,
    rules: [
      { token: 'comment', foreground: '8c8c8c', fontStyle: 'italic' },
      { token: 'keyword', foreground: '1677ff' },
      { token: 'string', foreground: '52c41a' },
      { token: 'number', foreground: 'fa8c16' },
      { token: 'type', foreground: '722ed1' },
      { token: 'type.identifier', foreground: '722ed1' },
      { token: 'identifier', foreground: '262626' },
    ],
    colors: {
      'editor.background': '#ffffff',
      'editor.foreground': '#262626',
      'editorLineNumber.foreground': '#bfbfbf',
      'editorLineNumber.activeForeground': '#595959',
      'editorCursor.foreground': '#1677ff',
      'editor.selectionBackground': '#bae0ff',
      'editor.inactiveSelectionBackground': '#e6f7ff',
      'editor.lineHighlightBackground': '#f5fafc',
      'editorGutter.background': '#fafafa',
      'editorIndentGuide.background1': '#f0f0f0',
      'editorIndentGuide.activeBackground1': '#d9d9d9',
      'editorWidget.background': '#ffffff',
      'editorWidget.border': '#e8e8e8',
      'editorSuggestWidget.background': '#ffffff',
      'editorSuggestWidget.border': '#e8e8e8',
      'editorSuggestWidget.selectedBackground': '#e6f7ff',
      'scrollbarSlider.background': '#e8e8e880',
      'scrollbarSlider.hoverBackground': '#d9d9d9b3',
      'scrollbarSlider.activeBackground': '#bfbfbfcc',
    },
  })

  editor = monaco.editor.create(editorHost.value, {
    value: props.content || '',
    language: inferLanguage(props.path),
    theme: 'autox-light',
    automaticLayout: true,
    fontSize: 13,
    lineHeight: 20,
    minimap: { enabled: false },
    scrollBeyondLastLine: false,
    wordWrap: 'off',
    renderLineHighlight: 'all',
    smoothScrolling: true,
    cursorBlinking: 'smooth',
    padding: { top: 8 },
    tabSize: 2,
  })
})

watch(
  () => [props.path, props.loading] as const,
  ([path, loading]) => {
    if (!editor || loading || !path) return
    if (editor.getValue() !== props.content || editor.getModel()?.getLanguageId() !== inferLanguage(path)) {
      applyModel(props.content || '', inferLanguage(path))
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  changeListener?.dispose()
  editor?.getModel()?.dispose()
  editor?.dispose()
  editor = null
})

function focus() {
  editor?.focus()
}

defineExpose({ focus })
</script>

<style scoped>
.code-editor-panel {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  overflow: hidden;
}

.editor-toolbar {
  height: 40px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 8px 0 12px;
  background: #fafafa;
  border-bottom: 1px solid #f0f0f0;
  color: #333;
}

.editor-file-info {
  display: flex;
  align-items: center;
  min-width: 120px;
  font-size: 13px;
  font-weight: 600;
}

.editor-file-name {
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.editor-dirty {
  color: #ffa940;
  margin-left: 6px;
}

.editor-path {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: #8c8c8c;
  font-size: 11px;
  font-family: Consolas, Monaco, monospace;
}

.editor-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.editor-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  background: #fff;
  color: #1677ff;
  font-size: 12px;
}

.editor-host {
  flex: 1;
  min-height: 0;
}
</style>