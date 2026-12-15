<template>
  <main class="entry">
    <div class="entry-frame">
      <aside class="signal-panel" aria-label="GoCron 工作台">
        <div class="brand"><span class="brand-icon" aria-hidden="true">G</span><span>GoCron <small>控制台</small></span></div>
        <div class="signal-copy">
          <p class="caption"><span class="indicator" aria-hidden="true"></span> TASK CONTROL CENTER</p>
          <h2>任务调度<br>尽在掌控<span>。</span></h2>
          <p>集中管理定时任务、执行节点与运行记录。</p>
        </div>
        <svg class="signal-map" viewBox="0 0 440 140" fill="none" aria-hidden="true">
          <path d="M0 107h69l33-32h46l27 26h58l48-54h51l24 24h84M0 126h132l23-16h68m54 0h64l33-21h66" stroke="#56a8d9" stroke-opacity=".48"/>
          <path d="M0 22h440M0 49h440M0 76h440M0 103h440M22 0v140M77 0v140M132 0v140M187 0v140M242 0v140M297 0v140M352 0v140M407 0v140" stroke="#70b1d9" stroke-opacity=".12"/>
          <circle cx="102" cy="75" r="4" fill="#85e4f0"/><circle cx="281" cy="47" r="5" fill="#85e4f0"/><circle cx="356" cy="71" r="4" fill="#85e4f0"/>
        </svg>
        <p class="signal-footer">01 / SCHEDULER</p>
      </aside>
      <section class="entry-panel" aria-labelledby="login-heading">
        <div class="form-card">
          <p class="caption form-caption">SECURE SIGN IN</p>
          <h1 id="login-heading">用户登录</h1>
          <p class="form-intro">使用你的账号进入 GoCron 管理控制台。</p>
          <el-form ref="formRef" :model="form" :rules="rules" label-position="top" size="large" @submit.prevent="submit">
            <el-form-item label="用户名" prop="username">
              <el-input v-model.trim="form.username" autocomplete="username" placeholder="请输入用户名或邮箱" />
            </el-form-item>
            <el-form-item label="密码" prop="password">
              <el-input v-model.trim="form.password" autocomplete="current-password" type="password" placeholder="请输入密码" show-password />
            </el-form-item>
            <el-form-item label="数字验证码" prop="captchaCode">
              <div class="challenge">
                <el-input v-model.trim="form.captchaCode" inputmode="numeric" maxlength="6" autocomplete="off" placeholder="请输入验证码" />
                <button class="challenge-button" type="button" :disabled="captchaLoading || submitting" aria-label="刷新验证码" @click="refreshCaptcha">
                  <img v-if="captcha.image" :src="captcha.image" alt="数字验证码图片" />
                  <span v-else>{{ captchaLoading ? '正在加载' : '点击加载' }}</span>
                </button>
              </div>
            </el-form-item>
            <p class="challenge-hint">请输入图片中的 6 位数字，看不清可点击图片更换。</p>
            <p v-if="error" class="login-error" role="alert">{{ error }}</p>
            <el-button class="login-submit" type="primary" native-type="submit" :loading="submitting" :disabled="!captcha.id || captchaLoading">登录</el-button>
          </el-form>
        </div>
      </section>
    </div>
  </main>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useStore } from 'vuex'
import userService from '../../api/user'

const route = useRoute()
const router = useRouter()
const store = useStore()
const formRef = ref()
const form = reactive({ username: '', password: '', captchaCode: '' })
const captcha = ref({})
const captchaLoading = ref(false)
const submitting = ref(false)
const error = ref('')
const rules = {
  username: [{ required: true, message: '请输入用户名' }],
  password: [{ required: true, message: '请输入密码' }],
  captchaCode: [{ pattern: /^[0-9]{6}$/, required: true, message: '请输入 6 位数字验证码' }]
}

async function refreshCaptcha(preserveError = false) {
  if (captchaLoading.value) return
  captchaLoading.value = true
  captcha.value = {}
  form.captchaCode = ''
  formRef.value?.clearValidate('captchaCode')
  if (preserveError !== true) error.value = ''
  try {
    const challenge = await userService.captcha()
    if (!challenge?.id || !challenge.image?.startsWith('data:image/png;base64,')) throw new Error()
    captcha.value = challenge
  } catch {
    error.value = '验证码加载失败，请点击图片区域重试。'
  } finally {
    captchaLoading.value = false
  }
}

async function submit() {
  if (submitting.value || captchaLoading.value || !captcha.value.id) return
  submitting.value = true
  error.value = ''
  try {
    if (!(await formRef.value.validate().catch(() => false))) return
    const data = await userService.login({ username: form.username, password: form.password, captcha_id: captcha.value.id, captcha_code: form.captchaCode })
    store.commit('setUser', { token: data.token, uid: data.uid, username: data.username, isAdmin: data.is_admin })
    const redirect = route.query.redirect
    await router.push(typeof redirect === 'string' && /^\/(?!\/)/.test(redirect) ? redirect : '/')
  } catch (failure) {
    error.value = failure.response || failure.request ? '登录请求失败，请重试。' : (failure.message || '登录失败，请重试。')
    await refreshCaptcha(true)
  } finally {
    submitting.value = false
  }
}

onMounted(refreshCaptcha)
</script>

<style scoped>
.entry { min-height: 100dvh; display: grid; color: #17273a; }
.entry-frame { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
.signal-panel { display: flex; flex-direction: column; justify-content: space-between; min-width: 0; position: relative; isolation: isolate; overflow: hidden; padding: clamp(26px, 4vw, 52px); background: #101e35; color: #f2f7ff; }
.brand { display: flex; align-items: center; gap: 10px; font-size: 18px; font-weight: 700; }
.brand small { display: block; margin-top: 3px; color: #b9cbe1; font-size: 11px; font-weight: 500; }
.brand-icon { display: grid; width: 38px; height: 38px; place-items: center; border: 1px solid #78d8ec; border-radius: 9px; color: #a2edf4; }
.caption, .signal-footer { margin: 0; font: 650 11px/1.5 ui-monospace, Consolas, monospace; letter-spacing: .11em; color: #91dbed; }
.indicator { display: inline-block; width: 6px; height: 6px; margin-right: 5px; border-radius: 50%; background: #91dbed; }
.signal-copy { padding: 46px 0 76px; }
.signal-copy h2 { margin: 14px 0; font-size: clamp(32px, 4.4vw, 54px); line-height: 1.13; font-weight: 750; letter-spacing: -.04em; }
.signal-copy h2 span { color: #91dbed; }
.signal-copy > p:last-child { margin: 0; color: #c4d4e7; font-size: 14px; line-height: 1.65; }
.signal-map { position: absolute; bottom: 42px; right: 0; width: 100%; z-index: -1; }
.signal-footer { color: #a1b6d1; }
.entry-panel { background: #fff; display: grid; place-items: center; padding: clamp(24px, 5vw, 60px); }
.form-card { width: min(100%, 390px); }
.form-caption { color: #216b98; }
.form-card h1 { margin: 9px 0 8px; font-size: clamp(27px, 3.2vw, 34px); line-height: 1.22; font-weight: 750; }
.form-intro { margin: 0 0 24px; font-size: 14px; line-height: 1.65; color: #52647a; }
.challenge { display: grid; width: 100%; grid-template-columns: minmax(0, 1fr) minmax(100px, 132px); gap: 8px; }
.challenge-button { padding: 0; min-width: 0; height: 40px; border: 1px solid #c4d6ea; border-radius: 5px; overflow: hidden; background: #f2f8fe; color: #275275; cursor: pointer; }
.challenge-button img { display: block; width: 100%; height: 100%; object-fit: contain; }
.challenge-button:focus-visible { outline: 2px solid #216b98; outline-offset: 2px; }
.challenge-hint { margin: -4px 0 12px; color: #52647a; font-size: 12px; line-height: 1.5; }
.login-error { margin: 0 0 12px; color: #a5263c; font-size: 13px; }
.login-submit { width: 100%; min-height: 42px; margin-top: 2px; }
@media (max-width: 720px) {
  .entry-frame { grid-template-columns: minmax(0, 1fr); grid-template-rows: auto 1fr; }
  .signal-panel { padding: 21px 24px; }
  .signal-copy { padding: 19px 0 1px; }
  .signal-copy h2 { font-size: 28px; margin: 8px 0; }
  .signal-copy h2 br { display: none; }
  .signal-footer { display: none; }
  .signal-map { bottom: 0; opacity: .5; }
}
</style>
