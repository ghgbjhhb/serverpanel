<template>
  <div>
    <StatusBanner v-if="s && s.status !== 'online'" level="error" title="机器离线" detail="上线后才能管理文件" />
    <template v-else-if="s">
      <div v-if="!filesCap" class="card">
        <el-alert type="info" :closable="false" show-icon title="该机 Agent 版本低于 0.5.0，暂不支持文件管理"
          description="在「管理」页升级 Agent 后可用。" />
      </div>
      <template v-else>
        <div class="card file-manager-card">
          <div class="toolbar">
            <el-breadcrumb separator="/" class="crumbs">
              <el-breadcrumb-item><a @click.prevent="goTo('/')">/</a></el-breadcrumb-item>
              <el-breadcrumb-item v-for="(seg, i) in segs" :key="i">
                <a @click.prevent="goTo(prefix(i))">{{ seg }}</a>
              </el-breadcrumb-item>
            </el-breadcrumb>
            <span class="grow"></span>
            <el-input v-model="searchQuery" placeholder="搜索当前目录..." clearable size="small" style="width:160px" />
            <el-button size="small" :disabled="!path || path === '/'" @click="goUp">上一级</el-button>
            <el-button size="small" @click="refresh">刷新</el-button>
            <el-button size="small" @click="promptMkdir">新建目录</el-button>
            <el-button size="small" @click="promptNewFile">新建文件</el-button>
            <el-upload :show-file-list="false" :auto-upload="false" :on-change="onUploadPick" accept="*">
              <el-button size="small" type="primary">上传</el-button>
            </el-upload>
          </div>

          <div class="quick-bar">
            <span class="quick-label">快捷:</span>
            <span v-for="q in quickLinks" :key="q" class="qpill" @click="goTo(q)">{{ q }}</span>
            <template v-if="customBookmarks.length">
              <span class="quick-label" style="margin-left:6px">收藏:</span>
              <span v-for="b in customBookmarks" :key="b" class="qpill bookmark" @click="goTo(b)">
                {{ b }}
                <button class="bdel" title="移除收藏" @click.stop="removeBookmark(b)">×</button>
              </span>
            </template>
            <button class="bookmark-add" @click="addBookmark">+ 收藏当前</button>
          </div>

          <el-table :data="displayRows" v-loading="loading" size="small" class="files-table" @row-dblclick="(r: any) => openRow(r)">
            <el-table-column label="名称" min-width="260">
              <template #default="{ row }">
                <a class="fname" @click.prevent="openRow(row)">
                  <Folder v-if="row.dir" class="ficon dir" /><FileText v-else class="ficon file" />
                  <span class="ftext">{{ row.name }}</span>
                </a>
              </template>
            </el-table-column>
            <el-table-column label="大小" width="110">
              <template #default="{ row }">{{ row.dir ? '—' : fmtBytes(row.size) }}</template>
            </el-table-column>
            <el-table-column label="修改时间" width="180">
              <template #default="{ row }"><span class="muted">{{ fmtTime(row.mod_time) }}</span></template>
            </el-table-column>
            <el-table-column label="操作" width="240" align="right">
              <template #default="{ row }">
                <el-button v-if="!row.dir" link type="primary" size="small" @click="edit(row)">编辑</el-button>
                <el-button v-if="!row.dir && isArchive(row.name)" link type="warning" size="small" :loading="extracting === row.name" @click="extractArchive(row)">解压</el-button>
                <el-button v-if="!row.dir" link size="small" @click="download(row)">下载</el-button>
                <el-button link size="small" @click="rename(row)">改名</el-button>
                <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !displayRows.length" :description="searchQuery ? '未找到匹配文件' : '空目录'" />
        </div>

        <el-dialog v-model="editorOpen" :title="`编辑 ${editName}`" width="72%" destroy-on-close>
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:8px">
            <span class="muted">{{ editPath }} · {{ editSize }} 字节 · 权限 {{ editMode }} · 上限 2MB</span>
            <span class="muted" style="font-size:12px">支持按 Tab 键插入空格</span>
          </div>
          <el-input ref="editorInputRef" v-model="editContent" type="textarea" :rows="22" class="mono" @keydown.tab.prevent="onEditorTab" />
          <template #footer>
            <div style="display:flex;justify-content:space-between;align-items:center;width:100%">
              <el-checkbox v-model="backupBeforeSave">保存前备份原文件（.bak）</el-checkbox>
              <div>
                <el-button @click="editorOpen = false">取消</el-button>
                <el-button type="primary" :loading="saving" @click="saveEdit">保存（原子替换）</el-button>
              </div>
            </div>
          </template>
        </el-dialog>
      </template>
    </template>
    <div v-else class="card"><el-empty description="加载中…" /></div>
  </div>
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { FileText, Folder } from "lucide-vue-next";
import { api, errMsg, fmtBytes, fmtTime } from "../api";
import StatusBanner from "../components/StatusBanner.vue";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
const route = useRoute();
const { server: s } = useServer(() => route.params.id as string);
const sid = () => route.params.id as string;
const filesCap = computed(() => !!s.value?.capabilities?.files);

interface FileEntry { name: string; size: number; dir: boolean; mode: string; mod_time: string; }
const path = ref("/");
const rows = ref<FileEntry[]>([]);
const loading = ref(false);
const searchQuery = ref("");
const quickLinks = ["/etc", "/etc/nginx", "/opt", "/var/log", "/root", "/home", "/usr/local"];

const BOOKMARK_KEY = "server-file-bookmarks";
function loadBookmarks(): string[] {
  try {
    const raw = localStorage.getItem(BOOKMARK_KEY);
    return raw ? JSON.parse(raw) : [];
  } catch { return []; }
}
const customBookmarks = ref<string[]>(loadBookmarks());
function saveBookmarks() {
  try {
    localStorage.setItem(BOOKMARK_KEY, JSON.stringify(customBookmarks.value));
  } catch { /* ignore */ }
}
function addBookmark() {
  const p = path.value || "/";
  if (!customBookmarks.value.includes(p) && !quickLinks.includes(p)) {
    customBookmarks.value.push(p);
    saveBookmarks();
    ElMessage.success(`已收藏路径：${p}`);
  } else {
    ElMessage.info("该路径已在快捷目录或收藏夹中");
  }
}
function removeBookmark(p: string) {
  customBookmarks.value = customBookmarks.value.filter(x => x !== p);
  saveBookmarks();
}

const displayRows = computed(() => {
  if (!searchQuery.value.trim()) return rows.value;
  const q = searchQuery.value.trim().toLowerCase();
  return rows.value.filter(r => r.name.toLowerCase().includes(q));
});

const segs = computed(() => path.value.split("/").filter(Boolean));
function prefix(i: number) { return "/" + segs.value.slice(0, i + 1).join("/"); }
function join(dir: string, name: string) { return (dir === "/" ? "" : dir) + "/" + name; }
function nameOf(p: string) { return p.split("/").filter(Boolean).pop() || ""; }

async function refresh() {
  loading.value = true;
  try {
    const { data } = await api.get(`/servers/${sid()}/files`, { params: { path: path.value } });
    rows.value = data.entries ?? [];
    if (data.truncated) ElMessage.warning("目录条目过多，仅显示前 2000 项");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "读取目录失败"));
    rows.value = []; // 读失败必须清掉旧行，否则编辑/删除会落到旧目录的文件上
  } finally { loading.value = false; }
}
function goTo(p: string) { path.value = p.endsWith("/") && p !== "/" ? p.slice(0, -1) : p; refresh(); }
function goUp() { goTo("/" + segs.value.slice(0, -1).join("/")); }
function openRow(row: FileEntry) {
  if (row.dir) goTo(join(path.value, row.name));
  else edit(row);
}

// 读/编辑
const editorOpen = ref(false);
const editPath = ref("");
const editName = ref("");
const editContent = ref("");
const editSize = ref(0);
const editMode = ref("");
const saving = ref(false);
const originalContentB64 = ref("");
const backupBeforeSave = ref(true);
const editorInputRef = ref();

function onEditorTab(e: KeyboardEvent) {
  const textarea = (editorInputRef.value?.$el?.querySelector("textarea") || e.target) as HTMLTextAreaElement | null;
  if (!textarea) return;
  const start = textarea.selectionStart;
  const end = textarea.selectionEnd;
  const val = editContent.value;
  editContent.value = val.substring(0, start) + "  " + val.substring(end);
  void nextTick(() => {
    textarea.selectionStart = textarea.selectionEnd = start + 2;
  });
}

async function edit(row: FileEntry) {
  const p = join(path.value, row.name);
  try {
    const { data } = await api.get(`/servers/${sid()}/files/content`, { params: { path: p } });
    editPath.value = p; editName.value = row.name;
    editSize.value = data.size ?? 0; editMode.value = data.mode ?? "";
    originalContentB64.value = data.content_b64 || "";
    editContent.value = decodeB64(data.content_b64);
    editorOpen.value = true;
  } catch (e: unknown) { ElMessage.error(errMsg(e, "读取失败")); }
}
function decodeB64(b64: string): string {
  try { return decodeURIComponent(escape(atob(b64))); } catch { return atob(b64); }
}
function encodeB64(text: string): string {
  return btoa(unescape(encodeURIComponent(text)));
}
async function saveEdit() {
  saving.value = true;
  try {
    if (backupBeforeSave.value && originalContentB64.value) {
      try {
        await api.put(`/servers/${sid()}/files/content`, {
          path: editPath.value + ".bak",
          content_b64: originalContentB64.value,
        });
      } catch { /* ignore backup failure */ }
    }
    const res = await api.put(`/servers/${sid()}/files/content`, { path: editPath.value, content_b64: encodeB64(editContent.value) });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success(backupBeforeSave.value ? "已保存（原文件已备份为 .bak）" : "已保存");
    editorOpen.value = false;
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "保存失败")); }
  finally { saving.value = false; }
}

// 解压压缩包
const extracting = ref("");
function isArchive(name: string): boolean {
  const l = name.toLowerCase();
  return l.endsWith(".zip") || l.endsWith(".tar.gz") || l.endsWith(".tgz") || l.endsWith(".tar") || l.endsWith(".tar.bz2");
}

async function extractArchive(row: FileEntry) {
  try {
    await ElMessageBox.confirm(`解压文件 “${row.name}” 到当前目录（${path.value}）？`, "解压压缩包", {
      type: "info",
      confirmButtonText: "开始解压",
      cancelButtonText: "取消",
    });
  } catch { return; }

  extracting.value = row.name;
  try {
    const cur = path.value;
    const l = row.name.toLowerCase();
    const safeName = row.name.replace(/'/g, "'\\''");
    const safePath = cur.replace(/'/g, "'\\''");
    let cmd = "";
    if (l.endsWith(".zip")) {
      cmd = `cd '${safePath}' && unzip -o '${safeName}'`;
    } else if (l.endsWith(".tar.gz") || l.endsWith(".tgz")) {
      cmd = `cd '${safePath}' && tar -xzf '${safeName}'`;
    } else if (l.endsWith(".tar.bz2")) {
      cmd = `cd '${safePath}' && tar -xjf '${safeName}'`;
    } else if (l.endsWith(".tar")) {
      cmd = `cd '${safePath}' && tar -xf '${safeName}'`;
    }
    const res = await runExecAndWait(sid(), cmd);
    if (!res.ok) {
      ElMessage.error(errMsg(new Error(res.output), "解压失败（可能缺少 unzip/tar 工具或压缩包损坏）"));
    } else {
      ElMessage.success(`“${row.name}” 解压完成`);
      void refresh();
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "解压失败"));
  } finally {
    extracting.value = "";
  }
}

// 下载（≤2MB，走 base64 + blob，token 不进 URL）
async function download(row: FileEntry) {
  const p = join(path.value, row.name);
  try {
    const { data } = await api.get(`/servers/${sid()}/files/content`, { params: { path: p } });
    const bin = atob(data.content_b64);
    const buf = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
    const url = URL.createObjectURL(new Blob([buf]));
    const a = document.createElement("a");
    a.href = url; a.download = row.name; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 5000);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "下载失败")); }
}

// 上传
async function onUploadPick(file: any) {
  if (file.size > 2 * 1024 * 1024) { ElMessage.error("上传上限 2MB"); return; }
  try {
    // 二进制原样上传：不能 file.raw.text() 按 UTF-8 解码再 btoa，
    // 否则 PNG/证书包会被破坏还提示成功。
    const buf = await file.raw.arrayBuffer();
    const bytes = new Uint8Array(buf);
    let bin = "";
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    const res = await api.put(`/servers/${sid()}/files/content`, {
      path: join(path.value, file.name), content_b64: btoa(bin),
    });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success(`已上传 ${file.name}`);
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "上传失败")); }
}

// 建目录/新建文件/改名/删除
async function promptMkdir() {
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新目录名（将创建在当前目录）", "新建目录", { inputValue: "" });
    value = r.value;
  } catch { return; } // 取消/关闭不做任何操作
  if (!value) return;
  try {
    const res = await api.post(`/servers/${sid()}/files/mkdir`, { path: join(path.value, value) });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已创建");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "创建目录失败")); }
}
async function promptNewFile() {
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新文件名", "新建文件", { inputValue: "" });
    value = r.value;
  } catch { return; }
  if (!value) return;
  try {
    const res = await api.put(`/servers/${sid()}/files/content`, { path: join(path.value, value), content_b64: "" });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已创建");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "创建文件失败")); }
}
async function rename(row: FileEntry) {
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新名称", "改名", { inputValue: row.name });
    value = r.value;
  } catch { return; }
  if (!value || value === row.name) return;
  try {
    const res = await api.post(`/servers/${sid()}/files/rename`, { from: join(path.value, row.name), to: join(path.value, value) });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已改名");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "改名失败")); }
}
async function remove(row: FileEntry) {
  const kind = row.dir ? "目录（须为空）" : "文件";
  try {
    await ElMessageBox.confirm(`删除${kind} ${nameOf(join(path.value, row.name))}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  try {
    const res = await api.delete(`/servers/${sid()}/files`, { data: { path: join(path.value, row.name), confirm: true } });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已删除");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "删除失败")); }
}
onMounted(refresh);
</script>
<style scoped>
.file-manager-card { padding: 18px 20px; }
.toolbar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 14px; }
.crumbs { font-size: 15px; }
.crumbs a { font-weight: 600; cursor: pointer; color: var(--ink-2); }
.crumbs a:hover { color: var(--brand); }
.grow { flex: 1; }
.quick-bar { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-bottom: 16px; padding: 6px 10px; background: var(--bg); border-radius: 8px; }
.quick-label { font-size: 12px; color: var(--ink-3); font-weight: 500; }
.qpill { font-size: 12px; font-family: monospace; background: var(--surface); color: var(--ink-2); border: 1px solid var(--border); border-radius: 6px; padding: 2px 8px; cursor: pointer; transition: all .15s ease; display: inline-flex; align-items: center; gap: 4px; }
.qpill:hover { border-color: var(--brand); color: var(--brand); }
.qpill.bookmark { background: var(--brand-bg); border-color: transparent; color: var(--brand); font-weight: 500; }
.bdel { border: 0; background: none; cursor: pointer; color: var(--ink-3); font-size: 14px; line-height: 1; padding: 0; margin-left: 2px; }
.bdel:hover { color: var(--bad); }
.bookmark-add { border: 0; background: none; cursor: pointer; color: var(--brand); font-size: 12px; font-weight: 500; padding: 2px 6px; border-radius: 4px; }
.bookmark-add:hover { background: var(--hover); }
.files-table { margin-top: 4px; }
.fname { cursor: pointer; display: inline-flex; align-items: center; gap: 8px; color: var(--ink); text-decoration: none; font-size: 13px; }
.fname:hover { color: var(--brand); }
.fname:hover .ftext { text-decoration: underline; }
.ficon { width: 16px; height: 16px; flex-shrink: 0; }
.ficon.dir { color: #f59e0b; }
.ficon.file { color: var(--ink-3); }
.mono :deep(textarea) { font-family: ui-monospace, Menlo, Consolas, monospace; font-size: 12px; }
</style>
