import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// Dev proxy must match the local Master port (demo :18081, default :8080).
const MASTER = process.env.MASTER_URL || "http://127.0.0.1:18081";

export default defineConfig({
  plugins: [vue()],
	build: {
		rollupOptions: {
			output: {
				manualChunks: {
					vue: ['vue', 'vue-router'],
					element: ['element-plus'],
					charts: ['echarts'],
					term: ['@xterm/xterm', '@xterm/addon-fit']
				},
			},
		},
		chunkSizeWarningLimit: 1200,
	},
  server: {
    proxy: {
      "/api": MASTER,
      "/ws": { target: MASTER.replace(/^http/, "ws"), ws: true }
    }
  }
});
