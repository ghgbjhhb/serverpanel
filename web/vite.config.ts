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
        // 按模块 id 归类（而非按包名数组匹配），保证 echarts/core、echarts/charts
        // 与底层 zrender 都稳定落入同一个可缓存的 charts 异步 chunk，不打进入口。
        manualChunks(id: string) {
          if (!id.includes("node_modules")) return undefined;
          if (id.includes("node_modules/echarts") || id.includes("node_modules/zrender")) return "charts";
          if (id.includes("node_modules/vue/") || id.includes("node_modules/vue-router/") || id.includes("node_modules/@vue/")) return "vue";
          if (id.includes("node_modules/@xterm/")) return "term";
          return undefined;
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
