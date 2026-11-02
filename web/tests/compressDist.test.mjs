import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, readFile, writeFile, rm } from "node:fs/promises";
import path from "node:path";
import os from "node:os";
import { brotliDecompressSync, gunzipSync } from "node:zlib";
import { compressDist } from "../scripts/compress-dist.mjs";

test("build compression generates reversible Brotli/gzip assets without caching index.html", async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), "panel-assets-"));
  try {
    await mkdir(path.join(root, "assets"));
    const js = Buffer.from('console.log("server-panel");\n'.repeat(1000));
    await writeFile(path.join(root, "assets", "index-TestHASH42.js"), js);
    await writeFile(path.join(root, "index.html"), "<html>fresh entry</html>");
    const result = await compressDist(root);
    assert.equal(result.assets, 1);
    assert.deepEqual(brotliDecompressSync(await readFile(path.join(root, "assets", "index-TestHASH42.js.br"))), js);
    assert.deepEqual(gunzipSync(await readFile(path.join(root, "assets", "index-TestHASH42.js.gz"))), js);
    await assert.rejects(readFile(path.join(root, "index.html.br")), { code: "ENOENT" });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
