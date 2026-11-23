<template>
  <div class="diff-viewer">
    <div class="diff-header">
      <span class="diff-filename">{{ filename }}</span>
      <a-space>
        <a-radio-group v-model:value="viewMode" size="small" button-style="solid">
          <a-radio-button value="split">对比</a-radio-button>
          <a-radio-button value="unified">统一</a-radio-button>
        </a-radio-group>
      </a-space>
    </div>
    <div class="diff-body">
      <!-- 统一视图 -->
      <div v-if="viewMode === 'unified'" class="unified-diff">
        <div
          v-for="(line, i) in unifiedLines"
          :key="i"
          :class="['diff-line', lineClass(line.type)]"
        >
          <span class="line-num">{{ line.lineNum || '' }}</span>
          <span class="line-prefix">{{ linePrefix(line.type) }}</span>
          <span class="line-content">{{ line.content }}</span>
        </div>
      </div>

      <!-- 对比视图 -->
      <div v-else class="split-diff">
        <div class="split-left">
          <div
            v-for="(line, i) in splitLeftLines"
            :key="i"
            :class="['diff-line', line.type === 'removed' ? 'line-removed' : line.type === 'empty' ? 'line-empty' : 'line-unchanged']"
          >
            <span class="line-num">{{ line.lineNum || '' }}</span>
            <span class="line-content">{{ line.content }}</span>
          </div>
        </div>
        <div class="split-right">
          <div
            v-for="(line, i) in splitRightLines"
            :key="i"
            :class="['diff-line', line.type === 'added' ? 'line-added' : line.type === 'empty' ? 'line-empty' : 'line-unchanged']"
          >
            <span class="line-num">{{ line.lineNum || '' }}</span>
            <span class="line-content">{{ line.content }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 统计 -->
    <div class="diff-stats">
      <span class="stat-added">+{{ stats.added }}</span>
      <span class="stat-removed">-{{ stats.removed }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue'

interface DiffLine {
  type: 'added' | 'removed' | 'unchanged' | 'empty'
  content: string
  lineNum?: number
}

const props = defineProps<{
  original: string
  modified: string
  filename: string
}>()

const viewMode = ref<'split' | 'unified'>('unified')

// 简易 diff 算法
function computeDiff(orig: string, mod: string) {
  const origLines = orig.split('\n')
  const modLines = mod.split('\n')
  const result: { type: string; origLine?: string; modLine?: string; origNum?: number; modNum?: number }[] = []

  let oi = 0, mi = 0
  const maxLen = Math.max(origLines.length, modLines.length)

  // LCS-based simplified diff
  const origSet = new Map<string, number[]>()
  origLines.forEach((line, idx) => {
    if (!origSet.has(line)) origSet.set(line, [])
    origSet.get(line)!.push(idx)
  })

  const matched = new Set<number>()
  const modMatch = new Map<number, number>() // modIdx -> origIdx

  for (let i = 0; i < modLines.length; i++) {
    const positions = origSet.get(modLines[i])
    if (positions) {
      for (const pos of positions) {
        if (!matched.has(pos) && pos >= oi) {
          modMatch.set(i, pos)
          matched.add(pos)
          break
        }
      }
    }
  }

  let lastOrigIdx = -1
  for (let i = 0; i < modLines.length; i++) {
    if (modMatch.has(i)) {
      const origIdx = modMatch.get(i)!
      // Lines removed from original before this match
      for (let j = lastOrigIdx + 1; j < origIdx; j++) {
        result.push({ type: 'removed', origLine: origLines[j], origNum: j + 1 })
      }
      // The matched line
      result.push({ type: 'unchanged', origLine: origLines[origIdx], origNum: origIdx + 1, modLine: modLines[i], modNum: i + 1 })
      lastOrigIdx = origIdx
    } else {
      // Added line
      result.push({ type: 'added', modLine: modLines[i], modNum: i + 1 })
    }
  }
  // Remaining original lines
  for (let j = lastOrigIdx + 1; j < origLines.length; j++) {
    result.push({ type: 'removed', origLine: origLines[j], origNum: j + 1 })
  }

  return result
}

const diffResult = computed(() => computeDiff(props.original || '', props.modified || ''))

const unifiedLines = computed<DiffLine[]>(() => {
  return diffResult.value.map((d) => {
    if (d.type === 'unchanged') {
      return { type: 'unchanged' as const, content: d.origLine!, lineNum: d.origNum }
    } else if (d.type === 'removed') {
      return { type: 'removed' as const, content: d.origLine!, lineNum: d.origNum }
    } else {
      return { type: 'added' as const, content: d.modLine!, lineNum: d.modNum }
    }
  })
})

const splitLeftLines = computed<DiffLine[]>(() => {
  const lines: DiffLine[] = []
  for (const d of diffResult.value) {
    if (d.type === 'unchanged') {
      lines.push({ type: 'unchanged', content: d.origLine!, lineNum: d.origNum })
    } else if (d.type === 'removed') {
      lines.push({ type: 'removed', content: d.origLine!, lineNum: d.origNum })
    } else {
      lines.push({ type: 'empty', content: '' })
    }
  }
  return lines
})

const splitRightLines = computed<DiffLine[]>(() => {
  const lines: DiffLine[] = []
  for (const d of diffResult.value) {
    if (d.type === 'unchanged') {
      lines.push({ type: 'unchanged', content: d.modLine!, lineNum: d.modNum })
    } else if (d.type === 'added') {
      lines.push({ type: 'added', content: d.modLine!, lineNum: d.modNum })
    } else {
      lines.push({ type: 'empty', content: '' })
    }
  }
  return lines
})

const stats = computed(() => {
  let added = 0, removed = 0
  for (const d of diffResult.value) {
    if (d.type === 'added') added++
    if (d.type === 'removed') removed++
  }
  return { added, removed }
})

function lineClass(type: string) {
  return type === 'added' ? 'line-added' : type === 'removed' ? 'line-removed' : 'line-unchanged'
}

function linePrefix(type: string) {
  return type === 'added' ? '+' : type === 'removed' ? '-' : ' '
}
</script>

<style scoped>
.diff-viewer {
  font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
  font-size: 12px;
  border: 1px solid #e8e8e8;
  border-radius: 4px;
  overflow: hidden;
}

.diff-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  background: #f6f8fa;
  border-bottom: 1px solid #e8e8e8;
}

.diff-filename {
  font-weight: 600;
  color: #333;
}

.diff-body {
  max-height: 500px;
  overflow: auto;
}

.diff-line {
  display: flex;
  padding: 0 8px;
  line-height: 20px;
  white-space: pre;
}

.line-num {
  width: 40px;
  text-align: right;
  color: #999;
  padding-right: 8px;
  flex-shrink: 0;
  user-select: none;
}

.line-prefix {
  width: 16px;
  flex-shrink: 0;
  font-weight: bold;
}

.line-content {
  flex: 1;
}

.line-added {
  background: #e6ffec;
}

.line-added .line-prefix {
  color: #1a7f37;
}

.line-removed {
  background: #ffebe9;
}

.line-removed .line-prefix {
  color: #cf222e;
}

.line-unchanged {
  background: #fff;
}

.line-empty {
  background: #f6f8fa;
}

.split-diff {
  display: flex;
}

.split-left,
.split-right {
  flex: 1;
  border-right: 1px solid #e8e8e8;
}

.split-right {
  border-right: none;
}

.diff-stats {
  display: flex;
  gap: 12px;
  padding: 6px 12px;
  background: #f6f8fa;
  border-top: 1px solid #e8e8e8;
  font-size: 12px;
}

.stat-added {
  color: #1a7f37;
  font-weight: 600;
}

.stat-removed {
  color: #cf222e;
  font-weight: 600;
}
</style>
