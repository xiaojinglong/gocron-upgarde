<template>
  <div class="console-shell" :class="{'console-login': isLogin}">
    <app-nav-menu v-if="!isLogin && $store.getters.user.token" />
    <main id="main-container" v-cloak>
      <header v-if="pageTitle" class="console-page-heading">
        <div class="console-eyebrow">GOCRON / {{ pageTitle[0] }}</div>
        <h1>{{ pageTitle[1] }}</h1>
      </header>
      <router-view/>
    </main>
  </div>
</template>

<script>
import installService from './api/install'
import appNavMenu from './components/common/navMenu.vue'

const titles = {
  install: ['初始化', '系统安装'],
  'task-list': ['任务管理', '定时任务'],
  'task-create': ['任务管理', '新增任务'],
  'task-edit': ['任务管理', '编辑任务'],
  'task-log': ['任务管理', '任务日志'],
  'host-list': ['运行资源', '任务节点'],
  'host-create': ['运行资源', '新增节点'],
  'host-edit': ['运行资源', '编辑节点'],
  'user-list': ['系统配置', '用户管理'],
  'user-create': ['系统配置', '新增用户'],
  'user-edit': ['系统配置', '编辑用户'],
  'user-edit-password': ['系统配置', '修改用户密码'],
  'user-edit-my-password': ['账户', '修改密码'],
  'system-notification-email': ['系统管理', '通知配置'],
  'system-notification-slack': ['系统管理', '通知配置'],
  'system-notification-webhook': ['系统管理', '通知配置'],
  'login-log': ['系统管理', '登录日志']
}

export default {
  name: 'App',
  computed: {
    isLogin () { return this.$route.name === 'user-login' },
    pageTitle () { return titles[this.$route.name] }
  },
  created () {
    installService.status((data) => {
      if (!data) {
        this.$router.push('/install')
      }
    })
  },
  components: {appNavMenu}
}
</script>
<style>
[v-cloak] { display: none !important; }
:root {
  --el-color-primary: #315be8;
  --el-color-primary-light-3: #5475eb;
  --el-color-primary-light-5: #8aa1f4;
  --el-color-primary-light-7: #bbc9fa;
  --el-color-primary-light-8: #d6dffd;
  --el-color-primary-light-9: #eef2ff;
  --el-color-primary-dark-2: #2145be;
  --el-text-color-primary: #182336;
  --el-text-color-regular: #465369;
  --console-border: #e4e9f2;
  --console-canvas: #f3f5f9;
}
body { margin: 0; font: 14px/1.5 system-ui, 'Microsoft YaHei', sans-serif; color: var(--el-text-color-primary); background: var(--console-canvas); }
.console-shell, .console-shell * { box-sizing: border-box; }
.console-shell { min-height: 100dvh; }
#main-container { padding: 24px clamp(16px, 2.8vw, 44px) 36px; }
.console-login #main-container { padding: 0; }
.console-mark { display: inline-grid; place-items: center; color: white; background: #315be8; border-radius: 9px; font: 800 17px/1 system-ui; width: 34px; height: 34px; flex: none; }
.console-page-heading { margin-bottom: 20px; }
.console-eyebrow { font-size: 12px; font-weight: 700; letter-spacing: .1em; color: #596780; }
.console-page-heading h1 { margin: 4px 0 0; font-size: clamp(23px, 2.2vw, 31px); font-weight: 760; }
#main-container > .el-container > .el-main { min-width: 0; padding: clamp(14px, 2vw, 26px); border: 1px solid var(--console-border); border-radius: 12px; background: #fff; box-shadow: 0 3px 16px #202d4910; }
#main-container > .el-container > .el-main > .el-form { max-width: 100%; }
.console-filters { background: #f7f9fc; border: 1px solid var(--console-border); padding: 15px 16px 0; border-radius: 9px; margin-bottom: 18px; }
.console-filters .el-form-item { margin-bottom: 14px; margin-right: 20px; }
.console-filters .el-select { width: 145px; }
.console-filters .el-input { width: clamp(130px, 12vw, 190px); }
#main-container .el-pagination { margin: 14px 0; flex-wrap: wrap; }
#main-container .el-table { border-radius: 8px; --el-table-header-bg-color: #f5f7fc; --el-table-header-text-color: #3c4a61; }
#main-container .el-table .el-table__cell { padding-block: 11px; }
#main-container .el-main > .el-row.is-justify-end { column-gap: 10px; }
#main-container .el-main > .el-row.is-justify-end > .el-col { flex: none; max-width: none; width: auto; }
#main-container .el-main > .el-row.is-justify-end > .el-col:empty { display: none; }
</style>
