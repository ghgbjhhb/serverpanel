(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, data) => {
    const result = document.createElement("pre");
    result.id = "e2e-result";
    result.textContent = status + " " + JSON.stringify(data);
    document.body.appendChild(result);
  };
  try {
    let cards = [];
    for (let i = 0; i < 80; i++) {
      cards = [...document.querySelectorAll(".app-card")];
      if (cards.find(c => c.textContent.includes("Dozzle") && c.textContent.includes("安全升级"))) break;
      await pause(100);
    }
    const dozzle = cards.find(c => c.textContent.includes("Dozzle"));
    const redis = cards.find(c => c.textContent.includes("Redis 7"));
    if (!dozzle || !redis) throw Error("Catalog cards not rendered");
    const upgrade = [...dozzle.querySelectorAll("button")].find(b => b.textContent.includes("安全升级"));
    if (!upgrade) throw Error("Stateless app has no upgrade button");
    if (redis.textContent.includes("安全升级")) throw Error("Stateful database allows automatic upgrade");
    upgrade.click();
    for (let i = 0; i < 50 && !document.body.textContent.includes("确认无状态容器升级"); i++) await pause(100);
    if (!document.body.textContent.includes("确认无状态容器升级")) throw Error("Missing typed-name approval prompt");
    const counter = await (await fetch("/audit-count")).json();
    if (counter.writes) throw Error("Upgrade action occurred without approval");
    finish("PASS", { statelessUpgrade: true, databaseUpgrade: false, confirmation: true, writes: 0 });
  } catch (e) { finish("FAIL", { message: String(e) }); }
})();
