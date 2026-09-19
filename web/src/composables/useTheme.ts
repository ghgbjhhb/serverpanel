// 主题工具：light/dark 切换 + 持久化，供 App 顶栏与设置页复用。
import { ref } from "vue";

export type Theme = "light" | "dark";

const theme = ref<Theme>((localStorage.getItem("theme") as Theme) || "light");

export function applyTheme() {
  document.documentElement.dataset.theme = theme.value;
  localStorage.setItem("theme", theme.value);
}

export function toggleTheme() {
  theme.value = theme.value === "dark" ? "light" : "dark";
  applyTheme();
}

export function useTheme() {
  return { theme, applyTheme, toggleTheme };
}
