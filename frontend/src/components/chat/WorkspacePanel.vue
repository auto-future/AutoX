<template>
  <div :class="['file-tree-panel', { collapsed }]">
    <div class="tree-header">
      <span v-if="!collapsed" class="tree-title">📂 工作区</span>
      <div v-if="!collapsed" class="tree-header-actions">
        <a-tooltip title="代码编辑器 / 对话视图">
          <a-button type="text" size="small" :class="{ active: editorVisible }" @click="emit('toggle-editor')">
            <template #icon><CodeOutlined /></template>
          </a-button>
        </a-tooltip>
        <a-button
          type="text"
          size="small"
          @click="emit('update:collapsed', !collapsed)"
          title="收起工作区"
        >
          <template #icon><MenuFoldOutlined /></template>
        </a-button>
      </div>
      <a-button
        v-if="collapsed"
        type="text"
        size="small"
        @click="emit('update:collapsed', !collapsed)"
        title="展开工作区"
      >
        <template #icon><MenuUnfoldOutlined /></template>
      </a-button>
    </div>
    <div v-if="!collapsed" class="tree-content" @scroll.capture="emit('close-context-menu')">
      <div class="workspace-path-bar">
        <a-input
          :value="pathInput"
          placeholder="输入目录路径，如 D:\projects\my-app"
          size="small"
          class="path-input"
          @update:value="(v: string) => emit('update:pathInput', v)"
          @pressEnter="emit('confirm-path')"
        >
          <template #prefix>
            <FolderOpenOutlined style="color: #8c8c8c; font-size: 12px" />
          </template>
        </a-input>
        <a-tooltip title="加载目录">
          <a-button type="text" size="small" @click="emit('confirm-path')" class="path-action-btn">
            <template #icon><SearchOutlined /></template>
          </a-button>
        </a-tooltip>
        <a-tooltip title="刷新">
          <a-button type="text" size="small" @click="emit('refresh')" :disabled="!path" class="path-action-btn">
            <template #icon><ReloadOutlined /></template>
          </a-button>
        </a-tooltip>
      </div>
      <div v-if="path" class="current-path-display" :title="path">
        <span class="path-label">{{ path }}</span>
      </div>
      <a-spin v-if="loading" size="small" style="margin-top: 40px; text-align: center; width: 100%" />
      <a-tree
        v-else-if="treeData.length > 0"
        :tree-data="treeData"
        :expanded-keys="expandedKeys"
        :loaded-keys="loadedKeys"
        :load-data="loadData"
        @expand="(keys: any) => emit('expand', keys)"
        block-node
        show-icon
        class="project-tree"
      >
        <template #title="nodeData">
          <span
            class="tree-node-title"
            :title="nodeData.actualPath || nodeData.key"
            :data-path="nodeData.actualPath || nodeData.key"
            :data-type="nodeData.nodeType"
            :style="{ cursor: nodeData.isLeaf ? 'pointer' : undefined }"
            @contextmenu.stop.prevent="emit('context-menu', $event, nodeData.actualPath || nodeData.key)"
            @dblclick.stop="emit('file-dblclick', $event)"
          >{{ nodeData.title }}</span>
        </template>
      </a-tree>
      <div v-else class="tree-empty">
        <FolderOpenOutlined style="font-size: 32px; color: #d9d9d9; margin-bottom: 8px" />
        <span v-if="!path">请输入目录路径打开工作区</span>
        <span v-else>该目录下暂无文件</span>
      </div>
    </div>

    <Teleport to="body">
      <div
        v-if="contextMenu.visible"
        class="tree-context-menu"
        :style="{ left: contextMenu.x + 'px', top: contextMenu.y + 'px' }"
        @click.stop
      >
        <div v-if="contextMenu.type !== 'directory'" class="context-menu-item" @click="emit('open-in-editor', contextMenu.path)">
          <CodeOutlined style="margin-right: 6px; font-size: 12px" />
          在代码编辑器打开
        </div>
        <div v-if="contextMenu.type !== 'directory'" class="context-menu-divider" />
        <div class="context-menu-item" @click="emit('copy-node', 'copy')">
          <CopyOutlined style="margin-right: 6px; font-size: 12px" />
          复制
        </div>
        <div class="context-menu-item" @click="emit('copy-node', 'cut')">
          <ScissorOutlined style="margin-right: 6px; font-size: 12px" />
          剪切
        </div>
        <div
          :class="['context-menu-item', { disabled: !clipboard }]"
          @click="clipboard && emit('paste-node')"
        >
          <SnippetsOutlined style="margin-right: 6px; font-size: 12px" />
          粘贴
          <span v-if="clipboard" class="menu-hint">{{ clipboard.name }}</span>
        </div>
        <div class="context-menu-divider" />
        <div class="context-menu-item" @click="emit('rename-node')">
          <EditOutlined style="margin-right: 6px; font-size: 12px" />
          重命名
        </div>
        <div class="context-menu-item" @click="emit('create-folder')">
          <FolderAddOutlined style="margin-right: 6px; font-size: 12px" />
          新建文件夹
        </div>
        <div class="context-menu-item danger" @click="emit('delete-node')">
          <DeleteOutlined style="margin-right: 6px; font-size: 12px" />
          删除
        </div>
        <div class="context-menu-divider" />
        <div class="context-menu-item" @click="emit('copy-tree-path')">
          <LinkOutlined style="margin-right: 6px; font-size: 12px" />
          复制全路径
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import {
  CodeOutlined,
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  FolderAddOutlined,
  FolderOpenOutlined,
  LinkOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  ReloadOutlined,
  ScissorOutlined,
  SearchOutlined,
  SnippetsOutlined,
} from '@ant-design/icons-vue'

defineProps<{
  collapsed: boolean
  editorVisible?: boolean
  loading: boolean
  treeData: any[]
  expandedKeys: string[]
  loadedKeys: string[]
  path: string
  pathInput: string
  loadData: (node: any) => Promise<void>
  contextMenu: { visible: boolean; x: number; y: number; path: string; type: string }
  clipboard: { path: string; type: string; name: string; mode: 'copy' | 'cut' } | null
}>()

const emit = defineEmits<{
  (e: 'update:collapsed', v: boolean): void
  (e: 'update:pathInput', v: string): void
  (e: 'confirm-path'): void
  (e: 'refresh'): void
  (e: 'expand', keys: string[]): void
  (e: 'context-menu', ev: MouseEvent, path: string): void
  (e: 'file-dblclick', ev: MouseEvent): void
  (e: 'toggle-editor'): void
  (e: 'open-in-editor', path: string): void
  (e: 'copy-tree-path'): void
  (e: 'copy-node', mode: 'copy' | 'cut'): void
  (e: 'paste-node'): void
  (e: 'delete-node'): void
  (e: 'rename-node'): void
  (e: 'create-folder'): void
  (e: 'close-context-menu'): void
}>()
</script>

<style scoped>
.file-tree-panel {
  width: 260px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  overflow: hidden;
  transition: width 0.2s ease;
}

.file-tree-panel.collapsed {
  width: 40px;
}

.tree-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 8px 8px 12px;
  border-bottom: 1px solid #f0f0f0;
  background: #fafafa;
  flex-shrink: 0;
  min-height: 40px;
}

.tree-header-actions {
  display: flex;
  align-items: center;
  gap: 2px;
}

.tree-header-actions .ant-btn.active {
  color: #1890ff;
  background: #e6f7ff;
}

.tree-title {
  font-size: 13px;
  font-weight: 600;
  color: #333;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tree-content {
  flex: 1;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 4px;
  display: flex;
  flex-direction: column;
}

.workspace-path-bar {
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 4px 4px 6px;
  border-bottom: 1px solid #f0f0f0;
  flex-shrink: 0;
}

.path-input {
  flex: 1;
  font-size: 12px;
}

.path-input :deep(.ant-input) {
  font-size: 12px;
  height: 28px;
}

.path-input :deep(.ant-input-affix-wrapper) {
  height: 28px;
  padding: 0 6px;
}

.path-action-btn {
  width: 28px;
  height: 28px;
  padding: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 6px;
  color: #595959;
  flex-shrink: 0;
  transition: all 0.2s;
}

.path-action-btn:hover {
  background: #e6f7ff;
  color: #1890ff;
}

.current-path-display {
  padding: 4px 8px;
  margin: 4px 0;
  background: #f6f8fa;
  border-radius: 4px;
  flex-shrink: 0;
}

.path-label {
  font-size: 11px;
  color: #8c8c8c;
  word-break: break-all;
  line-height: 1.4;
  display: block;
}

.tree-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 40px 12px;
  color: #999;
  font-size: 13px;
  text-align: center;
  flex: 1;
}

.project-tree :deep(.ant-tree-node-content-wrapper) {
  font-size: 12px;
  padding: 2px 4px;
}

.project-tree :deep(.ant-tree-title) {
  font-size: 12px;
}

.tree-node-title {
  display: inline-block;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: middle;
}
</style>

<style>
.tree-context-menu {
  position: fixed;
  z-index: 9999;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 6px;
  box-shadow: 0 3px 12px rgba(0, 0, 0, 0.15);
  padding: 4px 0;
  min-width: 160px;
}

.context-menu-item {
  display: flex;
  align-items: center;
  padding: 6px 12px;
  font-size: 13px;
  color: #333;
  cursor: pointer;
  transition: background 0.15s;
  white-space: nowrap;
}

.context-menu-item:hover {
  background: #e6f7ff;
  color: #1890ff;
}

.context-menu-item.disabled {
  color: #bfbfbf;
  cursor: not-allowed;
}

.context-menu-item.disabled:hover {
  background: transparent;
  color: #bfbfbf;
}

.context-menu-item.danger {
  color: #ff4d4f;
}

.context-menu-item.danger:hover {
  background: #fff1f0;
  color: #ff4d4f;
}

.context-menu-divider {
  height: 1px;
  margin: 4px 0;
  background: #f0f0f0;
}

.menu-hint {
  margin-left: auto;
  padding-left: 12px;
  max-width: 90px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  color: #bfbfbf;
}
</style>