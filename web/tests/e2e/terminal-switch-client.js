(async () => {
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const finish = (result, detail) => {
    const el = document.createElement("pre");
    el.id = "e2e-result";
    el.textContent = result + " " + JSON.stringify(detail);
    document.body.append(el);
  };
  const until = async (fn, label, limit = 6000) => {
    const start = Date.now();
    while (Date.now() - start < limit) {
      if (fn()) return;
      await sleep(70);
    }
    throw Error("timeout: " + label);
  };
  try {
    await until(() => document.querySelector(".qp-pill") &&
      window.__termSockets?.some(s => s.serverId === "mock-0"), "initial PTY");
    const first = [...document.querySelectorAll(".qp-pill")].find(el => el.textContent.trim() === "htop");
    if (!first) throw Error("missing htop shortcut");
    first.click(); // Waits for a delayed old-server reconnect.
    await sleep(90);
    // Navigate to another server while the first command awaits WebSocket OPEN.
    history.pushState({}, "", "/servers/mock-2/terminal?e2e=terminal-switch");
    dispatchEvent(new PopStateEvent("popstate", { state: {} }));
    await until(() => window.__termSockets.some(s => s.serverId === "mock-2" && s.readyState === 1),
      "new host websocket");
    await sleep(400);
    const stray = window.__termSends.filter(item => item.data.op === "input" && item.data.data.includes("htop"));
    if (stray.length) throw Error("shortcut leaked across hosts: " + JSON.stringify(stray));

    const second = [...document.querySelectorAll(".qp-pill")].find(el => el.textContent.trim() === "df -h");
    if (!second) throw Error("missing new-target shortcut");
    second.click();
    await until(() => window.__termSends.some(item => item.serverId === "mock-2" &&
      item.data.op === "input" && item.data.data.includes("df -h")), "correct new-target command");
    const wrong = window.__termSends.filter(item =>
      item.serverId !== "mock-2" && item.data.op === "input");
    if (wrong.length) throw Error("input delivered to old host: " + JSON.stringify(wrong));
    finish("PASS", { staleCommandCanceled: true, newTarget: "mock-2", wrongHostInputs: 0 });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
