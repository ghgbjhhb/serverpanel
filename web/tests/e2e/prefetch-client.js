(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, details) => {
    const element = document.createElement("pre");
    element.id = "e2e-result";
    element.textContent = status + " " + JSON.stringify(details);
    document.body.appendChild(element);
  };
  const longTasks = [];
  let observer;
  try {
    if (PerformanceObserver.supportedEntryTypes.includes("longtask")) {
      observer = new PerformanceObserver(list => {
        longTasks.push(...list.getEntries().map(item => item.duration));
      });
      observer.observe({ entryTypes: ["longtask"] });
    }
    let nav;
    for (let i = 0; i < 100; i++) {
      nav = document.querySelector('.side button[title="服务器"]');
      if (nav && document.querySelector(".server-grid")) break;
      await pause(50);
    }
    if (!nav) throw Error("sidebar server navigation not mounted");
    const before = performance.getEntriesByType("resource")
      .filter(e => /\/assets\/Servers-[^/]+\.js/.test(e.name));
    if (before.length) throw Error("Servers chunk was eagerly downloaded before intent");
    nav.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
    let prefetched = false;
    for (let i = 0; i < 110; i++) {
      prefetched = performance.getEntriesByType("resource")
        .some(e => /\/assets\/Servers-[^/]+\.js/.test(e.name));
      if (prefetched) break;
      await pause(80);
    }
    if (!prefetched) throw Error("hover did not preload the Servers route chunk");
    const started = performance.now();
    nav.click();
    let hasRows = false;
    for (let i = 0; i < 150; i++) {
      hasRows = document.querySelectorAll(".el-table__body .el-table__row").length >= 3;
      if (hasRows) break;
      await pause(40);
    }
    if (!hasRows || location.pathname !== "/servers") throw Error("prefetched route failed to navigate/render");
    const navigationMs = Math.round(performance.now() - started);
    const calls = await (await fetch("/audit-count")).json();
    if (calls.writes) throw Error("prefetch initiated a write");
    finish("PASS", {
      chunkPrefetched: prefetched,
      navigationMs,
      longTasks: longTasks.length,
      maxLongTaskMs: Math.round(Math.max(0, ...longTasks)),
      writes: calls.writes
    });
  } catch (e) { finish("FAIL", { error: String(e) }); }
  finally { observer?.disconnect(); }
})();
