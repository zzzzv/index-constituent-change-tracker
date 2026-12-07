import { fileURLToPath, URL } from 'node:url'

import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

// 部署在 GitHub Pages 的项目子路径下，也可能被 ict serve 挂在根路径。
// 用相对 base，配合 hash 路由与 document.baseURI 解析数据地址；
// 线上通过 VITE_DATA_BASE 指向 data-dist 分支的 raw 地址，数据更新不需要重建页面。
// 本地开发用 `ict build --out frontend/public/data` 生成的数据，随 public/ 拷贝进 dist。
export default defineConfig({
  base: './',
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 1200,
  },
  server: {
    host: '0.0.0.0',
    port: 5173,
  },
})
