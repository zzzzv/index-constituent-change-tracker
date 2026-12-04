<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'

const route = useRoute()
const indexActive = computed(() => route.name === 'index')
const aboutActive = computed(() => route.name === 'about')
</script>

<template>
  <div class="flex min-h-screen flex-col">
    <header class="fixed inset-x-0 top-0 z-40 border-b border-line/70 bg-white/85 backdrop-blur-md">
      <div class="mx-auto flex h-14 max-w-[1320px] items-center gap-3 px-4 sm:px-6">
        <RouterLink to="/" class="flex shrink-0 items-center gap-2">
          <span
            class="grid h-7 w-7 place-items-center rounded-[9px] bg-gradient-to-br from-brand to-brand-deep text-white shadow-[0_8px_18px_-10px_rgba(43,108,246,1)]"
          >
            <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M2.5 13.5V8.5M6.5 13.5V3.5M10.5 13.5V6.5M14 13.5V1.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
            </svg>
          </span>
          <span class="text-[15px] font-semibold tracking-tight">
            恒指<span class="text-brand">调整</span>研究
          </span>
        </RouterLink>

        <span class="hidden h-4 w-px bg-line sm:block" />

        <nav class="ml-auto flex items-center gap-0.5 sm:ml-0">
          <RouterLink
            to="/"
            class="rounded-full px-3 py-1.5 text-[13px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand"
            :class="{ 'bg-brand-soft text-brand': route.name === 'home' }"
          >
            指数概览
          </RouterLink>
          <RouterLink
            to="/index/HSI"
            class="rounded-full px-3 py-1.5 text-[13px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand"
            :class="{ 'bg-brand-soft text-brand': indexActive }"
          >
            调整分析
          </RouterLink>
          <RouterLink
            to="/about"
            class="rounded-full px-3 py-1.5 text-[13px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand"
            :class="{ 'bg-brand-soft text-brand': aboutActive }"
          >
            口径说明
          </RouterLink>
        </nav>
      </div>
    </header>

    <main class="mx-auto w-full max-w-[1320px] flex-1 px-4 pb-16 pt-20 sm:px-6">
      <RouterView v-slot="{ Component }">
        <component :is="Component" :key="route.fullPath" />
      </RouterView>
    </main>

    <footer class="border-t border-line/70 bg-white/60">
      <div
        class="mx-auto flex max-w-[1320px] flex-col gap-1 px-4 py-5 text-[12px] text-ink-mute sm:flex-row sm:items-center sm:justify-between sm:px-6"
      >
        <span>数据：恒生指数公司公告 · 东方财富公开行情。仅供研究，不构成投资建议。</span>
        <span>价格指数口径 · 不含股息 · 拆股修正</span>
      </div>
    </footer>
  </div>
</template>
