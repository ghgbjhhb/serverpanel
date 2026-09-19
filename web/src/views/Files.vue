<template>
  <div>
    <StatusBanner v-if="s && s.status !== 'online'" level="error" title="机器离线" detail="上线后才能管理文件" />
    <template v-else-if="s">
      <div v-if="!filesCap" class="card">
        <el-alert type="info" :closable="false" show-icon title="该机 Agent 版本低于 0.5.0，暂不支持文件管理"
          description="在「管理」页升级 Agent 后可用。" />
      </div>
      <template v-else>
        <div class="card toolbar">
          <el-breadcrumb separator="/" class="crumbs">
            <el-breadcrumb-item><a @click.prevent="goTo('/')">/</a></el-breadcrumb-item>
            <el-breadcrumb-item v-for="(seg, i) in segs" :key="i">
              <a @click.prevent="goTo(prefix(i))">{{ seg }}</a>
            </el-breadcrumb-item>
          </el-breadcrumb>
          <span class="grow"></span>
          <el-button size="small" :disabled="!path || path === '/'" @click="goUp">上一级</el-button>
          <el-button size="small" @click="refresh">刷新</el-button>
          <el-button size="small" @click="promptMkdir">新建目录</el-button>
          <el-button size="small" @click="promptNewFile">新建文件</el-button>
          <el-upload :show-file-list="false" :auto-upload="false" :on-change="onUploadPick" accept="*">
            <el-button size="small" type="primary">上传到当前目录</el-button>
          </el-upload>
        </div>

        <div class="card quick">
          <span class="muted">常用：</span>
          <el-tag v-for="q in quickLinks" :key="q" class="qtag" @click="goTo(q)">{{ q }}</el-tag>
          <span class="muted" style="margin-left:12px">单文件 ≤ 2MB；全部操作经 Agent 只读/原子写完成，写操作记审计。</span>
        </div>

        <div class="card">
          <el-table :data="rows" v-loading="loading" size="small" @row-dblclick="(r: any) => openRow(r)">
            <el-table-column label="名称" min-width="260">
              <template #default="{ row }">
                <a class="fname" @click.prevent="openRow(row)">
                  <Folder v-if="row.dir" class="ficon" /><FileText v-else class="ficon" />
                  {{ row.name }}
                </a>
              </template>
            </el-table-column>
            <el-table-column label="大小" width="110">
              <template #default="{ row }">{{ row.dir ? '—' : fmtBytes(row.size) }}</template>
            </el-table-column>
            <el-table-column label="修改时间" width="180">
              <template #default="{ row }"><span class="muted">{{ fmtTime(row.mod_time) }}</span></template>
            </el-table-column>
            <el-table-column label="操作" width="230">
              <template #default="{ row }">
                <el-button v-if="!row.dir" size="small" @click="edit(row)">编辑</el-button>
                <el-button v-if="!row.dir" size="small" @click="download(row)">下载</el-button>
                <el-button size="small" @click="rename(row)">改名</el-button>
                <el-button size="small" type="danger" plain @click="remove(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !rows.length" description="空目录" />
        </div>

        <el-dialog v-model="editorOpen" :title="`编辑 ${editName}`" width="72%" destroy-on-close>
          <p class="muted">{{ editPath }} · {{ editSize }} 字节 · 权限 {{ editMode }} · 上限 2MB</p>
          <el-input v-model="editContent" type="textarea" :rows="22" class="mono" />
          <template #footer>
            <el-button @click="editorOpen = false">取消</el-button>
            <el-button type="primary" :loading="saving" @click="saveEdit">保存（原子替换）</el-button>
          </template>
        </el-dialog>
      </template>
    </template>
    <div v-else class="card"><el-empty description="加载中…" /></div>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { FileText, Folder } from "lucide-vue-next";
import { api, errMsg, fmtBytes, fmtTime } from "../api";
import StatusBanner from "../components/StatusBanner.vue";
import { useServer } from "../composables/useServers";
const route = useRoute();
const { server: s } = useServer(() => route.params.id as string);
const sid = () => route.params.id as string;
const filesCap = computed(() => !!s.value?.capabilities?.files);

interface FileEntry { name: string; size: number; dir: boolean; mode: string; mod_time: string; }
const path = ref("/");
const rows = ref<FileEntry[]>([]);
const loading = ref(false);
const quickLinks = ["/etc", "/etc/nginx", "/opt", "/var/log", "/root", "/home", "/usr/local"];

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
async function edit(row: FileEntry) {
  const p = join(path.value, row.name);
  try {
    const { data } = await api.get(`/servers/${sid()}/files/content`, { params: { path: p } });
    editPath.value = p; editName.value = row.name;
    editSize.value = data.size ?? 0; editMode.value = data.mode ?? "";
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
    await api.put(`/servers/${sid()}/files/content`, { path: editPath.value, content_b64: encodeB64(editContent.value) });
    ElMessage.success("已保存");
    editorOpen.value = false;
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "保存失败")); }
  finally { saving.value = false; }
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
  const text = await file.raw.text();
  try {
    await api.put(`/servers/${sid()}/files/content`, {
      path: join(path.value, file.name), content_b64: encodeB64(text),
    });
    ElMessage.success(`已上传 ${file.name}`);
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "上传失败")); }
}

// 建目录/新建文件/改名/删除
async function promptMkdir() {
  const { value } = await ElMessageBox.prompt("新目录名（将创建在当前目录）", "新建目录", { inputValue: "" });
  if (!value) return;
  await api.post(`/servers/${sid()}/files/mkdir`, { path: join(path.value, value) });
  ElMessage.success("已创建"); refresh();
}
async function promptNewFile() {
  const { value } = await ElMessageBox.prompt("新文件名", "新建文件", { inputValue: "" });
  if (!value) return;
  await api.put(`/servers/${sid()}/files/content`, { path: join(path.value, value), content_b64: "" });
  ElMessage.success("已创建"); refresh();
}
async function rename(row: FileEntry) {
  const { value } = await ElMessageBox.prompt("新名称", "改名", { inputValue: row.name });
  if (!value || value === row.name) return;
  await api.post(`/servers/${sid()}/files/rename`, { from: join(path.value, row.name), to: join(path.value, value) });
  ElMessage.success("已改名"); refresh();
}
async function remove(row: FileEntry) {
  const kind = row.dir ? "目录（须为空）" : "文件";
  try {
    await ElMessageBox.confirm(`删除${kind} ${nameOf(join(path.value, row.name))}？`, "确认", { type: "warning" });
  } catch { return; }
  try {
    await api.delete(`/servers/${sid()}/files`, { data: { path: join(path.value, row.name), confirm: true } });
    ElMessage.success("已删除"); refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "删除失败")); }
}
onMounted(refresh);
</script>
<style scoped>
.toolbar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.crumbs { font-size: 15px; }
.crumbs a { font-weight: 600; cursor: pointer; }
.grow { flex: 1; }
.quick { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-top: 12px; }
.qtag { cursor: pointer; }
.fname { cursor: pointer; display: inline-flex; align-items: center; gap: 7px; }
.fname:hover { color: var(--brand); }
.ficon { width: 15px; height: 15px; opacity: .7; }
.mono :deep(textarea) { font-family: ui-monospace, Menlo, Consolas, monospace; font-size: 12px; }
</style>
