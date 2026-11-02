(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const rows = () => [...document.querySelectorAll(".el-table__body tbody tr.el-table__row")];
  const finish = (result, details) => {
    const element = document.createElement("pre");
    element.id = "e2e-result";
    element.textContent = result + " " + JSON.stringify(details);
    document.body.appendChild(element);
  };
  try {
    for (let i = 0; i < 80 && rows().length < 3; i++) await pause(100);
    if (rows().length !== 3) throw Error("Expected three servers in real table");
    const table = document.querySelector(".server-table-card");
    if (!table) throw Error("Server table not found");
    const before = table.getBoundingClientRect().top;
    const selection = rows()[0].querySelector("label.el-checkbox, .el-checkbox__input, .el-checkbox");
    if (!selection) throw Error("Selection checkbox missing");
    selection.click();
    await pause(200);
    const after = table.getBoundingClientRect().top;
    if (Math.abs(after - before) > 2) throw Error("Table moved when selecting");
    if (!document.querySelector(".batch-bar")?.textContent.includes("已选中 1")) throw Error("Selection not recorded");
    await pause(16000);
    if (!document.querySelector(".batch-bar")?.textContent.includes("已选中 1")) throw Error("Selection lost after polling");
    const counter = await (await fetch("/audit-count")).json();
    if (counter.listCalls < 2) throw Error("Polling did not run: " + counter.listCalls);
    finish("PASS", { selected: 1, topBefore: before, topAfter: after, requests: counter.listCalls });
  } catch (e) { finish("FAIL", { message: String(e) }); }
})();
