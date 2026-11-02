(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, details) => {
    const element = document.createElement("pre");
    element.id = "e2e-result";
    element.textContent = status + " " + JSON.stringify(details);
    document.body.appendChild(element);
  };
  const rows = () => Array.from(document.querySelectorAll(".el-table__body tbody tr.el-table__row"));
  const selected = () => document.querySelector(".batch-bar .batch-count")?.textContent || "";
  const changePage = async direction => {
    const button = document.querySelector(".el-pagination .btn-" + direction);
    if (!button || button.disabled) throw Error("Missing page navigation " + direction);
    button.click();
    await pause(250);
  };
  try {
    for (let i = 0; i < 120 && rows().length !== 50; i++) await pause(100);
    if (rows().length !== 50) throw Error("Expected only 50 visible rows, got " + rows().length);
    if (!document.querySelector(".server-pagination")?.textContent.includes("123")) throw Error("Total server count missing");
    const first = rows()[0].querySelector(".el-checkbox");
    if (!first) throw Error("Missing page one checkbox");
    first.click();
    await pause(150);
    if (!selected().includes("已选中 1")) throw Error("Page one selection lost");
    await changePage("next");
    if (rows().length !== 50 || !rows()[0].textContent.includes("模拟节点 51")) throw Error("Incorrect page two");
    const second = rows()[0].querySelector(".el-checkbox");
    if (!second) throw Error("Missing page two checkbox");
    second.click();
    await pause(200);
    if (!selected().includes("已选中 2")) throw Error("Cross-page selection was discarded: " + selected());
    await changePage("prev");
    if (!rows()[0].querySelector(".el-checkbox.is-checked")) throw Error("Page one checkbox not restored");
    if (!selected().includes("已选中 2")) throw Error("Returning to first page lost selections");
    const calls = await (await fetch("/audit-count")).json();
    if (calls.writes) throw Error("Unexpected API writes");
    finish("PASS", { total: 123, visibleRows: rows().length, selected: 2, writes: calls.writes });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
