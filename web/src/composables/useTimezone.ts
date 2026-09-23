// 全局显示时区：单例 ref + localStorage，App 启动同步一次，设置页保存时更新。
// format.ts 的 fmtTime/fmtAxis 读同一份 localStorage，全站时间展示自动跟随时区。
import { ref } from "vue";
import { api } from "../api";
import { DEFAULT_TIMEZONE, getTimezone, setTimezone } from "../utils/format";

export const COMMON_TIMEZONES = [
  "Asia/Shanghai", "Asia/Hong_Kong", "Asia/Taipei", "Asia/Singapore", "Asia/Tokyo",
  "Asia/Seoul", "Asia/Dubai", "Europe/London", "Europe/Paris", "Europe/Berlin",
  "America/New_York", "America/Chicago", "America/Los_Angeles", "Australia/Sydney",
  "Pacific/Auckland", "UTC"
];

const timezone = ref(getTimezone());

/** 应用启动时同步后端设置（失败则沿用本地缓存/默认上海）。 */
export async function syncTimezone(): Promise<void> {
  try {
    const { data } = await api.get("/settings");
    const tz = (data?.timezone as string) || DEFAULT_TIMEZONE;
    setTimezone(tz);
    timezone.value = getTimezone();
  } catch { /* ignore：用缓存值 */ }
}

/** 设置页保存成功后调用，即时生效不刷新。 */
export function applyTimezone(tz: string): void {
  setTimezone(tz);
  timezone.value = getTimezone();
}

export function useTimezone() {
  return { timezone, syncTimezone, applyTimezone };
}
