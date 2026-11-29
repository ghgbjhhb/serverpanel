<template>
  <PageHead title="我的服务" desc="常用服务与网址快捷直达">
    <template #icon><Globe class="hicon" /></template>
    <template #actions>
      <el-input v-model="q" placeholder="搜索名称 / 网址 / 备注" clearable style="width:200px" :prefix-icon="Search" />
      <el-button @click="exportJson">导出 JSON</el-button>
      <el-button @click="pickImport">导入 JSON</el-button>
      <el-button type="primary" @click="openAdd">＋ 添加网址</el-button>
      <input ref="file" type="file" accept="application/json,.json" class="hidef" @change="onFile" />
    </template>
  </PageHead>
  <div v-if="view.length" class="grid">
    <div v-for="s in view" :key="s.id" class="scard" @click="go(s)">
      <div class="stop">
        <span class="favicon">{{ favicon(s.url) }}</span>
        <strong class="sname">{{ s.name }}</strong>
      </div>
      <div class="muted url">{{ hostOf(s.url) }}</div>
      <div v-if="s.note" class="muted note">{{ s.note }}</div>
      <div class="sops" @click.stop>
        <el-button link type="primary" size="small" @click="openEdit(s)">编辑</el-button>
        <el-dropdown trigger="click" @command="(cmd: string) => onCardAction(cmd, s)">
          <el-button link size="small">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item :disabled="idxOf(s) <= 0" command="up">上移</el-dropdown-item>
              <el-dropdown-item :disabled="idxOf(s) >= sites.length - 1" command="down">下移</el-dropdown-item>
              <el-dropdown-item :disabled="idxOf(s) === 0" command="top">置顶</el-dropdown-item>
              <el-dropdown-item command="remove" divided>删除</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>
  </div>
  <div v-else class="card"><el-empty :description="sites.length ? '没有匹配的网址' : '暂无收藏网址，点击右上角添加'" /></div>
  <el-dialog v-model="show" :title="ed.id ? '编辑网址' : '添加网址'" width="440px">
    <el-form :model="ed" label-width="52px">
      <el-form-item label="名称" required><el-input v-model="ed.name" maxlength="30" show-word-limit placeholder="如：探针" /></el-form-item>
      <el-form-item label="网址" required><el-input v-model="ed.url" maxlength="200" placeholder="如：https://status.example.com" /></el-form-item>
      <el-form-item label="备注"><el-input v-model="ed.note" maxlength="60" placeholder="可选，一句话说明" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="show = false">取消</el-button>
      <el-button type="primary" @click="save">保存</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { Globe, Search, ArrowDown } from "lucide-vue-next";
import PageHead from "../components/PageHead.vue";
// 网址导航：本机 localStorage，与终端常用命令同策略（免后端、即改即用）。
// 导入/导出 JSON 解决换浏览器/清缓存后收藏丢失的痛点。
interface Site { id: string; name: string; url: string; note: string }
const SITE_KEY = "my-sites";
function loadSites(): Site[] {
  try {
    const arr = JSON.parse(localStorage.getItem(SITE_KEY) || "[]") as Site[];
    return Array.isArray(arr) ? arr.filter((s) => s && s.url) : [];
  } catch { return []; }
}
const sites = ref<Site[]>(loadSites());
function persist() {
  try { localStorage.setItem(SITE_KEY, JSON.stringify(sites.value)); }
  catch { ElMessage.error("本地存储写入失败（可能被浏览器禁用或空间已满），修改不会被保存"); }
}
// 网址归一化：缺协议默认 https；只允许 http(s)，防 javascript: 注入。
function normUrl(u: string): string {
  const t = u.trim();
  if (/^https?:\/\//i.test(t)) return t;
  return "https://" + t;
}
function hostOf(u: string): string {
  try { return new URL(normUrl(u)).host; } catch { return u; }
}
// 首字头像：取名称首字，无需外链 favicon（内网地址多，外链图标常 404）。
function favicon(u: string): string {
  const s = sites.value.find((x) => x.url === u);
  return (s?.name || hostOf(u)).trim().slice(0, 1).toUpperCase() || "S";
}
function go(s: Site) {
  const url = normUrl(s.url);
  try {
    const u = new URL(url);
    if (u.protocol !== "http:" && u.protocol !== "https:") { ElMessage.warning("只支持 http(s) 网址"); return; }
  } catch { ElMessage.warning("网址格式不对"); return; }
  window.open(url, "_blank", "noopener");
}
// 顶部搜索：按名称/网址/备注过滤（不区分大小写），只影响展示不动数据。
const q = ref("");
const view = computed<Site[]>(() => {
  const k = q.value.trim().toLowerCase();
  if (!k) return sites.value;
  return sites.value.filter((s) => [s.name, s.url, s.note].some((v) => (v || "").toLowerCase().includes(k)));
});
function idxOf(s: Site) { return sites.value.findIndex((x) => x.id === s.id); }
// 卡片「更多」菜单统一分发。
function onCardAction(cmd: string, s: Site) {
  if (cmd === "up") move(s, -1);
  else if (cmd === "down") move(s, 1);
  else if (cmd === "top") top(s);
  else if (cmd === "remove") void remove(s);
}
// 排序：置顶/上移/下移直接改数组顺序并落盘。
function top(s: Site) { const i = idxOf(s); if (i > 0) { sites.value.splice(i, 1); sites.value.unshift(s); persist(); } }
function move(s: Site, d: number) {
  const i = idxOf(s); const j = i + d;
  if (i < 0 || j < 0 || j >= sites.value.length) return;
  [sites.value[i], sites.value[j]] = [sites.value[j], sites.value[i]];
  persist();
}
// 导出全部收藏（含搜索框无关的完整数据），文件名带日期。
function exportJson() {
  if (!sites.value.length) { ElMessage.warning("还没有收藏可导出"); return; }
  const blob = new Blob([JSON.stringify(sites.value, null, 2)], { type: "application/json" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `my-sites-${new Date().toISOString().slice(0, 10)}.json`;
  a.click();
  URL.revokeObjectURL(a.href);
  ElMessage.success(`已导出 ${sites.value.length} 条网址收藏`);
}
// 导入：解析 JSON 数组，字段校验 + 归一化，按 id 合并去重（同名同网址也算重复）。
const file = ref<HTMLInputElement>();
function pickImport() { file.value?.click(); }
function isValidUrl(u: unknown): u is string {
  if (typeof u !== "string" || !u.trim()) return false;
  try {
    const p = new URL(normUrl(u)).protocol;
    return p === "http:" || p === "https:";
  } catch { return false; }
}
function normSite(o: unknown): Site | null {
  if (!o || typeof o !== "object") return null;
  const r = o as Record<string, unknown>;
  const name = typeof r.name === "string" ? r.name.trim().slice(0, 30) : "";
  if (!isValidUrl(r.url)) return null;
  return {
    id: typeof r.id === "string" && r.id ? r.id : "w" + Date.now() + Math.random().toString(36).slice(2, 6),
    name: name || hostOf(r.url as string),
    url: normUrl(r.url as string),
    note: typeof r.note === "string" ? r.note.trim().slice(0, 60) : "",
  };
}
async function onFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const f = input.files?.[0];
  input.value = ""; // 允许连续导入同一文件
  if (!f) return;
  let raw: unknown;
  try { raw = JSON.parse(await f.text()); }
  catch { ElMessage.error("文件不是合法 JSON"); return; }
  const arr: unknown[] | null = Array.isArray(raw) ? raw : (raw && typeof raw === "object" && Array.isArray((raw as Record<string, unknown>).sites) ? (raw as { sites: unknown[] }).sites : null);
  if (!arr) { ElMessage.error("JSON 需要是网址数组（或 { sites: [...] }）"); return; }
  const incoming = arr.map(normSite).filter((s): s is Site => !!s);
  if (!incoming.length) { ElMessage.error("没有可导入的网址（需含 name/url 字段）"); return; }
  // 合并去重：以 (name, url) 为业务键，已有的跳过，新条目按导入顺序追加。
  const key = (s: Site) => `${s.name}|${s.url}`.toLowerCase();
  const exist = new Set(sites.value.map(key));
  const add = incoming.filter((s) => !exist.has(key(s)));
  if (!add.length) { ElMessage.warning(`导入 ${incoming.length} 条全部重复，未新增`); return; }
  sites.value = [...sites.value, ...add];
  persist();
  ElMessage.success(`导入完成：新增 ${add.length} 条，去重跳过 ${incoming.length - add.length} 条`);
}
const show = ref(false);
const ed = ref<Site>({ id: "", name: "", url: "", note: "" });
function openAdd() { ed.value = { id: "", name: "", url: "", note: "" }; show.value = true; }
function openEdit(s: Site) { ed.value = { ...s }; show.value = true; }
function save() {
  const name = ed.value.name.trim();
  const url = ed.value.url.trim();
  if (!name || !url) { ElMessage.warning("名称和网址都要填"); return; }
  try {
    const u = new URL(normUrl(url));
    if (u.protocol !== "http:" && u.protocol !== "https:") throw new Error("bad");
  } catch { ElMessage.warning("网址格式不对"); return; }
  if (ed.value.id) {
    const i = sites.value.findIndex((s) => s.id === ed.value.id);
    if (i >= 0) sites.value[i] = { ...ed.value, name, url, note: ed.value.note.trim() };
  } else {
    sites.value.push({ id: "w" + Date.now(), name, url, note: ed.value.note.trim() });
  }
  persist(); show.value = false;
}
async function remove(s: Site) {
  try {
    await ElMessageBox.confirm(`删除导航「${s.name}」？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  sites.value = sites.value.filter((x) => x.id !== s.id);
  persist();
}
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: 14px; }
.scard { background: var(--surface); border: 1px solid var(--card-border); box-shadow: var(--card-shadow); border-radius: 12px; padding: 18px 20px; cursor: pointer; transition: all .2s ease; }
.scard:hover { border-color: var(--brand); transform: translateY(-2px); box-shadow: var(--card-shadow-hover); }
.stop { display: flex; align-items: center; gap: 10px; }
.favicon { width: 28px; height: 28px; border-radius: 8px; background: var(--brand-bg); color: var(--brand); font-weight: 600; display: flex; align-items: center; justify-content: center; font-size: 14px; flex-shrink: 0; }
.sname { font-size: 15px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.url { font-size: 12px; margin: 8px 0 2px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--ink-3); }
.note { font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--ink-2); }
.sops { display: flex; gap: 2px; margin-top: 10px; flex-wrap: wrap; }
@media (max-width: 1100px) { .grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 700px) { .grid { grid-template-columns: 1fr; } }
</style>
