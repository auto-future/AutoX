<template>
  <div class="skills-management">
    <div class="page-header">
      <h2>
        <ThunderboltOutlined /> Skills 管理
      </h2>
      <a-space>
        <a-button @click="rebuildIndex" :loading="rebuilding">
          <template #icon><SyncOutlined /></template>
          重建向量索引
        </a-button>
        <a-button @click="showUploadModal">
          <template #icon><UploadOutlined /></template>
          上传 ZIP
        </a-button>
        <a-button type="primary" @click="showAddModal">
          <template #icon><PlusOutlined /></template>
          导入 Skill
        </a-button>
      </a-space>
    </div>

    <a-alert
      type="info"
      show-icon
      style="margin-bottom: 16px"
      message="Skills 通过内置 read_skills 工具按需读取"
      description="每个 Skill 是一个包含 SKILL.md 的目录。所有 Skill 的 name 与 description 已写入向量库，AI 可通过语义检索发现并调用 read_skills 工具读取完整的 SKILL.md 内容。"
    >
      <template #action>
        <a-tag v-if="indexStats.built" color="green">
          索引已构建 · {{ indexStats.skillCount }} 个 · {{ indexStats.engine }}({{ indexStats.dimension }}维)
        </a-tag>
        <a-tag v-else color="orange">索引未构建</a-tag>
      </template>
    </a-alert>

    <a-table
      :columns="columns"
      :data-source="skills"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <a @click="viewContent(record)"><strong>{{ record.name }}</strong></a>
        </template>
        <template v-if="column.key === 'description'">
          <span class="desc-text">{{ record.description || '-' }}</span>
        </template>
        <template v-if="column.key === 'dirPath'">
          <a-typography-text code copyable>{{ record.dirPath }}</a-typography-text>
        </template>
        <template v-if="column.key === 'enabled'">
          <a-switch
            :checked="record.enabled"
            @change="(v: boolean) => toggleEnabled(record, v)"
          />
        </template>
        <template v-if="column.key === 'action'">
          <a-space>
            <a-button size="small" type="link" @click="viewContent(record)">
              查看 SKILL.md
            </a-button>
            <a-button size="small" type="link" @click="showEditModal(record)">
              编辑
            </a-button>
            <a-button size="small" type="link" danger @click="deleteSkill(record)">
              删除
            </a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- 导入/编辑弹窗 -->
    <a-modal
      v-model:open="modalVisible"
      :title="editingSkill ? '编辑 Skill' : '导入 Skill'"
      @ok="saveSkill"
      :confirm-loading="saving"
      width="640px"
    >
      <a-form :model="formData" :label-col="{ span: 5 }" :wrapper-col="{ span: 18 }">
        <a-form-item label="Skill 目录" required>
          <a-input
            v-model:value="formData.dirPath"
            placeholder="包含 SKILL.md 的目录绝对路径，例如 D:\\skills\\my-skill"
            :disabled="!!editingSkill"
          />
          <div class="hint">导入时会自动解析 SKILL.md 的 frontmatter 获取 name 与 description</div>
        </a-form-item>
        <a-form-item label="名称">
          <a-input v-model:value="formData.name" placeholder="留空则使用 SKILL.md 中的 name" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea
            v-model:value="formData.description"
            placeholder="留空则使用 SKILL.md 中的 description"
            :rows="3"
          />
        </a-form-item>
        <a-form-item label="启用">
          <a-switch v-model:checked="formData.enabled" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- SKILL.md 内容弹窗 -->
    <a-modal
      v-model:open="contentVisible"
      :title="`SKILL.md - ${currentSkill?.name}`"
      :footer="null"
      width="860px"
    >
      <a-spin :spinning="contentLoading">
        <pre class="skill-content">{{ skillContent }}</pre>
      </a-spin>
    </a-modal>

    <!-- 上传 ZIP 弹窗 -->
    <a-modal
      v-model:open="uploadVisible"
      title="上传 ZIP 包导入 Skill"
      :confirm-loading="uploading"
      ok-text="开始解析"
      @ok="handleUpload"
      width="640px"
    >
      <a-alert
        type="info"
        show-icon
        style="margin-bottom: 16px"
        message="ZIP 包中需包含 SKILL.md"
        description="支持 SKILL.md 位于压缩包根目录，或位于其中一层子目录。系统会自动解压、解析 frontmatter 的 name/description，并写入向量索引。"
      />
      <a-upload-dragger
        v-model:file-list="uploadFileList"
        :before-upload="beforeUpload"
        :max-count="1"
        accept=".zip"
        @remove="onUploadRemove"
      >
        <p class="ant-upload-drag-icon">
          <InboxOutlined />
        </p>
        <p class="ant-upload-text">点击或拖拽 ZIP 文件到此区域</p>
        <p class="ant-upload-hint">仅支持 .zip 格式，最大 20MB</p>
      </a-upload-dragger>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import {
  ThunderboltOutlined,
  PlusOutlined,
  SyncOutlined,
  UploadOutlined,
  InboxOutlined,
} from '@ant-design/icons-vue'
import { api, type SkillRecord } from '@/api/client'

const skills = ref<SkillRecord[]>([])
const loading = ref(false)
const saving = ref(false)
const rebuilding = ref(false)

const indexStats = ref<{ built: boolean; skillCount: number; engine: string; dimension: number; buildTime: string }>({
  built: false,
  skillCount: 0,
  engine: '',
  dimension: 0,
  buildTime: '',
})

const modalVisible = ref(false)
const editingSkill = ref<SkillRecord | null>(null)

const contentVisible = ref(false)
const contentLoading = ref(false)
const skillContent = ref('')
const currentSkill = ref<SkillRecord | null>(null)

// 上传 ZIP 相关
const uploadVisible = ref(false)
const uploading = ref(false)
const uploadFileList = ref<any[]>([])
const selectedZipFile = ref<File | null>(null)


const formData = reactive({
  dirPath: '',
  name: '',
  description: '',
  enabled: true,
})

const columns = [
  { title: '名称', key: 'name', width: 180 },
  { title: '描述', key: 'description' },
  { title: '目录', key: 'dirPath', width: 260 },
  { title: '启用', key: 'enabled', width: 80 },
  { title: '操作', key: 'action', width: 260 },
]

async function loadSkills() {
  loading.value = true
  try {
    skills.value = await api.listSkills()
  } catch (e: any) {
    message.error('加载 Skills 失败: ' + (e?.message || e))
  } finally {
    loading.value = false
  }
}

async function loadIndexStats() {
  try {
    indexStats.value = await api.getSkillIndexStats()
  } catch {
    /* ignore */
  }
}

function resetForm() {
  formData.dirPath = ''
  formData.name = ''
  formData.description = ''
  formData.enabled = true
}


function showUploadModal() {
  uploadFileList.value = []
  selectedZipFile.value = null
  uploadVisible.value = true
}

function beforeUpload(file: File) {
  if (!/\.zip$/i.test(file.name)) {
    message.error('仅支持 .zip 格式的压缩包')
    return false
  }
  if (file.size > 20 * 1024 * 1024) {
    message.error('文件超过 20MB 限制')
    return false
  }
  selectedZipFile.value = file
  // 返回 false 阻止自动上传，由 handleUpload 手动提交
  return false
}

function onUploadRemove() {
  selectedZipFile.value = null
}

async function handleUpload() {
  if (!selectedZipFile.value) {
    message.warning('请先选择 ZIP 文件')
    return
  }
  uploading.value = true
  try {
    const res = await api.uploadSkillZip(selectedZipFile.value)
    message.success(`已导入 Skill：${res.skill?.name || ''}`)
    uploadVisible.value = false
    uploadFileList.value = []
    selectedZipFile.value = null
    await loadSkills()
    await loadIndexStats()
  } catch (e: any) {
    message.error('上传解析失败: ' + (e?.response?.data?.error || e?.message || e))
  } finally {
    uploading.value = false
  }
}

function showAddModal() {
  editingSkill.value = null
  resetForm()
  modalVisible.value = true
}

function showEditModal(record: SkillRecord) {
  editingSkill.value = record
  formData.dirPath = record.dirPath
  formData.name = record.name
  formData.description = record.description
  formData.enabled = record.enabled
  modalVisible.value = true
}

async function saveSkill() {
  if (!editingSkill.value && !formData.dirPath.trim()) {
    message.warning('请填写 Skill 目录')
    return
  }
  saving.value = true
  try {
    if (editingSkill.value) {
      await api.updateSkill(editingSkill.value.id, {
        name: formData.name.trim() || undefined,
        description: formData.description,
        enabled: formData.enabled,
      })
      message.success('已更新')
    } else {
      await api.importSkill(formData.dirPath.trim())
      message.success('已导入')
    }
    modalVisible.value = false
    await loadSkills()
    await loadIndexStats()
  } catch (e: any) {
    message.error('保存失败: ' + (e?.response?.data?.error || e?.message || e))
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(record: SkillRecord, enabled: boolean) {
  try {
    await api.updateSkill(record.id, { enabled })
    record.enabled = enabled
    message.success(enabled ? '已启用' : '已禁用')
    await loadIndexStats()
  } catch (e: any) {
    message.error('操作失败: ' + (e?.message || e))
  }
}

async function deleteSkill(record: SkillRecord) {
  Modal.confirm({
    title: '确认删除',
    content: `确定要删除 Skill「${record.name}」吗？（不会删除磁盘上的目录）`,
    okType: 'danger',
    async onOk() {
      try {
        await api.deleteSkill(record.id)
        message.success('已删除')
        await loadSkills()
        await loadIndexStats()
      } catch (e: any) {
        message.error('删除失败: ' + (e?.message || e))
      }
    },
  })
}

async function viewContent(record: SkillRecord) {
  currentSkill.value = record
  contentVisible.value = true
  contentLoading.value = true
  skillContent.value = ''
  try {
    const res = await api.getSkillContent(record.id)
    skillContent.value = res.content
  } catch (e: any) {
    skillContent.value = '读取失败: ' + (e?.response?.data?.error || e?.message || e)
  } finally {
    contentLoading.value = false
  }
}

async function rebuildIndex() {
  rebuilding.value = true
  try {
    const res = await api.rebuildSkillIndex()
    message.success(`索引已重建：${res.count} 个 Skill（${res.engine}, ${res.dimension}维）`)
    await loadIndexStats()
  } catch (e: any) {
    message.error('重建索引失败: ' + (e?.response?.data?.error || e?.message || e))
  } finally {
    rebuilding.value = false
  }
}

onMounted(async () => {
  await loadSkills()
  await loadIndexStats()
})
</script>

<style scoped>
.skills-management {
  padding: 24px;
}
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;
}
.page-header h2 {
  margin: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}
.desc-text {
  color: #666;
}
.hint {
  font-size: 12px;
  color: #999;
  margin-top: 4px;
}
.skill-content {
  background: #f6f8fa;
  padding: 16px;
  border-radius: 6px;
  max-height: 60vh;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 13px;
  line-height: 1.6;
}
</style>