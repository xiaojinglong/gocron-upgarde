<template>
  <el-dialog :model-value="Boolean(issue)" title="节点密钥（仅显示一次）"
    :close-on-click-modal="false" :close-on-press-escape="false" :show-close="false" destroy-on-close>
    <template v-if="issue">
      <p>请将密钥保存到仅节点账号可读的文件，不要写入任务、日志或版本库。</p>
      <p>在节点上设置 <code>GOCRON_NODE_ID={{ issue.id }}</code>，让 <code>GOCRON_NODE_KEY_FILE</code> 指向密钥文件，然后重启节点。</p>
      <el-input :model-value="issue.node_key" aria-label="节点密钥" readonly autocomplete="off" spellcheck="false" />
    </template>
    <template #footer>
      <el-button type="primary" @click="$emit('dismiss')">关闭并清除显示</el-button>
    </template>
  </el-dialog>
</template>

<script>
export default {
  props: {
    issue: {type: Object, default: null}
  },
  emits: ['dismiss']
}
</script>
