<template>
  <el-container>
    <el-main>
      <el-form ref="form" :model="form" :rules="formRules" :disabled="saving" label-width="100px" style="width: 500px;" @submit.prevent="submit">
        <el-form-item>
          <el-input v-model="form.id" type="hidden"></el-input>
        </el-form-item>
        <el-form-item label="节点名称" prop="alias">
          <el-input v-model="form.alias"></el-input>
        </el-form-item>
        <el-form-item label="主机名" prop="name">
          <el-input v-model="form.name" :disabled="standalone"></el-input>
        </el-form-item>
        <el-form-item label="端口" prop="port">
          <el-input v-model.number="form.port" :disabled="standalone"></el-input>
          <span v-if="standalone" class="download-hint">主机名和端口已写入可执行文件，无法在此修改。</span>
        </el-form-item>
        <el-form-item label="备注">
          <el-input
            type="textarea"
            :rows="5"
            width="100"
            v-model="form.remark">
          </el-input>
        </el-form-item>
        <el-form-item v-if="isCreate" label="安装方式">
          <el-select v-model="mode" aria-label="安装方式">
            <el-option label="单文件可执行程序" value="standalone" />
            <el-option label="ZIP 安装包（兼容）" value="zip" />
            <el-option label="手动配置（仅显示密钥）" value="manual" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="withDownload" label="Linux 平台">
          <el-select v-model="platform" aria-label="Linux 平台">
            <el-option v-for="(label, value) in linuxPlatforms" :key="value" :label="label" :value="value" />
          </el-select>
          <span class="download-hint">下载文件含有节点专用凭据，请勿分享或提交到版本库。<template v-if="mode === 'standalone'">在目标 Linux 主机上赋予文件执行权限（<code>chmod 700</code>），再以普通用户运行，无需额外配置文件。</template></span>
        </el-form-item>
        <el-form-item v-if="downloadError">
          <el-alert :title="downloadError" type="error" :closable="false" show-icon />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" native-type="submit" :loading="saving" :disabled="Boolean(issuedKey)">
            {{ submitLabel }}
          </el-button>
          <el-button :disabled="saving || Boolean(issuedKey)" @click="cancel">取消</el-button>
        </el-form-item>
      </el-form>
      <node-key-dialog :issue="issuedKey" @dismiss="dismissKey" />
    </el-main>
  </el-container>
</template>

<script>
import hostService from '../../api/host'
import { downloadNode, linuxPlatforms } from '../../utils/nodeDownload'
import NodeKeyDialog from './nodeKeyDialog.vue'

export default {
  name: 'edit',
  components: {NodeKeyDialog},
  data: function () {
    return {
      saving: false,
      issuedKey: null,
      mode: 'standalone',
      platform: 'linux-amd64',
      linuxPlatforms,
      standalone: false,
      downloadError: '',
      form: {
        id: '',
        name: '',
        port: 5921,
        alias: '',
        remark: ''
      },
      formRules: {
        name: [
          {required: true, message: '请输入主机名', trigger: 'blur'}
        ],
        port: [
          {required: true, message: '请输入端口', trigger: 'blur'},
          {type: 'number', message: '端口无效'}
        ],
        alias: [
          {required: true, message: '请输入节点名称', trigger: 'blur'}
        ]
      }
    }
  },
  computed: {
    isCreate () { return this.$route.name === 'host-create' },
    withDownload () { return this.isCreate && this.mode !== 'manual' },
    submitLabel () {
      if (!this.withDownload) return '保存'
      if (this.saving) return this.mode === 'zip' ? '正在生成 ZIP 安装包…' : '正在生成可执行文件…'
      return this.mode === 'zip' ? '保存并下载 ZIP 安装包' : '保存并下载可执行文件'
    }
  },
  created () {
    const id = this.$route.params.id
    if (!id) {
      return
    }
    hostService.detail(id, (data) => {
      if (!data) {
        this.$message.error('数据不存在')
        this.cancel()
        return
      }
      this.form.id = data.id
      this.form.name = data.name
      this.form.port = data.port
      this.form.alias = data.alias
      this.form.remark = data.remark
      this.standalone = Boolean(data.standalone_platform)
    })
  },
  methods: {
    submit () {
      this.$refs['form'].validate((valid) => {
        if (!valid) {
          return false
        }
        this.save()
      })
    },
    save () {
      if (this.saving || this.issuedKey) {
        return
      }
      this.downloadError = ''
      this.saving = true
      if (this.withDownload) {
        this.saveDownload()
        return
      }
      hostService.update(this.form, (data) => {
        if (data?.node_key) {
          this.issuedKey = data
        } else {
          this.$router.push('/host')
        }
      }).finally(() => {
        this.saving = false
      })
    },
    async saveDownload () {
      const platform = this.platform
      const zip = this.mode === 'zip'
      try {
        const result = await (zip ? hostService.createBundle(this.form, platform) : hostService.createStandalone(this.form, platform))
        if (result.blob) {
          downloadNode(result, platform, zip)
          this.$message.success('节点程序已保存并下载，可在「程序记录」中再次下载。')
          this.$router.push('/host')
        } else if (!result.redirected) {
          this.downloadError = result.error
        }
      } catch {
        this.downloadError = '未能下载节点文件。请先检查节点列表中是否已创建，再决定是否重试。'
      } finally {
        this.saving = false
      }
    },
    dismissKey () {
      this.issuedKey = null
      this.$router.push('/host')
    },
    cancel () {
      this.$router.push('/host')
    }
  }
}
</script>

<style scoped>
.download-hint { margin-top: 6px; color: #596780; line-height: 1.5; }
</style>
