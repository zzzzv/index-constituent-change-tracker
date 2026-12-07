/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** 数据集根地址；留空表示读同目录下的 data/。 */
  readonly VITE_DATA_BASE?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}

declare module '*.vue' {
  import type { DefineComponent } from 'vue'

  const component: DefineComponent<Record<string, unknown>, Record<string, unknown>, unknown>
  export default component
}
