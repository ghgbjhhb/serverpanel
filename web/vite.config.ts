import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import { fileURLToPath, URL } from "node:url";
import Components from "unplugin-vue-components/vite";
import AutoImport from "unplugin-auto-import/vite";
import { ElementPlusResolver } from "unplugin-vue-components/resolvers";

// Dev proxy must match the local Master port (demo :18081, default :8080).
const MASTER = process.env.MASTER_URL || "http://127.0.0.1:18081";

export default defineConfig({
  plugins: [
    vue(),
    // Element Plus 按需引入：模板 el-* 自动注册，ElMessage 等 API 自动导入，
    // 使 element 包从 916KB 全量降为实际使用的组件。
    Components({ resolvers: [ElementPlusResolver()] }),
    AutoImport({
      resolvers: [ElementPlusResolver()],
      imports: ["vue", "vue-router"],
      dts: "src/auto-imports.d.ts"
    })
  ],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) }
  },
  build: {
    target: "es2020",
    sourcemap: false,
    rollupOptions: {
      output: {
        // element 不再强制单包：按需引入后各组件随页面分包，
        // 首屏只加载用到的 el-button/el-table 等，不再背 900KB 全量。
        manualChunks: {
          vue: ['vue', 'vue-router'],
          charts: ['echarts'],
          term: ['@xterm/xterm', '@xterm/addon-fit']
        },
        chunkFileNames: "assets/[name]-[hash].js",
        entryFileNames: "assets/[name]-[hash].js",
        assetFileNames: "assets/[name]-[hash].[ext]"
      },
    },
    chunkSizeWarningLimit: 600,
  },
  server: {
    host: "127.0.0.1",
    proxy: {
      "/api": MASTER,
      "/ws": { target: MASTER.replace(/^http/, "ws"), ws: true }
    }
  }
});
