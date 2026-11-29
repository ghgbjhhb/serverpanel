<template>
  <PageHead title="总览" desc="集群实时监控与服务器资源全景">
    <template #icon><LayoutDashboard class="hicon" /></template>
    <template #actions>
      <el-button size="small" @click="openPublicStatus">公开大屏 ↗</el-button>
      <el-button size="small" @click="$router.push('/status-monitor')">可用性监控</el-button>
      <el-button size="small" :loading="refreshing" @click="handleRefresh">刷新</el-button>
      <el-button type="primary" size="small" @click="$router.push('/servers')">＋ 添加服务器</el-button>
    </template>
  </PageHead>

  <!-- 离线/异常系统横幅 -->
  <StatusBanner v-if="failed" level="error" title="服务器列表加载失败" detail="数据可能过时，请检查网络后刷新重试。">
    <template #actions><el-button size="small" @click="handleRefresh">重试</el-button></template>
  </StatusBanner>
  <StatusBanner v-else-if="offline.length" level="error" title="有机器离线"
    :detail="`${offline.length} 台服务器已离线：${offline.slice(0, 3).map((s) => s.name).join('、')}${offline.length > 3 ? '…' : ''}`">
    <template #actions><el-button size="small" @click="filterStatus = 'offline'">筛选离线机器</el-button></template>
  </StatusBanner>

  <!-- 集群宏观大盘 KPI -->
  <div class="cluster-kpis">
    <div class="kpi-card" :class="{ alert: firingCount > 0, offline: offline.length > 0 }" @click="$router.push('/alerts')">
      <div class="kpi-icon-wrap" :class="firingCount ? 'bad' : offline.length ? 'warn' : 'ok'">
        <ShieldAlert v-if="firingCount" class="kpi-icon" />
        <WifiOff v-else-if="offline.length" class="kpi-icon" />
        <Server v-else class="kpi-icon" />
      </div>
      <div class="kpi-info">
        <div class="kpi-title">集群状态</div>
        <div class="kpi-value">
          <b>{{ online }}</b><span class="sub">/ {{ total }} 在线</span>
        </div>
        <div class="kpi-desc">
          <span v-if="firingCount" class="text-bad">{{ firingCount }} 条活跃告警</span>
          <span v-else-if="offline.length" class="text-warn">{{ offline.length }} 台机器离线</span>
          <span v-else class="text-ok">所有系统运行正常</span>
        </div>
      </div>
    </div>

    <div class="kpi-card">
      <RingGauge :val="clusterCpu" :size="54" :stroke-width="5" />
      <div class="kpi-info">
        <div class="kpi-title">集群平均 CPU</div>
        <div class="kpi-value"><b>{{ clusterCpu.toFixed(1) }}</b><span class="sub">%</span></div>
        <div class="kpi-desc">共 {{ online }} 台在线节点计算</div>
      </div>
    </div>

    <div class="kpi-card">
      <RingGauge :val="clusterMemPct" :size="54" :stroke-width="5" />
      <div class="kpi-info">
        <div class="kpi-title">集群内存总用量</div>
        <div class="kpi-value"><b class="kpi-num">{{ clusterMemPct.toFixed(1) }}</b><span class="sub">%</span></div>
        <div class="kpi-desc"><b>{{ fmtBytes(clusterMemUsed) }}</b> / {{ fmtBytes(clusterMemTotal) }}</div>
      </div>
    </div>

    <div class="kpi-card" @click="$router.push('/traffic')">
      <div class="kpi-icon-wrap info">
        <Activity class="kpi-icon" />
      </div>
      <div class="kpi-info">
        <div class="kpi-title">实时网络总速率</div>
        <div class="kpi-value net-speed">
          <span class="speed-box down" title="下行总带宽"><span class="arrow down-arr">↓</span> <b>{{ fmtBps(clusterRxBps) }}</b></span>
          <span class="speed-box up" title="上行总带宽"><span class="arrow up-arr">↑</span> <b>{{ fmtBps(clusterTxBps) }}</b></span>
        </div>
        <div class="kpi-desc">快照备份：{{ backupText }}</div>
      </div>
    </div>
  </div>

  <!-- 工具过滤栏与视图切换 -->
  <div class="control-bar">
    <div class="status-pills">
      <button class="spill" :class="{ on: filterStatus === 'all' }" @click="filterStatus = 'all'">
        全部 ({{ servers.length }})
      </button>
      <button class="spill" :class="{ on: filterStatus === 'online' }" @click="filterStatus = 'online'">
        <span class="pdot ok"></span> 在线 ({{ online }})
      </button>
      <button v-if="firingCount" class="spill bad-pill" :class="{ on: filterStatus === 'alert' }" @click="filterStatus = 'alert'">
        <span class="pdot bad"></span> 告警 ({{ firingCount }})
      </button>
      <button v-if="offline.length" class="spill bad-pill" :class="{ on: filterStatus === 'offline' }" @click="filterStatus = 'offline'">
        <span class="pdot bad"></span> 离线 ({{ offline.length }})
      </button>
    </div>

    <div class="filters-right">
      <el-input v-model="searchQ" size="small" placeholder="搜索名称 / 主机名 / IP / 备注" clearable style="width:190px" />
      <el-select v-if="allGroups.length" v-model="selectedGroup" size="small" placeholder="全部分组" clearable style="width:115px">
        <el-option label="全部分组" value="" />
        <el-option v-for="g in allGroups" :key="g" :label="`${g} (${groupCount(g)})`" :value="g" />
      </el-select>
      <el-select v-model="sortBy" size="small" style="width:120px">
        <el-option label="默认排序" value="default" />
        <el-option label="CPU 降序" value="cpu_desc" />
        <el-option label="内存 降序" value="mem_desc" />
        <el-option label="磁盘 降序" value="disk_desc" />
        <el-option label="名称 升序" value="name_asc" />
      </el-select>
      <!-- 视图模式切换 -->
      <el-radio-group v-model="viewMode" size="small" @change="saveViewMode">
        <el-radio-button label="grid" title="网格卡片视图"><LayoutGrid class="view-icon" /></el-radio-button>
        <el-radio-button label="table" title="紧凑表格视图"><ListFilter class="view-icon" /></el-radio-button>
      </el-radio-group>
    </div>
  </div>

  <!-- 网格卡片视图 -->
  <div v-if="viewMode === 'grid'">
    <!-- Reserve card geometry before the first response; avoid false empty-state flash. -->
    <div v-if="!serversReady && !failed" class="server-grid" aria-busy="true" aria-label="正在加载服务器">
      <div v-for="n in 3" :key="n" class="server-card skeleton-server" aria-hidden="true">
        <div class="skeleton-bar skeleton-title"></div>
        <div class="skeleton-bar skeleton-subtitle"></div>
        <div class="skeleton-bar skeleton-metrics"></div>
        <div class="skeleton-bar skeleton-metrics"></div>
      </div>
    </div>
    <div v-else-if="shownServers.length" class="server-grid">
      <div
        v-for="s in shownServers"
        :key="s.id"
        class="server-card"
        :class="{
          'has-alert': firingIds.has(s.id),
          'is-offline': s.status !== 'online'
        }"
        @click="$router.push(`/servers/${s.id}`)"
      >
        <!-- 卡片头部 -->
        <div class="card-head">
          <div class="title-line">
            <span class="status-dot" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
            <strong class="server-name" :title="s.name || s.hostname || s.id">{{ s.name || s.hostname || s.id }}</strong>
            <button class="ren-btn" title="修改名称" @click.stop="startRename(s)">✎</button>
          </div>
          <!-- 快捷操作区 -->
          <div class="quick-actions" @click.stop>
            <button v-if="s.status === 'online'" class="qbtn" title="直接打开 SSH 终端" @click="openTerminal(s.id)">
              <TerminalSquare class="qico" />
            </button>
            <button v-if="s.status === 'online'" class="qbtn" title="浏览文件管理" @click="openFiles(s.id)">
              <FolderTree class="qico" />
            </button>
            <el-dropdown trigger="click" @command="(cmd: string) => onMoreCommand(cmd, s)">
              <button class="qbtn" title="更多操作" aria-label="更多操作">
                <MoreHorizontal class="qico" />
              </button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="firewall">防火墙</el-dropdown-item>
                  <el-dropdown-item command="logs">日志</el-dropdown-item>
                  <el-dropdown-item command="realm">端口转发</el-dropdown-item>
                  <el-dropdown-item command="rename">重命名</el-dropdown-item>
                  <el-dropdown-item command="note">编辑备注</el-dropdown-item>
                  <el-dropdown-item command="copyIp">复制 IP</el-dropdown-item>
                  <el-dropdown-item divided command="restart">重启 Agent</el-dropdown-item>
                  <el-dropdown-item command="upgrade">升级 Agent</el-dropdown-item>
                  <el-dropdown-item command="reapply">重推全部配置</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <span v-if="firingIds.has(s.id)" class="badge-alert">告警</span>
            <span v-if="failedIds.has(s.id)" class="badge-fail">下发失败</span>
          </div>
        </div>

        <!-- IP 与备注 -->
        <div class="meta-row">
          <span class="ip-tag mono" @click.stop="copyIp(serverAddress(s) || s.hostname || '')" title="点击复制 IP">
            {{ serverAddress(s) || s.hostname || '—' }}
          </span>
          <span v-if="s.group" class="group-tag">{{ s.group }}</span>
        </div>
        <div class="note-box" :class="{ empty: !s.note }" @click.stop="startNote(s)" :title="s.note || '点击添加备注'">
          {{ s.note || '＋ 备注' }}
        </div>

        <!-- 在线状态资源指标 -->
        <template v-if="s.status === 'online' && s.last_metrics">
          <div class="metrics-block">
            <!-- CPU 胶囊 -->
            <div class="metric-row">
              <span class="m-label">CPU</span>
              <div class="m-bar-wrap">
                <div class="m-bar" :class="barColor(cpuOf(s))" :style="{ width: Math.min(cpuOf(s), 100) + '%' }"></div>
              </div>
              <span class="m-val" :class="textColor(cpuOf(s))">{{ cpuOf(s).toFixed(0) }}%</span>
            </div>

            <!-- 内存 胶囊 -->
            <div class="metric-row">
              <span class="m-label">内存</span>
              <div class="m-bar-wrap">
                <div class="m-bar" :class="barColor(memOf(s))" :style="{ width: Math.min(memOf(s), 100) + '%' }"></div>
              </div>
              <span class="m-val" :class="textColor(memOf(s))">{{ memOf(s).toFixed(0) }}%</span>
            </div>

            <!-- 磁盘 胶囊 -->
            <div class="metric-row">
              <span class="m-label">磁盘</span>
              <div class="m-bar-wrap">
                <div class="m-bar" :class="barColor(diskOf(s))" :style="{ width: Math.min(diskOf(s), 100) + '%' }"></div>
              </div>
              <span class="m-val" :class="textColor(diskOf(s))">{{ diskOf(s).toFixed(0) }}%</span>
            </div>
          </div>

          <!-- 实时网络速率与负载 -->
          <div class="card-network">
            <span class="net-item down" title="实时下行速率">
              <span class="arrow down-arr">↓</span> <b>{{ fmtBps(s.last_metrics.net_rx_bps ?? 0) }}</b>
            </span>
            <span class="net-item up" title="实时上行速率">
              <span class="arrow up-arr">↑</span> <b>{{ fmtBps(s.last_metrics.net_tx_bps ?? 0) }}</b>
            </span>
            <span class="net-item load" title="1分钟平均系统负载">
              <span class="load-lbl">负载</span> <b>{{ (s.last_metrics.load1 ?? 0).toFixed(2) }}</b>
            </span>
          </div>

          <!-- 三网延迟胶囊 (CT/CU/CM) -->
          <div v-if="s.probes && hasProbes(s.probes)" class="card-probes">
            <span v-if="s.probes.telecom" class="c-pill" :class="probePillClass(s.probes.telecom)" :title="probeTooltip('电信', s.probes.telecom)">
              <span class="cp-lbl">电信</span>
              <span class="cp-val">{{ formatProbeVal(s.probes.telecom) }}</span>
            </span>
            <span v-if="s.probes.unicom" class="c-pill" :class="probePillClass(s.probes.unicom)" :title="probeTooltip('联通', s.probes.unicom)">
              <span class="cp-lbl">联通</span>
              <span class="cp-val">{{ formatProbeVal(s.probes.unicom) }}</span>
            </span>
            <span v-if="s.probes.mobile" class="c-pill" :class="probePillClass(s.probes.mobile)" :title="probeTooltip('移动', s.probes.mobile)">
              <span class="cp-lbl">移动</span>
              <span class="cp-val">{{ formatProbeVal(s.probes.mobile) }}</span>
            </span>
          </div>

          <!-- 月度账期流量进度条（若配置了限额） -->
          <div v-if="s.traffic_limit_gb && s.traffic_limit_gb > 0" class="card-traffic-bar">
            <div class="traffic-bar-info">
              <span class="tb-lbl">月流量</span>
              <span class="tb-val"><b>{{ fmtTrafficUsed(s) }}</b> / {{ s.traffic_limit_gb }} GB</span>
            </div>
            <div class="tb-track">
              <div class="tb-fill" :class="trafficBarColor(s)" :style="{ width: `${trafficPct(s)}%` }"></div>
            </div>
          </div>

          <!-- 底栏：开机时间与心跳 -->
          <div class="card-foot">
            <span class="foot-time">开机 {{ fmtUptime(s.boot_time) }}</span>
            <span class="foot-dot">·</span>
            <span class="foot-heartbeat">{{ agoTs(s.last_heartbeat) }}</span>
          </div>
        </template>

        <!-- 离线展示 -->
        <div v-else class="offline-placeholder">
          <WifiOff class="offline-icon" />
          <span>离线 · 最后心跳 {{ fmtTime(s.last_heartbeat) }}</span>
          <div class="offline-ops" @click.stop>
            <button class="offline-btn" title="连接诊断" @click="$router.push(`/servers/${s.id}/manage`)">连接诊断</button>
            <button class="offline-btn" title="查看告警" @click="$router.push('/alerts')">查看告警</button>
          </div>
        </div>
      </div>
    </div>
    <div v-else class="card empty-card">
      <el-empty :description="servers.length ? '没有匹配的服务器，试试清空搜索' : '还没有服务器，先添加第一台'" />
    </div>
  </div>

  <!-- 紧凑表格视图（高密度横向对比） -->
  <div v-else class="card table-card">
    <el-table
      :data="shownServers"
      class="compact-table"
      style="width:100%"
      v-loading="!serversReady && !failed"
      @row-click="(s: Srv) => $router.push(`/servers/${s.id}`)"
    >
      <el-table-column label="状态" width="80">
        <template #default="{ row }">
          <span class="st" :class="row.status === 'online' ? 'ok' : 'bad'">
            {{ row.status === 'online' ? '在线' : '离线' }}
          </span>
        </template>
      </el-table-column>

      <el-table-column label="名称 / IP" min-width="190">
        <template #default="{ row }">
          <div class="table-name-wrap">
            <div class="table-name">
              <strong>{{ row.name || row.hostname || row.id }}</strong>
              <span v-if="firingIds.has(row.id)" class="badge-alert-mini">告警</span>
            </div>
            <div class="table-ip mono">
              {{ serverAddress(row) || row.hostname || '—' }}
              <span v-if="row.note" class="table-note-mini">· {{ row.note }}</span>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column prop="group" label="分组" width="95">
        <template #default="{ row }">
          <span v-if="row.group" class="group-tag">{{ row.group }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="CPU" width="130" sortable :sort-method="(a: Srv, b: Srv) => cpuOf(a) - cpuOf(b)">
        <template #default="{ row }">
          <div v-if="row.status === 'online'" class="table-metric">
            <span class="m-val" :class="textColor(cpuOf(row))">{{ cpuOf(row).toFixed(0) }}%</span>
            <div class="m-bar-wrap">
              <div class="m-bar" :class="barColor(cpuOf(row))" :style="{ width: Math.min(cpuOf(row), 100) + '%' }"></div>
            </div>
          </div>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="内存" width="145" sortable :sort-method="(a: Srv, b: Srv) => memOf(a) - memOf(b)">
        <template #default="{ row }">
          <div v-if="row.status === 'online'" class="table-metric">
            <span class="m-val" :class="textColor(memOf(row))">{{ memOf(row).toFixed(0) }}%</span>
            <div class="m-bar-wrap">
              <div class="m-bar" :class="barColor(memOf(row))" :style="{ width: Math.min(memOf(row), 100) + '%' }"></div>
            </div>
          </div>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="磁盘" width="130" sortable :sort-method="(a: Srv, b: Srv) => diskOf(a) - diskOf(b)">
        <template #default="{ row }">
          <div v-if="row.status === 'online'" class="table-metric">
            <span class="m-val" :class="textColor(diskOf(row))">{{ diskOf(row).toFixed(0) }}%</span>
            <div class="m-bar-wrap">
              <div class="m-bar" :class="barColor(diskOf(row))" :style="{ width: Math.min(diskOf(row), 100) + '%' }"></div>
            </div>
          </div>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="实时速率" min-width="155">
        <template #default="{ row }">
          <div v-if="row.status === 'online' && row.last_metrics" class="table-net mono">
            <span class="net-row"><span class="arrow down-arr">↓</span> <b>{{ fmtBps(row.last_metrics.net_rx_bps ?? 0) }}</b></span>
            <span class="net-row"><span class="arrow up-arr">↑</span> <b>{{ fmtBps(row.last_metrics.net_tx_bps ?? 0) }}</b></span>
          </div>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="三网延迟" min-width="190">
        <template #default="{ row }">
          <div v-if="row.status === 'online' && row.probes && hasProbes(row.probes)" class="table-probes">
            <span v-if="row.probes.telecom" class="c-pill-mini" :class="probePillClass(row.probes.telecom)" :title="probeTooltip('电信', row.probes.telecom)">
              <span class="cp-lbl">电</span> {{ formatProbeVal(row.probes.telecom) }}
            </span>
            <span v-if="row.probes.unicom" class="c-pill-mini" :class="probePillClass(row.probes.unicom)" :title="probeTooltip('联通', row.probes.unicom)">
              <span class="cp-lbl">联</span> {{ formatProbeVal(row.probes.unicom) }}
            </span>
            <span v-if="row.probes.mobile" class="c-pill-mini" :class="probePillClass(row.probes.mobile)" :title="probeTooltip('移动', row.probes.mobile)">
              <span class="cp-lbl">移</span> {{ formatProbeVal(row.probes.mobile) }}
            </span>
          </div>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="负载" width="80">
        <template #default="{ row }">
          <b v-if="row.status === 'online' && row.last_metrics" class="mono table-load-val">
            {{ (row.last_metrics.load1 ?? 0).toFixed(2) }}
          </b>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>

      <el-table-column label="心跳" width="105">
        <template #default="{ row }">
          <span class="muted mono" :title="fmtTime(row.last_heartbeat)">{{ agoTs(row.last_heartbeat) }}</span>
        </template>
      </el-table-column>

      <el-table-column label="操作" width="190" fixed="right">
        <template #default="{ row }">
          <div class="table-actions" @click.stop>
            <el-button v-if="row.status === 'online'" link type="primary" size="small" @click="openTerminal(row.id)">终端</el-button>
            <el-button v-if="row.status === 'online'" link type="primary" size="small" @click="openFiles(row.id)">文件</el-button>
            <el-button link type="info" size="small" @click="$router.push(`/servers/${row.id}`)">详情</el-button>
            <el-button link type="info" size="small" @click="startRename(row)">重命名</el-button>
            <el-button link type="info" size="small" @click="startNote(row)">备注</el-button>
            <el-button link type="info" size="small" @click="copyIp(serverAddress(row) || row.hostname || '')">复制 IP</el-button>
            <el-dropdown trigger="click" @command="(cmd: string) => onMoreCommand(cmd, row)">
              <el-button link type="info" size="small" class="more-btn" aria-label="更多操作">更多 ▾</el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="firewall">防火墙</el-dropdown-item>
                  <el-dropdown-item command="logs">日志</el-dropdown-item>
                  <el-dropdown-item command="realm">端口转发</el-dropdown-item>
                  <el-dropdown-item divided command="restart">重启 Agent</el-dropdown-item>
                  <el-dropdown-item command="upgrade">升级 Agent</el-dropdown-item>
                  <el-dropdown-item command="reapply">重推全部配置</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </template>
      </el-table-column>
    </el-table>
  </div>

  <!-- 需要处理（折叠收起区） -->
  <div v-if="attention.length || firingAlerts.length" class="attention-block">
    <div class="attention-header" @click="attentionCollapsed = !attentionCollapsed">
      <div class="attention-title">
        <span class="bad-dot"></span>
        <strong>需要处理（{{ attention.length + firingAlerts.length }}）</strong>
        <span class="muted tip-text">{{ attentionCollapsed ? '已默认折叠，点击展开查看' : '点击收起' }}</span>
      </div>
      <el-button link size="small" type="primary">
        {{ attentionCollapsed ? '展开查看 ▾' : '收起 ▴' }}
      </el-button>
    </div>
    <el-collapse-transition>
      <div v-show="!attentionCollapsed" class="card list attention-list">
        <div v-if="firingAlerts.length" class="attention-alerts">
          <div v-for="a in firingAlerts" :key="a.id" class="alert-row">
            <span class="bad-dot"></span>
            <span class="alert-msg" :title="a.message">{{ a.message }}</span>
            <span class="muted alert-src">{{ alertServerName(a) }}</span>
            <el-button
              link type="primary" size="small"
              :loading="ackingIds.has(a.id)"
              @click.stop="ackAlert(a)"
            >已读/确认</el-button>
          </div>
        </div>
        <div v-for="s in attention" :key="s.id" class="row" @click="$router.push(`/servers/${s.id}`)">
          <span class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span>
          <span class="name">{{ s.name }}<span class="muted"> · {{ serverAddress(s) || s.hostname || '—' }}</span></span>
          <span class="muted why">{{ whyOf(s) }}</span>
          <span class="go">处理 ›</span>
        </div>
      </div>
    </el-collapse-transition>
  </div>

  <!-- 重命名弹窗（复用公共组件，组件内部完成保存） -->
  <ServerRenameDialog
    v-model:visible="renShow"
    :server-id="renId"
    :initial-name="renName"
    @saved="onRenamed"
  />

  <!-- 备注弹窗 -->
  <el-dialog v-model="noteShow" title="修改服务器备注" width="440px">
    <el-input v-model="noteText" type="textarea" :rows="3" maxlength="200" show-word-limit placeholder="如：生产环境 / 业务说明 / 到期时间" />
    <template #footer>
      <el-button @click="noteShow = false">取消</el-button>
      <el-button type="primary" :loading="noteBusy" @click="confirmNote">保存</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import {
  Activity, FolderTree, LayoutDashboard, LayoutGrid, ListFilter,
  MoreHorizontal, Server, ShieldAlert, TerminalSquare, WifiOff
} from "lucide-vue-next";
import {
  api, ago, copyText, errMsg, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct,
  type AlertItem, type Server as Srv
} from "../api";
import type { ProbeSummary } from "../types";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import RingGauge from "../components/RingGauge.vue";
import ServerRenameDialog from "../components/ServerRenameDialog.vue";
import { useServers } from "../composables/useServers";
import { usePolling } from "../composables/usePolling";
import { loadSharedAlerts } from "../composables/sharedAlerts";
import { serverAddress } from "../utils/serverAddress";

const router = useRouter();
const { servers, refresh, failed, ready: serversReady } = useServers();
const alerts = ref<AlertItem[]>([]);
const firingCount = ref(0);
const backupText = ref("—");
const attentionCollapsed = ref(true);
const refreshing = ref(false);

const viewMode = ref<"grid" | "table">(
  (localStorage.getItem("dash_view_mode") as "grid" | "table") || "grid"
);
function saveViewMode(m: "grid" | "table") {
  localStorage.setItem("dash_view_mode", m);
}

// 筛选与排序
const searchQ = ref("");
const filterStatus = ref<"all" | "online" | "alert" | "offline">("all");
const selectedGroup = ref("");
const sortBy = ref("default");

// 秒级时钟推进心跳
const now = ref(Date.now());
function agoTs(s: string) {
  void now.value;
  return ago(s);
}

const total = computed(() => servers.value.length);
const online = computed(() => servers.value.filter((s) => s.status === "online").length);
const offline = computed(() => servers.value.filter((s) => s.status !== "online"));
const firingIds = computed(() => new Set(alerts.value.filter((a) => a.status === "firing").map((a) => a.server_id)));
const failedIds = computed(() => {
  const m = new Set<string>();
  for (const s of servers.value) {
    if (s.last_apply && /fail|error/i.test(s.last_apply)) m.add(s.id);
  }
  return m;
});

// 计算集群宏观聚合指标
const onlineServers = computed(() => servers.value.filter((s) => s.status === "online" && s.last_metrics));

const clusterCpu = computed(() => {
  const list = onlineServers.value;
  if (!list.length) return 0;
  const sum = list.reduce((acc, s) => acc + (s.last_metrics?.cpu_usage ?? 0), 0);
  return sum / list.length;
});

const clusterMemUsed = computed(() => {
  return onlineServers.value.reduce((acc, s) => acc + (s.last_metrics?.mem_used ?? 0), 0);
});

const clusterMemTotal = computed(() => {
  return onlineServers.value.reduce((acc, s) => acc + (s.last_metrics?.mem_total ?? 0), 0);
});

const clusterMemPct = computed(() => {
  if (clusterMemTotal.value <= 0) return 0;
  return (clusterMemUsed.value / clusterMemTotal.value) * 100;
});

const clusterRxBps = computed(() => {
  return onlineServers.value.reduce((acc, s) => acc + (s.last_metrics?.net_rx_bps ?? 0), 0);
});

const clusterTxBps = computed(() => {
  return onlineServers.value.reduce((acc, s) => acc + (s.last_metrics?.net_tx_bps ?? 0), 0);
});

// 分组处理
const allGroups = computed(() => {
  const gs = new Set<string>();
  for (const s of servers.value) {
    if (s.group && s.group.trim()) gs.add(s.group.trim());
  }
  return Array.from(gs);
});

function groupCount(g: string) {
  return servers.value.filter((s) => s.group === g).length;
}

function pseudoFS(fs: string) {
  return ["squashfs", "tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "fuse.snapfuse"].includes(fs);
}

function cpuOf(s: Srv) {
  return s.last_metrics?.cpu_usage ?? 0;
}

function memOf(s: Srv) {
  return memPct(s);
}

function diskOf(s: Srv) {
  const ds = (s.last_metrics?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  if (!ds.length) return 0;
  const root = ds.find((d) => d.path === "/");
  return root ? root.usage : Math.max(...ds.map((d) => d.usage));
}

function barColor(val: number): string {
  if (val >= 90) return "hot";
  if (val >= 75) return "warm";
  return "ok";
}

function textColor(val: number): string {
  if (val >= 90) return "text-bad";
  if (val >= 75) return "text-warn";
  return "";
}

function openPublicStatus() {
  window.open("/status", "_blank");
}

function hasProbes(p?: Record<string, ProbeSummary>) {
  return !!(p && (p.telecom || p.unicom || p.mobile));
}

function formatProbeVal(p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return "—";
  if (p.loss_percent > 0) {
    return `${p.latency_ms.toFixed(0)}ms (${p.loss_percent}%)`;
  }
  return `${p.latency_ms.toFixed(0)}ms`;
}

function probePillClass(p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return "empty";
  if (p.loss_percent >= 15 || p.latency_ms >= 250) return "bad";
  if (p.loss_percent > 0 || p.latency_ms >= 120) return "warn";
  return "good";
}

function probeTooltip(name: string, p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return `${name}: 暂无探测数据`;
  return `${name}: 延时 ${p.latency_ms}ms, 丢包率 ${p.loss_percent}%`;
}

// ==================== 账单周期用量共享缓存 ====================
// 首页配额条优先使用 /traffic/summary 的真实周期 used_bytes，避免网卡累计计数器
// 在重启清零/未按周期裁剪时与 /traffic 页面显示不一致。无汇总时回退到 net_total。
interface TrafficSummaryUsage {
  server_id: string;
  used_bytes?: string;
  cycle_rx_bytes?: string;
  cycle_tx_bytes?: string;
  month_rx_bytes?: string;
  month_tx_bytes?: string;
  traffic_billing_mode?: string;
  traffic_offset_gb?: number;
}

const sharedTrafficUsedGB = ref<Record<string, number>>({});
let trafficSummaryLoading = false;

async function loadSharedTrafficSummary() {
  if (document.hidden || trafficSummaryLoading) return;
  // 没有配置流量限额的服务器时不发请求，避免请求风暴。
  if (!servers.value.some(s => (s.traffic_limit_gb ?? 0) > 0)) return;
  trafficSummaryLoading = true;
  try {
    const { data } = await api.get<{ items?: TrafficSummaryUsage[] }>("/traffic/summary", { timeout: 15000 });
    const modeOf = (s: Srv, item?: TrafficSummaryUsage) => item?.traffic_billing_mode ?? s.traffic_billing_mode ?? "rx_tx";
    const offsetOf = (s: Srv, item?: TrafficSummaryUsage) => Number(item?.traffic_offset_gb ?? s.traffic_offset_gb ?? 0);
    const next: Record<string, number> = {};
    for (const s of servers.value) {
      const item = (data.items || []).find(i => i.server_id === s.id);
      if (!item) continue;
      const rx = Number(item.cycle_rx_bytes ?? item.month_rx_bytes ?? 0);
      const tx = Number(item.cycle_tx_bytes ?? item.month_tx_bytes ?? 0);
      const rawBytes = Number(item.used_bytes ?? (rx + tx));
      const mode = modeOf(s, item);
      const billedBytes = mode === "tx" ? tx : mode === "max" ? Math.max(rx, tx) : rawBytes;
      next[s.id] = Math.max(0, billedBytes / (1024 ** 3) + offsetOf(s, item));
    }
    sharedTrafficUsedGB.value = next;
  } catch {
    // 保留上次成功的汇总数据；失败时各卡片自然回退到 net_total。
  } finally {
    trafficSummaryLoading = false;
  }
}

function trafficUsedGB(s: Srv): number | null {
  const v = sharedTrafficUsedGB.value[s.id];
  return typeof v === "number" && Number.isFinite(v) ? v : null;
}

function fmtTrafficUsed(s: Srv): string {
  const used = trafficUsedGB(s);
  if (used !== null) return used.toFixed(1);
  const bytes = (s.last_metrics?.net_total_rx ?? 0) + (s.last_metrics?.net_total_tx ?? 0);
  const gb = bytes / (1024 * 1024 * 1024);
  return gb.toFixed(1);
}

function trafficPct(s: Srv): number {
  if (!s.traffic_limit_gb || s.traffic_limit_gb <= 0) return 0;
  const used = trafficUsedGB(s);
  const gb = used !== null ? used : ((s.last_metrics?.net_total_rx ?? 0) + (s.last_metrics?.net_total_tx ?? 0)) / (1024 * 1024 * 1024);
  return Math.min(100, Math.round((gb / s.traffic_limit_gb) * 100));
}

function trafficBarColor(s: Srv): string {
  const pct = trafficPct(s);
  const alertThresh = s.traffic_alert_pct || 80;
  if (pct >= 95) return "crit";
  if (pct >= alertThresh) return "warn";
  return "ok";
}

// 过滤后的服务器列表
const shownServers = computed(() => {
  let list = servers.value.slice();

  // 状态筛选
  if (filterStatus.value === "online") {
    list = list.filter((s) => s.status === "online");
  } else if (filterStatus.value === "alert") {
    list = list.filter((s) => firingIds.value.has(s.id));
  } else if (filterStatus.value === "offline") {
    list = list.filter((s) => s.status !== "online");
  }

  // 搜索
  const q = searchQ.value.trim().toLowerCase();
  if (q) {
    list = list.filter(
      (s) =>
        (s.name || "").toLowerCase().includes(q) ||
        (s.hostname || "").toLowerCase().includes(q) ||
        (s.id || "").toLowerCase().includes(q) ||
        (s.ipv4 || "").toLowerCase().includes(q) ||
        (s.ipv6 || "").toLowerCase().includes(q) ||
        (s.note || "").toLowerCase().includes(q)
    );
  }

  // 分组筛选
  if (selectedGroup.value) {
    list = list.filter((s) => s.group === selectedGroup.value);
  }

  // 排序
  if (sortBy.value === "cpu_desc") {
    list.sort((a, b) => cpuOf(b) - cpuOf(a));
  } else if (sortBy.value === "mem_desc") {
    list.sort((a, b) => memOf(b) - memOf(a));
  } else if (sortBy.value === "disk_desc") {
    list.sort((a, b) => diskOf(b) - diskOf(a));
  } else if (sortBy.value === "name_asc") {
    list.sort((a, b) => (a.name || a.id).localeCompare(b.name || b.id));
  }
  return list;
});

// 需要处理列表
const attention = computed(() => {
  const rank = (s: Srv) => (s.status !== "online" ? 0 : firingIds.value.has(s.id) ? 1 : 2);
  return servers.value
    .filter((s) => s.status !== "online" || firingIds.value.has(s.id) || failedIds.value.has(s.id))
    .sort((a, b) => rank(a) - rank(b));
});

function whyOf(s: Srv): string {
  const w: string[] = [];
  if (s.status !== "online") w.push("离线");
  if (firingIds.value.has(s.id)) w.push("有活跃告警");
  if (failedIds.value.has(s.id)) w.push("下发配置失败");
  return w.join(" · ");
}

// 快捷操作
function openTerminal(id: string) {
  router.push(`/servers/${id}/terminal`);
}

function openFiles(id: string) {
  router.push(`/servers/${id}/files`);
}

/** 网格卡片与表格视图共用的「更多」菜单命令。 */
async function onMoreCommand(cmd: string, s: Srv) {
  if (cmd === "firewall") { router.push(`/servers/${s.id}/firewall`); return; }
  if (cmd === "logs") { router.push(`/servers/${s.id}/logs`); return; }
  if (cmd === "realm") { router.push(`/servers/${s.id}/realm`); return; }
  if (cmd === "rename") { startRename(s); return; }
  if (cmd === "note") { startNote(s); return; }
  if (cmd === "copyIp") { await copyIp(serverAddress(s) || s.hostname || ""); return; }
  if (cmd === "restart") {
    try {
      await ElMessageBox.confirm(`重启 ${s.name || s.hostname || s.id} 的 Agent？约 5 秒后自动重连。`, "确认重启", {
        type: "warning", confirmButtonText: "重启", cancelButtonText: "取消"
      });
    } catch { return; }
    try {
      await api.post(`/servers/${s.id}/restart`);
      ElMessage.success("已下发，正在等待 Agent 重连…");
      void refresh();
    } catch (e: unknown) { ElMessage.error(errMsg(e, "重启失败")); }
    return;
  }
  if (cmd === "upgrade") {
    try {
      await ElMessageBox.confirm(`从 Master 拉取新 Agent 二进制并重启 ${s.name || s.hostname || s.id}？升级失败时 5 分钟内自动回滚。`, "确认升级", {
        type: "warning", confirmButtonText: "升级", cancelButtonText: "取消"
      });
    } catch { return; }
    try {
      await api.post(`/servers/${s.id}/upgrade`);
      ElMessage.success("已下发升级，正在等待 Agent 重启…");
      void refresh();
    } catch (e: unknown) { ElMessage.error(errMsg(e, "升级失败")); }
    return;
  }
  if (cmd === "reapply") {
    try {
      await ElMessageBox.confirm(`重新下发 ${s.name || s.hostname || s.id} 的全部已保存配置（防火墙、转发、容器等）？离线节点将无法下发。`, "确认重新下发", {
        type: "warning", confirmButtonText: "重新下发", cancelButtonText: "取消"
      });
    } catch { return; }
    try {
      const { data } = await api.post<{ ok?: boolean }>(`/servers/${s.id}/reapply`, { confirm: true });
      if (data?.ok === false) ElMessage.warning("部分配置下发失败，请前往服务器管理查看详情");
      else ElMessage.success("全部配置已重新下发");
      void refresh();
    } catch (e: unknown) { ElMessage.error(errMsg(e, "重新下发失败（服务器可能离线）")); }
  }
}

async function copyIp(ip: string) {
  if (!ip) return;
  await copyText(ip);
  ElMessage.success(`已复制 IP: ${ip}`);
}

// 顶部「需要处理」中的可确认告警（尚未 ack/resolved 的条目）。
const firingAlerts = computed(() => alerts.value.filter((a) => a.status === "firing"));
const ackingIds = ref<Set<number>>(new Set());
function alertServerName(a: AlertItem): string {
  return servers.value.find((s) => s.id === a.server_id)?.name || a.server_id;
}
async function ackAlert(a: AlertItem) {
  if (ackingIds.value.has(a.id)) return;
  const next = new Set(ackingIds.value);
  next.add(a.id);
  ackingIds.value = next;
  try {
    await api.post(`/alerts/${a.id}/ack`);
    // 局部移除该条，同时同步计数，避免整块重新渲染或跳转页面。
    alerts.value = alerts.value.filter((x) => x.id !== a.id);
    firingCount.value = Math.max(0, firingCount.value - 1);
    ElMessage.success("已确认");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "确认失败"));
  } finally {
    const done = new Set(ackingIds.value);
    done.delete(a.id);
    ackingIds.value = done;
  }
}

async function handleRefresh() {
  refreshing.value = true;
  try {
    await refresh(true);
    await loadSide();
  } finally {
    refreshing.value = false;
  }
}

// 重命名（保存逻辑由 ServerRenameDialog 完成）
const renShow = ref(false);
const renId = ref("");
const renName = ref("");

function startRename(s: Srv) {
  renId.value = s.id;
  renName.value = s.name || "";
  renShow.value = true;
}

async function onRenamed() {
  await refresh();
}

// 备注
const noteShow = ref(false);
const noteId = ref("");
const noteText = ref("");
const noteBusy = ref(false);

function startNote(s: Srv) {
  noteId.value = s.id;
  noteText.value = s.note || "";
  noteShow.value = true;
}

async function confirmNote() {
  noteBusy.value = true;
  try {
    await api.patch(`/servers/${noteId.value}`, { note: noteText.value.trim() });
    noteShow.value = false;
    await refresh();
    ElMessage.success("备注已保存");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    noteBusy.value = false;
  }
}

// Side information is independent: don't wait for alerts before showing backup status.
let sideLoading = false;
async function loadSide() {
  if (document.hidden || sideLoading) return;
  sideLoading = true;
  try {
    await Promise.all([
      (async () => {
        try {
          const a = await loadSharedAlerts();
          alerts.value = a.items;
          firingCount.value = a.firing;
        } catch {
          // Keep last known good state during intermittent network errors.
        }
      })(),
      (async () => {
        try {
          const b = await api.get("/backups");
          const items = b.data.items ?? [];
          if (items.length) {
            const d = Date.now() - new Date(items[0].created_at).getTime();
            const h = Math.floor(d / 3600000);
            backupText.value = h < 1 ? "刚刚" : h < 24 ? `${h}小时前` : `${Math.floor(h / 24)}天前`;
          } else {
            backupText.value = "从未备份";
          }
        } catch {
          // Keep last known snapshot freshness, rather than flickering to "—".
        }
      })(),
      loadSharedTrafficSummary()
    ]);
  } finally {
    sideLoading = false;
  }
}

// 服务器列表就绪后立刻补一次周期用量，避免首屏 30s 空窗。
watch(servers, (list) => {
  if (list.length) void loadSharedTrafficSummary();
});

// 页面可见时立即补一次侧栏数据，间隔轮询由 usePolling 统一管理（含可见性暂停与卸载清理）。
usePolling(loadSide, 30000);
usePolling(() => { now.value = Date.now(); }, 10000);
</script>

<style scoped>
.skeleton-server { min-height: 260px; pointer-events: none; display: flex; flex-direction: column; gap: 20px; }
.skeleton-bar {
  height: 13px; border-radius: 6px;
  background: var(--hover);
  animation: skeleton-glow 1.5s ease-in-out infinite alternate;
}
.skeleton-title { width: 56%; height: 18px; }
.skeleton-subtitle { width: 36%; }
.skeleton-metrics { width: 100%; height: 32px; }
@keyframes skeleton-glow { to { opacity: .50; } }
@media (prefers-reduced-motion: reduce) {
  .skeleton-bar { animation: none; }
}
.hicon { width: 22px; height: 22px; color: var(--brand); }

/* 集群大盘宏观 KPI */
.cluster-kpis {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 14px;
  margin-bottom: 16px;
}
.kpi-card {
  display: flex;
  align-items: center;
  gap: 14px;
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 16px 18px;
  cursor: pointer;
  transition: all .2s ease;
}
.kpi-card:hover {
  border-color: var(--brand);
  transform: translateY(-1px);
  box-shadow: var(--card-shadow-hover);
}
.kpi-card.alert {
  border-color: color-mix(in srgb, var(--bad) 40%, transparent);
  background: linear-gradient(to bottom right, var(--surface), var(--bad-bg));
}
.kpi-icon-wrap {
  width: 46px;
  height: 46px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.kpi-icon-wrap.ok { background: var(--ok-bg); color: var(--ok); }
.kpi-icon-wrap.bad { background: var(--bad-bg); color: var(--bad); }
.kpi-icon-wrap.warn { background: var(--warn-bg); color: var(--warn); }
.kpi-icon-wrap.info { background: var(--info-bg); color: var(--brand); }
.kpi-icon { width: 22px; height: 22px; }
.kpi-info { flex: 1; min-width: 0; }
.kpi-title { font-size: 13px; color: var(--ink-2); font-weight: 600; }
.kpi-value {
  font-size: 24px;
  font-weight: 800;
  color: var(--ink);
  margin: 3px 0 2px;
  font-variant-numeric: tabular-nums;
  display: flex;
  align-items: baseline;
  gap: 4px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.kpi-value .sub {
  font-size: 13px;
  color: var(--ink-3);
  font-weight: 600;
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
}
.kpi-value.net-speed {
  font-size: 14px;
  display: flex;
  flex-direction: row;
  gap: 14px;
  align-items: center;
}
.kpi-value.net-speed .speed-box {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13.5px;
}
.kpi-value.net-speed .speed-box b {
  font-size: 16px;
  font-weight: 800;
  color: var(--ink);
}
.kpi-desc {
  font-size: 12px;
  color: var(--ink-2);
  font-weight: 500;
  margin-top: 3px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.kpi-desc b {
  color: var(--ink);
  font-weight: 700;
}

/* 过滤工具条 */
.control-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 14px;
  gap: 12px;
  flex-wrap: wrap;
}
.status-pills { display: flex; gap: 6px; flex-wrap: wrap; }
.spill {
  border: 1px solid var(--card-border);
  background: var(--surface);
  box-shadow: var(--card-shadow);
  color: var(--ink-2);
  font-size: 12px;
  padding: 5px 12px;
  border-radius: 99px;
  cursor: pointer;
  transition: all .15s ease;
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.spill:hover { border-color: var(--brand); color: var(--brand); }
.spill.on { background: var(--brand-bg); color: var(--brand); font-weight: 600; border-color: var(--brand); }
.spill.bad-pill.on { background: var(--bad-bg); color: var(--bad); border-color: var(--bad); }
.pdot { width: 6px; height: 6px; border-radius: 99px; }
.pdot.ok { background: var(--ok); }
.pdot.bad { background: var(--bad); }
.filters-right { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.view-icon { width: 14px; height: 14px; }

/* 网格卡片布局 */
.server-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 14px;
}
.server-card {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 16px 18px;
  cursor: pointer;
  transition: all .2s ease;
  display: flex;
  flex-direction: column;
  position: relative;
}
.server-card:hover {
  border-color: var(--brand);
  transform: translateY(-2px);
  box-shadow: var(--card-shadow-hover);
}
.server-card.has-alert {
  border-color: color-mix(in srgb, var(--bad) 50%, transparent);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--bad) 20%, transparent);
}
.server-card.is-offline {
  opacity: 0.75;
}

/* 卡片头部 */
.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.title-line {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1;
}
.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 99px;
  flex-shrink: 0;
}
.status-dot.ok { background: var(--ok); box-shadow: 0 0 0 2px var(--ok-bg); position: relative; }
.status-dot.ok::after {
  content: ""; position: absolute; inset: -3px; border-radius: inherit;
  border: 1px solid var(--ok); animation: dot-pulse 2.4s ease-out infinite;
}
.status-dot.bad { background: var(--bad); box-shadow: 0 0 0 2px var(--bad-bg); }
@keyframes dot-pulse { 0% { transform: scale(.75); opacity: .7; } 70%, 100% { transform: scale(1.5); opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .status-dot.ok::after { animation: none; display: none; } }
.server-name {
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.server-card:hover .server-name { color: var(--brand); }
.ren-btn {
  opacity: 0;
  flex-shrink: 0;
  background: none;
  border: none;
  color: var(--ink-3);
  cursor: pointer;
  font-size: 13px;
  line-height: 1;
  padding: 2px 4px;
  border-radius: 5px;
  transition: opacity .15s, color .15s, background-color .15s;
}
.server-card:hover .ren-btn,
.ren-btn:focus-visible { opacity: 1; }
.ren-btn:hover { color: var(--brand); background: var(--brand-bg); }
.quick-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
.qbtn {
  background: var(--hover);
  border: none;
  border-radius: 6px;
  padding: 4px 6px;
  cursor: pointer;
  color: var(--ink-2);
  display: inline-flex;
  align-items: center;
  transition: all .15s;
}
.qbtn:hover { background: var(--brand-bg); color: var(--brand); }
.qico { width: 14px; height: 14px; }
.badge-alert {
  font-size: 11px;
  background: var(--bad-bg);
  color: var(--bad);
  border: 1px solid var(--bad);
  padding: 1px 7px;
  border-radius: 99px;
  font-weight: 500;
}
.badge-fail {
  font-size: 11px;
  background: var(--hover);
  color: var(--ink-3);
  padding: 1px 7px;
  border-radius: 99px;
}

/* IP 与分组与备注 */
.meta-row {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 8px 0 5px;
}
.ip-tag {
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  background: var(--hover);
  border: 1px solid var(--border);
  padding: 2px 8px;
  border-radius: 6px;
  cursor: copy;
  transition: all .15s ease;
}
.ip-tag:hover {
  color: var(--brand);
  border-color: var(--brand);
  background: var(--brand-bg);
}
.group-tag {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ink-2);
  background: var(--hover);
  border: 1px solid var(--border);
  padding: 1px 7px;
  border-radius: 5px;
  flex-shrink: 0;
}
.note-box {
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-2);
  background: var(--hover);
  border: 1px solid transparent;
  border-radius: 7px;
  padding: 4px 9px;
  margin-bottom: 10px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color .15s ease, color .15s ease;
}
.note-box:hover { border-color: var(--brand); }
.note-box.empty { color: var(--ink-3); opacity: 0.9; }

/* 资源进度条 */
.metrics-block {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 4px;
}
.metric-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
}
.m-label {
  width: 32px;
  color: var(--ink-2);
  font-weight: 600;
  font-size: 12.5px;
}
.m-bar-wrap {
  flex: 1;
  height: 8px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
  box-shadow: inset 0 1px 2px color-mix(in srgb, var(--ink) 8%, transparent);
}
[data-theme="dark"] .m-bar-wrap { background: color-mix(in srgb, var(--ink) 10%, transparent); }
.m-bar {
  height: 100%;
  border-radius: 99px;
  transition: width .3s ease;
}
.m-bar.ok { background: var(--brand); }
.m-bar.warm { background: var(--warn); }
.m-bar.hot { background: var(--bad); }
.m-val {
  min-width: 44px;
  text-align: right;
  font-weight: 700;
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--ink);
}
.m-val.text-bad {
  color: var(--bad);
  font-weight: 800;
}
.m-val.text-warn {
  color: var(--warn);
  font-weight: 800;
}

/* 实时网络与底栏 */
.card-network {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 12px;
  padding: 8px 11px;
  background: var(--hover);
  border: 1px solid var(--border);
  border-radius: 8px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.net-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.net-item .arrow {
  font-weight: 800;
  font-size: 13px;
  line-height: 1;
}
.down-arr { color: var(--info); }
.up-arr { color: var(--brand); }
.net-item b {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 700;
  font-size: 12px;
  color: var(--ink);
}
.load-lbl {
  color: var(--ink-3);
  font-size: 11px;
  font-weight: 600;
}
.card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 10px;
  padding: 0 4px;
  font-size: 11.5px;
  color: var(--ink-2);
  font-weight: 500;
}
.foot-dot { opacity: 0.5; }
.offline-placeholder {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--ink-3);
  font-size: 12px;
  padding: 24px 0 12px;
}
.offline-icon { width: 18px; height: 18px; color: var(--bad); }
.offline-ops { display: flex; gap: 6px; margin-left: auto; }
.offline-btn {
  border: 1px solid var(--card-border);
  background: var(--surface);
  color: var(--ink-2);
  font-size: 11.5px;
  padding: 3px 9px;
  border-radius: 6px;
  cursor: pointer;
  transition: all .15s;
}
.offline-btn:hover { border-color: var(--brand); color: var(--brand); background: var(--brand-bg); }

/* 表格视图样式 */
.table-card { padding: 8px 16px; }
.compact-table :deep(.el-table__row) { cursor: pointer; }
.compact-table :deep(.el-table__body td.el-table__cell) { color: var(--ink); }
[data-theme="dark"] .compact-table :deep(.el-table__body tr:hover > td.el-table__cell) { background: color-mix(in srgb, var(--brand) 12%, var(--surface)); }
.table-name-wrap { display: flex; flex-direction: column; min-width: 0; }
.table-name { display: flex; align-items: center; gap: 6px; min-width: 0; }
.table-name strong { font-size: 14px; font-weight: 600; color: var(--ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.table-name:hover strong { color: var(--brand); }
.table-ip {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-2);
  margin-top: 2px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.table-note-mini { color: var(--ink-3); font-weight: 400; opacity: 0.92; }
.badge-alert-mini { font-size: 10px; color: var(--bad); background: var(--bad-bg); border-radius: 4px; padding: 0 4px; font-weight: 600; }
.table-metric { display: flex; align-items: center; gap: 8px; }
.table-metric .m-val { min-width: 40px; text-align: left; }
.table-metric .m-bar-wrap { min-width: 42px; height: 7px; background: var(--hover); }
.table-net { display: flex; flex-direction: column; font-size: 12px; gap: 2px; }
.table-net .net-row { display: inline-flex; align-items: center; gap: 4px; }
.table-net b { font-size: 12px; font-weight: 700; color: var(--ink); }
.table-load-val { font-size: 13px; font-weight: 700; color: var(--ink); }
.table-actions { display: flex; gap: 2px; align-items: center; flex-wrap: wrap; }
.table-actions .more-btn { padding: 0 2px; }

/* 辅助语义颜色 */
.text-ok { color: var(--ok); }
.text-warn { color: var(--warn); }
.text-bad { color: var(--bad); font-weight: 600; }

/* 折叠处理列表 */
.attention-block { margin: 24px 0 12px; }
.attention-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 12px 18px;
  cursor: pointer;
  transition: border-color .2s ease, box-shadow .2s ease;
}
.attention-header:hover { border-color: var(--brand); box-shadow: var(--card-shadow-hover); }
.attention-header strong { font-size: 13px; color: var(--ink); }
.attention-title { display: flex; align-items: center; gap: 8px; }
.bad-dot { width: 8px; height: 8px; border-radius: 99px; background: var(--bad); box-shadow: 0 0 0 3px var(--bad-bg); flex-shrink: 0; }
.tip-text { font-size: 12px; margin-left: 6px; }
.attention-list { margin-top: 8px; border-radius: 12px; padding: 4px 18px; }
.list { padding: 4px 24px; }
.row { display: flex; align-items: center; gap: 14px; padding: 13px 0; border-bottom: 1px solid var(--border); cursor: pointer; transition: color .15s ease; }
.row:last-child { border: 0; }
.row:hover .name { color: var(--brand); }
.name { font-weight: 600; flex: 1; color: var(--ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name .muted { font-weight: 400; margin-left: 6px; }
.why { font-size: 12px; }
.attention-alerts { border-bottom: 1px solid var(--border); padding: 4px 0; }
.alert-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 0;
}
.alert-row + .alert-row { border-top: 1px solid var(--border); }
.alert-row .bad-dot { width: 6px; height: 6px; box-shadow: none; }
.alert-msg {
  font-size: 12.5px;
  color: var(--ink);
  font-weight: 600;
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.alert-src { font-size: 12px; max-width: 160px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 三网微胶囊与账期流量条 */
.card-probes {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 6px;
  margin-top: 8px;
}
.c-pill {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 3px 6px;
  border-radius: 6px;
  background: var(--hover);
  font-size: 11px;
}
.cp-lbl {
  font-weight: 600;
  font-size: 10px;
  color: var(--ink-3);
}
.cp-val {
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  font-size: 11px;
}
.c-pill.good .cp-val { color: var(--ok); }
.c-pill.warn .cp-val { color: var(--warn); }
.c-pill.bad .cp-val { color: var(--bad); }
.c-pill.empty .cp-val { color: var(--ink-3); opacity: 0.5; }

.card-traffic-bar {
  margin-top: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.traffic-bar-info {
  display: flex;
  justify-content: space-between;
  font-size: 11px;
  color: var(--ink-3);
}
.tb-lbl { font-weight: 600; }
.tb-val b { color: var(--ink); font-variant-numeric: tabular-nums; }
.tb-track {
  height: 5px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
}
.tb-fill {
  height: 100%;
  border-radius: 99px;
  transition: width .3s ease;
}
.tb-fill.ok { background: var(--brand); }
.tb-fill.warn { background: var(--warn); }
.tb-fill.crit { background: var(--bad); }

.table-probes {
  display: flex;
  gap: 4px;
  align-items: center;
}
.c-pill-mini {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  font-size: 11px;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--hover);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}
.c-pill-mini.good { color: var(--ok); }
.c-pill-mini.warn { color: var(--warn); }
.c-pill-mini.bad { color: var(--bad); }
.c-pill-mini.empty { color: var(--ink-3); opacity: 0.5; }

/* 响应式适配 */
@media (max-width: 1200px) {
  .cluster-kpis { grid-template-columns: repeat(2, 1fr); }
}
@media (max-width: 768px) {
  .cluster-kpis { grid-template-columns: 1fr; }
  .server-grid { grid-template-columns: 1fr; }
  .control-bar { flex-direction: column; align-items: stretch; }
  .filters-right { justify-content: space-between; }
}
</style>
