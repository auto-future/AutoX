<template>
  <div
    class="resize-handle"
    :class="[`direction-${direction}`, { dragging }]"
    role="separator"
    :aria-orientation="direction === 'vertical' ? 'vertical' : 'horizontal'"
    @mousedown="onMouseDown"
  >
    <div class="resize-grip"></div>
  </div>
</template>

<script setup lang="ts">
import { ref, onUnmounted } from 'vue'

const props = withDefaults(
  defineProps<{
    /** vertical = 左右拖拽（调宽度）；horizontal = 上下拖拽（调高度） */
    direction?: 'vertical' | 'horizontal'
    /** 当前尺寸（受控）；拖拽时基于它 + 位移计算新尺寸 */
    currentSize: number
    /** 最小尺寸 */
    min?: number
    /** 最大尺寸 */
    max?: number
    /** 反向：手柄位于面板右侧时（拖拽使面板变宽的方向相反） */
    reverse?: boolean
  }>(),
  { direction: 'vertical', min: 120, max: 900, reverse: false }
)

const emit = defineEmits<{
  /** 拖拽中实时派发新的尺寸（px） */
  (e: 'resize', size: number): void
  /** 拖拽结束（用于持久化） */
  (e: 'resize-end', size: number): void
}>()

const dragging = ref(false)
let startPos = 0
let startSize = 0
/** 记录拖拽中的最新尺寸，避免 mouseup 时读到旧的 props.currentSize */
let lastSize = 0

function clamp(v: number): number {
  return Math.min(props.max, Math.max(props.min, Math.round(v)))
}

function onMouseDown(e: MouseEvent) {
  e.preventDefault()
  e.stopPropagation()
  dragging.value = true
  startSize = props.currentSize || 0
  lastSize = startSize
  startPos = props.direction === 'vertical' ? e.clientX : e.clientY
  document.body.style.cursor = props.direction === 'vertical' ? 'col-resize' : 'row-resize'
  document.body.style.userSelect = 'none'
  document.addEventListener('mousemove', onMouseMove)
  document.addEventListener('mouseup', onMouseUp)
}

function onMouseMove(e: MouseEvent) {
  if (!dragging.value) return
  const rawDelta = props.direction === 'vertical' ? e.clientX - startPos : e.clientY - startPos
  const delta = props.reverse ? -rawDelta : rawDelta
  lastSize = clamp(startSize + delta)
  emit('resize', lastSize)
}

function onMouseUp() {
  if (!dragging.value) return
  dragging.value = false
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  document.removeEventListener('mousemove', onMouseMove)
  document.removeEventListener('mouseup', onMouseUp)
  emit('resize-end', lastSize || props.currentSize)
}

onUnmounted(() => {
  document.removeEventListener('mousemove', onMouseMove)
  document.removeEventListener('mouseup', onMouseUp)
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
})
</script>

<style scoped>
.resize-handle {
  flex-shrink: 0;
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  background: transparent;
  /* 高于相邻面板，保证热区不被覆盖 */
  z-index: 20;
  user-select: none;
  transition: background 0.15s ease;
}

/* 左右分隔：8px 稳定热区，不再用负 margin（负 margin 会让边缘被相邻面板吃掉） */
.resize-handle.direction-vertical {
  width: 8px;
  cursor: col-resize;
}

.resize-handle.direction-horizontal {
  height: 8px;
  cursor: row-resize;
}

/* 常驻可见的细线：让用户一眼看出「这里可以拖」 */
.resize-grip {
  border-radius: 2px;
  background: #d9d9d9;
  transition: background 0.15s ease, width 0.15s ease, height 0.15s ease;
  pointer-events: none;
}

.resize-handle.direction-vertical .resize-grip {
  width: 2px;
  height: 40px;
}

.resize-handle.direction-horizontal .resize-grip {
  height: 2px;
  width: 40px;
}

/* hover：整条热区出现淡蓝底，grip 变主色且加长，反馈明显 */
.resize-handle:hover {
  background: rgba(22, 119, 255, 0.1);
}

.resize-handle:hover .resize-grip {
  background: #1677ff;
}

.resize-handle.direction-vertical:hover .resize-grip {
  height: 56px;
}

.resize-handle.direction-horizontal:hover .resize-grip {
  width: 56px;
}

/* 拖拽中：底色加深、grip 实心 */
.resize-handle.dragging {
  background: rgba(22, 119, 255, 0.18);
}

.resize-handle.dragging .resize-grip {
  background: #1677ff;
}

.resize-handle.direction-vertical.dragging .resize-grip {
  height: 72px;
}

.resize-handle.direction-horizontal.dragging .resize-grip {
  width: 72px;
}
</style>
