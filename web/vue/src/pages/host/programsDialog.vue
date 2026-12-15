<template>
  <el-dialog :model-value="true" title="节点程序记录" width="min(760px, 94vw)"
    align-center append-to-body :close-on-click-modal="false" @close="$emit('dismiss')">
    <strong class="target">#{{ node.id }} · {{ node.alias }} · {{ node.name }}:{{ node.port }}</strong>
    <p class="hint">每次成功生成或重新生成的节点程序都会保存在调度端，可在这里再次下载。文件中包含节点凭据，请勿公开分享。</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button link @click="load">重试</el-button>
    </el-alert>
    <el-table v-loading="loading" :data="programs" empty-text="该节点暂无已保存的节点程序" border>
      <el-table-column label="生成时间" min-width="175">
        <template #default="{ row }">{{ formatTime(row.created) }}</template>
      </el-table-column>
      <el-table-column label="程序类型" min-width="125">
        <template #default="{ row }">{{ formatLabels[row.format] || row.format }}</template>
      </el-table-column>
      <el-table-column label="平台" min-width="110">
        <template #default="{ row }">{{ linuxPlatforms[row.platform] || row.platform }}</template>
      </el-table-column>
      <el-table-column label="大小" width="95">
        <template #default="{ row }">{{ formatSize(row.size) }}</template>
      </el-table-column>
      <el-table-column label="版本" width="85">
        <template #default="{ row }">
          <el-tag v-if="row.current" type="success">当前</el-tag>
          <el-tag v-else type="info">历史</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="115">
        <template #default="{ row }">
          <el-button type="primary" link :loading="downloading === row.id"
            :disabled="downloading !== null && downloading !== row.id" @click="download(row)">再次下载</el-button>
        </template>
      </el-table-column>
    </el-table>
    <template #footer>
      <el-button @click="$emit('dismiss')">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script>
import hostService from '../../api/host'
import { downloadNode, linuxPlatforms } from '../../utils/nodeDownload'

export default {
  name: 'program-records-dialog',
  props: {node: Object},
  emits: ['dismiss'],
  data () {
    return {
      loading: false,
      downloading: null,
      error: '',
      programs: [],
      linuxPlatforms,
      formatLabels: {standalone: '单文件程序', zip: 'ZIP 安装包'}
    }
  },
  created () {
    this.load()
  },
  methods: {
    load () {
      if (this.loading) return
      this.loading = true
      this.error = ''
      Promise.resolve(hostService.programs(this.node.id, (programs) => {
        this.programs = Array.isArray(programs) ? programs : []
      })).then((ok) => {
        if (!ok) this.error = '节点程序记录加载失败，请重试。'
      }).finally(() => {
        this.loading = false
      })
    },
    async download (program) {
      if (this.downloading !== null) return
      this.downloading = program.id
      try {
        const result = await hostService.downloadProgram(program.id, program.format)
        if (result.blob) {
          downloadNode(result, program.platform, program.format === 'zip')
          this.$message.success('已下载保存的节点程序')
        } else if (!result.redirected) {
          this.$message.error(result.error)
        }
      } catch {
        this.$message.error('下载失败，请刷新后重试。')
      } finally {
        this.downloading = null
      }
    },
    formatTime (value) {
      const date = new Date(value)
      return value && !Number.isNaN(date.valueOf())
        ? new Intl.DateTimeFormat('zh-CN', {dateStyle: 'medium', timeStyle: 'medium'}).format(date)
        : '—'
    },
    formatSize (value) {
      if (!Number.isFinite(value) || value < 0) return '—'
      if (value >= 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MB`
      if (value >= 1024) return `${(value / 1024).toFixed(1)} KB`
      return `${value} B`
    }
  }
}
</script>

<style scoped>
.target { display: block; overflow-wrap: anywhere; margin-bottom: 10px; }
.hint { color: var(--el-text-color-secondary); line-height: 1.5; }
</style>
