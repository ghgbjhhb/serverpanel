// 通用轮询：setInterval + 页面可见性暂停，卸载自动清理。
import { onUnmounted } from "vue";

export function usePolling(
  fn: () => void | Promise<unknown>,
  intervalMs: number,
  opts?: { immediate?: boolean; pauseWhenHidden?: boolean }
) {
  const immediate = opts?.immediate ?? true;
  const pauseWhenHidden = opts?.pauseWhenHidden ?? true;
  let timer = 0;

  function tick() {
    if (pauseWhenHidden && document.hidden) return;
    void fn();
  }

  function onVisible() {
    if (!document.hidden) tick();
  }

  function stop() {
    if (timer) {
      window.clearInterval(timer);
      timer = 0;
    }
    document.removeEventListener("visibilitychange", onVisible);
  }

  function start() {
    stop(); // 防止重复 start 产生多个 interval / 监听器
    if (immediate) tick();
    if (pauseWhenHidden) document.addEventListener("visibilitychange", onVisible);
    timer = window.setInterval(tick, intervalMs);
  }

  start();
  onUnmounted(stop);

  return { start, stop };
}
