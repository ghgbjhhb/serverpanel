(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const result = (state, payload) => {
    const el = document.createElement("pre");
    el.id = "e2e-result";
    el.textContent = state + " " + JSON.stringify(payload);
    document.body.appendChild(el);
  };
  try {
    let ready = false;
    for (let i = 0; i < 130; i++) {
      const text = document.querySelector(".hourly-card")?.textContent ?? "";
      const charts = document.querySelectorAll(".performance-chart canvas, .hourly-chart canvas");
      ready = text.includes("接收 RX") && text.includes("发送 TX") &&
        text.includes("有采样的小时") && charts.length >= 2 &&
        Array.from(charts).every(c => c.width > 0 && c.height > 0);
      if (ready) break;
      await pause(100);
    }
    if (!ready) throw Error("Hourly chart never rendered with genuine RX/TX series; " +
      (document.querySelector(".hourly-card")?.textContent ?? "missing hourly card").slice(0, 250));
    const overview = document.querySelector(".detail-intro")?.textContent || "";
    if (!overview.includes("运行正常") || !overview.includes("运行概览")) throw Error("Modern overview missing");
    const hourly = document.querySelector(".hourly-card")?.textContent || "";
    if (!hourly.includes("23") || !hourly.includes("/ 24")) throw Error("Missing hours not handled");
    const legend = document.querySelector(".trend-legend")?.textContent || "";
    if (!legend.includes("CPU 使用率") || !legend.includes("内存占用"))
      throw Error("Chart legend labels not visible in DOM: " + legend);
    const counter = await (await fetch("/audit-count")).json();
    if (counter.writes) throw Error("Display performed write requests");
    result("PASS", {
      canvasCount: document.querySelectorAll(".performance-chart canvas, .hourly-chart canvas").length,
      legendLabels: legend.trim().replace(/\s+/g, " "),
      hourCoverage: 23,
      writes: counter.writes
    });
  } catch (err) { result("FAIL", { error: String(err) }); }
})();
