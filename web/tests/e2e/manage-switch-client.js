(async () => {
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, result) => {
    const el = document.createElement("pre");
    el.id = "e2e-result";
    el.textContent = status + " " + JSON.stringify(result);
    document.body.append(el);
  };
  const until = async (pred, name, max = 5000) => {
    const start = Date.now();
    while (Date.now() - start < max) {
      if (pred()) return;
      await sleep(60);
    }
    throw Error("Timed out waiting for " + name);
  };
  try {
    await until(() => document.querySelector(".danger-card button") &&
      document.querySelector(".server-title")?.textContent?.includes("模拟节点 1"), "server management");
    const actions = [...document.querySelectorAll(".danger-card button")];
    const deleteButton = actions.find(b => b.textContent.includes("移除"));
    if (!deleteButton) throw Error("Missing dangerous delete button");
    const baseline = (await (await fetch("/audit-count")).json()).writes;
    deleteButton.click();
    await until(() => document.querySelector(".el-message-box")?.textContent?.includes("删除服务器"), "confirm modal");

    // Route changes while a global Element Plus confirmation dialog remains.
    history.pushState({}, "", "/servers/mock-2/manage?e2e=manage-switch");
    dispatchEvent(new PopStateEvent("popstate", { state: {} }));
    await until(() => document.querySelector(".server-title")?.textContent?.includes("模拟节点 3"),
      "new host route");

    const modal = document.querySelector(".el-message-box");
    if (modal) {
      const approve = [...modal.querySelectorAll("button")].find(b => b.textContent.includes("删除"));
      if (approve) approve.click();
    }
    await sleep(320);
    const { writes } = await (await fetch("/audit-count")).json();
    const delta = writes - baseline;
    if (delta !== 0) throw Error("Server delete was sent to wrong host after route switch (" + delta + ")");
    finish("PASS", { crossHostDeleteCanceled: true, writes: delta });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
