(async () => {
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, detail) => {
    const node = document.createElement("pre");
    node.id = "e2e-result";
    node.textContent = status + " " + JSON.stringify(detail);
    document.body.append(node);
  };
  const visible = () => [...document.querySelectorAll(".files-table .el-table__body .el-table__row")]
    .map(row => row.textContent || "").join("|");
  const until = async (pred, name, timeout = 4000) => {
    const start = Date.now();
    while (Date.now() - start < timeout) {
      if (pred()) return;
      await sleep(60);
    }
    throw new Error("Timed out: " + name + " current rows: " + visible());
  };
  try {
    await until(() => document.querySelector(".quick-bar .qpill") && visible().includes("etc"), "file manager ready");
    const chips = [...document.querySelectorAll(".quick-bar .qpill")];
    const etc = chips.find(el => el.textContent.trim() === "/etc");
    const opt = chips.find(el => el.textContent.trim() === "/opt");
    if (!etc || !opt) throw new Error("Missing directory shortcuts");

    etc.click(); // Deliberately slow response.
    await sleep(100);
    opt.click(); // Fast response must win, even when /etc finishes later.
    await until(() => visible().includes("CURRENT_OPT_FILE"), "opt directory loaded");
    if (visible().includes("STALE_ETC_FILE")) throw new Error("Old directory result appeared first");
    await sleep(1750);
    const rows = visible();
    if (!rows.includes("CURRENT_OPT_FILE") || rows.includes("STALE_ETC_FILE")) {
      throw new Error("Late /etc response corrupted current /opt actions: " + rows);
    }
    const crumbs = document.querySelector(".file-manager-card .crumbs")?.textContent || "";
    if (!crumbs.includes("opt")) throw new Error("Current breadcrumb changed: " + crumbs);
    // A deletion confirmation opened for /opt must not act on /etc
    // after the user navigates while the modal is open.
    const targetRow = [...document.querySelectorAll(".files-table .el-table__body .el-table__row")]
      .find(row => row.textContent?.includes("CURRENT_OPT_FILE"));
    const deleteButton = [...(targetRow?.querySelectorAll("button") || [])]
      .find(button => button.textContent?.includes("删除"));
    if (!deleteButton) throw new Error("Missing delete action for test row");
    deleteButton.click();
    await until(() => document.querySelector(".el-message-box"), "delete confirmation shown");
    etc.click();
    const modal = document.querySelector(".el-message-box");
    const approve = [...(modal?.querySelectorAll("button") || [])]
      .find(button => button.textContent?.includes("删除"));
    if (!approve) throw new Error("Missing confirm-delete button");
    approve.click();
    await sleep(300);
    const count = await (await fetch("/audit-count")).json();
    if (count.writes) throw new Error("Navigating during delete confirmation performed a write");
    finish("PASS", { latestDirectory: "/opt", staleResponseIgnored: true,
      crossDirectoryDeleteBlocked: true, writes: count.writes });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
