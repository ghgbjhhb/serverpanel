(async () => {
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, value) => {
    const node = document.createElement("pre");
    node.id = "e2e-result";
    node.textContent = status + " " + JSON.stringify(value);
    document.body.append(node);
  };
  const until = async (predicate, what, maxMs = 4000) => {
    const start = Date.now();
    while (Date.now() - start < maxMs) {
      if (predicate()) return;
      await sleep(60);
    }
    throw Error("timeout " + what);
  };
  try {
    await until(() => document.querySelector(".file-manager-card input[type=file]") &&
      document.querySelector(".files-table .el-table__row"), "file manager");
    const input = [...document.querySelectorAll(".file-manager-card input[type=file]")]
      .find(el => !el.hasAttribute("webkitdirectory"));
    if (!input) throw Error("File upload input missing");
    const transfer = new DataTransfer();
    transfer.items.add(new File(["mock content"], "test-pending.txt", { type: "text/plain" }));
    input.files = transfer.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => document.querySelector(".upload-progress-widget")?.textContent?.includes("待确认"), "pending upload result");
    const widget = document.querySelector(".upload-progress-widget")?.textContent ?? "";
    if (widget.includes("成功上传全部")) throw Error("Pending upload falsely reported as completed");
    if (!widget.includes("待确认")) throw Error("202 pending did not display a pending status");
    if (!widget.includes("0/1") && !widget.includes("1/1")) throw Error("Upload count abnormal: " + widget);
    const counts = await (await fetch("/audit-count")).json();
    if (counts.writes !== 1) throw Error("Expected exactly one mocked file write, got " + counts.writes);
    finish("PASS", { pendingUploadNeverMarkedSuccess: true, mockWrites: counts.writes });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
