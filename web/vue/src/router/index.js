import { createRouter, createWebHashHistory } from 'vue-router'
import store from '../store/index'
import NotFound from '../components/common/notFound.vue'

import TaskList from '../pages/task/list.vue'
import TaskEdit from '../pages/task/edit.vue'
import TaskLog from '../pages/taskLog/list.vue'

import HostList from '../pages/host/list.vue'
import HostEdit from '../pages/host/edit.vue'

import UserList from '../pages/user/list.vue'
import UserEdit from '../pages/user/edit.vue'
import UserLogin from '../pages/user/login.vue'
import UserEditPassword from '../pages/user/editPassword.vue'
import UserEditMyPassword from '../pages/user/editMyPassword.vue'

import NotificationEmail from '../pages/system/notification/email.vue'
import NotificationSlack from '../pages/system/notification/slack.vue'
import NotificationWebhook from '../pages/system/notification/webhook.vue'
import SystemLayout from '../pages/system/layout.vue'

import Install from '../pages/install/index.vue'
import LoginLog from '../pages/system/loginLog.vue'
import Dashboard from '../pages/system/dashboard.vue'

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    {
      path: '/:pathMatch(.*)*',
      component: NotFound,
      meta: {
        noLogin: true,
        noNeedAdmin: true
      }
    },
    {
      path: '/',
      name: 'home',
      // Immediately redirected by the guard, once the current role is known.
      component: { render: () => null }
    },
    {
      path: '/install',
      name: 'install',
      component: Install,
      meta: {
        noLogin: true,
        noNeedAdmin: true
      }
    },
    {
      path: '/task',
      name: 'task-list',
      component: TaskList,
      meta: {
        noNeedAdmin: true
      }
    },
    {
      path: '/task/create',
      name: 'task-create',
      component: TaskEdit
    },
    {
      path: '/task/edit/:id',
      name: 'task-edit',
      component: TaskEdit
    },
    {
      path: '/task/log',
      name: 'task-log',
      component: TaskLog,
      meta: {
        noNeedAdmin: true
      }
    },
    {
      path: '/host',
      name: 'host-list',
      component: HostList,
      meta: {
        noNeedAdmin: true
      }
    },
    {
      path: '/host/create',
      name: 'host-create',
      component: HostEdit
    },
    {
      path: '/host/edit/:id',
      name: 'host-edit',
      component: HostEdit
    },
    {
      path: '/user',
      name: 'user-list',
      component: UserList
    },
    {
      path: '/user/create',
      name: 'user-create',
      component: UserEdit
    },
    {
      path: '/user/edit/:id',
      name: 'user-edit',
      component: UserEdit
    },
    {
      path: '/user/login',
      name: 'user-login',
      component: UserLogin,
      meta: {
        noLogin: true
      }
    },
    {
      path: '/user/edit-password/:id',
      name: 'user-edit-password',
      component: UserEditPassword
    },
    {
      path: '/user/edit-my-password',
      name: 'user-edit-my-password',
      component: UserEditMyPassword,
      meta: {
        noNeedAdmin: true
      }
    },
    {
      path: '/system',
      component: SystemLayout,
      redirect: { name: 'system-notification-email' },
      children: [
        { path: 'notification/email', name: 'system-notification-email', component: NotificationEmail },
        { path: 'notification/slack', name: 'system-notification-slack', component: NotificationSlack },
        { path: 'notification/webhook', name: 'system-notification-webhook', component: NotificationWebhook },
        { path: 'login-log', name: 'login-log', component: LoginLog }
      ]
    },
    {
      path: '/dashboard',
      name: 'dashboard',
      component: Dashboard
    }
  ]
})

router.beforeEach((to) => {
  if (to.meta.noLogin) {
    return
  }
  const { token, isAdmin } = store.getters.user
  if (token) {
    if (to.name === 'home') {
      return { name: isAdmin ? 'dashboard' : 'task-list', query: to.query }
    }
    return isAdmin || to.meta.noNeedAdmin ? undefined : '/404.html'
  }

  return {
    path: '/user/login',
    query: to.name === 'home' && !Object.keys(to.query).length ? {} : {redirect: to.fullPath}
  }
})

export default router
