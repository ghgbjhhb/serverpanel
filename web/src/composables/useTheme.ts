// 主题工具：light/dark 切换 + 持久化，供 App 顶栏与设置页复用。
import { ref } from "vue";

export type Theme = "light" | "dark";

// 隐私模式/禁用存储时 localStorage 读写都可能抛异常，统一安全兜底。
function safeGetItem(key: string): string {
  try { return localStorage.getItem(key) || ""; } catch { return ""; }
}
function safeSetItem(key: string, value: string) {
  try { localStorage.setItem(key, value); } catch { /* 存储不可用时仅内存切换 */ }
}

const theme = ref<Theme>((safeGetItem("theme") as Theme) || "light");

export function applyTheme() {
  const root = document.documentElement;
  root.dataset.theme = theme.value;
  // Element Plus 官方暗色 css-vars 依赖 html.dark，与 data-theme 同步维护。
  root.classList.toggle("dark", theme.value === "dark");
  safeSetItem("theme", theme.value);
}

export function toggleTheme() {
  theme.value = theme.value === "dark" ? "light" : "dark";
  applyTheme();
}

export function useTheme() {
  return { theme, applyTheme, toggleTheme };
}
