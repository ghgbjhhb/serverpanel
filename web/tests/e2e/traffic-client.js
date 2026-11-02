(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, data) => {
    const result = document.createElement("pre");
    result.id = "e2e-result";
    result.textContent = status + " " + JSON.stringify(data);
    document.body.appendChild(result);
  };
  try {
    let canvas = null;
    for (let i = 0; i < 100; i++) {
      canvas = document.querySelector(".chart-card canvas");
      if (canvas && canvas.width > 0 && canvas.height > 0) break;
      await pause(100);
    }
    if (!canvas || !canvas.width || !canvas.height) throw Error("ECharts canvas did not render");
    if (!document.body.textContent.includes("模拟节点")) throw Error("Server name missing");
    const count = await (await fetch("/audit-count")).json();
    if (count.writes) throw Error("Unexpected write call in chart render");
    finish("PASS", { rendered: true, width: canvas.width, height: canvas.height, apiCalls: count.listCalls });
  } catch (error) { finish("FAIL", { error: String(error) }); }
})();
