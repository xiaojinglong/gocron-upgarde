<template>
  <el-dialog :model-value="true" title="重新生成节点程序" width="min(520px, 92vw)"
    align-center append-to-body :close-on-click-modal="false"
    :close-on-press-escape="!busy" :show-close="!busy" @close="$emit('dismiss')">
    <strong class="target">#{{ node.id }} · {{ node.alias }} · {{ node.name }}:{{ node.port }}</strong>
    <p>将为这个普通节点生成新的单文件可执行程序。生成成功后节点切换为独立节点模式，旧程序无法读取新程序中的密钥。</p>
    <el-form label-position="top">
      <el-form-item label="Linux 平台">
        <el-select v-model="platform" aria-label="Linux 平台" :disabled="busy" style="width: 100%">
          <el-option v-for="(label, value) in linuxPlatforms" :key="value" :label="label" :value="value" />
        </el-select>
      </el-form-item>
      <el-form-item v-if="node.has_node_key && !node.has_pending_node_key_rotation" label="旧节点身份有效期">
        <el-radio-group v-model="minutes" :disabled="busy" aria-label="旧节点身份有效期">
          <el-radio value="60">宽限 60 分钟（推荐）</el-radio>
          <el-radio value="0">立即失效</el-radio>
        </el-radio-group>
        <p v-if="minutes === '60'">生成成功后，旧节点仍可接收任务 60 分钟。请在宽限期内下载新程序、停止旧节点、替换并启动新节点，验证后可提前结束过渡期。</p>
        <p v-else class="warning">生成成功后，旧节点身份立即失效。新程序启动前，节点无法接收任务。</p>
      </el-form-item>
    </el-form>
    <p v-if="node.has_pending_node_key_rotation" class="warning">此节点有未完成的旧轮换。生成成功后旧密钥和待轮换密钥立即失效，请停止旧程序后运行新文件。</p>
    <p v-else-if="!node.has_node_key">这是首次签发，无需等待宽限期，下载后可直接部署新程序。</p>
    <p>下载文件包含节点专用凭据，请勿公开分享或提交到版本库。不要同时运行两个节点版本。</p>
    <template #footer>
      <el-button :disabled="busy" @click="$emit('dismiss')">取消</el-button>
      <el-button type="primary" :loading="busy" @click="$emit('confirm', {platform, minutes})">确认生成并下载</el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { ref } from 'vue'
import { linuxPlatforms } from '../../utils/nodeDownload'

const props = defineProps({node: Object, busy: Boolean})
defineEmits(['dismiss', 'confirm'])
const platform = ref('linux-amd64')
const minutes = ref(props.node.has_node_key && !props.node.has_pending_node_key_rotation ? '60' : '0')
</script>

<style scoped>
.target { display: block; overflow-wrap: anywhere; margin-bottom: 10px; }
.warning { color: var(--el-color-danger-dark-2); }
</style>
