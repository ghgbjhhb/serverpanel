/**
 * Pre-compress content-hashed Vite assets for low-CPU serving by Master.
 * Only assets with meaningful savings get sidecars; index.html is excluded
 * because the SPA entry always needs revalidation across deployments.
 */
import { readdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { brotliCompressSync, constants, gzipSync } from "node:zlib";

const compressible = new Set([".js", ".css", ".svg", ".json", ".txt", ".html", ".wasm"]);

export async function compressDist(dist) {
  let assets = 0, bytesOriginal = 0, bytesBrotli = 0;
  async function walk(dir) {
    for (const file of await readdir(dir, { withFileTypes: true })) {
      const full = path.join(dir, file.name);
      if (file.isDirectory()) { await walk(full); continue; }
      if (!file.isFile() || !compressible.has(path.extname(file.name))) continue;
      if (!full.startsWith(path.join(dist, "assets") + path.sep)) continue;
      const content = await readFile(full);
      if (content.byteLength < 1024) continue;
      const br = brotliCompressSync(content, {
        params: { [constants.BROTLI_PARAM_QUALITY]: 8 }
      });
      const gz = gzipSync(content, { level: 9 });
      if (br.length < content.length * 0.9) await writeFile(full + ".br", br);
      if (gz.length < content.length * 0.9) await writeFile(full + ".gz", gz);
      assets++;
      bytesOriginal += content.length;
      bytesBrotli += br.length;
    }
  }
  await walk(dist);
  return { assets, bytesOriginal, bytesBrotli };
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const dist = path.resolve(process.argv[2] || "dist");
  const result = await compressDist(dist);
  console.log("precompressed assets:", result.assets,
    "original:", result.bytesOriginal, "brotli:", result.bytesBrotli,
    "reduction:", Math.round(100 * (1 - result.bytesBrotli / Math.max(1, result.bytesOriginal))) + "%");
}
