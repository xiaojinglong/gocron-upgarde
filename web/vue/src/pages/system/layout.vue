<template>
  <el-container>
    <el-main>
      <el-tabs class="system-tabs" :model-value="route.name" @tab-change="changeTab">
        <el-tab-pane v-for="tab in tabs" :key="tab.name" :label="tab.label" :name="tab.name" />
      </el-tabs>
      <pre v-if="route.name !== 'login-log'"><code style="color:darkgray">
      通知模板支持的变量

      TaskId 任务ID
      TaskName 任务名称
      Status 任务执行结果状态
      Result 任务执行输出
      </code></pre>
      <router-view />
    </el-main>
  </el-container>
</template>

<script setup>
import { useRoute, useRouter } from 'vue-router'

const route = useRoute()
const router = useRouter()
const tabs = [
  {name: 'system-notification-email', label: '邮件'},
  {name: 'system-notification-slack', label: 'Slack'},
  {name: 'system-notification-webhook', label: 'Webhook'},
  {name: 'login-log', label: '登录日志'}
]

function changeTab (name) {
  router.push({name})
}
</script>

<style scoped>
.system-tabs { --el-tabs-item-padding: clamp(9px, 2vw, 20px); }
.system-tabs :deep(.el-tabs__item) { padding-inline: var(--el-tabs-item-padding); }
</style>
