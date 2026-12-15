<template>
  <el-dialog :model-value="true" :title="ending ? '提前结束宽限期' : '替换节点程序'"
    width="min(480px, 92vw)" align-center append-to-body :close-on-click-modal="false"
    :close-on-press-escape="!busy" :show-close="!busy" @close="$emit('dismiss')">
    <strong class="target">#{{ node.id }} · {{ node.alias }} · {{ linuxPlatforms[node.standalone_platform] }}</strong>
    <p v-if="ending">请确认新程序已启动并能正常接收任务。结束后，上一版节点身份立即失效，当前版本不受影响。此操作无法撤销。</p>
    <template v-else>
      <p v-if="reissue" class="warning">宽限期内不能再次延长。仅在下载丢失等需要补发时继续：生成成功后，当前和上一版节点身份都会立即失效，只有本次下载的程序可以接收任务。</p>
      <template v-else>
        <el-radio-group v-model="minutes" aria-label="旧节点身份有效期" :disabled="busy">
          <el-radio value="60">宽限 60 分钟（推荐）</el-radio>
          <el-radio value="0">立即失效</el-radio>
        </el-radio-group>
        <p v-if="minutes === '60'">生成成功后，旧程序仍可接收任务 60 分钟。请在宽限期内完成替换，验证新程序后可提前结束宽限期。</p>
        <p v-else class="warning">生成成功后，旧节点身份立即失效。新程序启动前，节点无法接收任务。</p>
      </template>
      <p>请在目标主机停止旧程序，用下载的新文件替换并重新启动。不要同时运行两个版本。</p>
    </template>
    <template #footer>
      <el-button :disabled="busy" @click="$emit('dismiss')">取消</el-button>
      <el-button :type="minutes === '60' && !ending ? 'primary' : 'danger'" :loading="busy" @click="$emit('confirm', minutes)">
        {{ ending ? '确认提前结束' : reissue ? '确认立即补发' : '确认替换并下载' }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { ref } from 'vue'
import { linuxPlatforms } from '../../utils/nodeDownload'

const props = defineProps({node: Object, ending: Boolean, reissue: Boolean, busy: Boolean})
defineEmits(['dismiss', 'confirm'])
const minutes = ref(props.reissue ? '0' : '60')
</script>

<style scoped>
.target { display: block; overflow-wrap: anywhere; margin-bottom: 10px; }
.warning { color: var(--el-color-danger-dark-2); }
</style>
