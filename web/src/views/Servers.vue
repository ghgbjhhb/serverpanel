<template>
  <PageHead title="服务器" desc="服务器列表与在线健康状态管理">
    <template #icon><ServerIcon class="hicon" /></template>
    <template #actions>
      <div class="filters">
        <el-input v-model="q" placeholder="搜索名称 / IP" clearable style="width:180px" />
        <el-select v-model="filt" placeholder="状态" clearable style="width:110px">
          <el-option label="在线" value="online" /><el-option label="离线" value="offline" />
        </el-select>
        <el-select v-model="grp" placeholder="全部组" clearable filterable style="width:130px">
          <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
        </el-select>
        <el-button @click="openMCPDialog"><Bot :size="15" style="margin-right:4px" />MCP 接入</el-button>
        <el-button type="primary" @click="add" :loading="adding">＋ 添加服务器</el-button>
      </div>
    </template>
  </PageHead>

  <StatusBanner v-if="failed" level="error" title="服务器列表加载失败" detail="本页数据可能过时，请检查网络或刷新重试" />

  <!-- 批量操作悬浮/操作条 -->
  <transition name="el-zoom-in-top">
    <div v-if="selectedServers.length > 0" class="batch-bar card">
      <div class="batch-left">
        <span class="batch-count">已选中 <b>{{ selectedServers.length }}</b> 台服务器</span>
        <span v-if="selectedOfflineCount > 0" class="batch-sub-warn">({{ selectedOfflineCount }} 台离线)</span>
        <el-divider direction="vertical" />
        <el-button link size="small" @click="clearSelection">取消全选</el-button>
        <el-button v-if="selectedOfflineCount > 0" link size="small" type="primary" @click="selectOnlyOnline">
          仅选在线 ({{ selectedOnlineCount }})
        </el-button>
      </div>
      <div class="batch-actions">
        <el-button v-if="!selectedServers.some(isWindows)" type="success" size="small" @click="openBatchExecDialog">
          <Play :size="14" style="margin-right: 4px" />批量命令执行
        </el-button>
        <el-button v-if="!selectedServers.some(isWindows)" type="primary" size="small" @click="openBatchShareDialog">
          <Terminal :size="14" style="margin-right: 4px" />批量导出 AI 终端链接
        </el-button>
        <el-button size="small" @click="openBatchGroupDialog">
          <FolderInput :size="14" style="margin-right: 4px" />批量改分组
        </el-button>
        <el-button type="danger" size="small" plain @click="batchDelete">
          <Trash2 :size="14" style="margin-right: 4px" />批量删除
        </el-button>
      </div>
    </div>
  </transition>

  <div class="card server-table-card">
    <el-table
      ref="tableRef"
      :data="visibleRows"
      row-key="id"
      class="click-rows"
      style="width:100%"
      v-loading="loading"
      @row-click="onRowClick"
      @selection-change="handleSelectionChange"
    >
      <template #empty>
        <el-empty :description="servers.length ? '没有匹配的服务器，试试清空筛选' : '还没有服务器，添加第一台'">
          <el-button v-if="!servers.length" type="primary" @click="add">＋ 添加服务器</el-button>
        </el-empty>
      </template>
      <el-table-column type="selection" :reserve-selection="true" width="45" />
      <el-table-column label="状态" width="90" sortable :sort-method="(a: Server, b: Server) => a.status.localeCompare(b.status)">
        <template #default="{ row }"><span class="st" :class="row.status === 'online' ? 'ok' : 'bad'">{{ row.status === 'online' ? '在线' : '离线' }}</span></template>
      </el-table-column>
      <el-table-column prop="name" label="名称" min-width="170" sortable :sort-method="(a: Server, b: Server) => (a.name || a.id).localeCompare(b.name || b.id)">
        <template #default="{ row }">
          <span class="nm" @click.stop="startRename(row)">{{ row.name || row.hostname || '—' }}</span>
          <el-button link size="small" class="renbtn" title="重命名" @click.stop="startRename(row)">✎</el-button>
          <el-tag v-if="isOutdated(row)" size="small" type="warning" class="tag-outdated" title="旧版本 Agent，已计划后台自动静默升级">自动升级中</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="group" label="分组" width="100" show-overflow-tooltip sortable />
      <el-table-column label="IP" min-width="150">
        <template #default="{ row }">
          <span class="nowrap ip-row">
            {{ row.ipv4 || '—' }}
            <el-button v-if="row.ipv4" link size="small" class="copybtn" title="复制 IP" @click.stop="copyIp(row.ipv4)">⎘</el-button>
          </span>
        </template>
      </el-table-column>
      <el-table-column prop="os" label="系统" min-width="120" show-overflow-tooltip />
      <el-table-column label="CPU" width="140" sortable :sort-method="(a: Server, b: Server) => cpuOf(a) - cpuOf(b)">
        <template #default="{ row }"><Meter :val="cpuOf(row)" /></template>
      </el-table-column>
      <el-table-column label="内存" width="140" sortable :sort-method="(a: Server, b: Server) => memPct(a) - memPct(b)">
        <template #default="{ row }"><Meter :val="memPct(row)" /></template>
      </el-table-column>
      <el-table-column label="心跳" width="120" sortable :sort-method="(a: Server, b: Server) => (new Date(a.last_heartbeat || 0).getTime()) - (new Date(b.last_heartbeat || 0).getTime())">
        <template #default="{ row }"><span class="muted" :title="fmtTime(row.last_heartbeat)">{{ agoTs(row.last_heartbeat) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="180" fixed="right">
        <template #default="{ row }">
          <el-button v-if="row.status === 'online' && supportsTerminal(row)" link type="primary" size="small" @click.stop="$router.push(`/servers/${row.id}/terminal`)">终端</el-button>
          <el-button v-if="row.status === 'online'" link type="primary" size="small" @click.stop="$router.push(`/servers/${row.id}/files`)">文件</el-button>
          <el-button link type="info" size="small" @click.stop="$router.push(`/servers/${row.id}`)">详情</el-button>
          <el-button link type="danger" size="small" :loading="delId === row.id" @click.stop="askRemove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <div v-if="shown.length > pageSize" class="server-pagination">
      <span class="muted">共 {{ shown.length }} 台，当前显示 {{ visibleRows.length }} 台 · 跨页选择保留</span>
      <el-pagination
        v-model:current-page="currentPage"
        v-model:page-size="pageSize"
        :page-sizes="[25, 50, 100]"
        :total="shown.length"
        layout="sizes, prev, pager, next"
        background
        small
      />
    </div>
  </div>

  <!-- 添加服务器弹窗 -->
  <el-dialog v-model="showAdd" title="添加服务器" width="440px">
    <el-form :model="form" label-width="64px">
      <el-form-item label="名称"><el-input v-model="form.name" :placeholder="nameHint" maxlength="60" show-word-limit clearable /></el-form-item>
      <el-form-item label="分组"><el-input v-model="form.group" placeholder="可选，如 生产 / 测试" maxlength="40" clearable /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="showAdd = false">取消</el-button>
      <el-button type="primary" :loading="adding" @click="confirmAdd">生成接入命令</el-button>
    </template>
  </el-dialog>

  <!-- 一键接入命令展示弹窗 -->
  <el-dialog v-model="show" title="一键接入命令" width="560px">
    <p class="muted">Linux：在目标机以 root 执行：</p>
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <el-button size="small" @click="copyStr(cmd)">复制 Linux 命令</el-button>
    <p class="muted">Windows：以管理员身份打开 PowerShell 并执行：</p>
    <template v-if="windowsCmd">
      <el-input v-model="windowsCmd" type="textarea" :rows="3" readonly />
      <el-button size="small" @click="copyStr(windowsCmd)">复制 Windows 命令</el-button>
    </template>
    <el-alert v-else title="当前主控未提供 Windows 安装命令，请升级主控后获取。" type="info" :closable="false" />
    <template #footer>
      <el-button type="primary" :disabled="!newId" @click="enter">进入这台</el-button>
    </template>
  </el-dialog>

  <!-- 面板级 MCP 接入 -->
  <el-dialog v-model="mcpShow" title="MCP 接入" width="700px" @open="loadMCPLinks">
    <p class="muted" style="margin-top:0">按工具范围生成 MCP 链接；项目只读链接仅能访问指定服务器和目录。</p>
    <div style="display:flex; gap:10px; align-items:flex-end; margin:16px 0">
      <el-form-item label="名称" style="margin-bottom:0; flex:1">
        <el-input v-model="mcpLabel" maxlength="60" placeholder="如 ChatGPT / Cursor" />
      </el-form-item>
      <el-form-item label="工具范围" style="margin-bottom:0; width:170px">
        <el-select v-model="mcpScope" style="width:100%">
          <el-option label="全量（运维）" value="full" />
          <el-option label="远程调试（编程）" value="debug" />
          <el-option label="只读（试用）" value="readonly" />
          <el-option label="项目只读" value="project" />
        </el-select>
      </el-form-item>
      <el-form-item label="有效期" style="margin-bottom:0; width:150px">
        <el-select v-model="mcpTTL" style="width:100%">
          <el-option label="1 天" :value="86400" />
          <el-option label="7 天" :value="604800" />
          <el-option label="30 天" :value="2592000" />
          <el-option label="90 天" :value="7776000" />
          <el-option label="365 天" :value="31536000" />
          <el-option label="长期（10 年）" :value="315360000" />
        </el-select>
      </el-form-item>
      <el-button type="primary" :loading="mcpGenerating" :disabled="mcpScope === 'project' && (!mcpProjectServer || !mcpProjectRoot.trim())" @click="generateMCPLink">生成链接</el-button>
    </div>
    <div v-if="mcpScope === 'project'" style="margin-bottom:16px">
      <el-form-item label="项目服务器">
        <el-select v-model="mcpProjectServer" filterable placeholder="选择一台服务器" style="width:100%">
          <el-option v-for="node in servers" :key="node.id" :value="node.id" :label="node.name || node.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="项目根目录"><el-input v-model="mcpProjectRoot" placeholder="Linux 或 Windows 绝对路径" /></el-form-item>
      <p class="muted" style="font-size:12px">需要 Agent 0.8.6 或更新版本。仅允许列出节点、检查状态、浏览目录和读取文件（单文件不超过 5 MiB），不能执行命令或修改文件。</p>
    </div>

    <div v-if="mcpURL" class="card" style="padding:14px; margin-bottom:16px">
      <div style="font-weight:600; margin-bottom:8px">新 MCP 链接</div>
      <el-input :model-value="mcpURL" readonly>
        <template #append><el-button @click="copyStr(mcpURL)">复制</el-button></template>
      </el-input>
      <div class="muted" style="font-size:12px; margin-top:8px">明文链接只在创建时显示一次；当前公网基址会自动写入链接。</div>
    </div>

    <div style="font-weight:600; margin-bottom:8px">已创建链接</div>
    <el-table :data="mcpLinks" size="small" max-height="260px" v-loading="mcpLoading">
      <el-table-column prop="label" label="名称" min-width="120" />
      <el-table-column label="范围" width="100">
        <template #default="{ row }">
          <el-tag size="small" :type="row.scope === 'readonly' ? 'info' : (row.scope === 'debug' ? 'warning' : 'success')">
            {{ { full: '全量', debug: '调试', readonly: '只读', project: '项目只读' }[row.scope as string] ?? row.scope ?? '全量' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="项目目录" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.project_root || "—" }}</template>
      </el-table-column>
      <el-table-column label="有效期" min-width="170">
        <template #default="{ row }">{{ fmtTime(row.expires_at) }}</template>
      </el-table-column>
      <el-table-column label="最近使用" min-width="160">
        <template #default="{ row }">{{ row.last_used_at ? fmtTime(row.last_used_at) : '未使用' }}</template>
      </el-table-column>
      <el-table-column label="状态" width="90">
        <template #default="{ row }">
          <el-tag size="small" :type="row.revoked_at ? 'info' : (new Date(row.expires_at).getTime() <= Date.now() ? 'warning' : 'success')">
            {{ row.revoked_at ? '已撤销' : (new Date(row.expires_at).getTime() <= Date.now() ? '已过期' : '有效') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="80">
        <template #default="{ row }">
          <el-button v-if="!row.revoked_at && new Date(row.expires_at).getTime() > Date.now()" link type="danger" size="small" @click="revokeMCP(row.id)">撤销</el-button>
        </template>
      </el-table-column>
    </el-table>
  </el-dialog>

  <!-- 行内重命名弹窗 -->
  <el-dialog v-model="renShow" title="重命名" width="400px">
    <el-input v-model="renName" maxlength="60" show-word-limit placeholder="服务器名称" @keyup.enter="confirmRename" />
    <template #footer>
      <el-button @click="renShow = false">取消</el-button>
      <el-button type="primary" :loading="renBusy" @click="confirmRename">保存</el-button>
    </template>
  </el-dialog>

  <!-- 批量命令并发执行弹窗 (Fleet Batch Exec) -->
  <el-dialog
    v-model="batchExecShow"
    title="集群批量命令并发执行 (Fleet Batch Exec)"
    width="840px"
    class="batch-exec-dialog"
    :close-on-click-modal="false"
  >
    <!-- 头部机器概况 -->
    <div class="exec-head-card">
      <div class="exec-stats">
        <span>目标节点：共 <b>{{ selectedServers.length }}</b> 台</span>
        <el-tag size="small" type="success" style="margin-left: 8px;">
          {{ batchExecOnlineServers.length }} 台在线可执行
        </el-tag>
        <el-tag v-if="selectedOfflineCount > 0" size="small" type="info" style="margin-left: 6px;">
          {{ selectedOfflineCount }} 台离线将跳过
        </el-tag>
      </div>
      <div class="exec-server-tags">
        <span
          v-for="s in selectedServers"
          :key="s.id"
          class="server-pill"
          :class="{ online: s.status === 'online', offline: s.status !== 'online' }"
        >
          <span class="pill-dot"></span>
          {{ s.name || s.hostname || s.id }}
        </span>
      </div>
    </div>

    <!-- 脚本配置区域 -->
    <el-form label-position="top" style="margin-top: 14px;">
      <el-form-item>
        <template #label>
          <div style="display:flex; justify-content:space-between; align-items:center; width:100%;">
            <span>常用快捷预置命令</span>
            <div style="display:flex; gap: 8px;">
              <el-button link type="primary" size="small" @click="openSaveBookmarkDialog">
                ⭐ 存为常用脚本
              </el-button>
              <el-button v-if="customScripts.length" link size="small" @click="manageBookmarksShow = true">
                管理自定义 ({{ customScripts.length }})
              </el-button>
            </div>
          </div>
        </template>
        <el-select
          v-model="batchExecPreset"
          placeholder="从常用脚本库选择，或在下方直接编写 Bash 命令…"
          clearable
          style="width: 100%"
          @change="onBatchExecPresetChange"
        >
          <el-option-group v-if="customScripts.length" label="⭐ 我的自定义常用脚本">
            <el-option
              v-for="cs in customScripts"
              :key="cs.id"
              :label="`⭐ ${cs.name}`"
              :value="cs.script"
            />
          </el-option-group>
          <el-option-group label="📊 系统体检与资源分析">
            <el-option label="常用综合体检 (系统内核 / 运行时间 / 磁盘分区 / 内存余量)" value="uname -a && echo '--- UPTIME ---' && uptime && echo '--- DISK ---' && df -h / && echo '--- MEMORY ---' && free -m" />
            <el-option label="系统负载与高 CPU 消耗进程 Top 6" value="uptime && echo '--- TOP PROCESSES ---' && ps aux --sort=-%cpu | head -n 7" />
            <el-option label="TCP BBR 拥塞控制与队列规则检查" value="sysctl net.ipv4.tcp_congestion_control net.core.default_qdisc" />
          </el-option-group>
          <el-option-group label="🐳 Docker 容器运维">
            <el-option label="Docker 容器运行清单与端口映射" value="docker ps --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'" />
            <el-option label="清理未使用的 Docker 镜像、容器与构建缓存" value="docker system prune -f" />
          </el-option-group>
          <el-option-group label="🌐 网络诊断与出口测速">
            <el-option label="三网公网出口 IPv4 探测与测速" value="curl -s4m 5 https://api.ipify.org && echo '' && curl -s4m 5 -o /dev/null -w '测速耗时: %{time_total}s 速度: %{speed_download}B/s\n' https://speed.hetzner.de/100MB.bin" />
          </el-option-group>
          <el-option-group label="🧹 垃圾清理与维护">
            <el-option label="清理 apt/yum 软件包缓存与 3 天前日志" value="apt-get clean 2>/dev/null || yum clean all 2>/dev/null; journalctl --vacuum-time=3d 2>/dev/null; echo 'Cleanup done.'" />
          </el-option-group>
        </el-select>
      </el-form-item>

      <el-form-item label="Bash 执行脚本 (每台服务器 root 独立并发执行)">
        <el-input
          v-model="batchExecScript"
          type="textarea"
          :rows="4"
          placeholder="请输入需要并发下发的 Shell 脚本，例如：uptime && df -h /"
          class="exec-textarea"
          spellcheck="false"
        />
      </el-form-item>

      <div style="display:flex; justify-content:space-between; align-items:center;">
        <div style="display:flex; align-items:center; gap: 8px;">
          <span class="muted" style="font-size: 13px;">单机等待超时：</span>
          <el-radio-group v-model="batchExecTimeout" size="small">
            <el-radio-button :label="15">15 秒</el-radio-button>
            <el-radio-button :label="30">30 秒</el-radio-button>
            <el-radio-button :label="60">60 秒</el-radio-button>
          </el-radio-group>
        </div>
        <div style="display:flex; gap: 10px;">
          <el-button
            type="primary"
            :loading="batchExecRunning"
            :disabled="!batchExecScript.trim() || batchExecOnlineServers.length === 0"
            @click="runFleetBatchExec"
          >
            <Play :size="14" style="margin-right: 4px;" />
            {{ batchExecRunning ? '并发执行中…' : '立即并发下发全部在线节点' }}
          </el-button>
        </div>
      </div>
    </el-form>

    <!-- 执行结果展示与 AI 导出区域 -->
    <div v-if="batchExecResults.length > 0" class="exec-results-wrap">
      <el-divider style="margin: 18px 0 14px;" />

      <!-- 汇总与复制操作栏 -->
      <div class="results-action-bar">
        <div class="results-summary">
          <span class="res-badge ok">成功: {{ batchExecSuccessCount }}</span>
          <span v-if="batchExecFailCount > 0" class="res-badge fail">失败: {{ batchExecFailCount }}</span>
          <span v-if="batchExecTimeoutCount > 0" class="res-badge warn">超时: {{ batchExecTimeoutCount }}</span>
          <span v-if="selectedOfflineCount > 0" class="res-badge gray">离线跳过: {{ selectedOfflineCount }}</span>
        </div>
        <div class="results-copy-btns">
          <el-button
            v-if="batchExecFailCount > 0 || batchExecTimeoutCount > 0"
            type="danger"
            size="small"
            plain
            @click="copyStr(batchExecErrorOnlyGuide)"
          >
            <Bot :size="13" style="margin-right: 4px;" />仅复制报错节点 (AI 精简排障)
          </el-button>
          <el-button type="primary" size="small" @click="copyStr(batchExecMarkdownGuide)">
            <Copy :size="13" style="margin-right: 4px;" />一键复制全部结果 (Markdown / AI 分析)
          </el-button>
          <el-button size="small" @click="copyStr(batchExecJsonGuide)">
            复制 JSON
          </el-button>
        </div>
      </div>

      <!-- 结果状态筛选与快捷展开/折叠栏 -->
      <div class="results-filter-bar">
        <div class="filter-left">
          <span class="filter-label muted">结果筛选：</span>
          <el-radio-group v-model="batchExecFilter" size="small">
            <el-radio-button label="all">全部 ({{ batchExecResults.length }})</el-radio-button>
            <el-radio-button label="error">
              仅看失败与异常 ({{ batchExecFailCount + batchExecTimeoutCount }})
            </el-radio-button>
            <el-radio-button label="ok">仅看成功 ({{ batchExecSuccessCount }})</el-radio-button>
          </el-radio-group>
        </div>
        <div class="filter-right">
          <el-button link size="small" @click="setAllExpand(true)">全部展开</el-button>
          <el-divider direction="vertical" />
          <el-button link size="small" @click="setAllExpand(false)">全部折叠</el-button>
        </div>
      </div>

      <!-- 节点执行进度与输出列表 -->
      <div class="nodes-output-list">
        <div
          v-for="r in displayedBatchExecResults"
          :key="r.serverId"
          class="node-output-card"
          :class="r.status"
        >
          <div class="node-output-head" @click="r.expanded = !r.expanded">
            <div class="node-output-left">
              <span class="st-dot" :class="r.status"></span>
              <span class="node-name">{{ r.serverName }}</span>
              <span class="node-ip muted mono">{{ r.serverIp || '—' }}</span>
            </div>
            <div class="node-output-right">
              <span v-if="r.duration != null" class="duration-text mono">{{ (r.duration / 1000).toFixed(1) }}s</span>
              <el-tag size="small" :type="r.status === 'ok' ? 'success' : r.status === 'running' ? 'warning' : r.status === 'pending' ? 'info' : 'danger'">
                {{ r.status === 'ok' ? '执行成功' : r.status === 'running' ? '执行中…' : r.status === 'pending' ? '等待下发' : r.status === 'timeout' ? '超时' : r.status === 'offline' ? '离线跳过' : '报错失败' }}
              </el-tag>
              <component :is="r.expanded ? ChevronUp : ChevronDown" :size="15" class="toggle-icon" />
            </div>
          </div>
          <el-collapse-transition>
            <div v-show="r.expanded" class="node-output-body">
              <pre class="terminal-box">{{ r.output || (r.status === 'running' ? '指令已送达 Agent，正在实时执行中…' : '无标准输出') }}</pre>
            </div>
          </el-collapse-transition>
        </div>
      </div>
    </div>
  </el-dialog>

  <!-- 批量生成/导出 AI 终端链接弹窗 -->
  <el-dialog v-model="batchShareShow" title="批量生成 AI 临时远程链接" width="660px" class="batch-share-dialog">
    <div v-if="batchResults.length === 0">
      <div class="server-tags-box">
        <div class="box-title">目标服务器 ({{ selectedServers.length }} 台):</div>
        <div class="tags-wrap">
          <el-tag
            v-for="s in selectedServers"
            :key="s.id"
            size="small"
            :type="s.status === 'online' ? 'success' : 'danger'"
            effect="light"
            class="srv-tag"
          >
            <span class="st-dot-tiny" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
            {{ s.name || s.hostname || s.id }}
            <span class="srv-tag-ip muted mono">{{ s.ipv4 || '' }}</span>
          </el-tag>
        </div>
        <el-alert
          v-if="selectedOfflineCount > 0"
          :title="`选中的服务器中有 ${selectedOfflineCount} 台当前离线，生成后需待 Agent 上线方可执行命令`"
          type="warning"
          :closable="false"
          show-icon
          style="margin-top: 10px"
        />
      </div>

      <el-form :model="batchForm" label-position="top">
        <el-form-item label="备注说明前缀">
          <el-input v-model="batchForm.label" maxlength="30" placeholder="如：AI批量运维诊断" clearable />
        </el-form-item>
        <div class="form-row-compact">
          <el-form-item label="统一有效期" class="compact-item">
            <div class="ttl-wrap">
              <el-select v-model="batchForm.ttl" style="width: 140px">
                <el-option :value="900" label="15 分钟" />
                <el-option :value="3600" label="1 小时" />
                <el-option :value="86400" label="24 小时" />
                <el-option :value="-1" label="自定义…" />
              </el-select>
              <el-input-number
                v-if="batchForm.ttl === -1"
                v-model="batchForm.customTTL"
                :min="60"
                :max="86400"
                controls-position="right"
                style="width: 120px; margin-left: 8px"
              />
              <span v-if="batchForm.ttl === -1" class="muted" style="margin-left: 6px">秒</span>
            </div>
          </el-form-item>
          <el-form-item label="每台允许执行次数" class="compact-item">
            <div class="uses-wrap">
              <el-input-number
                v-model="batchForm.maxUses"
                :min="0"
                :max="100000"
                controls-position="right"
                style="width: 130px"
              />
              <span class="muted" style="margin-left: 8px; font-size: 12px">0 = 不限</span>
            </div>
          </el-form-item>
        </div>
      </el-form>

      <div class="dialog-foot-actions">
        <el-button @click="batchShareShow = false">取消</el-button>
        <el-button type="primary" :loading="batchGenerating" @click="generateBatchShare">
          立即生成 {{ selectedServers.length }} 台服务器链接
        </el-button>
      </div>
    </div>

    <!-- 生成结果展示卡片与复制入口 -->
    <div v-else>
      <div class="batch-result-card">
        <div class="result-header">
          <div class="result-title">
            <Bot :size="18" class="icon-bot" />
            <span>已成功生成 {{ batchResults.length }} 台服务器的临时远程链接</span>
          </div>
          <el-tag size="small" type="success" effect="plain">
            有效至 {{ fmtTime(batchResults[0].expires_at) }}
          </el-tag>
        </div>

        <div class="result-actions">
          <el-button type="primary" size="large" class="copy-main-btn" @click="copyStr(batchAiGuide)">
            <Copy :size="17" style="margin-right: 6px" />
            一键复制给 AI（含全部服务器链接与使用方法）
          </el-button>
        </div>

        <div class="result-sub-actions">
          <el-button link size="small" @click="copyStr(batchJsonString)">
            复制 JSON 配置清单
          </el-button>
          <span class="divider-dot">·</span>
          <el-button link size="small" @click="copyStr(batchRawUrls)">
            仅复制执行链接列表
          </el-button>
          <span class="divider-dot">·</span>
          <el-button link size="small" @click="showBatchPreview = !showBatchPreview">
            {{ showBatchPreview ? '收起说明详情' : '展开查看说明' }}
            <ChevronUp v-if="showBatchPreview" :size="14" style="margin-left: 2px" />
            <ChevronDown v-else :size="14" style="margin-left: 2px" />
          </el-button>
        </div>

        <el-collapse-transition>
          <div v-if="showBatchPreview" class="preview-box">
            <div class="preview-tabs">
              <span
                class="preview-tab"
                :class="{ active: previewTab === 'prompt' }"
                @click="previewTab = 'prompt'"
              >AI 提示词文本</span>
              <span
                class="preview-tab"
                :class="{ active: previewTab === 'json' }"
                @click="previewTab = 'json'"
              >JSON 配置</span>
            </div>
            <el-input
              type="textarea"
              :model-value="previewTab === 'prompt' ? batchAiGuide : batchJsonString"
              readonly
              :rows="8"
              class="preview-textarea"
            />
          </div>
        </el-collapse-transition>
      </div>

      <div class="result-table-header">
        <span class="table-title-sm">链接明细列表：</span>
        <el-button link size="small" type="primary" @click="batchResults = []">重新配置生成</el-button>
      </div>

      <el-table :data="batchResults" size="small" max-height="220px" class="batch-links-table">
        <el-table-column prop="serverName" label="服务器" min-width="120">
          <template #default="{ row }">
            <span class="font-medium">{{ row.serverName }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="serverIp" label="IP" min-width="120">
          <template #default="{ row }">
            <span class="mono text-xs">{{ row.serverIp || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="执行接口" min-width="220">
          <template #default="{ row }">
            <span class="mono text-xs truncate" :title="row.exec_url">{{ row.exec_url }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="60" align="center">
          <template #default="{ row }">
            <el-button link size="small" @click="copyStr(row.exec_url)">复制</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </el-dialog>

  <!-- 批量修改分组弹窗 -->
  <el-dialog v-model="batchGroupShow" title="批量修改分组" width="420px">
    <div style="margin-bottom: 12px; font-size: 13px; color: var(--ink-2);">
      将选中的 <b>{{ selectedServers.length }}</b> 台服务器统一修改至以下分组：
    </div>
    <el-select
      v-model="batchTargetGroup"
      filterable
      allow-create
      default-first-option
      placeholder="输入或选择分组名称"
      style="width: 100%"
      clearable
    >
      <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
    </el-select>
    <template #footer>
      <el-button @click="batchGroupShow = false">取消</el-button>
      <el-button type="primary" :loading="batchGroupBusy" @click="confirmBatchGroup">保存分组</el-button>
    </template>
  </el-dialog>

  <!-- 管理自定义常用脚本弹窗 -->
  <el-dialog v-model="manageBookmarksShow" title="管理自定义常用脚本库" width="560px">
    <div v-if="!customScripts.length" class="muted" style="text-align: center; padding: 24px 0;">
      暂无自定义常用脚本，可在执行器中输入脚本后点击「⭐ 存为常用脚本」
    </div>
    <el-table v-else :data="customScripts" size="small" max-height="350px">
      <el-table-column prop="name" label="脚本名称" min-width="140">
        <template #default="{ row }">
          <span style="font-weight: 600;">⭐ {{ row.name }}</span>
        </template>
      </el-table-column>
      <el-table-column prop="script" label="命令内容" min-width="240" show-overflow-tooltip>
        <template #default="{ row }">
          <code class="mono" style="font-size: 11px;">{{ row.script }}</code>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="120" align="center">
        <template #default="{ row, $index }">
          <el-button link type="primary" size="small" @click="useCustomScript(row)">套用</el-button>
          <el-button link type="danger" size="small" @click="deleteCustomScript($index)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <template #footer>
      <el-button @click="manageBookmarksShow = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox, ElNotification } from "element-plus";
import {
  Server as ServerIcon, Terminal, FolderInput, Trash2, Copy,
  Bot, ChevronDown, ChevronUp, Play
} from "lucide-vue-next";
import {
  api, ago, copyText, createMCPLink, createShareLink, errMsg, fmtTime, listMCPLinks, memPct, revokeMCPLink,
  type MCPLink, type Server, type ShareLinkCreated
} from "../api";
import Meter from "../components/Meter.vue";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
import { resolveSelectedServers, retainSelectedIds } from "../utils/serverSelection";
import { isWindows, supportsTerminal } from "../utils/nodePlatform";

const router = useRouter();
const { servers, refresh, failed } = useServers();
const loading = ref(false);
const show = ref(false);
const cmd = ref("");
const windowsCmd = ref("");
const newId = ref("");
const adding = ref(false);
const filt = ref("");
const grp = ref("");
const q = ref("");
const masterVer = ref("");
const mcpShow = ref(false);
const mcpLabel = ref("ChatGPT");
const mcpScope = ref("debug");
const mcpProjectServer = ref("");
const mcpProjectRoot = ref("");
const mcpTTL = ref(2592000);
const mcpURL = ref("");
const mcpLinks = ref<MCPLink[]>([]);
const mcpLoading = ref(false);
const mcpGenerating = ref(false);

function openMCPDialog() {
  mcpURL.value = "";
  mcpShow.value = true;
}

async function loadMCPLinks() {
  mcpLoading.value = true;
  try {
    mcpLinks.value = await listMCPLinks();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "MCP 链接加载失败"));
  } finally {
    mcpLoading.value = false;
  }
}

async function generateMCPLink() {
  mcpGenerating.value = true;
  try {
    const created = await createMCPLink({ label: mcpLabel.value.trim() || "ChatGPT", ttl_seconds: mcpTTL.value, scope: mcpScope.value, ...(mcpScope.value === "project" ? { project_server_id: mcpProjectServer.value, project_root: mcpProjectRoot.value.trim() } : {}) });
    mcpURL.value = created.mcp_url;
    await loadMCPLinks();
    ElMessage.success("MCP 链接已生成");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "MCP 链接生成失败"));
  } finally {
    mcpGenerating.value = false;
  }
}

async function revokeMCP(id: number) {
  await revokeMCPLink(id);
  await loadMCPLinks();
  ElMessage.success("MCP 链接已撤销");
}

// 表格行对象每 15 秒会随数据快照整体替换；选择必须以稳定的服务器 ID 为准，
// 操作时始终从最新的完整列表取得当前对象（包括被筛选隐藏的服务器）。
const tableRef = ref();
const selectedServerIds = ref<string[]>([]);
const selectedServers = computed(() => resolveSelectedServers(servers.value, selectedServerIds.value));
const selectedOnlineCount = computed(() => selectedServers.value.filter(s => s.status === "online").length);
const selectedOfflineCount = computed(() => selectedServers.value.filter(s => s.status !== "online").length);

function handleSelectionChange(val: Server[]) {
  selectedServerIds.value = retainSelectedIds(val.map(s => s.id), servers.value);
}

// 真正删除了服务器时才取消其选择；普通轮询、状态变化、筛选和重新排序都保留选择。
watch(servers, (items) => {
  const valid = new Set(items.map(s => s.id));
  const remaining = retainSelectedIds(selectedServerIds.value, items);
  if (remaining.length !== selectedServerIds.value.length) selectedServerIds.value = remaining;
  for (const row of (tableRef.value?.getSelectionRows() ?? []) as Server[]) {
    if (!valid.has(row.id)) tableRef.value?.toggleRowSelection(row, false);
  }
}, { flush: "post" });

function clearSelection() {
  selectedServerIds.value = [];
  tableRef.value?.clearSelection();
}

function selectOnlyOnline() {
  tableRef.value?.clearSelection();
  shown.value.forEach(s => {
    if (s.status === "online") {
      tableRef.value?.toggleRowSelection(s, true);
    }
  });
}

function onRowClick(row: Server, column: any) {
  if (column?.type === "selection") return;
  router.push(`/servers/${row.id}`);
}

// ==================== 集群批量并发命令执行 (Fleet Batch Exec) ====================
interface BatchExecNodeResult {
  serverId: string;
  serverName: string;
  serverIp: string;
  status: "pending" | "running" | "ok" | "fail" | "timeout" | "offline";
  output: string;
  duration?: number;
  expanded: boolean;
}

// 自定义常用脚本
interface CustomScript {
  id: string;
  name: string;
  script: string;
}

const customScripts = ref<CustomScript[]>([]);
const manageBookmarksShow = ref(false);

function loadCustomScripts() {
  try {
    const raw = localStorage.getItem("server_panel_custom_scripts");
    if (raw) {
      customScripts.value = JSON.parse(raw);
    }
  } catch (e) {
    console.error("Failed to parse custom scripts", e);
  }
}

function saveCustomScripts() {
  try {
    localStorage.setItem("server_panel_custom_scripts", JSON.stringify(customScripts.value));
  } catch (e) {
    console.error("Failed to save custom scripts", e);
  }
}

async function openSaveBookmarkDialog() {
  const currentScript = batchExecScript.value.trim();
  if (!currentScript) {
    ElMessage.warning("当前脚本内容为空，无法保存");
    return;
  }
  try {
    const { value } = await ElMessageBox.prompt(
      "请输入常用脚本的展示名称（例如：查看 Nginx 错误日志 / 检测磁盘大文件）：",
      "保存为自定义常用脚本",
      {
        confirmButtonText: "保存",
        cancelButtonText: "取消",
        inputPlaceholder: "常用脚本名称",
        inputPattern: /\S+/,
        inputErrorMessage: "脚本名称不能为空",
      }
    );
    const name = value.trim();
    if (!name) return;
    const item: CustomScript = {
      id: Date.now().toString(),
      name,
      script: currentScript,
    };
    customScripts.value.unshift(item);
    saveCustomScripts();
    batchExecPreset.value = item.script;
    ElMessage.success(`已保存常用脚本「${name}」`);
  } catch {
    // cancelled
  }
}

function useCustomScript(row: CustomScript) {
  batchExecPreset.value = row.script;
  batchExecScript.value = row.script;
  manageBookmarksShow.value = false;
  ElMessage.success(`已载入脚本「${row.name}」`);
}

function deleteCustomScript(index: number) {
  const item = customScripts.value[index];
  if (!item) return;
  customScripts.value.splice(index, 1);
  saveCustomScripts();
  ElMessage.success("已删除该常用脚本");
}

const batchExecShow = ref(false);
const batchExecScript = ref("uname -a && uptime && df -h / && free -m");
const batchExecPreset = ref("");
const batchExecTimeout = ref(30);
const batchExecRunning = ref(false);
const batchExecResults = ref<BatchExecNodeResult[]>([]);
const batchExecFilter = ref<"all" | "error" | "ok">("all");

const batchExecOnlineServers = computed(() => {
  return selectedServers.value.filter(s => s.status === "online");
});

const batchExecSuccessCount = computed(() => batchExecResults.value.filter(r => r.status === "ok").length);
const batchExecFailCount = computed(() => batchExecResults.value.filter(r => r.status === "fail").length);
const batchExecTimeoutCount = computed(() => batchExecResults.value.filter(r => r.status === "timeout").length);

const displayedBatchExecResults = computed(() => {
  if (batchExecFilter.value === "error") {
    return batchExecResults.value.filter(r => r.status === "fail" || r.status === "timeout");
  }
  if (batchExecFilter.value === "ok") {
    return batchExecResults.value.filter(r => r.status === "ok");
  }
  return batchExecResults.value;
});

function setAllExpand(expanded: boolean) {
  displayedBatchExecResults.value.forEach(r => {
    r.expanded = expanded;
  });
}

function openBatchExecDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchExecResults.value = [];
  batchExecFilter.value = "all";
  batchExecShow.value = true;
}

function onBatchExecPresetChange(val: string) {
  if (val) {
    batchExecScript.value = val;
  }
}

async function runFleetBatchExec() {
  const script = batchExecScript.value.trim();
  if (!script) {
    ElMessage.warning("请输入要执行的脚本");
    return;
  }
  const online = batchExecOnlineServers.value;
  if (!online.length) {
    ElMessage.warning("所选服务器中没有在线节点");
    return;
  }

  batchExecRunning.value = true;
  const list: BatchExecNodeResult[] = selectedServers.value.map(s => {
    const isOnline = s.status === "online";
    return {
      serverId: s.id,
      serverName: s.name || s.hostname || s.id,
      serverIp: s.ipv4 || s.hostname || "",
      status: isOnline ? "pending" : "offline",
      output: isOnline ? "" : "服务器当前离线，已自动跳过执行",
      expanded: true
    };
  });
  batchExecResults.value = list;

  const timeoutMs = batchExecTimeout.value * 1000;
  const rounds = Math.max(10, Math.ceil(batchExecTimeout.value / 2));

  await Promise.all(
    list.filter(item => item.status === "pending").map(async (node) => {
      node.status = "running";
      const start = Date.now();
      try {
        const post = await api.post(`/servers/${encodeURIComponent(node.serverId)}/exec`, {
          script,
          confirm: true
        });
        const trace = post.data?.trace_id as string;
        if (!trace) {
          node.status = "fail";
          node.output = "下发失败：主控未返回 trace_id";
          node.duration = Date.now() - start;
          return;
        }

        let finished = false;
        for (let i = 0; i < rounds; i++) {
          if (Date.now() - start > timeoutMs) {
            break;
          }
          await new Promise(r => setTimeout(r, 1000));
          try {
            const res = await api.get(`/servers/${encodeURIComponent(node.serverId)}/exec/${encodeURIComponent(trace)}`);
            const st = res.data?.status;
            if (st === "ok") {
              node.status = "ok";
              node.output = String(res.data?.output ?? "");
              node.duration = Date.now() - start;
              finished = true;
              break;
            } else if (st === "fail" || st === "busy") {
              node.status = "fail";
              node.output = String(res.data?.output || st);
              node.duration = Date.now() - start;
              finished = true;
              break;
            } else if (st === "pending" || res.status === 202) {
              continue;
            } else if (res.status === 200) {
              node.status = "ok";
              node.output = String(res.data?.output ?? "");
              node.duration = Date.now() - start;
              finished = true;
              break;
            }
          } catch (e: any) {
            if (e?.response?.status === 202) continue;
            node.status = "fail";
            node.output = errMsg(e, "轮询回执出错");
            node.duration = Date.now() - start;
            finished = true;
            break;
          }
        }
        if (!finished) {
          node.status = "timeout";
          node.output = `执行等待超时 (${batchExecTimeout.value}s)，命令可能仍在后台运行`;
          node.duration = Date.now() - start;
        }
      } catch (err: any) {
        node.status = "fail";
        node.output = errMsg(err, "下发指令失败");
        node.duration = Date.now() - start;
      }
    })
  );

  batchExecRunning.value = false;
  ElMessage.success(`批量执行完成：${batchExecSuccessCount.value} 成功, ${batchExecFailCount.value} 失败`);
}

const batchExecMarkdownGuide = computed(() => {
  if (!batchExecResults.value.length) return "";
  const now = new Date().toLocaleString("zh-CN", { hour12: false });
  const script = batchExecScript.value.trim();
  const total = batchExecResults.value.length;
  const ok = batchExecSuccessCount.value;
  const fail = batchExecFailCount.value;
  const timeout = batchExecTimeoutCount.value;

  const lines = [
    `# 集群批量命令执行报告`,
    `- 执行脚本: \`${script}\``,
    `- 执行时间: ${now}`,
    `- 节点统计: 共 ${total} 台 (成功: ${ok}, 失败: ${fail}, 超时: ${timeout}, 离线跳过: ${selectedOfflineCount.value})`,
    ``,
    `---`,
    ``
  ];

  batchExecResults.value.forEach((r, idx) => {
    const dur = r.duration != null ? ` | 耗时: ${(r.duration / 1000).toFixed(1)}s` : "";
    const stText = r.status === "ok" ? "成功" : r.status === "fail" ? "失败" : r.status === "timeout" ? "超时" : r.status === "offline" ? "离线跳过" : r.status;
    lines.push(`## ${idx + 1}. ${r.serverName} (\`${r.serverIp || '无IP'}\` | ID: \`${r.serverId}\`) [状态: ${stText}${dur}]`);
    lines.push("```bash");
    lines.push(r.output ? r.output.trim() : "(无输出)");
    lines.push("```");
    lines.push("");
  });

  return lines.join("\n");
});

const batchExecErrorOnlyGuide = computed(() => {
  const errNodes = batchExecResults.value.filter(r => r.status === "fail" || r.status === "timeout");
  if (!errNodes.length) {
    return `# 集群批量命令执行报告（全部正常）\n所有节点均执行成功，无报错或超时节点。`;
  }
  const now = new Date().toLocaleString("zh-CN", { hour12: false });
  const script = batchExecScript.value.trim();
  const lines = [
    `# 集群批量命令执行异常分析求助 (仅含报错与超时节点)`,
    `- **执行脚本**: \`${script}\``,
    `- **执行时间**: ${now}`,
    `- **集群整体概况**: 共下发 ${batchExecResults.value.length} 台，其中【${batchExecSuccessCount.value} 台成功】，【${errNodes.length} 台异常】（已自动过滤正常节点日志以节省分析 Token）`,
    ``,
    `---`,
    ``,
    `## 异常节点执行回执与日志明细:`,
    ``
  ];

  errNodes.forEach((r, idx) => {
    const dur = r.duration != null ? ` | 耗时: ${(r.duration / 1000).toFixed(1)}s` : "";
    const stText = r.status === "fail" ? "执行失败 (exit != 0)" : "执行超时";
    lines.push(`### [异常节点 ${idx + 1}] ${r.serverName} (\`${r.serverIp || '无IP'}\` | ID: \`${r.serverId}\`)`);
    lines.push(`- 节点状态: **${stText}**${dur}`);
    lines.push("```bash");
    lines.push(r.output ? r.output.trim() : "(无输出)");
    lines.push("```");
    lines.push("");
  });

  lines.push("---");
  lines.push("## 给 AI 的排障指令:");
  lines.push("请分析上述异常节点在执行该脚本时的失败/超时原因（对比其他成功节点可能存在的环境依赖缺失、系统权限限制、端口占用或网络不通），并针对每一台报错节点给出修复排查的 Bash 命令。");

  return lines.join("\n");
});

const batchExecJsonGuide = computed(() => {
  return JSON.stringify(batchExecResults.value.map(r => ({
    server_id: r.serverId,
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    duration_ms: r.duration,
    output: r.output
  })), null, 2);
});

// 批量生成 AI 终端链接
interface BatchShareResult {
  serverId: string;
  serverName: string;
  serverIp: string;
  status: string;
  exec_url: string;
  info_url: string;
  expires_at: string;
  max_uses: number;
}

const batchShareShow = ref(false);
const batchGenerating = ref(false);
const showBatchPreview = ref(false);
const previewTab = ref<"prompt" | "json">("prompt");
const batchForm = ref({ label: "AI批量运维", ttl: 3600, customTTL: 3600, maxUses: 0 });
const batchResults = ref<BatchShareResult[]>([]);

function openBatchShareDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchResults.value = [];
  showBatchPreview.value = false;
  previewTab.value = "prompt";
  batchShareShow.value = true;
}

async function generateBatchShare() {
  const ttl = batchForm.value.ttl === -1 ? batchForm.value.customTTL : batchForm.value.ttl;
  if (!ttl || ttl < 60 || ttl > 86400) {
    ElMessage.warning("有效期填 60~86400 秒");
    return;
  }
  batchGenerating.value = true;
  batchResults.value = [];
  try {
    const list: BatchShareResult[] = [];
    const prefix = batchForm.value.label.trim() || "AI批量运维";
    for (const s of selectedServers.value) {
      try {
        const res = await createShareLink(s.id, {
          label: `${prefix}-${s.name || s.id}`.slice(0, 120),
          ttl_seconds: ttl,
          max_uses: batchForm.value.maxUses || 0,
        });
        list.push({
          serverId: s.id,
          serverName: s.name || s.hostname || s.id,
          serverIp: s.ipv4 || s.hostname || "",
          status: s.status,
          exec_url: res.exec_url,
          info_url: res.info_url,
          expires_at: res.expires_at,
          max_uses: res.max_uses,
        });
      } catch (err) {
        console.error("Failed to create share link for", s.name, err);
      }
    }
    batchResults.value = list;

    if (list.length > 0) {
      await nextTick();
      if (await copyText(batchAiGuide.value)) {
        ElNotification({
          title: "已自动复制到剪贴板",
          message: `已成功为 ${list.length} 台服务器生成链接并复制 AI 批量执行提示词！可直接粘贴发给 AI。`,
          type: "success",
          duration: 5000,
        });
      } else {
        ElMessage.success(`已为 ${list.length} 台服务器生成临时执行链接`);
      }
    } else {
      ElMessage.error("链接生成失败，请检查服务器状态");
    }
  } finally {
    batchGenerating.value = false;
  }
}

// 格式化复制给 AI 的完整指令内容
const batchAiGuide = computed(() => {
  if (!batchResults.value.length) return "";
  const first = batchResults.value[0];
  const expireStr = fmtTime(first.expires_at);
  const maxUsesStr = first.max_uses === 0 ? "不限次数" : `${first.max_uses} 次`;
  const count = batchResults.value.length;

  const tableRows = batchResults.value.map((r, i) =>
    `| ${i + 1} | ${r.serverName} | ${r.serverIp || '—'} | ${r.status === 'online' ? '在线' : '离线'} | \`${r.exec_url}\` | \`${r.info_url}\` |`
  ).join("\n");

  const jsonArrayStr = JSON.stringify(batchResults.value.map(r => ({
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    exec_url: r.exec_url,
    info_url: r.info_url,
  })), null, 2);

  const shellArrayStr = batchResults.value.map(r => `  "${r.exec_url}"`).join("\n");

  return [
    `# 批量远程 Linux 服务器临时执行权限（供 AI / 自动化 Agent 批量运维调用）`,
    ``,
    `你已获得以下 ${count} 台目标服务器的临时 Shell 命令执行控制权限，可通过 HTTP API 批量或并发运行 Shell 命令。请仔细阅读以下调用规约与脚本示例：`,
    ``,
    `---`,
    ``,
    `### 一、授权服务器清单（共 ${count} 台）`,
    ``,
    `| 序号 | 服务器名称 | IP / 主机名 | 状态 | 命令执行接口 (POST) | 存活探测接口 (GET) |`,
    `| :--- | :--- | :--- | :--- | :--- | :--- |`,
    tableRows,
    ``,
    `---`,
    ``,
    `### 二、权限与环境规约说明`,
    `1. 执行身份：以 root 用户身份执行，操作不可逆，请谨防高危命令。`,
    `2. 授权有效期：至 ${expireStr}（过期后所有请求将被拒绝）。`,
    `3. 允许调用次数：每台机器 ${maxUsesStr}。`,
    `4. 会话机制：One-Shot 进程。每次 POST 均为全新独立的临时子进程。cd 或 export 环境变量在请求结束后即销毁。多步操作必须使用 && 或 ; 连接（例如：cd /opt && ls -la）。`,
    `5. 单命令输出上限：256KB（超限截断，返回 truncated: true）。`,
    `6. 环境脱敏：系统已安全脱敏，所有包含 *TOKEN*、*SECRET*、*PASSWORD*、*KEY* 等敏感字眼的环境变量均已被剥离，请勿依赖 env 探测凭据。`,
    ``,
    `---`,
    ``,
    `### 三、接口调用格式 (POST)`,
    `- 请求头：Content-Type: application/json`,
    `- 请求体结构 (JSON)：`,
    `  {`,
    `    "command": "uname -a",      // [必填] 待执行的 shell 命令行`,
    `    "timeout_seconds": 30       // [可选] 命令超时时长(秒)，范围 5~60，缺省 30`,
    `  }`,
    `- 响应协议：Server-Sent Events (SSE) 事件流 (text/event-stream)`,
    `  * event: ready -> 连接建立`,
    `  * event: chunk -> 实时回显片段 {"seq": 1, "data": "片段文本"}（按 seq 递增累加拼接）`,
    `  * event: done  -> 执行结束 {"exit": 0, "err": "", "duration_ms": 45}（exit: 0 为成功）`,
    ``,
    `---`,
    ``,
    `### 四、直接可运行的批量执行脚本示例`,
    ``,
    `#### 【Python 3 批量并发执行脚本（标准库，无外部依赖）】`,
    `\`\`\`python`,
    `import json`,
    `import urllib.request`,
    `from concurrent.futures import ThreadPoolExecutor`,
    ``,
    `# 服务器清单配置`,
    `SERVERS = ${jsonArrayStr}`,
    ``,
    `COMMAND = "uname -a"  # 在此处填写你需要批量执行的命令`,
    ``,
    `def run_on_server(srv):`,
    `    payload = json.dumps({"command": COMMAND, "timeout_seconds": 30}).encode("utf-8")`,
    `    req = urllib.request.Request(srv["exec_url"], data=payload, headers={"Content-Type": "application/json"})`,
    `    output = []`,
    `    try:`,
    `        with urllib.request.urlopen(req, timeout=35) as resp:`,
    `            for raw_line in resp:`,
    `                line = raw_line.decode("utf-8", errors="replace").rstrip("\\r\\n")`,
    `                if line.startswith("data: "):`,
    `                    try:`,
    `                        msg = json.loads(line[6:])`,
    `                        if "data" in msg:`,
    `                            output.append(msg["data"])`,
    `                        elif "exit" in msg:`,
    `                            exit_code = msg["exit"]`,
    `                            duration = msg.get("duration_ms", 0)`,
    `                            return f"[{srv['name']}] 完成 (exit={exit_code}, 耗时={duration}ms):\\n" + "".join(output).strip()`,
    `                    except Exception:`,
    `                        pass`,
    `        return f"[{srv['name']}] 执行完毕:\\n" + "".join(output).strip()`,
    `    except Exception as e:`,
    `        return f"[{srv['name']}] 请求失败: {e}"`,
    ``,
    `# 使用线程池并发分发到所有服务器`,
    `print(f">>> 开始向 {len(SERVERS)} 台服务器分发命令: {COMMAND}\\n")`,
    `with ThreadPoolExecutor(max_workers=10) as executor:`,
    `    results = list(executor.map(run_on_server, SERVERS))`,
    `    for res in results:`,
    `        print("-" * 50)`,
    `        print(res)`,
    `\`\`\``,
    ``,
    `#### 【Bash / cURL 批量循环执行】`,
    `\`\`\`bash`,
    `COMMAND="uname -a"`,
    `SERVERS=(`,
    shellArrayStr,
    `)`,
    `for URL in "\${SERVERS[@]}"; do`,
    `  echo ">>> 执行中: \$URL"`,
    `  curl -N -s -X POST "\$URL" -H "Content-Type: application/json" -d "{\\"command\\": \\"\$COMMAND\\", \\"timeout_seconds\\": 30}"`,
    `  echo -e "\\n"`,
    `done`,
    `\`\`\``,
  ].join("\n");
});

const batchJsonString = computed(() => {
  return JSON.stringify(batchResults.value.map(r => ({
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    exec_url: r.exec_url,
    info_url: r.info_url,
    expires_at: r.expires_at,
    max_uses: r.max_uses,
  })), null, 2);
});

const batchRawUrls = computed(() => {
  return batchResults.value.map(r => `${r.serverName} (${r.serverIp || '无IP'}): ${r.exec_url}`).join("\n");
});

async function copyStr(text: string) {
  if (await copyText(text)) {
    ElMessage.success("已复制到剪贴板");
  } else {
    ElMessage.warning("复制失败，请手动选择复制");
  }
}

// 批量修改分组
const batchGroupShow = ref(false);
const batchGroupBusy = ref(false);
const batchTargetGroup = ref("");

function openBatchGroupDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchTargetGroup.value = "";
  batchGroupShow.value = true;
}

async function confirmBatchGroup() {
  const newGroup = batchTargetGroup.value.trim();
  batchGroupBusy.value = true;
  try {
    await Promise.all(
      selectedServers.value.map(s => api.patch(`/servers/${s.id}`, { group: newGroup }))
    );
    ElMessage.success(`已成功修改 ${selectedServers.value.length} 台服务器的分组`);
    batchGroupShow.value = false;
    clearSelection();
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "批量修改分组失败"));
  } finally {
    batchGroupBusy.value = false;
  }
}

// 批量删除
async function batchDelete() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  const count = selectedServers.value.length;
  try {
    await ElMessageBox.confirm(
      `确定要删除选中的 ${count} 台服务器吗？其 Token、监控数据与规则将一并清除，在线 Agent 会被断开。此操作不可恢复！`,
      "确认批量删除",
      { type: "error", confirmButtonText: `批量删除 (${count}台)`, cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  loading.value = true;
  try {
    await Promise.all(
      selectedServers.value.map(s => api.delete(`/servers/${s.id}?confirm=true`))
    );
    ElMessage.success(`已成功删除 ${count} 台服务器`);
    clearSelection();
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "批量删除失败"));
  } finally {
    loading.value = false;
  }
}

const groupOptions = computed(() => {
  const s = new Set<string>();
  for (const row of servers.value) {
    if (row.group && row.group.trim()) s.add(row.group.trim());
  }
  return Array.from(s);
});

function isOutdated(row: Server): boolean {
  if (isWindows(row) || !masterVer.value || !row.agent_version || row.status !== "online") return false;
  const parse = (v: string) => v.split(".").map(n => parseInt(n) || 0);
  const a = parse(row.agent_version);
  const m = parse(masterVer.value);
  for (let i = 0; i < 3; i++) {
    const av = a[i] || 0;
    const mv = m[i] || 0;
    if (av < mv) return true;
    if (av > mv) return false;
  }
  return false;
}

async function copyIp(ip: string) {
  if (await copyText(ip)) ElMessage.success(`已复制 IP: ${ip}`);
}

// 添加对话框：名称可自定义，默认按当前时间给出建议值。
const showAdd = ref(false);
const form = ref({ name: "", group: "" });
const nameHint = computed(() => {
  const d = new Date();
  const p = (n: number) => String(n).padStart(2, "0");
  return `server-${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}`;
});

// 行内重命名
const renShow = ref(false);
const renId = ref("");
const renName = ref("");
const renBusy = ref(false);
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }

// 本地秒级时钟：ago() 是纯函数，只在依赖变化时重算；读 now 形成响应式依赖，
// 让“x秒前”每秒推进，而不是等 15s 轮询数据回来才跳一次。
const now = ref(Date.now());
let clock = 0;
function agoTs(s: string) { void now.value; return ago(s); }

// At normal fleet sizes keep all rows visible. Above 50, limit DOM cost
// without narrowing bulk operations: selection remains keyed to the full list.
const currentPage = ref(1);
const pageSize = ref(50);
watch([q, filt, grp], () => { currentPage.value = 1; });

const shown = computed(() => {
  const qq = q.value.trim().toLowerCase();
  const g = grp.value.trim().toLowerCase();
  return servers.value.filter((s) => {
    if (filt.value && s.status !== filt.value) return false;
    if (g && !(s.group || "").toLowerCase().includes(g)) return false;
    if (qq) {
      const blob = `${s.name} ${s.ipv4} ${s.hostname} ${s.os}`.toLowerCase();
      if (!blob.includes(qq)) return false;
    }
    return true;
  });
});

const visibleRows = computed(() => {
  const pageCount = Math.max(1, Math.ceil(shown.value.length / pageSize.value));
  const page = Math.min(currentPage.value, pageCount);
  const start = (page - 1) * pageSize.value;
  return shown.value.slice(start, start + pageSize.value);
});
watch(() => shown.value.length, length => {
  const lastPage = Math.max(1, Math.ceil(length / pageSize.value));
  if (currentPage.value > lastPage) currentPage.value = lastPage;
});
watch(pageSize, () => { currentPage.value = 1; });

async function load() {
  loading.value = true;
  try { await refresh(); }
  finally { loading.value = false; }
}

async function add() {
  form.value = { name: "", group: grp.value };
  showAdd.value = true;
}

async function confirmAdd() {
  adding.value = true;
  try {
    const name = form.value.name.trim() || nameHint.value;
    const { data } = await api.post("/servers", { name, group: form.value.group });
    cmd.value = typeof data.install_cmd === "string" ? data.install_cmd : "";
    windowsCmd.value = typeof data.install_cmd_windows === "string" ? data.install_cmd_windows : "";
    newId.value = data.server?.id || "";
    showAdd.value = false;
    show.value = true;
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "添加失败"));
  } finally {
    adding.value = false;
  }
}

const delId = ref("");
async function askRemove(row: Server) {
  try {
    await ElMessageBox.confirm(
      `删除服务器 ${row.name || row.hostname || row.id}？其 Token、监控数据与规则一并清除，在线 Agent 会被断开。此操作不可恢复。`,
      "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  delId.value = row.id;
  try {
    await api.delete(`/servers/${row.id}?confirm=true`);
    ElMessage.success("已删除");
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    delId.value = "";
  }
}

function startRename(row: Server) {
  renId.value = row.id;
  renName.value = row.name || "";
  renShow.value = true;
}

async function confirmRename() {
  const name = renName.value.trim();
  if (!name) { ElMessage.warning("名称不能为空"); return; }
  renBusy.value = true;
  try {
    await api.patch(`/servers/${renId.value}`, { name });
    renShow.value = false;
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重命名失败"));
  } finally {
    renBusy.value = false;
  }
}

function enter() {
  if (!newId.value) return;
  show.value = false;
  router.push(`/servers/${newId.value}`);
}

onMounted(load);
onMounted(loadCustomScripts);
onMounted(async () => {
  try {
    const { data } = await api.get("/version");
    masterVer.value = data.agent || "";
  } catch {}
});
// Relative heartbeat strings need not re-render an entire table every second.
onMounted(() => { clock = window.setInterval(() => { if (!document.hidden) now.value = Date.now(); }, 15000); });
onUnmounted(() => { window.clearInterval(clock); });
</script>

<style scoped>
.server-pagination {
  display: flex; justify-content: space-between; align-items: center;
  flex-wrap: wrap; gap: 12px; padding: 16px 0 0;
}
.hicon { width: 22px; height: 22px; color: var(--brand); }
.click-rows :deep(.el-table__row) { cursor: pointer; }
.nowrap { white-space: nowrap; }
.nm { cursor: pointer; font-weight: 500; }
.nm:hover { color: var(--brand); text-decoration: underline; }
.renbtn { opacity: 0; margin-left: 2px; vertical-align: middle; }
.el-table__row:hover .renbtn { opacity: 1; }
.ip-row { display: inline-flex; align-items: center; gap: 4px; }
.copybtn { opacity: 0; padding: 0 4px; font-size: 14px; }
.el-table__row:hover .copybtn { opacity: 1; }
.tag-outdated { margin-left: 6px; font-size: 11px; }
.filters { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }

/* 批量操作条 */
.batch-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 10px 18px;
  max-height: 50vh;
  overflow-y: auto;
  /* 脱离文档流：勾选时不会把表格向下推，鼠标目标位置始终稳定。 */
  position: fixed;
  left: max(260px, calc(50vw - 520px));
  right: max(32px, calc(50vw - 520px));
  bottom: 18px;
  z-index: 8;
  margin-bottom: 0;
  background: var(--brand-bg);
  border: 1px solid var(--brand);
  border-radius: 10px;
  box-shadow: var(--card-shadow);
}
/* 保持稳定的末尾滚动空间，最后一行也不会被浮动操作栏遮住。 */
.server-table-card { margin-bottom: 100px; }
.batch-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  font-size: 13px;
}
.batch-count {
  color: var(--ink);
}
.batch-count b {
  color: var(--brand);
  font-size: 15px;
}
.batch-sub-warn {
  color: var(--bad);
  font-size: 12px;
}
.batch-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

/* 批量弹窗内部样式 */
.batch-share-dialog :deep(.el-dialog__body) {
  padding-top: 8px;
}
.server-tags-box {
  background: var(--hover);
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 14px;
}
.box-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-3);
  margin-bottom: 8px;
}
.tags-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 120px;
  overflow-y: auto;
}
.srv-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.st-dot-tiny {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
}
.st-dot-tiny.ok { background: var(--ok); }
.st-dot-tiny.bad { background: var(--bad); }
.srv-tag-ip { font-size: 10px; margin-left: 2px; }

.form-row-compact {
  display: flex;
  gap: 16px;
  align-items: flex-start;
}
.compact-item {
  flex: 1;
  margin-bottom: 12px;
}
.ttl-wrap, .uses-wrap {
  display: flex;
  align-items: center;
}
.dialog-foot-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 18px;
}

.batch-result-card {
  background: var(--brand-bg);
  border: 1px solid var(--brand);
  border-radius: 10px;
  padding: 14px 16px;
  margin-bottom: 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.result-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.result-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  font-size: 14px;
  color: var(--brand);
}
.icon-bot { color: var(--brand); }

.copy-main-btn {
  width: 100%;
  font-weight: 600;
  font-size: 14px;
  height: 42px;
  letter-spacing: 0.3px;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(79, 70, 229, 0.25);
}
.result-sub-actions {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  font-size: 12px;
}
.divider-dot { color: var(--ink-3); opacity: 0.5; }

.preview-box {
  margin-top: 4px;
  border-top: 1px dashed var(--border);
  padding-top: 10px;
}
.preview-tabs {
  display: flex;
  gap: 12px;
  margin-bottom: 6px;
  font-size: 12px;
}
.preview-tab {
  cursor: pointer;
  color: var(--ink-3);
  padding-bottom: 2px;
}
.preview-tab.active {
  color: var(--brand);
  font-weight: 600;
  border-bottom: 2px solid var(--brand);
}
.preview-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 11px;
  line-height: 1.5;
  background: var(--surface);
  color: var(--ink);
}

.result-table-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}
.table-title-sm {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.batch-links-table {
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--border);
}

.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

/* Batch Exec Dialog Styles */
.batch-exec-dialog :deep(.el-dialog__body) {
  padding-top: 10px;
}
.exec-head-card {
  background: var(--hover);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 14px;
}
.exec-stats {
  font-size: 13px;
  font-weight: 500;
  display: flex;
  align-items: center;
  margin-bottom: 8px;
}
.exec-server-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 90px;
  overflow-y: auto;
}
.server-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 4px;
  background: var(--surface);
  border: 1px solid var(--border);
  color: var(--ink-2);
}
.server-pill .pill-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--bad);
}
.server-pill.online .pill-dot {
  background: var(--ok);
}
.exec-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 13px;
  line-height: 1.5;
  background: #1e1e2e;
  color: #cdd6f4;
  border-radius: 6px;
}
.results-action-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}
.results-summary {
  display: flex;
  gap: 8px;
  align-items: center;
}
.res-badge {
  font-size: 12px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 4px;
}
.res-badge.ok { background: rgba(34, 197, 94, 0.15); color: #16a34a; }
.res-badge.fail { background: rgba(239, 68, 68, 0.15); color: #dc2626; }
.res-badge.warn { background: rgba(245, 158, 11, 0.15); color: #d97706; }
.res-badge.gray { background: rgba(148, 163, 184, 0.15); color: #64748b; }
.results-copy-btns {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.results-filter-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
  padding: 4px 0;
  font-size: 13px;
}
.filter-left {
  display: flex;
  align-items: center;
  gap: 8px;
}
.filter-right {
  display: flex;
  align-items: center;
}

.nodes-output-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 380px;
  overflow-y: auto;
  padding-right: 4px;
}
.node-output-card {
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  overflow: hidden;
  transition: border-color 0.15s;
}
.node-output-card.ok { border-left: 4px solid var(--ok); }
.node-output-card.fail { border-left: 4px solid var(--bad); }
.node-output-card.timeout { border-left: 4px solid var(--warn); }
.node-output-card.offline { border-left: 4px solid var(--border); opacity: 0.7; }
.node-output-card.running { border-left: 4px solid var(--brand); }

.node-output-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  cursor: pointer;
  background: var(--hover);
  user-select: none;
}
.node-output-left {
  display: flex;
  align-items: center;
  gap: 8px;
}
.node-output-left .st-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #94a3b8;
}
.node-output-left .st-dot.ok { background: var(--ok); }
.node-output-left .st-dot.fail { background: var(--bad); }
.node-output-left .st-dot.timeout { background: var(--warn); }
.node-output-left .st-dot.running { background: var(--brand); animation: pulse 1.2s infinite; }
.node-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.node-ip {
  font-size: 12px;
}
.node-output-right {
  display: flex;
  align-items: center;
  gap: 8px;
}
.duration-text {
  font-size: 11px;
  color: var(--ink-3);
}
.toggle-icon {
  color: var(--ink-3);
}
.node-output-body {
  padding: 0;
}
.terminal-box {
  margin: 0;
  padding: 10px 14px;
  background: #11111b;
  color: #a6adc8;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 220px;
  overflow-y: auto;
}

@media (max-width: 860px) {
  .filters { display: flex; flex-wrap: wrap; gap: 8px; }
  .batch-bar { left: 14px; right: 14px; bottom: 14px; flex-direction: column; align-items: stretch; gap: 10px; }
  .server-table-card { margin-bottom: 160px; }
  .form-row-compact { flex-direction: column; gap: 0; }
}
</style>
