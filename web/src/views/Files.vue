<template>
  <div>
    <StatusBanner v-if="s && s.status !== 'online'" level="error" title="机器离线" detail="上线后才能管理文件" />
    <template v-else-if="s">
      <div v-if="!filesCap" class="card">
        <el-alert type="info" :closable="false" show-icon title="该节点未报告文件管理能力" description="请检查 Agent 版本和节点支持情况。" />
      </div>
      <template v-else>
        <div
          class="card file-manager-card"
          :class="{ 'is-dragging-over': isDraggingOver }"
          @dragenter.prevent.stop="onDragEnter"
          @dragover.prevent.stop="onDragOver"
          @dragleave.prevent.stop="onDragLeave"
          @drop.prevent.stop="onDrop"
        >
          <!-- 拖动上传全域动效遮罩 -->
          <transition name="drag-fade">
            <div v-if="isDraggingOver" class="drag-upload-overlay">
              <div class="drag-overlay-content">
                <div class="drag-icon-pulse">
                  <UploadCloud class="drag-icon" />
                </div>
                <div class="drag-title">释放鼠标，立即上传到当前目录</div>
                <div class="drag-path mono">{{ path || '/' }}</div>
                <div class="drag-features">
                  <span class="drag-badge">📁 完整文件夹递归解析</span>
                  <span class="drag-badge">📄 多文件批量队列</span>
                  <span class="drag-badge">⚡ 自动保持目录层级</span>
                </div>
              </div>
            </div>
          </transition>

          <div class="toolbar">
            <el-breadcrumb separator="/" class="crumbs">
              <el-breadcrumb-item><a @click.prevent="goTo(pathParts.root)">{{ pathParts.root }}</a></el-breadcrumb-item>
              <el-breadcrumb-item v-for="(seg, i) in segs" :key="i">
                <a @click.prevent="goTo(prefix(i))">{{ seg }}</a>
              </el-breadcrumb-item>
            </el-breadcrumb>
            <span class="grow"></span>
            <el-input v-model="searchQuery" placeholder="搜索当前目录..." clearable size="small" style="width:160px" />
            <el-button size="small" :disabled="!segs.length" @click="goUp">上一级</el-button>
            <el-button size="small" @click="refresh">刷新</el-button>
            <el-button size="small" @click="promptMkdir">新建目录</el-button>
            <el-button size="small" @click="promptNewFile">新建文件</el-button>

            <!-- 多选文件与文件夹上传下拉按钮 -->
            <el-dropdown trigger="click" @command="handleUploadCommand">
              <el-button size="small" type="primary">
                <UploadCloud :size="14" style="margin-right:4px;" />上传
                <ChevronDown :size="12" style="margin-left:4px;" />
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="files">
                    <FileUp :size="14" style="margin-right:6px;" />上传文件 (支持多选)
                  </el-dropdown-item>
                  <el-dropdown-item command="folder">
                    <FolderUp :size="14" style="margin-right:6px;" />上传整个文件夹
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>

            <!-- 隐藏的原生多选/文件夹选择器 -->
            <input
              ref="fileInputRef"
              type="file"
              multiple
              style="display: none;"
              @change="onFileInputChange"
            />
            <input
              ref="folderInputRef"
              type="file"
              webkitdirectory
              directory
              multiple
              style="display: none;"
              @change="onFolderInputChange"
            />
          </div>

          <div class="path-bar">
            <el-input v-model="pathInput" :placeholder="windows ? '输入绝对路径，如 D:\\' : '输入绝对路径，如 /var/log'" @keyup.enter="goTo(pathInput)">
              <template #append><el-button @click="goTo(pathInput)">前往</el-button></template>
            </el-input>
          </div>
          <div class="quick-bar">
            <span class="quick-label">快捷:</span>
            <span v-for="q in quickLinks" :key="q" class="qpill" @click="goTo(q)">{{ q }}</span>
            <template v-if="visibleBookmarks.length">
              <span class="quick-label" style="margin-left:6px">收藏:</span>
              <span v-for="b in visibleBookmarks" :key="b" class="qpill bookmark" @click="goTo(b)">
                {{ b }}
                <button class="bdel" title="移除收藏" @click.stop="removeBookmark(b)">×</button>
              </span>
            </template>
            <button class="bookmark-add" @click="addBookmark">+ 收藏当前</button>
          </div>

          <el-table :data="displayRows" v-loading="loading" size="small" class="files-table" row-class-name="file-row" highlight-current-row @row-dblclick="(r: any) => openRow(r)">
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
                <el-button v-if="!windows && !row.dir && isArchive(row.name)" link type="warning" size="small" :loading="extracting === row.name" @click="extractArchive(row)">解压</el-button>
                <el-button v-if="!row.dir" link size="small" @click="download(row)">下载</el-button>
                <el-button link size="small" @click="rename(row)">改名</el-button>
                <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !displayRows.length" :description="searchQuery ? '未找到匹配文件' : '空目录'" />
        </div>

        <el-dialog v-model="editorOpen" :title="`编辑 ${editName}`" width="72%" destroy-on-close class="file-editor-dialog">
          <div class="editor-meta">
            <span class="muted">{{ editPath }} · {{ editSize }} 字节 · 权限 {{ editMode }} · 上限 2MB</span>
            <span class="muted editor-hint">支持按 Tab 键插入空格</span>
          </div>
          <el-input ref="editorInputRef" v-model="editContent" type="textarea" :rows="22" class="mono" @keydown.tab.prevent="onEditorTab" />
          <template #footer>
            <div class="editor-footer">
              <el-checkbox v-model="backupBeforeSave">保存前备份原文件（.bak）</el-checkbox>
              <div class="editor-footer-actions">
                <el-button @click="editorOpen = false">取消</el-button>
                <el-button type="primary" :loading="saving" @click="saveEdit">保存（原子替换）</el-button>
              </div>
            </div>
          </template>
        </el-dialog>

        <!-- 批量上传任务进度浮窗 -->
        <transition name="slide-up">
          <div v-if="uploadQueue.length > 0 && showProgressWidget" class="upload-progress-widget card">
            <div class="widget-header" @click="widgetMinimized = !widgetMinimized">
              <div class="widget-title">
                <span class="widget-spinner" v-if="isUploading"></span>
                <CheckCircle2 v-else-if="uploadFailCount === 0 && uploadUnconfirmedCount === 0" :size="16" class="text-success" />
                <AlertCircle v-else :size="16" class="text-danger" />
                <span>{{ isUploading ? '正在上传文件与目录…' : '上传任务已完成' }}</span>
                <span class="widget-count">({{ uploadSuccessCount + uploadFailCount + uploadUnconfirmedCount }}/{{ uploadQueue.length }})</span>
              </div>
              <div class="widget-actions" @click.stop>
                <button class="w-btn" :title="widgetMinimized ? '展开明细' : '收起'" @click="widgetMinimized = !widgetMinimized">
                  <component :is="widgetMinimized ? ChevronUp : ChevronDown" :size="15" />
                </button>
                <button v-if="!isUploading" class="w-btn" title="关闭" @click="closeProgressWidget">
                  <X :size="15" />
                </button>
              </div>
            </div>

            <!-- 总体进度条 -->
            <div class="widget-progress-bar">
              <el-progress
                :percentage="overallPercentage"
                :status="uploadFailCount > 0 ? (isUploading ? 'warning' : 'exception') : uploadUnconfirmedCount > 0 ? 'warning' : (overallPercentage === 100 ? 'success' : '')"
                :stroke-width="6"
              />
              <div class="widget-stats muted">
                <span>{{ fmtBytes(uploadedBytes) }} / {{ fmtBytes(totalUploadBytes) }}</span>
                <span v-if="uploadFailCount > 0" class="text-danger">{{ uploadFailCount }} 项失败</span>
                <span v-if="uploadUnconfirmedCount > 0" class="text-warning">{{ uploadUnconfirmedCount }} 项待确认</span>
              </div>
            </div>

            <!-- 当前执行中项提示 -->
            <div v-if="isUploading && currentUploadingItem" class="widget-current mono" :title="currentUploadingItem.relPath">
              正在处理: {{ currentUploadingItem.relPath }}
            </div>

            <!-- 展开的文件明细清单 -->
            <el-collapse-transition>
              <div v-show="!widgetMinimized" class="widget-details-list">
                <div
                  v-for="item in uploadQueue"
                  :key="item.id"
                  class="widget-item"
                  :class="item.status"
                >
                  <div class="item-left">
                    <Folder v-if="item.isDir" class="item-icon dir" />
                    <FileText v-else class="item-icon file" />
                    <span class="item-name mono" :title="item.relPath">{{ item.relPath }}</span>
                  </div>
                  <div class="item-right">
                    <span class="item-size muted">{{ item.isDir ? '目录' : fmtBytes(item.size) }}</span>
                    <span v-if="item.status === 'pending'" class="item-badge pending">等待</span>
                    <span v-else-if="item.status === 'uploading'" class="item-badge uploading">上传中</span>
                    <span v-else-if="item.status === 'success'" class="item-badge success">完成</span>
                    <span v-else-if="item.status === 'error'" class="item-badge error" :title="item.error">失败</span>
                    <span v-else-if="item.status === 'unconfirmed'" class="item-badge pending" :title="item.error">待确认</span>
                  </div>
                </div>
              </div>
            </el-collapse-transition>

            <!-- 底部操作按钮 -->
            <div v-if="isUploading" class="widget-footer">
              <el-button link type="danger" size="small" @click="cancelUpload">取消剩余任务</el-button>
            </div>
          </div>
        </transition>
      </template>
    </template>
    <div v-else class="card"><el-empty description="加载中…" /></div>
  </div>
</template>
<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import {
  FileText, Folder, UploadCloud, FileUp, FolderUp,
  ChevronDown, ChevronUp, CheckCircle2, AlertCircle, X
} from "lucide-vue-next";
import { api, errMsg, fmtBytes, fmtTime } from "../api";
import StatusBanner from "../components/StatusBanner.vue";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
import { createRequestEpoch } from "../utils/requestEpoch";
import { filePathParts, fileRoot, isWindows, joinFilePath, normalizeFilePath, parentFilePath, supportsFiles } from "../utils/nodePlatform";
const route = useRoute();
const { server: s } = useServer(() => route.params.id as string);
const sid = () => route.params.id as string;
const filesCap = computed(() => supportsFiles(s.value));

interface FileEntry { name: string; size: number; dir: boolean; mode: string; mod_time: string; }
const windows = computed(() => isWindows(s.value));
const path = ref("/");
const pathInput = ref("/");
const rows = ref<FileEntry[]>([]);
const loading = ref(false);
const directoryRequests = createRequestEpoch();
const searchQuery = ref("");
const quickLinks = computed(() => windows.value
  ? [fileRoot(s.value), ...["Windows", "ProgramData", "Users"].map(name => joinFilePath(fileRoot(s.value), name, true))]
  : ["/etc", "/etc/nginx", "/opt", "/var/log", "/root", "/home", "/usr/local"]);

const BOOKMARK_KEY = "server-file-bookmarks";
function loadBookmarks(): string[] {
  try {
    const raw = localStorage.getItem(BOOKMARK_KEY);
    return raw ? JSON.parse(raw) : [];
  } catch { return []; }
}
const customBookmarks = ref<string[]>(loadBookmarks());
const visibleBookmarks = computed(() => customBookmarks.value.filter(p => !!normalizeFilePath(p, windows.value)));
function saveBookmarks() {
  try {
    localStorage.setItem(BOOKMARK_KEY, JSON.stringify(customBookmarks.value));
  } catch { /* ignore */ }
}
function addBookmark() {
  const p = path.value || "/";
  if (!customBookmarks.value.includes(p) && !quickLinks.value.includes(p)) {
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

const pathParts = computed(() => filePathParts(path.value, windows.value));
const segs = computed(() => pathParts.value.segments);
function prefix(i: number) { return pathParts.value.root + segs.value.slice(0, i + 1).join(windows.value ? "\\" : "/"); }
function join(dir: string, name: string) { return joinFilePath(dir, name, windows.value); }

async function refresh() {
  const serverId = sid();
  const directory = path.value;
  const request = directoryRequests.issue();
  loading.value = true;
  try {
    const { data, status } = await api.get(`/servers/${serverId}/files`, { params: { path: directory } });
    if (status === 202) throw new Error("Agent 正在读取目录，结果尚未确认，请稍后刷新");
    if (data?.status !== "ok") throw new Error("Agent 未返回有效的目录列表");
    if (!directoryRequests.isCurrent(request) || sid() !== serverId || path.value !== directory) return;
    rows.value = data.entries ?? [];
    if (data.truncated) ElMessage.warning("目录条目过多，仅显示前 2000 项");
  } catch (e: unknown) {
    if (!directoryRequests.isCurrent(request) || sid() !== serverId || path.value !== directory) return;
    ElMessage.error(errMsg(e, "读取目录失败"));
    rows.value = []; // Never expose stale rows as actionable files.
  } finally {
    if (directoryRequests.isCurrent(request) && sid() === serverId && path.value === directory) {
      loading.value = false;
    }
  }
}
function goTo(p: string) {
  const normalized = normalizeFilePath(p, windows.value);
  if (!normalized) {
    ElMessage.warning(windows.value ? "请输入带盘符的绝对路径，例如 D:\\" : "请输入以 / 开头的绝对路径");
    return;
  }
  path.value = normalized;
  pathInput.value = normalized;
  // Clear old-directory actions immediately, before the new request resolves.
  rows.value = [];
  void refresh();
}
function goUp() { goTo(parentFilePath(path.value, windows.value)); }
function openRow(row: FileEntry) {
  if (row.dir) goTo(join(path.value, row.name));
  else edit(row);
}

// 读/编辑
const editorOpen = ref(false);
const editPath = ref("");
const editName = ref("");
const editServerId = ref("");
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
  const serverId = sid();
  const directory = path.value;
  const p = join(directory, row.name);
  try {
    const { data, status } = await api.get(`/servers/${serverId}/files/content`, { params: { path: p } });
    if (status === 202) throw new Error("Agent 读取文件仍在处理中，请稍后重试");
    if (data?.status !== "ok" || typeof data.content_b64 !== "string") {
      throw new Error("Agent 未返回有效的文件内容");
    }
    if (sid() !== serverId || path.value !== directory) return;
    editPath.value = p; editName.value = row.name; editServerId.value = serverId;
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
  const serverId = editServerId.value;
  if (!serverId || sid() !== serverId || !editorOpen.value || saving.value) {
    ElMessage.warning("编辑目标已变化，请重新打开文件");
    return;
  }
  const target = editPath.value;
  const content = encodeB64(editContent.value);
  saving.value = true;
  try {
    if (backupBeforeSave.value) {
      // Never claim the original was backed up if the copy failed or Agent
      // only accepted an asynchronous job. Do not overwrite in that case.
      try {
        const backup = await api.put(`/servers/${serverId}/files/content`, {
          path: target + ".bak",
          content_b64: originalContentB64.value,
        });
        if (backup.status === 202 || backup.data?.status !== "ok") {
          ElMessage.warning("备份结果尚未确认，原文件未覆盖；请稍后重试");
          return;
        }
      } catch (e: unknown) {
        ElMessage.error(errMsg(e, "保存前备份失败，原文件未覆盖"));
        return;
      }
    }
    if (sid() !== serverId || !editorOpen.value) {
      ElMessage.warning("服务器已切换，原文件未覆盖");
      return;
    }
    const res = await api.put(`/servers/${serverId}/files/content`, { path: target, content_b64: content });
    if (res.status === 202) {
      ElMessage.warning("Agent 仍在写入，结果未确认；请核实后再操作");
      return;
    }
    if (res.data?.status !== "ok") throw new Error("Agent 未确认文件保存成功");
    ElMessage.success(backupBeforeSave.value ? "已保存（原文件已备份为 .bak）" : "已保存");
    editorOpen.value = false;
    void refresh();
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
  const serverId = sid();
  const directory = path.value;
  try {
    await ElMessageBox.confirm(`解压文件 “${row.name}” 到当前目录（${directory}）？`, "解压压缩包", {
      type: "info",
      confirmButtonText: "开始解压",
      cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消解压");
    return;
  }

  extracting.value = row.name;
  try {
    const cur = directory;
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
    const res = await runExecAndWait(serverId, cmd);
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
// blob URL 需延迟释放（浏览器可能还在写盘），未到点的定时器在卸载时统一清理。
const pendingRevokes = new Map<number, string>();

function scheduleRevoke(url: string) {
  const timer = window.setTimeout(() => {
    pendingRevokes.delete(timer);
    URL.revokeObjectURL(url);
  }, 5000);
  pendingRevokes.set(timer, url);
}

function flushRevokes() {
  for (const [timer, url] of pendingRevokes) {
    window.clearTimeout(timer);
    URL.revokeObjectURL(url);
  }
  pendingRevokes.clear();
}

async function download(row: FileEntry) {
  const p = join(path.value, row.name);
  try {
    const { data, status } = await api.get(`/servers/${sid()}/files/content`, { params: { path: p } });
    if (status === 202) throw new Error("Agent 正在准备下载，尚未返回文件内容");
    if (data?.status !== "ok" || typeof data.content_b64 !== "string") throw new Error("Agent 未返回有效的文件内容");
    const bin = atob(data.content_b64);
    const buf = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
    const url = URL.createObjectURL(new Blob([buf]));
    const a = document.createElement("a");
    a.href = url; a.download = row.name; a.click();
    scheduleRevoke(url);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "下载失败")); }
}

// ==================== 拖拽与多文件/文件夹上传引擎 ====================
interface UploadTaskItem {
  id: string;
  relPath: string;
  targetFullPath: string;
  isDir: boolean;
  size: number;
  file?: File;
  status: "pending" | "uploading" | "success" | "unconfirmed" | "error";
  error?: string;
}

const isDraggingOver = ref(false);
let dragCounter = 0;
const fileInputRef = ref<HTMLInputElement>();
const folderInputRef = ref<HTMLInputElement>();

const uploadQueue = ref<UploadTaskItem[]>([]);
const showProgressWidget = ref(false);
const widgetMinimized = ref(false);
const isUploading = ref(false);
const abortUpload = ref(false);
const currentUploadingItem = ref<UploadTaskItem | null>(null);

const totalUploadBytes = computed(() => {
  return uploadQueue.value.reduce((sum, item) => sum + (item.isDir ? 0 : item.size), 0);
});

const uploadedBytes = computed(() => {
  return uploadQueue.value.reduce((sum, item) => {
    if (item.isDir) return sum;
    if (item.status === "success") return sum + item.size;
    return sum;
  }, 0);
});

const uploadSuccessCount = computed(() => {
  return uploadQueue.value.filter(item => item.status === "success").length;
});

const uploadFailCount = computed(() => {
  return uploadQueue.value.filter(item => item.status === "error").length;
});
const uploadUnconfirmedCount = computed(() =>
  uploadQueue.value.filter(item => item.status === "unconfirmed").length
);

const overallPercentage = computed(() => {
  if (uploadQueue.value.length === 0) return 0;
  const doneCount = uploadSuccessCount.value + uploadFailCount.value + uploadUnconfirmedCount.value;
  return Math.min(100, Math.round((doneCount / uploadQueue.value.length) * 100));
});

function handleUploadCommand(command: string) {
  if (command === "files") {
    fileInputRef.value?.click();
  } else if (command === "folder") {
    folderInputRef.value?.click();
  }
}

function onFileInputChange(e: Event) {
  const target = e.target as HTMLInputElement;
  const files = target.files;
  if (!files || files.length === 0) return;

  const baseDir = path.value || "/";
  const items: UploadTaskItem[] = [];

  for (let i = 0; i < files.length; i++) {
    const file = files[i];
    items.push({
      id: Math.random().toString(36).substring(2),
      relPath: file.name,
      targetFullPath: join(baseDir, file.name),
      isDir: false,
      size: file.size,
      file,
      status: "pending",
    });
  }

  target.value = "";
  void startUploadQueue(items);
}

function onFolderInputChange(e: Event) {
  const target = e.target as HTMLInputElement;
  const files = target.files;
  if (!files || files.length === 0) return;

  const baseDir = path.value || "/";
  const items: UploadTaskItem[] = [];

  for (let i = 0; i < files.length; i++) {
    const file = files[i];
    const relPath = file.webkitRelativePath || file.name;
    items.push({
      id: Math.random().toString(36).substring(2),
      relPath,
      targetFullPath: join(baseDir, relPath),
      isDir: false,
      size: file.size,
      file,
      status: "pending",
    });
  }

  target.value = "";
  void startUploadQueue(items);
}

function onDragEnter(e: DragEvent) {
  dragCounter++;
  if (e.dataTransfer && Array.from(e.dataTransfer.types).includes("Files")) {
    isDraggingOver.value = true;
  }
}

function onDragOver(e: DragEvent) {
  e.preventDefault();
  if (e.dataTransfer) {
    e.dataTransfer.dropEffect = "copy";
  }
}

function onDragLeave(e: DragEvent) {
  dragCounter--;
  if (dragCounter <= 0) {
    dragCounter = 0;
    isDraggingOver.value = false;
  }
}

async function onDrop(e: DragEvent) {
  dragCounter = 0;
  isDraggingOver.value = false;

  if (!e.dataTransfer) return;
  const serverId = sid();
  const baseDir = path.value || "/";
  const items = await parseDropItems(e.dataTransfer, baseDir);
  if (sid() !== serverId || path.value !== baseDir) {
    ElMessage.warning("服务器或目录已切换，已取消本次拖拽上传");
    return;
  }
  if (items.length > 0) {
    void startUploadQueue(items, serverId);
  }
}

async function parseDropItems(dataTransfer: DataTransfer, baseDir: string): Promise<UploadTaskItem[]> {
  const items = dataTransfer.items;
  const taskItems: UploadTaskItem[] = [];

  if (items && items.length > 0 && "webkitGetAsEntry" in DataTransferItem.prototype) {
    const entries: any[] = [];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (item.kind === "file") {
        const entry = (item as any).webkitGetAsEntry();
        if (entry) entries.push(entry);
      }
    }
    for (const entry of entries) {
      await traverseEntry(entry, "", taskItems, baseDir);
    }
  } else {
    const files = dataTransfer.files;
    for (let i = 0; i < files.length; i++) {
      const f = files[i];
      taskItems.push({
        id: Math.random().toString(36).substring(2),
        relPath: f.name,
        targetFullPath: join(baseDir, f.name),
        isDir: false,
        size: f.size,
        file: f,
        status: "pending",
      });
    }
  }
  return taskItems;
}

async function traverseEntry(entry: any, parentRelPath: string, result: UploadTaskItem[], baseDir: string) {
  const currentRelPath = parentRelPath ? `${parentRelPath}/${entry.name}` : entry.name;
  const targetFullPath = join(baseDir, currentRelPath);

  if (entry.isFile) {
    const file = await new Promise<File>((resolve, reject) => {
      entry.file(resolve, reject);
    });
    result.push({
      id: Math.random().toString(36).substring(2),
      relPath: currentRelPath,
      targetFullPath,
      isDir: false,
      size: file.size,
      file,
      status: "pending",
    });
  } else if (entry.isDirectory) {
    result.push({
      id: Math.random().toString(36).substring(2),
      relPath: currentRelPath,
      targetFullPath,
      isDir: true,
      size: 0,
      status: "pending",
    });

    const dirReader = entry.createReader();
    const children = await readAllEntriesFromReader(dirReader);
    for (const child of children) {
      await traverseEntry(child, currentRelPath, result, baseDir);
    }
  }
}

async function readAllEntriesFromReader(reader: any): Promise<any[]> {
  const entries: any[] = [];
  while (true) {
    const batch = await new Promise<any[]>((resolve, reject) => {
      reader.readEntries(resolve, reject);
    });
    if (!batch || batch.length === 0) break;
    entries.push(...batch);
  }
  return entries;
}

function ensureAllParentDirs(items: UploadTaskItem[], baseDir: string): UploadTaskItem[] {
  const dirMap = new Map<string, UploadTaskItem>();
  const fileTasks: UploadTaskItem[] = [];

  for (const item of items) {
    if (item.isDir) {
      dirMap.set(item.targetFullPath, item);
    } else {
      fileTasks.push(item);
    }
  }

  for (const f of fileTasks) {
    const parts = f.relPath.split("/");
    if (parts.length > 1) {
      let acc = "";
      for (let i = 0; i < parts.length - 1; i++) {
        acc = acc ? `${acc}/${parts[i]}` : parts[i];
        const dirPath = join(baseDir, acc);
        if (!dirMap.has(dirPath)) {
          dirMap.set(dirPath, {
            id: Math.random().toString(36).substring(2),
            relPath: acc,
            targetFullPath: dirPath,
            isDir: true,
            size: 0,
            status: "pending",
          });
        }
      }
    }
  }

  const sortedDirs = Array.from(dirMap.values()).sort(
    (a, b) => a.relPath.split("/").length - b.relPath.split("/").length
  );

  return [...sortedDirs, ...fileTasks];
}

function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = reader.result as string;
      const commaIdx = res.indexOf(",");
      resolve(commaIdx >= 0 ? res.slice(commaIdx + 1) : res);
    };
    reader.onerror = () => reject(new Error("读取文件数据失败"));
    reader.readAsDataURL(file);
  });
}

async function startUploadQueue(rawItems: UploadTaskItem[], expectedServerId = sid()) {
  if (!rawItems.length) return;
  if (sid() !== expectedServerId) {
    ElMessage.warning("服务器已切换，已取消本次上传");
    return;
  }
  if (isUploading.value) {
    ElMessage.warning("已有上传任务正在执行，请先等待或取消");
    return;
  }
  // Always pin uploads to their starting server; switching the selected
  // server must never send the remainder of a batch to another machine.
  const uploadServerId = expectedServerId;
  const baseDir = path.value || "/";
  const normalizedItems = ensureAllParentDirs(rawItems, baseDir);

  uploadQueue.value = normalizedItems;
  showProgressWidget.value = true;
  widgetMinimized.value = false;
  isUploading.value = true;
  abortUpload.value = false;

  const dirTasks = normalizedItems.filter(item => item.isDir);
  const fileTasks = normalizedItems.filter(item => !item.isDir);

  // 1. 优先创建目录结构
  for (const dirItem of dirTasks) {
    if (abortUpload.value) break;
    currentUploadingItem.value = dirItem;
    dirItem.status = "uploading";
    try {
      const res = await api.post(`/servers/${uploadServerId}/files/mkdir`, { path: dirItem.targetFullPath });
      if (res.status === 202) {
        dirItem.status = "unconfirmed";
        dirItem.error = "Agent 已接收，但目录是否创建尚未确认";
      } else if (res.data?.status === "ok") {
        dirItem.status = "success";
      } else {
        throw new Error("Agent 未确认目录创建成功");
      }
    } catch (e: any) {
      const msg = errMsg(e, "");
      if (msg.includes("exist") || msg.includes("已存在")) {
        dirItem.status = "success";
      } else {
        dirItem.status = "error";
        dirItem.error = msg || "创建目录失败";
      }
    }
  }

  // 2. 顺序上传文件
  for (const fileItem of fileTasks) {
    if (abortUpload.value) {
      if (fileItem.status === "pending") {
        fileItem.status = "error";
        fileItem.error = "已取消上传";
      }
      continue;
    }

    currentUploadingItem.value = fileItem;
    fileItem.status = "uploading";

    if (fileItem.size > 2 * 1024 * 1024) {
      fileItem.status = "error";
      fileItem.error = "超过单文件 2MB 上限";
      continue;
    }

    try {
      if (!fileItem.file) throw new Error("文件对象缺失");
      const b64 = await fileToBase64(fileItem.file);
      const res = await api.put(`/servers/${uploadServerId}/files/content`, {
        path: fileItem.targetFullPath,
        content_b64: b64,
      });
      if (res.status === 202) {
        fileItem.status = "unconfirmed";
        fileItem.error = "Agent 已接收，上传结果未确认；请刷新目录核实";
      } else if (res.data?.status === "ok") {
        fileItem.status = "success";
      } else {
        throw new Error("Agent 未确认文件上传成功");
      }
    } catch (e: any) {
      fileItem.status = "error";
      fileItem.error = errMsg(e, "上传失败");
    }
  }

  isUploading.value = false;
  currentUploadingItem.value = null;

  const successCount = uploadSuccessCount.value;
  const failCount = uploadFailCount.value;
  const unconfirmedCount = uploadUnconfirmedCount.value;

  if (failCount === 0 && unconfirmedCount === 0) {
    ElMessage.success(`成功上传全部 ${successCount} 个文件/目录`);
  } else {
    ElMessage.warning(`上传结束：${successCount} 个成功，${failCount} 个失败，${unconfirmedCount} 个待确认（请核实后再重试）`);
  }

  void refresh();
}

function cancelUpload() {
  abortUpload.value = true;
  ElMessage.info("正在停止剩余文件上传…");
}

function closeProgressWidget() {
  showProgressWidget.value = false;
}

// 建目录/新建文件/改名/删除
async function promptMkdir() {
  const serverId = sid();
  const directory = path.value;
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新目录名（将创建在当前目录）", "新建目录", { inputValue: "" });
    value = r.value;
  } catch { return; } // 取消/关闭不做任何操作
  if (!value) return;
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消创建目录");
    return;
  }
  try {
    const res = await api.post(`/servers/${serverId}/files/mkdir`, { path: join(directory, value) });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已创建");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "创建目录失败")); }
}
async function promptNewFile() {
  const serverId = sid();
  const directory = path.value;
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新文件名", "新建文件", { inputValue: "" });
    value = r.value;
  } catch { return; }
  if (!value) return;
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消新建文件");
    return;
  }
  try {
    const res = await api.put(`/servers/${serverId}/files/content`, { path: join(directory, value), content_b64: "" });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已创建");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "创建文件失败")); }
}
async function rename(row: FileEntry) {
  const serverId = sid();
  const directory = path.value;
  const source = join(directory, row.name);
  let value: string;
  try {
    const r = await ElMessageBox.prompt("新名称", "改名", { inputValue: row.name });
    value = r.value;
  } catch { return; }
  if (!value || value === row.name) return;
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，请重新选择文件");
    return;
  }
  try {
    const res = await api.post(`/servers/${serverId}/files/rename`, { from: source, to: join(directory, value) });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已改名");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "改名失败")); }
}
async function remove(row: FileEntry) {
  const serverId = sid();
  const directory = path.value;
  const target = join(directory, row.name);
  const kind = row.dir ? "目录（须为空）" : "文件";
  try {
    await ElMessageBox.confirm(`删除${kind} ${target}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消删除");
    return;
  }
  try {
    const res = await api.delete(`/servers/${serverId}/files`, { data: { path: target, confirm: true } });
    if (res.status === 202) ElMessage.warning("Agent 处理中，请稍后刷新确认");
    else ElMessage.success("已删除");
    refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "删除失败")); }
}
// Vue may reuse this component across server routes. Invalidate outstanding
// directory reads, cancel pending uploads and clear files from the prior host.
watch(sid, () => {
  directoryRequests.invalidate();
  rows.value = [];
  loading.value = false;
  path.value = "/";
  pathInput.value = "/";
  searchQuery.value = "";
  editorOpen.value = false;
  abortUpload.value = true;
});
watch(s, server => {
  if (!server || server.id !== sid() || !supportsFiles(server) || server.status !== "online") return;
  // Wait for the selected server's OS before issuing an absolute path.
  if (path.value === "/" && isWindows(server)) {
    goTo(fileRoot(server));
  } else if (!loading.value && rows.value.length === 0) {
    void refresh();
  }
}, { immediate: true });
onUnmounted(() => {
  directoryRequests.invalidate();
  abortUpload.value = true;
  // 页面卸载时立即 revoke 剩余下载 blob，避免定时器与内存泄漏。
  flushRevokes();
});
</script>
<style scoped>
.file-manager-card { padding: 18px 20px; }
.toolbar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 12px; }
.crumbs { font-size: 14px; min-width: 0; overflow-wrap: anywhere; }
.crumbs a { font-weight: 600; cursor: pointer; color: var(--ink-2); }
.crumbs a:hover { color: var(--brand); }
.grow { flex: 1; min-width: 12px; }
.path-bar { margin-bottom: 12px; max-width: 600px; }
.quick-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 14px; padding: 8px 12px; background: var(--hover); border: 1px solid var(--border); border-radius: 8px; }
.quick-label { font-size: 12px; color: var(--ink-3); font-weight: 500; }
.qpill { font-size: 12px; font-family: monospace; background: var(--surface); color: var(--ink-2); border: 1px solid var(--border); border-radius: 6px; padding: 2px 8px; cursor: pointer; transition: all .15s ease; display: inline-flex; align-items: center; gap: 4px; }
.qpill:hover { border-color: var(--brand); color: var(--brand); }
.qpill.bookmark { background: var(--brand-bg); border-color: transparent; color: var(--brand); font-weight: 500; }
.bdel { border: 0; background: none; cursor: pointer; color: var(--ink-3); font-size: 14px; line-height: 1; padding: 0; margin-left: 2px; }
.bdel:hover { color: var(--bad); }
.bookmark-add { border: 0; background: none; cursor: pointer; color: var(--brand); font-size: 12px; font-weight: 500; padding: 2px 6px; border-radius: 4px; }
.bookmark-add:hover { background: var(--hover); }
.files-table { margin-top: 4px; }
/* 文件行 hover / 选中反馈：与暗色主题变量保持一致 */
:deep(.el-table .file-row:hover > td.el-table__cell) { background: var(--brand-bg) !important; }
:deep(.el-table .file-row.current-row > td.el-table__cell) { background: var(--brand-bg) !important; box-shadow: inset 2px 0 0 var(--brand); }
.fname { cursor: pointer; display: inline-flex; align-items: center; gap: 8px; color: var(--ink); text-decoration: none; font-size: 13px; }
.fname:hover { color: var(--brand); }
.fname:hover .ftext { text-decoration: underline; }
.ficon { width: 16px; height: 16px; flex-shrink: 0; }
.ficon.dir { color: var(--warn); }
.ficon.file { color: var(--ink-3); }
.mono :deep(textarea) { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; }
/* 代码/日志预览弹窗：统一语义色变量 */
.file-editor-dialog :deep(.el-dialog__body) { padding-top: 12px; }
.editor-meta { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; overflow-wrap: anywhere; }
.editor-hint { flex-shrink: 0; }
.file-editor-dialog :deep(.el-textarea__inner) {
  background: var(--term-bg);
  color: var(--term-fg);
  border-color: var(--border);
  line-height: 1.6;
}
.editor-footer { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; width: 100%; }
.editor-footer-actions { display: flex; gap: 8px; flex-wrap: wrap; }

/* 拖拽上传遮罩 & 动效 */
.file-manager-card {
  position: relative;
  transition: all 0.25s ease;
}
.file-manager-card.is-dragging-over {
  border-color: var(--brand);
  box-shadow: 0 0 0 2px var(--brand-bg), 0 10px 28px rgba(59, 130, 246, 0.2);
}
.drag-upload-overlay {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 50;
  border-radius: 12px;
  background: var(--surface);
  opacity: 0.96;
  backdrop-filter: blur(10px);
  display: flex;
  align-items: center;
  justify-content: center;
  border: 2px dashed var(--brand);
  animation: dashPulse 2s infinite ease-in-out;
  pointer-events: none;
}
.drag-overlay-content {
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  max-width: 480px;
  padding: 24px;
}
.drag-icon-pulse {
  width: 72px;
  height: 72px;
  border-radius: 50%;
  background: var(--brand-bg);
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--brand);
  animation: floatBounce 2s infinite ease-in-out;
  box-shadow: 0 0 20px rgba(59, 130, 246, 0.25);
}
.drag-icon {
  width: 38px;
  height: 38px;
}
.drag-title {
  font-size: 18px;
  font-weight: 700;
  color: var(--ink);
}
.drag-path {
  font-size: 13px;
  color: var(--brand);
  background: var(--brand-bg);
  padding: 4px 12px;
  border-radius: 6px;
  word-break: break-all;
}
.drag-features {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: center;
  margin-top: 4px;
}
.drag-badge {
  font-size: 11px;
  color: var(--ink-2);
  background: var(--hover);
  border: 1px solid var(--border);
  border-radius: 20px;
  padding: 2px 10px;
}

@keyframes floatBounce {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-8px); }
}
@keyframes dashPulse {
  0%, 100% { border-color: var(--brand); }
  50% { border-color: #38bdf8; }
}

/* 上传进度悬浮窗 */
.upload-progress-widget {
  position: fixed;
  right: 24px;
  bottom: 24px;
  z-index: 2000;
  width: 380px;
  max-width: calc(100vw - 48px);
  border-radius: 10px;
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.2);
  border: 1px solid var(--border);
  background: var(--surface);
  overflow: hidden;
  padding: 0;
  display: flex;
  flex-direction: column;
}
.widget-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 14px;
  background: var(--hover);
  border-bottom: 1px solid var(--border);
  cursor: pointer;
  user-select: none;
}
.widget-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.widget-spinner {
  width: 14px;
  height: 14px;
  border: 2px solid var(--brand-bg);
  border-top-color: var(--brand);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to { transform: rotate(360deg); }
}
.widget-count {
  font-size: 12px;
  color: var(--ink-3);
  font-weight: 500;
}
.widget-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
.w-btn {
  background: none;
  border: none;
  cursor: pointer;
  padding: 4px;
  color: var(--ink-3);
  border-radius: 4px;
  display: flex;
  align-items: center;
}
.w-btn:hover {
  background: var(--border);
  color: var(--ink);
}
.widget-progress-bar {
  padding: 12px 14px 6px;
}
.widget-stats {
  display: flex;
  justify-content: space-between;
  font-size: 11px;
  margin-top: 6px;
}
.widget-current {
  padding: 4px 14px 8px;
  font-size: 11px;
  color: var(--brand);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.widget-details-list {
  max-height: 200px;
  overflow-y: auto;
  border-top: 1px solid var(--border);
  background: var(--bg);
}
.widget-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 14px;
  border-bottom: 1px solid var(--border);
  font-size: 12px;
}
.item-left {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow: hidden;
  flex: 1;
  margin-right: 8px;
}
.item-icon {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}
.item-icon.dir { color: var(--warn); }
.item-icon.file { color: var(--ink-3); }
.item-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  color: var(--ink);
}
.item-right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}
.item-size {
  font-size: 11px;
}
.item-badge {
  font-size: 10px;
  padding: 1px 6px;
  border-radius: 4px;
  font-weight: 500;
}
.item-badge.pending { background: var(--hover); color: var(--ink-3); }
.item-badge.uploading { background: var(--brand-bg); color: var(--brand); }
.item-badge.success { background: var(--ok-bg); color: var(--ok); }
.item-badge.error { background: var(--bad-bg); color: var(--bad); cursor: help; }
.widget-footer {
  padding: 6px 14px;
  border-top: 1px solid var(--border);
  display: flex;
  justify-content: flex-end;
  background: var(--surface);
}

.text-success { color: var(--ok); }
.text-danger { color: var(--bad); }

.drag-fade-enter-active, .drag-fade-leave-active {
  transition: opacity 0.2s ease, transform 0.2s ease;
}
.drag-fade-enter-from, .drag-fade-leave-to {
  opacity: 0;
  transform: scale(0.98);
}
.slide-up-enter-active, .slide-up-leave-active {
  transition: all 0.25s cubic-bezier(0.16, 1, 0.3, 1);
}
.slide-up-enter-from, .slide-up-leave-to {
  opacity: 0;
  transform: translateY(16px);
}
</style>
