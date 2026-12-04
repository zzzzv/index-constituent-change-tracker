<script setup lang="ts">
import { computed, ref } from 'vue'

const props = defineProps<{ warnings: string[] }>()
const expanded = ref(false)

const visible = computed(() =>
  expanded.value ? props.warnings : props.warnings.slice(0, 3),
)
</script>

<template>
  <div
    v-if="warnings.length"
    class="rounded-card border border-warn/30 bg-warn/[0.07] px-4 py-3 text-[12.5px] text-[#8a5a05]"
  >
    <div class="flex items-start gap-2">
      <svg class="mt-0.5 shrink-0" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path d="M8 1.75 15 14H1L8 1.75Z" stroke="#B45309" stroke-width="1.4" stroke-linejoin="round" />
        <path d="M8 6v3.6M8 11.7v.6" stroke="#B45309" stroke-width="1.5" stroke-linecap="round" />
      </svg>
      <div class="min-w-0 flex-1">
        <p class="font-semibold">数据提示（{{ warnings.length }}）</p>
        <ul class="mt-1 space-y-0.5">
          <li v-for="message in visible" :key="message" class="break-words leading-relaxed">
            · {{ message }}
          </li>
        </ul>
        <button
          v-if="warnings.length > 3"
          type="button"
          class="mt-1 text-[12px] font-medium text-[#8a5a05] underline decoration-dotted underline-offset-2"
          @click="expanded = !expanded"
        >
          {{ expanded ? '收起' : `展开其余 ${warnings.length - 3} 条` }}
        </button>
      </div>
    </div>
  </div>
</template>
