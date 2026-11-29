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
            <el-checkbox v-model="showHidden" size="small">显示隐藏文件</el-checkbox>
            <el-input v-model="searchQuery" placeholder="当前目录筛选..." clearable size="small" style="width:160px" />
            <el-dropdown trigger="click" @command="onSearchCommand">
              <el-button size="small">
                搜索 <ChevronDown :size="12" style="margin-left:4px;" />
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="name">全目录递归搜索（按文件名）</el-dropdown-item>
                  <el-dropdown-item command="content">全目录递归搜索（按文件内容）</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button size="small" :disabled="!segs.length" @click="goUp">上一级</el-button>
            <el-button size="small" @click="refresh">刷新</el-button>
            <el-button size="small" @click="promptMkdir">新建目录</el-button>
            <el-button size="small" @click="promptNewFile">新建文件</el-button>
            <el-button size="small" @click="openTerminalHere" title="在新终端标签中打开当前目录">
              <TerminalSquare :size="14" style="margin-right:4px;" />在终端打开此目录
            </el-button>
            <el-dropdown v-if="canArchive" trigger="click" @command="onArchiveCommand">
              <el-button size="small">
                打包压缩 <ChevronDown :size="12" style="margin-left:4px;" />
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="tar.gz">打包当前目录为 tar.gz（不含子目录）</el-dropdown-item>
                  <el-dropdown-item command="zip">打包当前目录为 zip（不含子目录）</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>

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
            <div v-if="windows && driveLetters.length" class="drive-switcher">
              <span class="drive-label">盘符:</span>
              <el-button
                v-for="d in driveLetters"
                :key="d"
                size="small"
                :type="path.toUpperCase().startsWith(d) ? 'primary' : 'default'"
                plain
                @click="goTo(d + '\\')"
              >{{ d }}</el-button>
            </div>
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

          <el-table
            :data="displayRows"
            v-loading="loading"
            size="small"
            class="files-table"
            row-class-name="file-row"
            highlight-current-row
            @row-dblclick="(r: any) => openRow(r)"
            @selection-change="onSelectionChange"
          >
            <el-table-column type="selection" width="42" />
            <el-table-column label="名称" min-width="260">
              <template #default="{ row }">
                <a class="fname" @click.prevent="openRow(row)">
                  <Folder v-if="row.dir" class="ficon dir" /><FileImage v-else-if="isImage(row.name)" class="ficon image" /><FileText v-else class="ficon file" />
                  <span class="ftext">{{ row.name }}</span>
                  <span v-if="row.is_symlink" class="symlink-badge" :title="row.link_target ? '-> ' + row.link_target : '软链接'">链接</span>
                  <span v-if="row.is_symlink && row.link_target" class="symlink-target mono" :title="row.link_target">-&gt; {{ row.link_target }}</span>
                </a>
              </template>
            </el-table-column>
            <el-table-column label="大小" width="110">
              <template #default="{ row }">{{ row.dir ? '—' : fmtBytes(row.size) }}</template>
            </el-table-column>
            <el-table-column label="权限" width="90">
              <template #default="{ row }"><span class="mono muted">{{ row.mode || '—' }}</span></template>
            </el-table-column>
            <el-table-column label="修改时间" width="180">
              <template #default="{ row }"><span class="muted">{{ fmtTime(row.mod_time) }}</span></template>
            </el-table-column>
            <el-table-column label="操作" width="270" align="right">
              <template #default="{ row }">
                <el-button v-if="!row.dir && isImage(row.name)" link size="small" @click="previewImage(row)">预览</el-button>
                <el-button v-if="!row.dir" link type="primary" size="small" @click="edit(row)">编辑</el-button>
                <el-button v-if="canExtract(row)" link type="warning" size="small" :loading="extracting === row.name" @click="extractArchive(row)">解压</el-button>
                <el-button v-if="canPack(row)" link type="warning" size="small" :loading="packingKey === packKey(row)" @click="promptPack(row)">压缩</el-button>
                <el-button v-if="!windows && !row.dir && isScript(row.name)" link type="success" size="small" :loading="runningScript === row.name" @click="runScript(row)">执行脚本</el-button>
                <el-button v-if="!row.dir" link size="small" @click="download(join(path, row.name), row.name, sid())">下载</el-button>
                <el-button link size="small" @click="rename(row)">改名</el-button>
                <el-dropdown trigger="click" @command="(c: string) => onRowCommand(c, row)">
                  <el-button link size="small">更多<ChevronDown :size="11" style="margin-left:2px;" /></el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="perm">权限/属性</el-dropdown-item>
                      <el-dropdown-item v-if="canExtract(row)" command="extract">解压到当前目录</el-dropdown-item>
                      <el-dropdown-item v-if="canPack(row)" command="pack">打包压缩…</el-dropdown-item>
                      <el-dropdown-item command="copy">复制到…</el-dropdown-item>
                      <el-dropdown-item command="move">移动到…</el-dropdown-item>
                      <el-dropdown-item v-if="!windows && !row.dir && isScript(row.name)" command="script">执行脚本</el-dropdown-item>
                      <el-dropdown-item command="delete" divided>删除</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !displayRows.length" :description="searchQuery ? '未找到匹配文件' : '空目录'" />

          <!-- 悬浮批量操作栏 -->
          <transition name="slide-up">
            <div v-if="selectedRows.length" class="bulk-bar">
              <span class="bulk-count">已选 <strong>{{ selectedRows.length }}</strong> 项</span>
              <el-button size="small" type="danger" plain :loading="bulkBusy" @click="bulkDelete">批量删除</el-button>
              <el-button size="small" :loading="bulkBusy" @click="openBulkPerm">批量 chmod</el-button>
              <el-button size="small" :disabled="bulkBusy" @click="openTransfer('copy')">复制到…</el-button>
              <el-button size="small" :disabled="bulkBusy" @click="openTransfer('move')">移动到…</el-button>
              <el-dropdown v-if="canArchive" trigger="click" :disabled="bulkBusy" @command="(c: string) => bulkPack(c)">
                <el-button size="small">批量打包<ChevronDown :size="11" style="margin-left:3px;" /></el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="tar.gz">tar.gz</el-dropdown-item>
                    <el-dropdown-item command="zip">zip</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
              <el-button
                v-if="archiveCap"
                size="small"
                type="primary"
                plain
                :disabled="bulkBusy || downloading || !selectedRows.length"
                :loading="bulkDownloadBusy"
                @click="bulkDownload"
              >打包下载</el-button>
              <el-button link size="small" @click="clearSelection">取消选择</el-button>
            </div>
          </transition>

          <!-- 复制到 / 移动到（原生接口，支持批量逐项执行并汇总） -->
          <el-dialog v-model="transferOpen" :title="transferMode === 'copy' ? '复制到…' : '移动到…'" width="560px" destroy-on-close>
            <div class="transfer-meta muted">
              共 {{ transferTargets.length }} 项：<span class="mono transfer-names">{{ transferNames }}</span>
            </div>
            <el-form label-position="top" size="small" @submit.prevent>
              <el-form-item :label="transferTargets.length === 1 && !transferTargets[0].dir
                ? (transferMode === 'copy' ? '目标路径（含文件名，可改名）' : '目标路径（含文件名，可改名）')
                : (transferMode === 'copy' ? '目标目录（各项将被复制到该目录内）' : '目标目录（各项将被移动进该目录）')">
                <el-input
                  v-model="transferDst"
                  class="mono"
                  :placeholder="windows ? '例如 D:\\backup\\a.txt' : '例如 /tmp/dest'"
                  @keyup.enter="submitTransfer"
                />
              </el-form-item>
            </el-form>
            <div class="muted transfer-hint">输入绝对路径；单文件默认填当前目录 + 文件名，批量填目标目录（如 /tmp/dest），目标目录需已存在。</div>
            <template #footer>
              <el-button @click="transferOpen = false">取消</el-button>
              <el-button type="primary" :loading="transferBusy" @click="submitTransfer">
                {{ transferMode === 'copy' ? '开始复制' : '开始移动' }}
              </el-button>
            </template>
          </el-dialog>
        </div>

          <el-dialog
            v-model="editorOpen"
            :title="`编辑 ${editName}${editorDirty ? ' ●' : ''}`"
            width="72%"
            destroy-on-close
            class="file-editor-dialog"
            :before-close="onEditorBeforeClose"
          >
            <div class="editor-meta">
              <span class="muted">{{ editPath }} · {{ editSize }} 字节 · 权限 {{ editMode }} · 上限 2MB</span>
              <span class="muted editor-hint">支持按 Tab 键插入空格<span v-if="editorDirty" class="dirty-flag"> · 未保存修改</span></span>
            </div>
            <div class="editor-code-area">
              <div ref="gutterRef" class="editor-gutter" aria-hidden="true"><div v-for="n in lineNumbers" :key="n">{{ n }}</div></div>
              <el-input ref="editorInputRef" v-model="editContent" type="textarea" :rows="22" class="mono" resize="none" @scroll="onEditorScroll" @keydown.tab.prevent="onEditorTab" />
            </div>
            <template #footer>
            <div class="editor-footer">
              <el-checkbox v-model="backupBeforeSave">保存前备份原文件（.bak）</el-checkbox>
              <div class="editor-footer-actions">
                <el-button @click="cancelEdit">取消</el-button>
                <el-button type="primary" :loading="saving" @click="saveEdit">保存（原子替换）</el-button>
              </div>
            </div>
          </template>
        </el-dialog>

        <!-- 大文件提示：不做在线编辑，给出末尾查看/下载 -->
        <el-dialog v-model="largeOpen" title="文件超过 2MB 在线编辑限制" width="520px">
          <p class="large-tip">{{ largeName }}（{{ fmtBytes(largeSize) }}）超过 2MB，无法在浏览器中直接编辑，避免占用内存或截断内容。</p>
          <template #footer>
            <el-button @click="largeOpen = false">关闭</el-button>
            <el-button v-if="!windows" type="primary" :loading="tailLoading" @click="viewTail">查看末尾 300 行</el-button>
            <el-button @click="download(largePath, largeName, largeServerId)">下载文件</el-button>
          </template>
        </el-dialog>

        <!-- 末尾 300 行只读预览 -->
        <el-dialog v-model="tailOpen" :title="`${tailName} · 末尾 300 行`" width="76%" class="file-editor-dialog">
          <el-alert v-if="tailTruncated" type="warning" :closable="false" show-icon title="输出较长，仅展示末尾 300 行（只读）" />
          <el-input :model-value="tailContent" type="textarea" :rows="22" readonly class="mono" />
          <template #footer>
            <el-button @click="tailOpen = false">关闭</el-button>
            <el-button type="primary" @click="download(largePath, largeName, largeServerId)">下载完整文件</el-button>
          </template>
        </el-dialog>

        <!-- 图片轻量预览（base64，>5MB 拒绝） -->
        <el-dialog v-model="imageOpen" :title="`预览 ${imageName}`" width="70%" class="image-preview-dialog">
          <div v-if="imgError" class="img-err">{{ imgError }}</div>
          <img v-else-if="imageDataUrl" :src="imageDataUrl" :alt="imageName" class="preview-img" />
          <el-skeleton v-else :rows="12" animated />
        </el-dialog>

        <!-- 权限/属性弹窗 -->
        <el-dialog v-model="permOpen" title="权限/属性" width="600px" destroy-on-close>
          <div class="perm-head">
            <div class="perm-target mono">{{ permTarget }}</div>
            <div class="muted">{{ permEntry?.dir ? '目录' : '文件' }} · {{ permEntry ? fmtBytes(permEntry.size) : '' }} · 修改时间 {{ permEntry ? fmtTime(permEntry.mod_time) : '' }}</div>
          </div>
          <el-form label-position="top" size="small">
            <el-form-item label="权限（八进制，如 0755 / 0644）">
              <el-input v-model="permOctal" class="mono" maxlength="4" style="width:180px" @input="onOctalInput" />
            </el-form-item>
            <el-form-item label="rwx 勾选（与八进制联动）">
              <div class="perm-grid">
                <div v-for="g in permGroups" :key="g.key" class="perm-group">
                  <div class="perm-group-title">{{ g.label }}</div>
                  <el-checkbox v-for="(flag, i) in g.flags" :key="flag" v-model="permBits[g.key][i]" @change="syncBitsToOctal">{{ flag }}</el-checkbox>
                </div>
              </div>
            </el-form-item>
            <el-form-item label="所有者:用户组（chown，仅 Linux）">
              <el-input v-model="permOwner" class="mono" placeholder="如 root:root，留空不改" :disabled="windows" />
            </el-form-item>
          </el-form>
          <div class="stat-box">
            <div class="stat-title">stat / SHA-256</div>
            <div v-if="statText" class="stat-content mono">{{ statText }}</div>
            <div v-else class="muted">点击「读取属性」获取 stat 与校验值</div>
            <div class="stat-ops">
              <el-button size="small" :loading="statLoading" @click="loadStat">读取属性</el-button>
              <el-button v-if="sha256" size="small" @click="copyStr(sha256)">复制 SHA-256</el-button>
            </div>
            <div v-if="sha256" class="sha mono">SHA-256: {{ sha256 }}</div>
          </div>
          <template #footer>
            <el-button @click="permOpen = false">取消</el-button>
            <el-button type="primary" :loading="permSaving" @click="applyPerm">应用更改</el-button>
          </template>
        </el-dialog>

        <!-- 全目录递归搜索结果 -->
        <el-dialog v-model="searchOpen" :title="searchTitle" width="80%" class="search-dialog">
          <div class="search-meta muted">{{ searchHint }}</div>
          <el-table :data="searchResults" v-loading="searching" size="small" max-height="52vh">
            <el-table-column label="路径" min-width="380">
              <template #default="{ row }"><span class="mono search-path">{{ row }}</span></template>
            </el-table-column>
            <el-table-column label="操作" width="160" align="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="jumpToResult(row)">跳转目录</el-button>
                <el-button link size="small" @click="openResultFile(row)">打开编辑</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!searching && !searchResults.length" description="无匹配结果" :image-size="60" />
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
                <span>{{ fmtBytes(uploadedBytes) }} / {{ fmtBytes(totalUploadBytes) }}（{{ overallPercentage }}%）</span>
                <span v-if="uploadFailCount > 0" class="text-danger">{{ uploadFailCount }} 项失败</span>
                <span v-if="uploadUnconfirmedCount > 0" class="text-warning">{{ uploadUnconfirmedCount }} 项待确认</span>
              </div>
              <div v-if="isUploading && currentUploadingItem && !currentUploadingItem.isDir" class="widget-current mono">
                当前文件: {{ (currentFileUploaded / 1048576).toFixed(2) }}/{{ (currentFileTotal / 1048576).toFixed(2) }} MB · {{ currentFilePercentage }}%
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
              <el-button link type="danger" size="small" @click="cancelUpload">取消上传</el-button>
            </div>
          </div>
        </transition>

        <!-- 大文件下载进度浮窗 -->
        <transition name="slide-up">
          <div v-if="showDownloadWidget" class="upload-progress-widget card download-widget">
            <div class="widget-header">
              <div class="widget-title">
                <span class="widget-spinner" v-if="downloading"></span>
                <CheckCircle2 v-else :size="16" class="text-success" />
                <span>{{ downloading ? '正在下载文件…' : '下载完成' }}</span>
              </div>
            </div>
            <div class="widget-progress-bar">
              <el-progress :percentage="downloadPercentage" :status="downloading ? '' : 'success'" :stroke-width="6" />
              <div class="widget-stats muted">
                <span class="mono" :title="downloadName">{{ downloadName }}</span>
                <span>{{ fmtBytes(downloadLoaded) }} / {{ fmtBytes(downloadTotal) }}（{{ downloadPercentage }}%）</span>
              </div>
            </div>
            <div v-if="downloading" class="widget-footer">
              <el-button link type="danger" size="small" @click="cancelDownload">取消下载</el-button>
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
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import {
  FileText, FileImage, Folder, UploadCloud, FileUp, FolderUp,
  ChevronDown, ChevronUp, CheckCircle2, AlertCircle, X, TerminalSquare
} from "lucide-vue-next";
import { api, copyText, errMsg, fmtBytes, fmtTime } from "../api";
import StatusBanner from "../components/StatusBanner.vue";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
import { createRequestEpoch } from "../utils/requestEpoch";
import { filePathParts, fileRoot, isWindows, joinFilePath, normalizeFilePath, parentFilePath, supportsFiles } from "../utils/nodePlatform";
const route = useRoute();
const router = useRouter();
const { server: s } = useServer(() => route.params.id as string);
const sid = () => route.params.id as string;
const filesCap = computed(() => supportsFiles(s.value));

interface FileEntry { name: string; size: number; dir: boolean; mode: string; mod_time: string; is_symlink?: boolean; link_target?: string; }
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
  let list = rows.value;
  if (!showHidden.value) list = list.filter(r => !r.name.startsWith("."));
  if (!searchQuery.value.trim()) return list;
  const q = searchQuery.value.trim().toLowerCase();
  return list.filter(r => r.name.toLowerCase().includes(q));
});

const showHidden = ref(true);
const driveLetters = computed<string[]>(() => {
  if (!windows.value) return [];
  const set = new Set<string>();
  for (const d of s.value?.last_metrics?.disks ?? []) {
    const m = /^([a-z]):[\\/]/i.exec(d.path || "");
    if (m) set.add(m[1].toUpperCase() + ":");
  }
  return Array.from(set).sort();
});

// 分块阈值与大小：> 1.5 MiB 走分块，单块 2 MiB（base64 后约 2.67 MiB < 4 MiB 上限）。
const CHUNK_THRESHOLD = 1.5 * 1024 * 1024;
const CHUNK_SIZE = 2 * 1024 * 1024;

const pathParts = computed(() => filePathParts(path.value, windows.value));
const segs = computed(() => pathParts.value.segments);
function prefix(i: number) { return pathParts.value.root + segs.value.slice(0, i + 1).join(windows.value ? "\\" : "/"); }
function join(dir: string, name: string) { return joinFilePath(dir, name, windows.value); }

/** 所有进入 Shell 的路径/文件名都先 base64 编码，远端 base64 -d 还原；绝不拼接进命令。 */
function b64Shell(s: string): string { return btoa(unescape(encodeURIComponent(s))).replace(/=+$/, ""); }
function shellVal(s: string): string { return `$(printf '%s' '${b64Shell(s)}' | base64 -d)`; }
function b64Arg(s: string): string { return btoa(unescape(encodeURIComponent(s))); }
function shQuote(s: string): string { return `'${s.replace(/'/g, "'\\''")}'`; }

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
    clearSelection();
    if (data.truncated) ElMessage.warning("目录条目过多，仅显示前 2000 项");
  } catch (e: unknown) {
    if (!directoryRequests.isCurrent(request) || sid() !== serverId || path.value !== directory) return;
    ElMessage.error(errMsg(e, "读取目录失败"));
    rows.value = []; // Never expose stale rows as actionable files.
    clearSelection();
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
  clearSelection();
  void refresh();
}
function goUp() { goTo(parentFilePath(path.value, windows.value)); }
function openRow(row: FileEntry) {
  if (row.dir) goTo(join(path.value, row.name));
  else if (isImage(row.name)) void previewImage(row);
  else edit(row);
}
function openTerminalHere() {
  router.push(`/servers/${encodeURIComponent(sid())}/terminal?path=${encodeURIComponent(path.value)}`);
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
const gutterRef = ref();
const editorDirty = ref(false);
const decodedOriginal = ref("");
const lineNumbers = computed(() => {
  const count = Math.max(1, editContent.value.split("\n").length);
  return Array.from({ length: count }, (_, i) => i + 1);
});
watch(editContent, v => { editorDirty.value = v !== decodedOriginal.value; });
/** 关闭前若有未保存改动则弹确认；确认后清理脏标记再放行。 */
async function onEditorBeforeClose(done: () => void) {
  if (editorDirty.value) {
    try {
      await ElMessageBox.confirm("有未保存的修改，确定要关闭编辑器吗？", "未保存的修改", {
        type: "warning", confirmButtonText: "放弃修改并关闭", cancelButtonText: "继续编辑",
      });
    } catch { return; }
  }
  editorDirty.value = false;
  done();
}

/** 取消按钮复用关闭确认逻辑（before-close 只在点遮罩/右上角 X 时触发）。 */
function cancelEdit() {
  if (editorDirty.value) void onEditorBeforeClose(() => { editorOpen.value = false; });
  else { editorDirty.value = false; editorOpen.value = false; }
}

function onEditorScroll(e: Event) {
  const gutter = gutterRef.value as HTMLElement | null;
  if (gutter) gutter.scrollTop = (e.target as HTMLElement).scrollTop;
}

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
  if (row.is_symlink && !row.dir) {
    ElMessage.warning(
      row.link_target
        ? `“${row.name}” 是指向 ${row.link_target} 的软链接，软链接禁止覆写，请直接编辑目标文件。`
        : `“${row.name}” 是软链接，软链接禁止覆写，请直接编辑目标文件。`,
    );
    return;
  }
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
    const size = data.size ?? 0;
    if (size > 2 * 1024 * 1024) {
      largePath.value = p; largeName.value = row.name; largeSize.value = size;
      largeServerId.value = serverId; largeOpen.value = true;
      return;
    }
    editPath.value = p; editName.value = row.name; editServerId.value = serverId;
    editSize.value = size; editMode.value = data.mode ?? "";
    originalContentB64.value = data.content_b64 || "";
    decodedOriginal.value = decodeB64(data.content_b64);
    editContent.value = decodedOriginal.value;
    editorDirty.value = false;
    editorOpen.value = true;
  } catch (e: unknown) { ElMessage.error(errMsg(e, "读取失败")); }
}
function decodeB64(b64: string): string {
  try { return decodeURIComponent(escape(atob(b64))); } catch { return atob(b64); }
}
function encodeB64(text: string): string {
  return btoa(unescape(encodeURIComponent(text)));
}

const largeOpen = ref(false);
const largeName = ref("");
const largeSize = ref(0);
const largePath = ref("");
const largeServerId = ref("");
const tailOpen = ref(false);
const tailName = ref("");
const tailContent = ref("");
const tailTruncated = ref(false);
const tailLoading = ref(false);
async function viewTail() {
  const p = largePath.value;
  const serverId = largeServerId.value;
  if (!p || !serverId || windows.value) return;
  tailLoading.value = true;
  try {
    // 路径与文件名以 base64 传入，远端还原后再交给 tail。
    const res = await runExecAndWait(serverId, `tail -n 300 -- ${shellVal(p)}`);
    if (!res.ok) throw new Error(res.output);
    const all = res.output || "(空)";
    const lines = all.split("\n");
    tailTruncated.value = lines.length > 300;
    tailContent.value = lines.slice(-300).join("\n");
    tailName.value = largeName.value;
    tailOpen.value = true;
  } catch (e: unknown) { ElMessage.error(errMsg(e, "读取末尾失败")); }
  finally { tailLoading.value = false; }
}

// 图片预览：base64 内容为 data URL，超过 5MB 保护（先按 base64 字符数粗判再精判字节数）。
const IMAGE_EXT = /\.(png|jpe?g|gif|webp|svg)$/i;
function isImage(name: string): boolean { return IMAGE_EXT.test(name); }
const imageOpen = ref(false);
const imageName = ref("");
const imageDataUrl = ref("");
const imgError = ref("");
function mimeForImage(name: string): string {
  const l = name.toLowerCase();
  if (l.endsWith(".png")) return "image/png";
  if (l.endsWith(".jpg") || l.endsWith(".jpeg")) return "image/jpeg";
  if (l.endsWith(".gif")) return "image/gif";
  if (l.endsWith(".webp")) return "image/webp";
  return "image/svg+xml";
}
async function previewImage(row: FileEntry) {
  const serverId = sid();
  const p = join(path.value, row.name);
  imageName.value = row.name; imageDataUrl.value = ""; imgError.value = ""; imageOpen.value = true;
  try {
    const { data, status } = await api.get(`/servers/${serverId}/files/content`, { params: { path: p } });
    if (status === 202) throw new Error("Agent 仍在读取，请稍后重试");
    if (data?.status !== "ok" || typeof data.content_b64 !== "string") throw new Error("未返回有效图片内容");
    if (sid() !== serverId) return;
    const bytes = Math.floor(data.content_b64.length * 3 / 4);
    if (bytes > 5 * 1024 * 1024) throw new Error("图片超过 5MB，已跳过在线预览，请下载后查看");
    imageDataUrl.value = `data:${mimeForImage(row.name)};base64,${data.content_b64}`;
  } catch (e: unknown) { imgError.value = errMsg(e, "图片预览失败"); }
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
    decodedOriginal.value = editContent.value;
    editorDirty.value = false;
    editorOpen.value = false;
    void refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "保存失败")); }
  finally { saving.value = false; }
}

// ==================== 多选 / 批量操作 / 压缩包 ====================
const selectedRows = ref<FileEntry[]>([]);
const bulkBusy = ref(false);
const bulkDownloadBusy = ref(false);
function onSelectionChange(rows: FileEntry[]) { selectedRows.value = rows || []; }
function clearSelection() { selectedRows.value = []; }
const extracting = ref("");
const packingKey = ref("");
const runningScript = ref("");
function isArchive(name: string): boolean {
  const l = name.toLowerCase();
  return l.endsWith(".zip") || l.endsWith(".tar.gz") || l.endsWith(".tgz") || l.endsWith(".tar") || l.endsWith(".tar.bz2");
}
function isScript(name: string): boolean { return /\.sh$/i.test(name); }
function packKey(row: FileEntry): string { return join(path.value, row.name); }

/** 二期：原生打包/解压（file_ops.archive.v1），Linux/Windows 通用；旧 Linux 节点回退 shell。 */
const archiveCap = computed(() => s.value?.capabilities?.["file_ops.archive.v1"] === true);
const canArchive = computed(() => archiveCap.value || !windows.value);
function canExtract(row: FileEntry): boolean { return !row.dir && isArchive(row.name) && canArchive.value; }
function canPack(row: FileEntry): boolean { return !row.dir && !isArchive(row.name) && canArchive.value; }
/** 原生接口不存在（旧 Master/Agent）时才回退，避免逻辑失败被重复执行。 */
function nativeUnavailable(e: unknown): boolean {
  const status = (e as { response?: { status?: number } })?.response?.status;
  return status === 404 || status === 405 || status === 501;
}
function cmdOk(res: { ok: boolean; output: string }, fail: string) {
  if (!res.ok) throw new Error(res.output || fail);
  return res.output;
}

/** 解压：优先原生 extract，旧 Linux 节点回退 shell；目录与文件名 base64 编码防注入。 */
async function extractArchive(row: FileEntry) {
  const serverId = sid();
  const directory = path.value;
  try {
    await ElMessageBox.confirm(`解压文件 “${row.name}” 到当前目录（${directory}）？`, "解压压缩包", {
      type: "info", confirmButtonText: "开始解压", cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消解压");
    return;
  }
  extracting.value = row.name;
  try {
    if (archiveCap.value) {
      try {
        const res = await api.post(`/servers/${serverId}/files/extract`, { src: join(directory, row.name), dst: directory });
        if (res.status === 202) throw new Error("Agent 仍在解压，结果未确认");
        if (res.data?.status !== "ok") throw new Error(res.data?.error || "Agent 未确认解压完成");
        ElMessage.success(`“${row.name}” 解压完成`);
        void refresh();
        return;
      } catch (e: unknown) {
        // 原生接口不存在时才降级到 shell；Windows 没有 shell 退路，直接报错。
        if (windows.value || !nativeUnavailable(e)) throw e;
      }
    }
    if (windows.value) { ElMessage.warning("当前节点不支持解压"); return; }
    const l = row.name.toLowerCase();
    const dir = shellVal(directory);
    const file = shellVal(row.name);
    let cmd: string;
    if (l.endsWith(".zip")) cmd = `cd ${dir} && unzip -o -- ${file}`;
    else if (l.endsWith(".tar.gz") || l.endsWith(".tgz")) cmd = `cd ${dir} && tar -xzf ${file}`;
    else if (l.endsWith(".tar.bz2")) cmd = `cd ${dir} && tar -xjf ${file}`;
    else if (l.endsWith(".tar")) cmd = `cd ${dir} && tar -xf ${file}`;
    else throw new Error("不支持的压缩包格式");
    cmdOk(await runExecAndWait(serverId, cmd), "解压失败");
    ElMessage.success(`“${row.name}” 解压完成`);
    void refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "解压失败")); }
  finally { extracting.value = ""; }
}

/** 打包：所有名称 base64 传参；输出名做白名单校验，杜绝路径穿越与 Shell 注入。 */
function safeArchiveName(): string | null {
  const n = `files_${Date.now()}`;
  return /^[A-Za-z0-9_.-]+$/.test(n) ? n : null;
}
function archiveCmd(kind: string, names: string[], dir: string): string {
  const base = safeArchiveName();
  if (!base) throw new Error("非法的压缩包名称");
  const ext = kind === "zip" ? "zip" : "tar.gz";
  const outName = `${base}.${ext}`;
  const arr = `[${names.map(n => `'${b64Arg(n)}'`).join(",")}]`;
  const decode = `NAMES=(); for n in ${arr}; do NAMES+=("$(printf '%s' "$n" | base64 -d)"); done`;
  const cd = `cd ${shellVal(dir)}`;
  const cmd = kind === "zip"
    ? `printf '%s\\n' "\${NAMES[@]}" | zip -q -r ${shQuote(outName)} -@`
    : `tar -czf ${shQuote(outName)} -- "\${NAMES[@]}"`;
  return `${decode} && ${cd} && ${cmd}`;
}
async function promptPack(row: FileEntry) {
  try {
    await ElMessageBox.confirm(`将 “${row.name}” 打包压缩为 tar.gz 到当前目录？`, "打包压缩", {
      type: "info", confirmButtonText: "开始打包", cancelButtonText: "取消",
    });
  } catch { return; }
  await packSelected("tar.gz", [row]);
}
async function onArchiveCommand(kind: string) {
  if (kind !== "tar.gz" && kind !== "zip") return;
  const targets = rows.value.filter(r => !r.dir);
  if (!targets.length) { ElMessage.warning("当前目录没有可打包的文件"); return; }
  await packSelected(kind, targets);
}
async function bulkPack(kind: string) {
  if (kind !== "tar.gz" && kind !== "zip") return;
  const targets = selectedRows.value;
  if (!targets.length) return;
  await packSelected(kind, targets);
}
async function packSelected(kind: string, targets: FileEntry[]) {
  const serverId = sid();
  const directory = path.value;
  if (!canArchive.value) { ElMessage.warning("当前节点不支持打包压缩"); return; }
  if (!targets.length) return;
  const key = `${kind}:${directory}`;
  packingKey.value = key;
  try {
    const base = safeArchiveName();
    if (!base) throw new Error("非法的压缩包名称");
    const dst = join(directory, `${base}.${kind === "zip" ? "zip" : "tar.gz"}`);
    if (archiveCap.value) {
      try {
        const res = await api.post(`/servers/${serverId}/files/archive`, {
          srcs: targets.map(r => join(directory, r.name)),
          dst,
        });
        if (res.status === 202) throw new Error("Agent 仍在打包，结果未确认");
        if (res.data?.status !== "ok") throw new Error(res.data?.error || "Agent 未确认打包完成");
        ElMessage.success(`已将 ${targets.length} 项打包为 ${dst}`);
        void refresh();
        return;
      } catch (e: unknown) {
        if (windows.value || !nativeUnavailable(e)) throw e;
      }
    }
    if (windows.value) { ElMessage.warning("当前节点不支持打包压缩"); return; }
    const cmd = archiveCmd(kind, targets.map(r => r.name), directory);
    cmdOk(await runExecAndWait(serverId, cmd), "打包失败");
    ElMessage.success(`已将 ${targets.length} 项打包为 ${kind}`);
    void refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "打包失败")); }
  finally { packingKey.value = ""; }
}

/* ==================== 复制到 / 移动到（原生 file_ops copy/move） ==================== */
type TransferMode = "copy" | "move";
const transferOpen = ref(false);
const transferMode = ref<TransferMode>("copy");
const transferDst = ref("");
const transferBusy = ref(false);
const transferTargets = ref<FileEntry[]>([]);
const transferNames = computed(() => {
  const names = transferTargets.value.map(r => r.name);
  return names.length > 6 ? `${names.slice(0, 6).join("、")} 等` : names.join("、");
});

function openTransfer(mode: TransferMode, targets?: FileEntry[]) {
  const list = targets ?? selectedRows.value.slice();
  if (!list.length) { ElMessage.warning("请先选择要操作的项"); return; }
  transferMode.value = mode;
  transferTargets.value = list;
  // 单文件默认填「当前目录 + 文件名」；批量填目标目录（用户改为如 /tmp/dest）。
  transferDst.value = list.length === 1 ? join(path.value, list[0].name) : path.value;
  transferOpen.value = true;
}

async function submitTransfer() {
  if (transferBusy.value || !transferTargets.value.length) return;
  const serverId = sid();
  const directory = path.value;
  const normalized = normalizeFilePath(transferDst.value, windows.value);
  if (!normalized) {
    ElMessage.warning(windows.value ? "请输入带盘符的绝对路径，例如 D:\\backup" : "请输入以 / 开头的绝对路径，例如 /opt/backup");
    return;
  }
  const mode = transferMode.value;
  const verb = mode === "copy" ? "复制" : "移动";
  const targets = transferTargets.value.slice();
  const single = targets.length === 1;
  // 单文件：输入即完整目标路径；批量：输入目标目录，逐项拼接文件名。
  const srcOf = (r: FileEntry) => join(directory, r.name);
  const dstOf = (r: FileEntry) => single ? normalized : join(normalized, r.name);
  if (single && normalized === srcOf(targets[0])) {
    ElMessage.warning("目标路径与源文件相同，请填写其他路径");
    return;
  }
  if (!single && normalized === directory) {
    ElMessage.warning("目标目录与当前目录相同，请填写其他目录");
    return;
  }
  try {
    const desc = single ? `将 “${targets[0].name}” ${verb}到 “${normalized}”？` : `将 ${targets.length} 项${verb}到 “${normalized}”？`;
    await ElMessageBox.confirm(desc, single ? `${verb}文件` : `${verb}到目标目录`, {
      type: mode === "move" ? "warning" : "info",
      confirmButtonText: `开始${verb}`, cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid() !== serverId || path.value !== directory) {
    ElMessage.warning("服务器或目录已切换，已取消操作");
    return;
  }
  transferBusy.value = true;
  let ok = 0;
  const failures: string[] = [];
  try {
    for (const row of targets) {
      const src = srcOf(row);
      const dst = dstOf(row);
      try {
        const res = await api.post(`/servers/${serverId}/files/${mode}`, { src, dst });
        if (res.status === 202 || res.data?.status !== "ok") failures.push(`${row.name}: 结果未确认`);
        else ok++;
      } catch (e: unknown) {
        failures.push(`${row.name}: ${errMsg(e, "失败")}`);
      }
      if (sid() !== serverId) break;
    }
    if (failures.length) {
      ElMessageBox.alert(
        `${verb}完成：${ok} 项成功，${failures.length} 项失败。\n\n${failures.join("\n")}`,
        `${verb}结果`, { type: "warning", confirmButtonText: "关闭" },
      );
    } else {
      ElMessage.success(`${verb}完成：${ok} 项`);
    }
    transferOpen.value = false;
    if (sid() === serverId) { clearSelection(); void refresh(); }
  } finally { transferBusy.value = false; }
}

async function runScript(row: FileEntry) {
  const serverId = sid();
  if (windows.value) return;
  try {
    await ElMessageBox.confirm(`确认执行脚本 “${row.name}”？脚本将以面板的执行身份运行。`, "执行脚本", {
      type: "warning", confirmButtonText: "执行", cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid() !== serverId) return;
  runningScript.value = row.name;
  try {
    const cmd = `bash -- ${shellVal(join(path.value, row.name))}`;
    const out = cmdOk(await runExecAndWait(serverId, cmd), "脚本执行失败");
    ElMessageBox.alert(out || "(无输出)", `执行结果：${row.name}`, { confirmButtonText: "关闭" });
  } catch (e: unknown) { ElMessage.error(errMsg(e, "脚本执行失败")); }
  finally { runningScript.value = ""; }
}
function onRowCommand(command: string, row: FileEntry) {
  if (command === "perm") openPerm(row);
  else if (command === "extract") void extractArchive(row);
  else if (command === "pack") void promptPack(row);
  else if (command === "script") void runScript(row);
  else if (command === "copy") openTransfer("copy", [row]);
  else if (command === "move") openTransfer("move", [row]);
  else if (command === "delete") void remove(row);
}

async function bulkDelete() {
  const targets = selectedRows.value.slice();
  if (!targets.length || bulkBusy.value) return;
  const serverId = sid();
  const directory = path.value;
  try {
    await ElMessageBox.confirm(`确认删除选中的 ${targets.length} 项（含非空目录需谨慎）？此操作不可撤销。`, "批量删除", {
      type: "error", confirmButtonText: "删除", cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid() !== serverId || path.value !== directory) return;
  bulkBusy.value = true;
  let ok = 0, fail = 0;
  try {
    for (const row of targets) {
      try {
        const res = await api.delete(`/servers/${serverId}/files`, { data: { path: join(directory, row.name), confirm: true } });
        if (res.status === 202 || res.data?.status !== "ok") fail++;
        else ok++;
      } catch { fail++; }
    }
    ElMessage[fail ? "warning" : "success"](`批量删除完成：${ok} 项成功${fail ? `，${fail} 项失败` : ""}`);
    void refresh();
  } finally { bulkBusy.value = false; }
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

// 下载进度浮窗状态
const showDownloadWidget = ref(false);
const downloading = ref(false);
const downloadName = ref("");
const downloadLoaded = ref(0);
const downloadTotal = ref(0);
const downloadPercentage = computed(() => downloadTotal.value > 0
  ? Math.min(100, Math.round(downloadLoaded.value * 100 / downloadTotal.value)) : 0);
let downloadAbort: AbortController | null = null;
let downloadCancelled = false;
let downloadHideTimer = 0;

function cancelDownload() {
  downloadCancelled = true;
  downloadAbort?.abort();
  ElMessage.info("正在取消下载…");
}

function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const buf = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
  return buf;
}

function saveBlob(bytes: Uint8Array, name: string) {
  const url = URL.createObjectURL(new Blob([bytes as BlobPart]));
  const a = document.createElement("a");
  a.href = url; a.download = name; a.click();
  scheduleRevoke(url);
}

/** 优先用原生 stat 获取大小；旧 Agent 不支持时回退到本地目录缓存。 */
async function resolveRemoteSize(fullPath: string, serverId: string): Promise<number> {
  try {
    const res = await api.post(`/servers/${serverId}/files/stat`, { path: fullPath });
    if (res.status === 200 && res.data?.status === "ok" && typeof res.data.size === "number") return res.data.size;
  } catch { /* 旧 Agent / Master 无 stat：回退 */ }
  return rows.value.find(r => join(path.value, r.name) === fullPath)?.size ?? 0;
}

async function download(fullPath: string, name: string, serverId: string) {
  if (downloading.value) { ElMessage.warning("已有下载任务正在进行，请先等待"); return; }
  downloadAbort = new AbortController();
  downloadCancelled = false;
  downloadName.value = name;
  downloadLoaded.value = 0;
  downloadTotal.value = 0;
  window.clearTimeout(downloadHideTimer);
  downloading.value = true;
  try {
    const size = await resolveRemoteSize(fullPath, serverId);
    if (size > CHUNK_THRESHOLD) {
      // 大文件：按 2 MiB 分块读取并拼接，解除单次读取的 2 MiB 上限。
      downloadTotal.value = size;
      showDownloadWidget.value = true;
      const parts: Uint8Array[] = [];
      let offset = 0;
      while (offset < size) {
        if (downloadCancelled) throw new Error("__cancelled__");
        const length = Math.min(CHUNK_SIZE, size - offset);
        const { data, status } = await api.get(`/servers/${serverId}/files/chunk`, {
          params: { path: fullPath, offset, length },
          signal: downloadAbort.signal,
        });
        if (status === 202) throw new Error("Agent 正在准备分块，尚未返回内容");
        if (data?.status !== "ok" || typeof data.content_b64 !== "string") throw new Error("Agent 未返回有效的分块内容");
        const bytes = b64ToBytes(data.content_b64);
        if (!bytes.length) break;
        parts.push(bytes);
        offset += bytes.length;
        downloadLoaded.value = offset;
        if (bytes.length < length) break; // 远端提前结束，按实际字节落盘
      }
      if (downloadCancelled) throw new Error("__cancelled__");
      const merged = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
      let pos = 0;
      for (const p of parts) { merged.set(p, pos); pos += p.length; }
      saveBlob(merged, name);
      ElMessage.success(`已下载 ${fmtBytes(merged.length)}`);
    } else {
      // 小文件：保持原单次读取快速路径。
      const { data, status } = await api.get(`/servers/${serverId}/files/content`, { params: { path: fullPath } });
      if (status === 202) throw new Error("Agent 正在准备下载，尚未返回文件内容");
      if (data?.status !== "ok" || typeof data.content_b64 !== "string") throw new Error("Agent 未返回有效的文件内容");
      const bytes = b64ToBytes(data.content_b64);
      downloadTotal.value = bytes.length;
      downloadLoaded.value = bytes.length;
      saveBlob(bytes, name);
    }
  } catch (e: unknown) {
    if (downloadCancelled || downloadAbort.signal.aborted) ElMessage.info("下载已取消");
    else ElMessage.error(errMsg(e, "下载失败"));
  } finally {
    downloading.value = false;
    downloadAbort = null;
    if (showDownloadWidget.value) {
      downloadHideTimer = window.setTimeout(() => { showDownloadWidget.value = false; }, 3000);
    }
  }
}

/** 三期：多选批量打包下载 —— 远端打包到临时 zip，复用 download()（大文件自动分块），finally 清理临时文件。 */
async function bulkDownload() {
  const targets = selectedRows.value.slice();
  if (!targets.length || bulkDownloadBusy.value) return;
  if (!archiveCap.value) { ElMessage.warning("当前节点不支持打包下载"); return; }
  if (downloading.value) { ElMessage.warning("已有下载任务正在进行，请先等待"); return; }
  const serverId = sid();
  const directory = path.value;
  const ts = Date.now();
  // Linux 用 /tmp，Windows 用当前盘根下的临时 zip，均为面板专用命名。
  const tmpPath = windows.value
    ? joinFilePath(fileRoot(s.value), `panel-dl-${ts}.zip`, true)
    : `/tmp/panel-dl-${ts}.zip`;
  const dlName = `panel-download-${ts}.zip`;
  bulkDownloadBusy.value = true;
  try {
    ElMessage.info(`正在打包选中的 ${targets.length} 项到 ${tmpPath}…`);
    const res = await api.post(`/servers/${serverId}/files/archive`, {
      srcs: targets.map(r => join(directory, r.name)),
      dst: tmpPath,
    });
    if (res.status === 202) throw new Error("Agent 仍在打包，结果未确认，请稍后重试");
    if (res.data?.status !== "ok") throw new Error(res.data?.error || "Agent 未确认打包完成");
    if (sid() !== serverId) { ElMessage.warning("服务器已切换，已取消下载"); return; }
    ElMessage.success("打包完成，正在下载临时压缩包…");
    await download(tmpPath, dlName, serverId);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "打包下载失败"));
  } finally {
    // 下载完成或失败后都要清理远端临时 zip；即使服务器已切换，也针对原服务器尽力清理。
    try {
      await api.delete(`/servers/${serverId}/files`, { data: { path: tmpPath, confirm: true } });
    } catch { /* 清理失败不影响主流程 */ }
    bulkDownloadBusy.value = false;
  }
}

async function copyStr(s: string) {
  if (await copyText(s)) ElMessage.success("已复制到剪贴板");
  else ElMessage.error("复制失败，请手动选择复制");
}

// ==================== 权限 / 属性 ====================
const permOpen = ref(false);
const permEntry = ref<FileEntry | null>(null);
const permTarget = computed(() => permEntry.value ? join(path.value, permEntry.value.name) : `已选择 ${selectedRows.value.length} 项`);
const permOctal = ref("0755");
const permOwner = ref("");
const permSpecial = ref(0);
const permBits = ref<boolean[][]>([[true,true,true],[true,true,true],[true,true,true]]);
const statText = ref("");
const sha256 = ref("");
const statLoading = ref(false);
const permSaving = ref(false);
const permGroups = [
  { key: 0, label: "所有者 (u)", flags: ["r", "w", "x"] },
  { key: 1, label: "用户组 (g)", flags: ["r", "w", "x"] },
  { key: 2, label: "其他人 (o)", flags: ["r", "w", "x"] },
];
/**
 * 将 Agent 返回的 Go FileMode.String（如 "-rw-r--r--"、"drwxr-xr-x"、
 * "urwxr-xr-x"）或八进制串统一为 4 位八进制（含 setuid/setgid/sticky）。
 * 有效符号模式必须按 rwx 位精确换算，缺失时才回退到 0755。
 */
function normMode(mode: string): string {
  const raw = mode;
  const symbolic = raw.slice(-9);
  if (/^[rwxStTs-]{9}$/.test(symbolic)) {
    const prefix = raw.slice(0, -9);
    let special = 0;
    let perm = 0;
    if (prefix.includes("u")) special |= 4; // Go: ModeSetuid
    if (prefix.includes("g")) special |= 2; // Go: ModeSetgid
    if (prefix.includes("t")) special |= 1; // Go: ModeSticky
    for (let i = 0; i < 9; i++) {
      const c = symbolic[i];
      const bit = 1 << (8 - i);
      if (c === "r" || c === "w" || c === "x") perm |= bit;
      else if (c === "s") { perm |= bit; special |= i === 2 ? 4 : 2; }
      else if (c === "S") special |= i === 2 ? 4 : 2;
      else if (c === "t") { perm |= bit; special |= 1; }
      else if (c === "T") special |= 1;
    }
    return (special << 9 | perm).toString(8).padStart(4, "0");
  }
  const digits = raw.replace(/[^0-7]/g, "");
  if (!digits) return "0755";
  return (parseInt(digits.slice(-4), 8) & 0o7777).toString(8).padStart(4, "0");
}
function bitsFromOctal(oct: string): boolean[][] {
  const value = parseInt(normMode(oct).slice(-3), 8);
  return [0, 1, 2].map(i => [4, 2, 1].map(bit => !!(value & (bit << (6 - i * 3)))));
}
function octalFromBits(): string {
  let perm = 0;
  permBits.value.forEach((group, i) => group.forEach((on, j) => { if (on) perm |= [4, 2, 1][j] << (6 - i * 3); }));
  return (permSpecial.value << 9 | perm).toString(8).padStart(4, "0");
}
function onOctalInput(v: string) {
  const digits = (v || "").replace(/[^0-7]/g, "").slice(0, 4);
  permOctal.value = digits;
  if (digits.length < 3) return;
  const normalized = normMode(digits);
  permSpecial.value = parseInt(normalized.slice(0, 1), 8);
  permBits.value = bitsFromOctal(normalized);
}
function syncBitsToOctal() { permOctal.value = octalFromBits(); }
function openPerm(row: FileEntry) {
  permEntry.value = row;
  const mode = normMode(row.mode);
  permOctal.value = mode;
  permSpecial.value = parseInt(mode.slice(0, 1), 8);
  permBits.value = bitsFromOctal(mode);
  permOwner.value = "";
  statText.value = ""; sha256.value = "";
  permOpen.value = true;
}
function openBulkPerm() {
  const rowsSelected = selectedRows.value.slice();
  if (!rowsSelected.length) return;
  permEntry.value = null;
  permOctal.value = "0755";
  permSpecial.value = 0;
  permBits.value = bitsFromOctal(permOctal.value);
  permOwner.value = "";
  statText.value = `批量修改 ${rowsSelected.length} 项权限：\n${rowsSelected.map(r => join(path.value, r.name)).join("\n")}`;
  sha256.value = "";
  permOpen.value = true;
}
async function loadStat() {
  const target = permEntry.value;
  if (!target) { ElMessage.warning("批量选择仅支持修改权限，无法读取 stat"); return; }
  statLoading.value = true;
  const p = join(path.value, target.name);
  const serverId = sid();
  try {
    // 优先并发调用原生 stat / hash 端点，不拼 shell 命令。
    const [statRes, hashRes] = await Promise.allSettled([
      api.post(`/servers/${serverId}/files/stat`, { path: p }),
      api.post(`/servers/${serverId}/files/hash`, { path: p }),
    ]);
    const nativeStat = statRes.status === "fulfilled"
      && statRes.value.status !== 202 && statRes.value.data?.status === "ok"
      ? statRes.value.data : null;
    const nativeHash = hashRes.status === "fulfilled"
      && hashRes.value.status !== 202 && hashRes.value.data?.status === "ok"
      ? hashRes.value.data?.sha256 || "" : "";
    if (nativeStat) {
      const lines = [
        `文件: ${nativeStat.mode || ""} ${p}`,
        `类型: ${nativeStat.is_dir ? "目录" : "文件"}`,
        `大小: ${nativeStat.size ?? 0} 字节`,
        `权限: ${nativeStat.mode || "—"}`,
        `修改时间: ${nativeStat.mod_time || "—"}`,
      ];
      statText.value = lines.join("\n");
      sha256.value = nativeHash;
      if (nativeHash) ElMessage.success("已通过原生接口读取属性与 SHA-256");
      else if (nativeStat.is_dir) ElMessage.success("已通过原生接口读取属性（目录无 SHA-256）");
      return;
    }
    if (windows.value) throw new Error("当前节点不支持原生 stat，且 Windows 节点不支持 shell 回退");
    // 旧 Agent / Master 无原生端点：回退到原 shell 命令逻辑。
    const out = cmdOk(await runExecAndWait(serverId, `p=${shellVal(p)}; stat -c '文件: %n%n类型: %F%n大小: %s 字节%n权限: %A (%a)%n属主: %U (%u)%n属组: %G (%g)%n修改: %y' -- "$p"; if [ -f "$p" ]; then sha256sum -- "$p"; else echo '(目录无 SHA-256)'; fi`), "读取属性失败");
    statText.value = out;
    const m = out.match(/^([0-9a-f]{64})\s+/m);
    sha256.value = m ? m[1] : "";
  } catch (e: unknown) { ElMessage.error(errMsg(e, "读取 stat 失败")); }
  finally { statLoading.value = false; }
}

async function applyPerm() {
  const serverId = sid();
  const directory = path.value;
  const mode = normMode(permOctal.value);
  const targets = permEntry.value ? [permEntry.value] : selectedRows.value.slice();
  if (!targets.length) return;
  const owner = permOwner.value.trim();
  if (windows.value && owner) { ElMessage.warning("chown 仅支持 Linux 节点"); return; }
  if (owner && !/^[A-Za-z0-9_.-]+(?::[A-Za-z0-9_.-]+)?$/.test(owner)) {
    ElMessage.warning("所有者格式应为 user 或 user:group（仅允许字母、数字、_ . -）");
    return;
  }
  permSaving.value = true;
  try {
    let usedApi = false;
    // 优先走 Master 原生 chmod 端点 { path, mode }；批量时逐项调用。
    // 旧 Agent / Master 无该路由（404/405）时平滑回退到 exec chmod。
    try {
      for (const r of targets) {
        const res = await api.post(`/servers/${serverId}/files/chmod`, {
          path: join(directory, r.name), mode,
        });
        if (res.status === 202) throw new Error("chmod 未确认");
        if (res.data?.status !== "ok") throw new Error("chmod 未确认");
      }
      usedApi = true;
    } catch (e: unknown) {
      const code = (e as { response?: { status?: number } })?.response?.status;
      if (code !== 404 && code !== 405 && !String((e as Error)?.message || "").includes("未确认")) throw e;
    }
    if (!usedApi) {
      if (windows.value) throw new Error("当前 Agent 不支持 chmod 且节点为 Windows");
      const arr = targets.map(r => shQuote(b64Arg(join(directory, r.name)))).join(" ");
      const script = [
        `PATHS=(); for n in ${arr}; do PATHS+=("$(printf '%s' "$n" | base64 -d)"); done`,
        `echo "CHMOD_RESULT"`,
        `chmod ${mode} -- "\${PATHS[@]}"`,
        owner ? `echo "CHOWN_RESULT"; chown -- ${shQuote(owner)} "\${PATHS[@]}"` : "",
      ].filter(Boolean).join(" && ");
      cmdOk(await runExecAndWait(serverId, script), "修改权限失败");
    }
    ElMessage.success(owner ? "权限与属主已更新" : "权限已更新");
    permOpen.value = false;
    void refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "修改权限失败")); }
  finally { permSaving.value = false; }
}

// ==================== 全目录递归搜索 ====================
const searchOpen = ref(false);
const searching = ref(false);
const searchResults = ref<string[]>([]);
const searchMode = ref<"name" | "content">("name");
const searchTitle = computed(() => searchMode.value === "name" ? "全目录递归搜索（文件名）" : "全目录递归搜索（文件内容）");
const searchHint = computed(() => searchMode.value === "name"
  ? `find 搜索 ${path.value} 下名称包含「${searchQuery.value}」的路径（最多 300 条）`
  : `grep -rn 搜索 ${path.value} 下内容包含「${searchQuery.value}」的行（最多 300 条）`);

async function onSearchCommand(command: string) {
  if (command !== "name" && command !== "content") return;
  const q = searchQuery.value.trim();
  if (!q) { ElMessage.warning("请先输入搜索关键词（当前目录筛选输入框）"); return; }
  if (windows.value) { ElMessage.warning("递归搜索仅支持 Linux 节点"); return; }
  searchMode.value = command;
  const serverId = sid();
  const directory = path.value;
  searching.value = true;
  searchResults.value = [];
  searchOpen.value = true;
  try {
    // 关键词与起始目录均 base64 编码：find/grep 参数在远端还原，不进入 Shell 字符串。
    const decodedPattern = shellVal(q);
    const cmd = command === "name"
      ? `find ${shellVal(directory)} -type f -name "*${decodedPattern}*" -print 2>/dev/null | head -n 300`
      : `grep -rIn --binary-files=without-match -m 1 -F -- "${decodedPattern}" ${shellVal(directory)} 2>/dev/null | head -n 300 | cut -d: -f1 | sort -u | head -n 100`;
    const res = await runExecAndWait(serverId, cmd);
    const out = cmdOk(res, "搜索失败");
    const raw = out.split("\n").map(x => x.trim()).filter(Boolean);
    searchResults.value = (command === "content"
      ? raw.map(line => line.slice(0, line.indexOf(":")))
      : raw).slice(0, 300);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "搜索失败")); }
  finally { searching.value = false; }
}
function jumpToResult(p: string) {
  const dir = parentFilePath(p, windows.value);
  searchOpen.value = false;
  goTo(dir);
}
function openResultFile(p: string) {
  searchOpen.value = false;
  const serverId = sid();
  void (async () => {
    try {
      const { data, status } = await api.get(`/servers/${serverId}/files/content`, { params: { path: p } });
      if (status === 202) throw new Error("Agent 仍在读取，请稍后重试");
      if (data?.status !== "ok" || typeof data.content_b64 !== "string") throw new Error("未返回有效内容");
      const size = data.size ?? 0;
      if (size > 2 * 1024 * 1024) {
        largeName.value = p.split(/[\\/]/).pop() || p; largeSize.value = size;
        largePath.value = p; largeServerId.value = serverId;
        largeOpen.value = true;
        return;
      }
      editPath.value = p; editName.value = p.split(/[\\/]/).pop() || p; editServerId.value = serverId;
      editSize.value = size; editMode.value = data.mode ?? "";
      originalContentB64.value = data.content_b64 || "";
      decodedOriginal.value = decodeB64(data.content_b64);
      editContent.value = decodedOriginal.value;
      editorDirty.value = false;
      editorOpen.value = true;
    } catch (e: unknown) { ElMessage.error(errMsg(e, "打开失败")); }
  })();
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

// ==================== 拖拽与多文件/文件夹上传引擎 ====================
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
    return sum + (item.uploadedBytes ?? 0);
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
  if (totalUploadBytes.value > 0) {
    return Math.min(100, Math.round(uploadedBytes.value * 100 / totalUploadBytes.value));
  }
  const doneCount = uploadSuccessCount.value + uploadFailCount.value + uploadUnconfirmedCount.value;
  return Math.min(100, Math.round((doneCount / uploadQueue.value.length) * 100));
});

// 当前文件级上传进度（字节级，分块时逐块累加）。
const currentFileUploaded = ref(0);
const currentFileTotal = ref(0);
const currentFilePercentage = computed(() => currentFileTotal.value > 0
  ? Math.min(100, Math.round(currentFileUploaded.value * 100 / currentFileTotal.value)) : 0);

// 当前分块上传的临时文件路径（供取消时清理）。
let activeTempPath = "";

/** 将 ArrayBuffer 切片转 base64（每次仅 2 MiB，避免整文件编码占用内存）。 */
function bytesToB64(bytes: Uint8Array): string {
  let binary = "";
  const block = 8192;
  for (let i = 0; i < bytes.length; i += block) {
    binary += String.fromCharCode(...bytes.subarray(i, i + block));
  }
  return btoa(binary);
}

/** 分块上传：临时文件 dst + ".panel-upload-" + rand，逐块 PUT，最后原子 replace。 */
async function uploadChunked(item: UploadTaskItem, serverId: string): Promise<void> {
  const file = item.file!;
  const tempPath = `${item.targetFullPath}.panel-upload-${Math.random().toString(36).slice(2)}`;
  activeTempPath = tempPath;
  try {
    let offset = 0;
    while (offset < file.size) {
      if (abortUpload.value) throw new Error("已取消上传");
      const length = Math.min(CHUNK_SIZE, file.size - offset);
      const slice = new Uint8Array(await file.slice(offset, offset + length).arrayBuffer());
      const res = await api.put(`/servers/${serverId}/files/chunk`, {
        path: tempPath,
        offset,
        content_b64: bytesToB64(slice),
      });
      if (res.status === 202) throw new Error("Agent 已接收分块但尚未确认，请重试");
      if (res.data?.status !== "ok") throw new Error("Agent 未确认分块写入成功");
      offset += slice.length;
      currentFileUploaded.value = offset;
      item.uploadedBytes = offset;
    }
    if (abortUpload.value) throw new Error("已取消上传");
    const res = await api.post(`/servers/${serverId}/files/replace`, {
      src: tempPath, dst: item.targetFullPath,
    });
    if (res.status === 202) {
      item.status = "unconfirmed";
      item.error = "分块已写入，原子替换结果未确认；请刷新目录核实";
      return;
    }
    if (res.data?.status !== "ok") throw new Error("Agent 未确认原子替换成功");
    item.status = "success";
    item.uploadedBytes = file.size;
    activeTempPath = "";
  } catch (e: unknown) {
    // 失败/取消时尽力清理远端临时文件，避免垃圾残留。
    if (activeTempPath) {
      const stale = activeTempPath;
      activeTempPath = "";
      try {
        await api.delete(`/servers/${serverId}/files`, { data: { path: stale, confirm: true } });
      } catch { /* 清理失败不影响主流程报错 */ }
    }
    throw e;
  }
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
    currentFileUploaded.value = 0;
    currentFileTotal.value = fileItem.size;
    fileItem.status = "uploading";

    try {
      if (!fileItem.file) throw new Error("文件对象缺失");
      if (fileItem.size > CHUNK_THRESHOLD) {
        await uploadChunked(fileItem, uploadServerId);
      } else {
        const b64 = await fileToBase64(fileItem.file);
        if (abortUpload.value) throw new Error("已取消上传");
        const res = await api.put(`/servers/${uploadServerId}/files/content`, {
          path: fileItem.targetFullPath,
          content_b64: b64,
        });
        if (res.status === 202) {
          fileItem.status = "unconfirmed";
          fileItem.error = "Agent 已接收，上传结果未确认；请刷新目录核实";
        } else if (res.data?.status === "ok") {
          fileItem.status = "success";
          fileItem.uploadedBytes = fileItem.size;
        } else {
          throw new Error("Agent 未确认文件上传成功");
        }
      }
    } catch (e: any) {
      fileItem.status = "error";
      fileItem.error = errMsg(e, "上传失败");
    } finally {
      currentFileUploaded.value = 0;
    }
  }

  isUploading.value = false;
  currentUploadingItem.value = null;
  currentFileTotal.value = 0;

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

interface UploadTaskItem {
  id: string;
  relPath: string;
  targetFullPath: string;
  isDir: boolean;
  size: number;
  file?: File;
  status: "pending" | "uploading" | "success" | "unconfirmed" | "error";
  error?: string;
  uploadedBytes?: number;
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
  permOpen.value = false;
  searchOpen.value = false;
  abortUpload.value = true;
  downloadAbort?.abort();
  window.clearTimeout(downloadHideTimer);
  transferOpen.value = false;
  transferBusy.value = false;
  transferTargets.value = [];
  clearSelection();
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
  downloadAbort?.abort();
  window.clearTimeout(downloadHideTimer);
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
.drive-switcher { display: flex; align-items: center; gap: 4px; flex-wrap: wrap; margin-top: 6px; }
.drive-switcher .el-button { padding: 4px 9px; font-family: monospace; }
.drive-label { font-size: 12px; color: var(--ink-3); margin-right: 2px; }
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
.ficon.image { color: var(--info); }
.symlink-badge { flex-shrink: 0; font-size: 10px; line-height: 1; padding: 2px 5px; border-radius: 4px; background: var(--brand-bg); color: var(--brand); border: 1px solid var(--border); cursor: help; }
.symlink-target { flex-shrink: 0; font-size: 11px; color: var(--ink-3); cursor: help; max-width: 140px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bulk-bar {
  position: sticky; bottom: 12px; margin: 12px auto 0; width: fit-content;
  display: flex; align-items: center; gap: 10px; padding: 8px 14px;
  background: var(--surface); border: 1px solid var(--brand); border-radius: 10px;
  box-shadow: 0 8px 26px rgba(0,0,0,.18); z-index: 10;
}
.bulk-count { font-size: 12px; color: var(--ink-2); }
.bulk-count strong { color: var(--brand); }
.transfer-meta { font-size: 12px; margin-bottom: 12px; overflow-wrap: anywhere; }
.transfer-names { color: var(--ink-2); }
.transfer-hint { font-size: 11px; margin-top: -6px; }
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
.dirty-flag { color: var(--warn); font-weight: 600; }
.editor-code-area { display: flex; gap: 0; border: 1px solid var(--border); border-radius: 4px; overflow: hidden; }
.editor-gutter {
  width: 52px; flex-shrink: 0;
  height: calc(22 * 1.6 * 12px + 10px); box-sizing: border-box;
  overflow: hidden;
  padding: 5px 8px 5px 0; text-align: right;
  background: var(--hover); color: var(--ink-3);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px; line-height: 1.6; user-select: none;
}
.editor-code-area :deep(.el-textarea__inner) { border: 0 !important; border-radius: 0 !important; box-shadow: none !important; }
.large-tip { font-size: 13px; line-height: 1.7; color: var(--ink-2); overflow-wrap: anywhere; }
.preview-img { display: block; max-width: 100%; max-height: 70vh; margin: 0 auto; object-fit: contain; }
.img-err { color: var(--bad); font-size: 13px; padding: 18px; text-align: center; }
.perm-head { margin-bottom: 14px; }
.perm-target { font-size: 13px; color: var(--brand); overflow-wrap: anywhere; margin-bottom: 4px; }
.perm-grid { display: flex; gap: 18px; flex-wrap: wrap; }
.perm-group { display: flex; align-items: center; gap: 12px; padding: 8px 12px; border: 1px solid var(--border); border-radius: 8px; }
.perm-group-title { font-size: 12px; color: var(--ink-3); }
.stat-box { border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; background: var(--hover); }
.stat-title { font-weight: 600; font-size: 13px; margin-bottom: 6px; }
.stat-content { font-size: 11px; line-height: 1.6; white-space: pre-wrap; word-break: break-all; max-height: 180px; overflow-y: auto; }
.stat-ops { display: flex; gap: 8px; margin-top: 8px; }
.sha { font-size: 11px; margin-top: 8px; color: var(--ok); word-break: break-all; }
.search-meta { font-size: 12px; margin-bottom: 10px; overflow-wrap: anywhere; }
.search-path { font-size: 11px; word-break: break-all; }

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

.download-widget { bottom: 24px; right: 24px; }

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
