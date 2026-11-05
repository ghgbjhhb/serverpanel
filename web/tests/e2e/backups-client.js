(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, data) => {
    const node = document.createElement("pre");
    node.id = "e2e-result";
    node.textContent = status + " " + JSON.stringify(data);
    document.body.append(node);
  };
  try {
    let rows = [];
    let warning = "";
    for (let i = 0; i < 140; i++) {
      rows = Array.from(document.querySelectorAll(".el-table__body .el-table__row"));
      warning = document.querySelector(".el-alert")?.textContent ?? "";
      if (rows.length === 2 && warning.includes("1 份不可用")) break;
      await pause(60);
    }
    if (rows.length !== 2) throw Error("Expected two backup rows, got " + rows.length);
    if (!warning.includes("1 份不可用")) throw Error("Missing-file warning not visible");
    const good = rows.find(r => r.textContent?.includes("backup-has-file.db"));
    const absent = rows.find(r => r.textContent?.includes("backup-imported-missing.db"));
    if (!good || !absent) throw Error("Backup record labels missing");
    if (!absent.textContent?.includes("文件缺失")) throw Error("Missing backup has no status label");
    if (!good.textContent?.includes("文件存在")) throw Error("Valid backup mislabeled");
    const missingButtons = Array.from(absent.querySelectorAll("button"));
    const validButtons = Array.from(good.querySelectorAll("button"));
    if (missingButtons.length < 3 || !missingButtons[0].disabled || !missingButtons[1].disabled)
      throw Error("Missing snapshot still downloadable or restorable");
    if (validButtons.length < 3 || validButtons[0].disabled || validButtons[1].disabled)
      throw Error("Valid snapshot actions unexpectedly disabled");
    const counts = await (await fetch("/audit-count")).json();
    if (counts.writes) throw Error("Listing snapshots performed writes");
    finish("PASS", { missingCount: 1, missingActionsDisabled: true, writes: counts.writes });
  } catch (e) { finish("FAIL", { error: String(e) }); }
})();
