<template>
  <PageHead title="我的服务" desc="常用服务与网址快捷直达">
    <template #icon><Globe class="hicon" /></template>
    <template #actions><el-button type="primary" @click="openAdd">＋ 添加网址</el-button></template>
  </PageHead>
  <div v-if="sites.length" class="grid">
    <div v-for="s in sites" :key="s.id" class="scard" @click="go(s)">
      <div class="stop">
        <span class="favicon">{{ favicon(s.url) }}</span>
        <strong class="sname">{{ s.name }}</strong>
      </div>
      <div class="muted url">{{ hostOf(s.url) }}</div>
      <div v-if="s.note" class="muted note">{{ s.note }}</div>
      <div class="sops" @click.stop>
        <el-button link type="primary" size="small" @click="go(s)">打开</el-button>
        <el-button link size="small" @click="openEdit(s)">编辑</el-button>
        <el-button link type="danger" size="small" @click="remove(s)">删除</el-button>
      </div>
    </div>
  </div>
  <div v-else class="card"><el-empty description="暂无收藏网址，点击右上角添加" /></div>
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
import { ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { Globe } from "lucide-vue-next";
import PageHead from "../components/PageHead.vue";
// 网址导航：本机 localStorage，与终端常用命令同策略（免后端、即改即用）。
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
  try { localStorage.setItem(SITE_KEY, JSON.stringify(sites.value)); } catch { /* ignore */ }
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
.favicon { width: 34px; height: 34px; border-radius: 9px; background: var(--brand-bg); color: var(--brand); font-weight: 700; display: flex; align-items: center; justify-content: center; font-size: 15px; flex-shrink: 0; }
.sname { font-size: 15px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.url { font-size: 12px; margin: 8px 0 2px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--ink-3); }
.note { font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--ink-2); }
.sops { display: flex; gap: 2px; margin-top: 10px; }
@media (max-width: 1100px) { .grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 700px) { .grid { grid-template-columns: 1fr; } }
</style>
