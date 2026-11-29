// ECharts 实例复用：按需初始化 + ResizeObserver 自适应 + 卸载自动释放。
// 图表类型仍由调用方通过 echarts.use([...]) 按需注册（与 BandwidthTrend 一致）。
import { onUnmounted, type Ref } from "vue";
import "echarts/theme/v5";
import * as echarts from "echarts/core";

export function useECharts(elRef: Ref<HTMLElement | undefined>, theme = "v5") {
  let chart: echarts.ECharts | null = null;
  let observer: ResizeObserver | null = null;

  /** 首次调用时初始化；元素尚未挂载时返回 null，交由调用方下次重试。 */
  function ensure(): echarts.ECharts | null {
    if (chart) return chart;
    const el = elRef.value;
    if (!el) return null;
    chart = echarts.init(el, theme);
    // 单一 ResizeObserver 即可，无需再单独挂 window.resize。
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(() => chart?.resize());
      observer.observe(el);
    }
    return chart;
  }

  function setOption(opt: echarts.EChartsCoreOption, notMerge = true) {
    ensure()?.setOption(opt, notMerge);
  }

  function resize() {
    chart?.resize();
  }

  function dispose() {
    observer?.disconnect();
    observer = null;
    chart?.dispose();
    chart = null;
  }

  onUnmounted(dispose);

  return { ensure, setOption, resize, dispose };
}
