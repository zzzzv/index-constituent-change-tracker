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
          <span class="hidden text-[15px] font-semibold tracking-tight sm:inline">
            指数<span class="text-brand">调整</span>研究
          </span>
        </RouterLink>

        <span class="hidden h-4 w-px bg-line sm:block" />

        <nav class="ml-auto flex items-center gap-0.5 sm:ml-0">
          <RouterLink
            to="/"
            class="rounded-full px-2.5 py-1.5 text-[12.5px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand sm:px-3 sm:text-[13px]"
            :class="{ 'bg-brand-soft text-brand': route.name === 'home' }"
          >
            指数概览
          </RouterLink>
          <RouterLink
            to="/index/HSI"
            class="rounded-full px-2.5 py-1.5 text-[12.5px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand sm:px-3 sm:text-[13px]"
            :class="{ 'bg-brand-soft text-brand': indexActive }"
          >
            调整分析
          </RouterLink>
          <RouterLink
            to="/about"
            class="rounded-full px-2.5 py-1.5 text-[12.5px] font-medium text-ink-soft transition-colors hover:bg-brand-soft hover:text-brand sm:px-3 sm:text-[13px]"
            :class="{ 'bg-brand-soft text-brand': aboutActive }"
          >
            口径说明
          </RouterLink>
        </nav>

        <a
          href="https://github.com/zzzzv/index-constituent-change-tracker"
          target="_blank"
          rel="noreferrer"
          aria-label="GitHub 仓库"
          title="GitHub 仓库"
          class="ml-0.5 grid h-8 w-8 shrink-0 place-items-center rounded-full text-ink-mute transition-colors hover:bg-brand-soft hover:text-brand sm:ml-auto"
        >
          <svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <path
              d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0 0 16 8c0-4.42-3.58-8-8-8z"
            />
          </svg>
        </a>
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
        <span>数据：恒生指数公司 · 中证指数公司 · 东方财富 / 腾讯公开行情。仅供研究，不构成投资建议。</span>
        <span>价格指数口径 · 不含股息 · 拆股修正</span>
      </div>
    </footer>
  </div>
</template>
