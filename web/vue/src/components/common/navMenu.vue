<template>
  <header class="console-nav" v-cloak>
    <router-link class="console-nav-brand" to="/">
      <span class="console-mark" aria-hidden="true">G</span>
      <span>GoCron <small>管理控制台</small></span>
    </router-link>
    <el-menu
      class="console-nav-menu"
      aria-label="主导航"
      :ellipsis="false"
      :default-active="currentRoute"
      mode="horizontal"
      @select="navigate">
      <el-menu-item v-if="$store.getters.user.isAdmin && $router.hasRoute('dashboard')" index="/dashboard">仪表盘</el-menu-item>
      <el-menu-item index="/task">任务管理</el-menu-item>
      <el-menu-item index="/host">任务节点</el-menu-item>
      <el-menu-item v-if="$store.getters.user.isAdmin" index="/user">用户管理</el-menu-item>
      <el-menu-item v-if="$store.getters.user.isAdmin" index="/system">系统管理</el-menu-item>
      <el-sub-menu v-if="$store.getters.user.token" index="userStatus" class="user-menu">
        <template #title>{{ $store.getters.user.username }}</template>
        <el-menu-item index="/user/edit-my-password">修改密码</el-menu-item>
        <el-menu-item index="logout">退出</el-menu-item>
      </el-sub-menu>
    </el-menu>
  </header>
</template>

<script>

export default {
  name: 'app-nav-menu',
  data () {
    return {}
  },
  computed: {
    currentRoute () {
      const segments = this.$route.path.split('/')
      return `/${segments[1]}`
    }
  },
  methods: {
    navigate (index) {
      if (index === 'logout') {
        this.$store.commit('logout')
        this.$router.push('/user/login')
      } else {
        this.$router.push(index)
      }
    }
  }
}
</script>

<style scoped>
.console-nav { display: flex; align-items: center; gap: 28px; padding: 0 clamp(16px, 2.8vw, 44px); background: #fff; border-bottom: 1px solid var(--console-border); }
.console-nav-brand { display: flex; align-items: center; gap: 10px; text-decoration: none; color: #182336; font-size: 18px; font-weight: 760; line-height: 1.1; flex: none; }
.console-nav-brand small { display: block; color: #596780; font-size: 11px; letter-spacing: .06em; font-weight: 550; margin-top: 4px; }
.console-nav-menu { flex: 1; min-width: 0; border-bottom: 0; --el-menu-horizontal-height: 62px; }
.console-nav-menu > .el-menu-item { font-weight: 650; }
.user-menu { margin-left: auto; }
@media (max-width: 820px) {
  .console-nav { display: block; padding-top: 12px; }
  .console-nav-menu { flex-wrap: wrap; height: auto; --el-menu-horizontal-height: 46px; }
  .console-nav-menu > :deep(.el-menu-item), .console-nav-menu > :deep(.el-sub-menu .el-sub-menu__title) { padding-inline: 10px; }
}
</style>
