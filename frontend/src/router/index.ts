import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/',
      redirect: '/ai-chat',
    },
    {
      path: '/ai-chat',
      name: 'ai-chat',
      component: () => import('@/views/AiChat.vue'),
    },
    {
      path: '/settings',
      name: 'settings',
      component: () => import('@/views/AiConfig.vue'),
    },
    // 兼容旧链接
    {
      path: '/ai-config',
      redirect: '/settings',
    },
    {
      path: '/servers',
      name: 'servers',
      component: () => import('@/views/ServerManagement.vue'),
    },
    {
      path: '/mcp-servers',
      name: 'mcp-servers',
      component: () => import('@/views/McpServers.vue'),
    },
    {
      path: '/processes',
      name: 'processes',
      component: () => import('@/views/ProcessManagement.vue'),
    },
    {
      path: '/databases',
      name: 'databases',
      component: () => import('@/views/DatabaseManagement.vue'),
    },
    {
      path: '/skills',
      name: 'skills',
      component: () => import('@/views/SkillsManagement.vue'),
    },
    {
      path: '/logs',
      name: 'logs',
      component: () => import('@/views/LogManagement.vue'),
    },

    // 已移除的页面（项目浏览器 / 代码分析 / 分析任务）统一回首页，避免旧书签 404
    {
      path: '/scripts',
      redirect: '/ai-chat',
    },
    {
      path: '/code-analysis',
      redirect: '/ai-chat',
    },
    {
      path: '/analyze-tasks',
      redirect: '/ai-chat',
    },
    {
      path: '/:pathMatch(.*)*',
      redirect: '/ai-chat',
    },
  ],
})

export default router