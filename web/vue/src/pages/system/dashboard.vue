<template>
  <section class="dashboard" aria-labelledby="dashboard-title">
    <header class="dashboard-header">
      <div>
        <h1 id="dashboard-title">运行概览</h1>
        <p>查看任务状态、执行趋势、操作审计和近期成功登录。</p>
      </div>
      <el-button :loading="loading || auditLoading" @click="refresh">刷新</el-button>
    </header>

    <el-alert v-if="summaryError" :title="summaryError" type="error" :closable="false" show-icon />
    <div v-loading="loading" class="dashboard-summary">
      <template v-if="summary">
        <div class="dashboard-cards">
          <article v-for="metric in metrics" :key="metric.label" class="dashboard-card">
            <span>{{ metric.label }}</span>
            <strong>{{ metric.value }}</strong>
          </article>
        </div>
        <p class="report-date">昨日：{{ summary.yesterday.date }}（{{ summary.timezone }}）。执行量基于保留的任务日志。</p>
        <ul class="dashboard-breakdown" aria-label="昨日运行状态">
          <li v-for="(label, status) in statusLabels" :key="status">{{ label }} <strong>{{ summary.yesterday.by_status[status] }}</strong></li>
        </ul>

        <dashboard-trend :trend="summary.trend" :timezone="summary.timezone" />
      </template>
    </div>

    <section v-loading="auditLoading" class="dashboard-panel" aria-labelledby="audit-title">
      <div class="dashboard-heading"><h2 id="audit-title">操作审计</h2></div>
      <el-alert v-if="auditError" :title="auditError" type="error" :closable="false" show-icon />
      <el-table :data="operations" empty-text="暂无操作记录">
        <el-table-column label="操作人" min-width="125">
          <template #default="{ row }">{{ row.actor === 'signed_api' && !row.actor_id ? '签名 API' : row.actor }}</template>
        </el-table-column>
        <el-table-column label="动作" min-width="100">
          <template #default="{ row }">{{ actionLabels[row.action] || row.action }}</template>
        </el-table-column>
        <el-table-column label="资源" min-width="125">
          <template #default="{ row }">{{ resourceLabels[row.resource] || row.resource }}{{ row.resource_id > 0 ? ` #${row.resource_id}` : '' }}</template>
        </el-table-column>
        <el-table-column label="时间" min-width="170">
          <template #default="{ row }">{{ formatTime(row.created) }}</template>
        </el-table-column>
        <el-table-column label="结果" width="85">
          <template #default="{ row }">
            <el-tag :type="row.outcome === 'success' ? 'success' : 'danger'">{{ row.outcome === 'success' ? '成功' : '失败' }}</el-tag>
          </template>
        </el-table-column>
      </el-table>
      <nav class="dashboard-pagination" aria-label="操作审计分页">
        <el-button :disabled="auditLoading || auditCursors.length <= 1" @click="loadAudit(auditCursors.slice(0, -1))">上一页</el-button>
        <span aria-live="polite">第 {{ auditCursors.length }} 页</span>
        <el-button :disabled="auditLoading || !beforeID" @click="loadAudit([...auditCursors, beforeID])">下一页</el-button>
      </nav>
    </section>

    <section v-if="summary" class="dashboard-panel" aria-labelledby="login-title">
      <div class="dashboard-heading">
        <h2 id="login-title">近期成功登录</h2>
        <router-link to="/system/login-log">全部登录日志</router-link>
      </div>
      <el-table :data="summary.recent_logins" empty-text="暂无成功登录记录">
        <el-table-column prop="username" label="用户名" min-width="120" />
        <el-table-column prop="ip" label="IP 地址" min-width="120" />
        <el-table-column label="登录时间" min-width="170">
          <template #default="{ row }">{{ formatTime(row.created) }}</template>
        </el-table-column>
      </el-table>
    </section>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import axios from 'axios'
import '../../utils/httpClient'
import DashboardTrend from './dashboardTrend.vue'

const actionLabels = {
  change_password: '修改密码', clear: '清空', create: '创建', create_bundle: '生成节点安装包', create_standalone: '生成节点程序',
  delete: '删除', disable: '停用', download_program: '再次下载节点程序', enable: '启用', end_grace: '结束节点过渡期',
  prune: '清理', regenerate_program: '重新生成节点程序', replace_standalone: '替换节点程序', reset_password: '重置密码',
  rotate_key: '轮换节点密钥', run: '手动运行', save: '保存', stop: '停止', update: '更新'
}
const resourceLabels = {
  user: '用户', task: '任务', task_log: '任务日志', host: '主机', mail: '邮件设置',
  mail_recipient: '邮件接收者', slack: 'Slack 设置', slack_channel: 'Slack 频道', webhook: 'Webhook 设置'
}
const statusLabels = { success: '成功', failure: '失败', running: '运行中', canceled: '取消 / 中断', other: '其他' }
const router = useRouter()
const route = useRoute()
const summary = ref(null)
const operations = ref([])
const beforeID = ref(0)
const auditCursors = ref([0])
const loading = ref(false)
const auditLoading = ref(false)
const summaryError = ref('')
const auditError = ref('')

const metrics = computed(() => [
  { label: '任务总数', value: summary.value.tasks.total },
  { label: '启用任务', value: summary.value.tasks.enabled },
  { label: '停用任务', value: summary.value.tasks.disabled },
  { label: '昨日执行任务数', value: summary.value.yesterday.distinct_tasks },
  { label: '昨日执行次数', value: summary.value.yesterday.runs }
])
const formatter = computed(() => new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'medium', timeStyle: 'medium', timeZone: summary.value?.timezone || 'Asia/Shanghai'
}))

function formatTime (value) {
  const date = new Date(value)
  return value && !Number.isNaN(date.valueOf()) ? formatter.value.format(date) : '—'
}

async function read (url, params) {
  const { data } = await axios.get(url, { params })
  if (data.code === 401) {
    router.replace({ path: '/user/login', query: { redirect: route.fullPath } })
  } else if (data.code === 801) {
    router.replace('/install')
  }
  if (data.code !== 0) throw new Error('request failed')
  return data.data
}

async function loadSummary () {
  loading.value = true
  summaryError.value = ''
  try {
    summary.value = await read('/system/dashboard')
  } catch {
    summaryError.value = '统计数据加载失败，请刷新重试。'
  } finally {
    loading.value = false
  }
}

async function loadAudit (cursors = [0]) {
  if (auditLoading.value) return
  const cursor = cursors.at(-1)
  auditLoading.value = true
  auditError.value = ''
  try {
    const page = await read('/system/operation-log', cursor ? { before_id: cursor } : undefined)
    operations.value = page.data
    beforeID.value = page.next_before_id
    auditCursors.value = cursors
  } catch {
    auditError.value = '操作审计加载失败，请重试。'
  } finally {
    auditLoading.value = false
  }
}

function refresh () {
  if (loading.value || auditLoading.value) return
  loadSummary()
  loadAudit()
}

onMounted(refresh)
</script>

<style scoped>
.dashboard { display: grid; gap: 20px; }
.dashboard-header, .dashboard-heading { display: flex; align-items: center; justify-content: space-between; gap: 14px; }
.dashboard-header h1, .dashboard-heading h2 { margin: 0; }
.dashboard-header p, .report-date { margin: 8px 0 0; color: var(--el-text-color-secondary); }
.dashboard-summary { min-height: 52px; min-width: 0; }
.dashboard-cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(135px, 1fr)); gap: 12px; }
.dashboard-card, .dashboard-panel { background: var(--el-bg-color); border: 1px solid var(--el-border-color-light); border-radius: 8px; padding: 16px; min-width: 0; }
.dashboard-card strong { display: block; margin-top: 8px; font-size: 25px; }
.report-date { margin-bottom: 16px; font-size: 13px; }
.dashboard-breakdown { display: flex; flex-wrap: wrap; gap: 10px 25px; padding: 0; margin: 0 0 16px; list-style: none; }
.dashboard-heading { margin-bottom: 10px; }
.dashboard-heading h2 { font-size: 17px; }
.dashboard-heading a { color: var(--el-color-primary); font-size: 14px; }
.dashboard-pagination { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-top: 12px; }
</style>
