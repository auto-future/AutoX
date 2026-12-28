/**
 * 工作区（文件树 + 文件预览 + 右键菜单）
 * 从 AiChat.vue 抽离
 */
import { ref, computed, onMounted, onUnmounted, h } from 'vue'
import { message, Modal } from 'ant-design-vue'
import { api, type FileNode } from '@/api/client'

const WORKSPACE_PATH_KEY = 'ai-chat-workspace-path'
const COMPACT_DIR_MAX_DEPTH = 12

export function useWorkspace() {
  // ====== 文件树 ======
  const treeCollapsed = ref(false)
  const treeLoading = ref(false)
  const treeData = ref<any[]>([])
  const treeExpandedKeys = ref<string[]>([])
  const treeLoadedKeys = ref<string[]>([])
  const workspacePath = ref(localStorage.getItem(WORKSPACE_PATH_KEY) || '')
  const workspacePathInput = ref(workspacePath.value)

  /** 归一化路径，便于 compare */
  function normalizePath(p: string): string {
    return (p || '').replace(/[\\/]/g, '/').replace(/\/+$/, '')
  }

  /** 取路径最后一段名称 */
  function pathBaseName(p: string): string {
    return normalizePath(p).split('/').filter(Boolean).pop() || p
  }

  /**
   * IDEA 风格的空目录折叠：
   * 如果当前目录只有一个子目录且没有任何文件，继续向下探测，
   * 直到遇到含文件的目录或达到最大深度。
   * 返回最终要真正加载子节点的目录路径，以及需要合并显示的目录名。
   */
  async function resolveCompactDirPath(dirPath: string, rootName: string): Promise<{ path: string; names: string[]; children: FileNode[] }> {
    const names = [rootName]
    let currentPath = dirPath
    let children = await api.getFileTree(currentPath)
    let depth = 0

    while (depth < COMPACT_DIR_MAX_DEPTH) {
      const dirs = children.filter((n) => n.type === 'directory')
      const files = children.filter((n) => n.type === 'file')
      if (files.length > 0 || dirs.length !== 1) break

      const onlyDir = dirs[0]
      names.push(onlyDir.name)
      currentPath = onlyDir.path
      children = await api.getFileTree(currentPath)
      depth += 1
    }

    return { path: currentPath, names, children }
  }


  /**
   * 将后端返回的文件节点转换为 a-tree 数据格式
   * 仅处理当前层级，不递归（懒加载模式下子节点按需请求）
   */
  function convertToTreeNodes(nodes: FileNode[]): any[] {
    return nodes.map((node) => {
      const isDir = node.type === 'directory'
      return {
        key: node.path,
        title: node.name,
        isLeaf: !isDir,
        nodeType: node.type,
        compacted: false,
        // 目录节点不设 children，由 load-data 懒加载填充
      }
    })
  }

  /** 首次加载工作区根目录（仅一层） */
  async function loadFileTree(dirPath: string) {
    if (!dirPath || !dirPath.trim()) {
      treeData.value = []
      treeExpandedKeys.value = []
      treeLoadedKeys.value = []
      return
    }
    treeLoading.value = true
    try {
      const fileTree = await api.getFileTree(dirPath.trim())
      treeData.value = convertToTreeNodes(fileTree)
      // 不自动展开，用户手动点击才加载子节点
      treeExpandedKeys.value = []
      treeLoadedKeys.value = []
    } catch (e: any) {
      console.warn('[Workspace] 加载文件树失败:', e)
      message.error('加载目录失败: ' + (e.message || '路径不存在或无权限'))
      treeData.value = []
    } finally {
      treeLoading.value = false
    }
  }

  /** 懒加载：点击目录节点时，按需请求该目录的子节点 */
  async function loadTreeNode(node: any): Promise<void> {
    const nodeKey = node.key as string
    // 已加载过的节点不再重复请求
    if (treeLoadedKeys.value.includes(nodeKey)) return
    if (node?.isLeaf || node?.nodeType !== 'directory') return

    try {
      // 保留 key 为真实的最终目录，右键/复制路径仍然指向实际存在的目录
      const rootName = node.title || pathBaseName(nodeKey)
      const resolved = await resolveCompactDirPath(nodeKey, rootName)
      const childNodes = convertToTreeNodes(resolved.children)

      fillChildren(treeData.value, nodeKey, childNodes, {
        title: resolved.names.join('.'),
        compacted: resolved.names.length > 1,
        actualPath: resolved.path,
      })
      treeLoadedKeys.value = [...treeLoadedKeys.value, nodeKey]
    } catch (e: any) {
      console.warn('[Workspace] 加载子目录失败:', e)
    }
  }

  /** 递归查找目标节点并填充 children */
  function fillChildren(nodes: any[], targetKey: string, children: any[], patch?: Record<string, any>): boolean {
    for (const node of nodes) {
      if (normalizePath(node.key) === normalizePath(targetKey)) {
        node.children = children
        if (patch) Object.assign(node, patch)
        return true
      }
      if (node.children && fillChildren(node.children, targetKey, children, patch)) {
        return true
      }
    }
    return false
  }

  function handleWorkspacePathConfirm() {
    const path = workspacePathInput.value.trim()
    if (!path) {
      message.warning('请输入目录路径')
      return
    }
    workspacePath.value = path
    localStorage.setItem(WORKSPACE_PATH_KEY, path)
    loadFileTree(path)
  }

  /** 刷新工作区：重新加载当前路径，清空已加载缓存 */
  function refreshWorkspace() {
    if (workspacePath.value) {
      treeLoadedKeys.value = []
      loadFileTree(workspacePath.value)
    }
  }

  function onTreeExpand(keys: string[]) {
    treeExpandedKeys.value = keys
  }

  // ====== 文件预览 ======
  const filePreviewVisible = ref(false)
  const filePreviewPath = ref('')
  const filePreviewContent = ref('')
  const filePreviewLoading = ref(false)

  const filePreviewFileName = computed(() => {
    if (!filePreviewPath.value) return '文件预览'
    return filePreviewPath.value.replace(/[\\/]/g, '/').split('/').pop() || '文件预览'
  })

  async function handleFileDblClick(e: MouseEvent) {
    const el = e.currentTarget as HTMLElement
    const nodeType = el.getAttribute('data-type') || ''
    if (nodeType === 'directory') return // 目录不响应双击
    const path = el.getAttribute('data-path') || ''
    if (!path) return
    await openInCodeEditor(path)
  }

  // ====== 代码编辑器 ======
  const editorVisible = ref(false)
  const editorPath = ref('')
  const editorContent = ref('')
  const editorDirty = ref(false)
  const editorLoading = ref(false)
  const editorSaving = ref(false)

  async function openInCodeEditor(path: string) {
    if (!path) return
    editorPath.value = path
    editorVisible.value = true
    editorLoading.value = true
    editorDirty.value = false
    editorContent.value = ''
    try {
      editorContent.value = await api.getFileContent(path)
    } catch (e: any) {
      editorContent.value = '// 加载文件内容失败: ' + (e.message || '未知错误')
      message.error('加载文件失败: ' + (e.message || '未知错误'))
    } finally {
      editorLoading.value = false
    }
  }

  function handleEditorChange(value: string) {
    editorContent.value = value
    editorDirty.value = true
  }

  async function saveEditorContent() {
    if (!editorPath.value || editorSaving.value) return
    editorSaving.value = true
    try {
      await api.saveFileContent(editorPath.value, editorContent.value)
      editorDirty.value = false
      message.success('文件已保存')
    } catch (e: any) {
      message.error('保存失败: ' + (e.message || '未知错误'))
    } finally {
      editorSaving.value = false
    }
  }

  function closeCodeEditor() {
    if (editorDirty.value) {
      Modal.confirm({
        title: '未保存的修改',
        content: '当前文件有未保存的修改，确定关闭编辑器吗？',
        okText: '仍要关闭',
        cancelText: '继续编辑',
        okType: 'danger',
        onOk() {
          editorVisible.value = false
          editorDirty.value = false
        },
      })
      return
    }
    editorVisible.value = false
  }

  function toggleCodeEditor() {
    editorVisible.value = !editorVisible.value
  }

  async function copyPreviewPath() {
    try {
      await navigator.clipboard.writeText(filePreviewPath.value)
      message.success('已复制路径')
    } catch {
      message.error('复制失败')
    }
  }

  // ====== 右键菜单 ======
  const contextMenu = ref({ visible: false, x: 0, y: 0, path: '', type: '' })

  /** 内部剪贴板：记录被复制/剪切的节点 */
  const clipboard = ref<{ path: string; type: string; name: string; mode: 'copy' | 'cut' } | null>(null)

  function onTreeContextMenu(e: MouseEvent, path: string) {
    e.preventDefault()
    const el = e.target as HTMLElement
    const type = el?.getAttribute?.('data-type') || ''
    contextMenu.value = {
      visible: true,
      x: e.clientX,
      y: e.clientY,
      path,
      type,
    }
  }

  async function copyTreePath() {
    try {
      await navigator.clipboard.writeText(contextMenu.value.path)
      message.success('已复制: ' + contextMenu.value.path)
    } catch {
      message.error('复制失败')
    }
    contextMenu.value.visible = false
  }

  function closeContextMenu() {
    contextMenu.value.visible = false
  }

  // ====== 复制 / 剪切 / 粘贴 ======

  /** 复制（或剪切）当前右键节点到内部剪贴板 */
  function copyNode(mode: 'copy' | 'cut' = 'copy') {
    const { path, type } = contextMenu.value
    if (!path) return
    const name = path.replace(/[\\/]/g, '/').split('/').pop() || path
    clipboard.value = { path, type, name, mode }
    message.success(`${mode === 'cut' ? '已剪切' : '已复制'}: ${name}`)
    contextMenu.value.visible = false
  }

  /** 粘贴到目标目录（右键节点为目录则粘贴进该目录，否则粘贴到其父目录） */
  async function pasteNode() {
    const clip = clipboard.value
    if (!clip) {
      message.warning('剪贴板为空，请先复制或剪切')
      return
    }
    const { path, type } = contextMenu.value
    // 目标目录：右键的是目录 -> 用它；否则用其父目录
    const destDir = type === 'directory' ? path : path.replace(/[\\/][^\\/]*$/, '')
    if (!destDir) {
      message.error('无法确定目标目录')
      return
    }
    contextMenu.value.visible = false
    try {
      if (clip.mode === 'cut') {
        await api.movePath(clip.path, destDir)
        message.success(`已移动到: ${destDir}`)
        clipboard.value = null
      } else {
        await api.copyPath(clip.path, destDir)
        message.success(`已复制到: ${destDir}`)
      }
      await reloadAfterChange(destDir)
    } catch (e: any) {
      message.error('粘贴失败: ' + (e.message || '未知错误'))
    }
  }

  /** 删除当前右键节点 */
  function deleteNode() {
    const { path, type } = contextMenu.value
    if (!path) return
    const name = path.replace(/[\\/]/g, '/').split('/').pop() || path
    contextMenu.value.visible = false
    Modal.confirm({
      title: '确认删除',
      content: `确定要删除${type === 'directory' ? '目录' : '文件'}「${name}」吗？此操作不可恢复。`,
      okText: '删除',
      okType: 'danger',
      cancelText: '取消',
      async onOk() {
        try {
          await api.deletePath(path)
          message.success('已删除: ' + name)
          await reloadAfterChange(path.replace(/[\\/][^\\/]*$/, ''))
        } catch (e: any) {
          message.error('删除失败: ' + (e.message || '未知错误'))
        }
      },
    })
  }

  /** 重命名当前右键节点 */
  function renameNode() {
    const { path } = contextMenu.value
    if (!path) return
    const oldName = path.replace(/[\\/]/g, '/').split('/').pop() || path
    contextMenu.value.visible = false
    let input = oldName
    Modal.confirm({
      title: '重命名',
      content: () =>
        h('input', {
          value: oldName,
          style: 'width:100%;padding:6px 8px;border:1px solid #d9d9d9;border-radius:6px;outline:none',
          onInput: (ev: Event) => { input = (ev.target as HTMLInputElement).value },
        }),
      okText: '确定',
      cancelText: '取消',
      async onOk() {
        const newName = input.trim()
        if (!newName || newName === oldName) return
        try {
          await api.renamePath(path, newName)
          message.success('已重命名')
          await reloadAfterChange(path.replace(/[\\/][^\\/]*$/, ''))
        } catch (e: any) {
          message.error('重命名失败: ' + (e.message || '未知错误'))
        }
      },
    })
  }

  /** 在目标目录下新建文件夹 */
  function createFolder() {
    const { path, type } = contextMenu.value
    const parentDir = type === 'directory' ? path : path.replace(/[\\/][^\\/]*$/, '')
    if (!parentDir) {
      message.error('无法确定目标目录')
      return
    }
    contextMenu.value.visible = false
    let input = '新建文件夹'
    Modal.confirm({
      title: '新建文件夹',
      content: () =>
        h('input', {
          value: input,
          style: 'width:100%;padding:6px 8px;border:1px solid #d9d9d9;border-radius:6px;outline:none',
          onInput: (ev: Event) => { input = (ev.target as HTMLInputElement).value },
        }),
      okText: '创建',
      cancelText: '取消',
      async onOk() {
        const name = input.trim()
        if (!name) return
        try {
          await api.createDirectory(parentDir, name)
          message.success('已创建文件夹: ' + name)
          await reloadAfterChange(parentDir)
        } catch (e: any) {
          message.error('创建失败: ' + (e.message || '未知错误'))
        }
      },
    })
  }

  /**
   * 文件变更后刷新受影响的目录节点
   * 若变更目录是根目录则整体刷新；否则清空该节点缓存并重新加载其子节点
   */
  async function reloadAfterChange(dirPath: string) {
    const norm = (p: string) => p.replace(/[\\/]/g, '/').replace(/\/+$/, '')
    const target = norm(dirPath)
    const root = norm(workspacePath.value)
    if (!target || target === root) {
      refreshWorkspace()
      return
    }
    // 找到树中对应节点，清空已加载标记并重新拉取子节点
    const node = findNode(treeData.value, dirPath)
    if (node) {
      const displayKey = node.key as string
      treeLoadedKeys.value = treeLoadedKeys.value.filter(k => norm(k) !== norm(displayKey))
      node.children = undefined
      await loadTreeNode({ key: displayKey, title: node.title, nodeType: node.nodeType })
    } else {
      refreshWorkspace()
    }
  }

  /** 在树中按 key 查找节点（兼容折叠空目录后的 actualPath） */
  function findNode(nodes: any[], key: string): any {
    const norm = (p: string) => p.replace(/[\\/]/g, '/')
    for (const n of nodes) {
      if (norm(n.key) === norm(key) || (n.actualPath && norm(n.actualPath) === norm(key))) return n
      if (n.children) {
        const found = findNode(n.children, key)
        if (found) return found
      }
    }
    return null
  }

  /**
   * 初始化工作区：首页进入时自动加载目录树
   * 1. 优先使用 localStorage 中上次的路径
   * 2. 否则回退到系统设置里的默认工作目录（defaultWorkspace）
   */
  async function initWorkspace() {
    // 读取系统默认工作目录（作为兜底）
    let defaultPath = ''
    try {
      const sys = await api.getSystemConfig()
      defaultPath = (sys.defaultWorkspace || '').trim()
    } catch (e: any) {
      console.warn('[Workspace] 读取系统默认工作目录失败:', e)
    }

    // 1. 优先使用 localStorage 中上次的路径
    let path = workspacePath.value.trim()

    // 2. 上次路径为空 → 用默认工作目录
    if (!path) path = defaultPath

    if (!path) {
      // 两者都没有：保持空状态，提示用户输入
      return
    }

    workspacePath.value = path
    workspacePathInput.value = path
    localStorage.setItem(WORKSPACE_PATH_KEY, path)
    await loadFileTree(path)

    // 3. 上次路径已失效（加载失败且树为空）→ 回退到默认工作目录重试一次
    if (treeData.value.length === 0 && defaultPath && defaultPath !== path) {
      console.log('[Workspace] 上次路径无内容，回退到默认工作目录:', defaultPath)
      workspacePath.value = defaultPath
      workspacePathInput.value = defaultPath
      localStorage.setItem(WORKSPACE_PATH_KEY, defaultPath)
      await loadFileTree(defaultPath)
    }
  }

  // 点击其他区域关闭右键菜单 + 首页自动加载工作区
  //
  // 【注意】不能监听 document 的 scroll 事件来关闭菜单：
  //   scroll 事件虽然不冒泡，但会在 capture 阶段经过 document。
  //   聊天区/步骤区在 SSE 推送新 step 时用 scrollTop = scrollHeight 自动贴底
  //   （useChatTask.scrollToBottom、AiChat.pinStepsToBottom），
  //   这条滚动会触发 document 的 capture 监听，把正在显示的右键菜单立刻关掉
  //   —— 用户表现为「SSE 一来菜单就消失，像是页面刷新了」。
  //   改为仅在「工作区树容器自身滚动」时关闭（WorkspacePanel 的 .tree-content
  //   上绑定 @scroll → emit('close-context-menu')），其余滚动不再干扰菜单。
  onMounted(() => {
    document.addEventListener('click', closeContextMenu)
    initWorkspace()
  })
  onUnmounted(() => {
    document.removeEventListener('click', closeContextMenu)
  })

  return {
    // 文件树
    treeCollapsed,
    treeLoading,
    treeData,
    treeExpandedKeys,
    treeLoadedKeys,
    workspacePath,
    workspacePathInput,
    loadFileTree,
    loadTreeNode,
    handleWorkspacePathConfirm,
    refreshWorkspace,
    onTreeExpand,
    // 文件预览
    filePreviewVisible,
    filePreviewPath,
    filePreviewContent,
    filePreviewLoading,
    filePreviewFileName,
    handleFileDblClick,
    copyPreviewPath,
    // 代码编辑器
    editorVisible,
    editorPath,
    editorContent,
    editorDirty,
    editorLoading,
    editorSaving,
    openInCodeEditor,
    handleEditorChange,
    saveEditorContent,
    closeCodeEditor,
    toggleCodeEditor,
    // 右键菜单
    contextMenu,
    clipboard,
    onTreeContextMenu,
    copyTreePath,
    closeContextMenu,
    // 文件/目录操作
    copyNode,
    pasteNode,
    deleteNode,
    renameNode,
    createFolder,
  }
}