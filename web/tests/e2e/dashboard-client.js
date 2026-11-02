(async () => {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const finish = (status, details) => {
    const node = document.createElement("pre");
    node.id = "e2e-result";
    node.textContent = status + " " + JSON.stringify(details);
    document.body.appendChild(node);
  };
  let skeleton = false;
  const seesSkeleton = node => node.nodeType === 1 &&
    (node.matches?.(".skeleton-server") || node.querySelector?.(".skeleton-server"));
  const observer = new MutationObserver(records => {
    for (const record of records) {
      for (const added of record.addedNodes) {
        if (seesSkeleton(added)) skeleton = true;
      }
    }
  });
  observer.observe(document.body, { childList: true, subtree: true });
  try {
    let cards = 0;
    for (let i = 0; i < 170; i++) {
      cards = document.querySelectorAll(".server-grid .server-card:not(.skeleton-server)").length;
      if (cards >= 3) break;
      await pause(100);
    }
    if (cards !== 3) throw Error("Loaded cards never replaced skeleton");
    if (!skeleton) throw Error("Initial server list did not render skeleton before delayed response");
    if (document.querySelector(".skeleton-server")) throw Error("Skeleton remained after data loaded");
    const counter = await (await fetch("/audit-count")).json();
    if (counter.writes) throw Error("Unexpected API write");
    finish("PASS", { skeleton, loadedCards: cards, writes: counter.writes });
  } catch (e) { finish("FAIL", { error: String(e) }); }
  finally { observer.disconnect(); }
})();
