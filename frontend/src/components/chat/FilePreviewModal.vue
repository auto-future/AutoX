<template>
  <a-modal
    :open="open"
    :title="fileName"
    width="75%"
    :footer="null"
    :body-style="{ padding: 0 }"
    @update:open="(v: boolean) => emit('update:open', v)"
  >
    <div class="file-preview-path-bar">
      <span class="file-preview-path-text">{{ path }}</span>
      <a-button type="text" size="small" @click="emit('copy-path')" class="file-preview-copy-btn">
        <template #icon><CopyOutlined /></template>
      </a-button>
    </div>
    <pre class="file-preview-code"><code>{{ content }}</code></pre>
  </a-modal>
</template>

<script setup lang="ts">
import { CopyOutlined } from '@ant-design/icons-vue'

defineProps<{
  open: boolean
  fileName: string
  path: string
  content: string
}>()

const emit = defineEmits<{
  (e: 'update:open', v: boolean): void
  (e: 'copy-path'): void
}>()
</script>

<style scoped>
.file-preview-path-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 12px;
  background: #fafafa;
  border-bottom: 1px solid #f0f0f0;
}
.file-preview-path-text {
  font-size: 12px;
  color: #666;
  font-family: Consolas, Monaco, monospace;
  word-break: break-all;
}
.file-preview-copy-btn {
  flex-shrink: 0;
}
.file-preview-code {
  margin: 0;
  padding: 12px 16px;
  max-height: 65vh;
  overflow: auto;
  font-size: 12.5px;
  line-height: 1.6;
  font-family: Consolas, Monaco, 'Courier New', monospace;
  background: #1e1e1e;
  color: #d4d4d4;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
