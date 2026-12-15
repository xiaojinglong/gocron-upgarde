<template>
  <el-container>
    <el-main>
      <el-form class="console-filters" :inline="true" @submit.prevent="submitSearch">
        <el-row>
          <el-form-item label="节点ID">
            <el-input v-model.trim="searchParams.id"></el-input>
          </el-form-item>
          <el-form-item label="主机名">
            <el-input v-model.trim="searchParams.name"></el-input>
          </el-form-item>
          <el-form-item>
            <el-button type="primary" native-type="submit">搜索</el-button>
            <el-button @click="resetSearch">重置</el-button>
          </el-form-item>
        </el-row>
      </el-form>
      <el-row justify="end">
        <el-col :span="2">
          <el-button type="primary" v-if="this.$store.getters.user.isAdmin"  @click="toEdit(null)">新增</el-button>
        </el-col>
        <el-col :span="2">
          <el-button type="info" @click="refresh">刷新</el-button>
        </el-col>
      </el-row>
      <el-pagination
        background
        layout="prev, pager, next, sizes, total"
        :total="hostTotal"
        :page-size="searchParams.page_size"
        :current-page="searchParams.page"
        @size-change="changePageSize"
        @current-change="changePage"
        @prev-click="changePage"
        @next-click="changePage">
      </el-pagination>
      <el-table
        :data="hosts"
        tooltip-effect="dark"
        border
        style="width: 100%">
        <el-table-column
          prop="id"
          label="节点ID">
        </el-table-column>
        <el-table-column
          prop="alias"
          label="节点名称">
        </el-table-column>
        <el-table-column
          prop="name"
          label="主机名">
        </el-table-column>
        <el-table-column
          prop="port"
          label="端口">
        </el-table-column>
        <el-table-column label="单文件平台" width="130">
          <template #default="{row}">{{ linuxPlatforms[row.standalone_platform] || '—' }}</template>
        </el-table-column>
        <el-table-column label="查看任务">
          <template #default="scope">
            <el-button type="success" @click="toTasks(scope.row)">查看任务</el-button>
          </template>
        </el-table-column>
        <el-table-column
          prop="remark"
          label="备注">
        </el-table-column>
        <el-table-column label="操作" width="520" v-if="isAdmin">
          <template #default="scope">
            <el-row class="host-actions">
              <el-button type="primary" @click="toEdit(scope.row)">编辑</el-button>
              <el-button type="info" @click="ping(scope.row)">测试连接</el-button>
              <el-button type="warning" :disabled="actionBusy" @click="scope.row.standalone_platform ? openStandalone(scope.row) : openRegenerate(scope.row)">重新生成节点程序</el-button>
              <el-button type="info" :disabled="actionBusy" @click="openPrograms(scope.row)">程序记录</el-button>
              <el-button type="danger" :disabled="standalone?.node.id === scope.row.id" @click="remove(scope.row)">删除</el-button>
            </el-row>
            <div v-if="inGrace(scope.row)" class="grace-status">
              <span>宽限剩余 {{ countdown(scope.row) }}</span>
              <el-button link type="danger" :disabled="actionBusy || !scope.row.grace_generation" @click="openStandalone(scope.row, true)">提前结束</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
      <standalone-dialog v-if="isAdmin && standalone" v-bind="standalone" :busy="submitting"
        @dismiss="dismissStandalone" @confirm="submitStandalone" />
      <regenerate-dialog v-if="isAdmin && regenerate" :node="regenerate" :busy="submitting"
        @dismiss="dismissRegenerate" @confirm="submitRegenerate" />
      <programs-dialog v-if="isAdmin && programsNode" :node="programsNode" @dismiss="programsNode = null" />
    </el-main>
  </el-container>
</template>

<script>
import hostService from '../../api/host'
import listSearch from '../../utils/listSearch'
import { downloadNode, linuxPlatforms } from '../../utils/nodeDownload'
import StandaloneDialog from './standaloneDialog.vue'
import RegenerateDialog from './regenerateDialog.vue'
import ProgramsDialog from './programsDialog.vue'
export default {
  name: 'host-list',
  components: {StandaloneDialog, RegenerateDialog, ProgramsDialog},
  mixins: [listSearch({id: String, name: String})],
  data () {
    return {
      hosts: [],
      hostTotal: 0,
      standalone: null,
      regenerate: null,
      programsNode: null,
      submitting: false,
      serverNow: 0,
      graceTimer: null,
      listVersion: 0,
      linuxPlatforms,
      searchParams: {
        page_size: 20,
        page: 1,
        id: '',
        name: ''
      }
    }
  },
  computed: {
    isAdmin () { return Boolean(this.$store.getters.user.isAdmin) },
    actionBusy () { return Boolean(this.standalone || this.regenerate || this.programsNode) }
  },
  beforeUnmount () {
    this.listVersion++
    clearInterval(this.graceTimer)
  },
  methods: {
    search (callback = null) {
      const version = ++this.listVersion
      return hostService.list(this.listSearchApplied, (data) => {
        if (version !== this.listVersion) return
        this.hosts = data.data
        this.hostTotal = data.total
        this.startCountdown(data.server_unix)
        if (callback) {
          callback()
        }
      })
    },
    inGrace (node) {
      return Boolean(node.standalone_platform && this.serverNow > 0 && node.grace_until > this.serverNow)
    },
    countdown (node) {
      const seconds = node.grace_until - this.serverNow
      return [Math.floor(seconds / 60), seconds % 60].map(value => String(value).padStart(2, '0')).join(':')
    },
    startCountdown (serverUnix) {
      clearInterval(this.graceTimer)
      this.serverNow = serverUnix
      if (!this.isAdmin || !this.hosts.some(this.inGrace)) return
      const started = performance.now()
      this.graceTimer = setInterval(() => {
        this.serverNow = serverUnix + Math.floor((performance.now() - started) / 1000)
        if (!this.hosts.some(this.inGrace)) clearInterval(this.graceTimer)
      }, 1000)
    },
    remove (item) {
      this.$appConfirm(() => {
        hostService.remove(item.id, () => this.refresh())
      })
    },
    ping (item) {
      hostService.ping(item.id, () => {
        this.$message.success('连接成功')
      })
    },
    openStandalone (node, ending = false) {
      if (!this.isAdmin || this.actionBusy || !Object.hasOwn(linuxPlatforms, node.standalone_platform)) return
      this.standalone = {node, ending, reissue: !ending && this.inGrace(node)}
    },
    openRegenerate (node) {
      if (!this.isAdmin || this.actionBusy || !node || node.standalone_platform) return
      this.regenerate = node
    },
    openPrograms (node) {
      if (!this.isAdmin || this.actionBusy || !node) return
      this.programsNode = node
    },
    dismissRegenerate () {
      if (!this.submitting) this.regenerate = null
    },
    async submitRegenerate ({platform, minutes}) {
      if (!this.isAdmin || this.submitting || !this.regenerate) return
      const node = this.regenerate
      if (!this.hosts.includes(node) || node.standalone_platform) {
        this.$message.warning('节点状态已变化，请重新确认。')
        this.regenerate = null
        return
      }
      this.submitting = true
      try {
        const result = await hostService.regenerateProgram(node.id, platform, minutes)
        if (result.blob) {
          downloadNode(result, platform)
          this.$message.success('请使用下载的新程序替换旧节点并重新启动；之后可在「程序记录」再次下载。')
        } else if (!result.redirected) {
          this.$message.error(result.error)
        }
      } catch {
        this.$message.error('未能获取新节点程序，请检查节点状态和浏览器下载记录后再决定是否重试。')
      } finally {
        if (this.$route.name === this.listSearchRoute) await this.search()
        this.submitting = false
        this.regenerate = null
      }
    },
    dismissStandalone () {
      if (!this.submitting) this.standalone = null
    },
    async submitStandalone (minutes) {
      if (!this.isAdmin || this.submitting || !this.standalone) return
      const {node, ending, reissue} = this.standalone
      if (!this.hosts.includes(node) || (ending || reissue) !== this.inGrace(node)) {
        this.$message.warning('节点状态已变化，请重新确认。')
        this.dismissStandalone()
        return
      }
      this.submitting = true
      try {
        if (ending) {
          if (await hostService.endGrace(node.id, node.grace_generation)) {
            this.$message.success('宽限期已结束，上一版节点身份已失效。')
          }
          return
        }
        const result = await hostService.replaceStandalone(node.id, reissue ? '0' : minutes)
        if (result.blob) {
          downloadNode(result, node.standalone_platform)
          this.$message.success('请使用下载的可执行文件替换旧程序并重新启动节点；之后可在「程序记录」再次下载。')
        } else if (!result.redirected) {
          this.$message.error(result.error)
        }
      } catch {
        this.$message.error('未能获取新可执行文件，旧节点身份可能已经失效。请检查节点状态和浏览器下载记录后再决定是否重试。')
      } finally {
        if (this.$route.name === this.listSearchRoute) await this.search()
        this.submitting = false
        this.standalone = null
      }
    },
    toEdit (item) {
      let path = ''
      if (item === null) {
        path = '/host/create'
      } else {
        path = `/host/edit/${item.id}`
      }
      this.$router.push(path)
    },
    refresh () {
      this.search(() => {
        this.$message.success('刷新成功')
      })
    },
    toTasks (item) {
      this.$router.push(
        {
          path: '/task',
          query: {
            host_id: item.id
          }
        })
    }
  }
}
</script>

<style scoped>
.host-actions { gap: 8px; }
.host-actions .el-button { margin: 0; }
.grace-status { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin-top: 8px; font-variant-numeric: tabular-nums; }
</style>
