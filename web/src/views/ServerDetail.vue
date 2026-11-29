<template>
  <div v-if="s" class="detail-container">
    <div class="detail-intro">
      <div>
        <div class="detail-eyebrow">SERVER INSIGHTS</div>
        <h2>运行概览 <span>系统资源与网络流量监测</span></h2>
      </div>
      <div class="detail-intro-state">
        <span class="live-indicator" :class="{ offline: s.status !== 'online' }">
          <i class="live-dot"></i>{{ s.status === 'online' ? '运行正常' : '当前离线' }}
        </span>
        <span class="intro-refresh">实时指标每 15 秒更新</span>
      </div>
      <!-- 三期：电源安全操作（需 Agent 声明 agent.reboot.v1 且在线） -->
      <div v-if="canPower" class="power-actions">
        <span v-if="powerReceipt" class="power-receipt" :title="powerReceipt">{{ powerReceipt }}</span>
        <el-button size="small" type="warning" plain :loading="powerBusy === 'reboot'" :disabled="!!powerBusy" @click="powerAction('reboot')">重启系统</el-button>
        <el-button size="small" type="danger" plain :loading="powerBusy === 'shutdown'" :disabled="!!powerBusy" @click="powerAction('shutdown')">关机</el-button>
      </div>
    </div>
    <!-- 主机硬件与系统规格画卷 -->
    <div class="card host-spec-card">
      <div class="spec-grid">
        <div class="spec-item">
          <span class="spec-label">公网 IP</span>
          <div class="spec-val-row mono">
            <span class="spec-ip" @click="copy(serverAddress(s))" title="点击复制">{{ serverAddress(s) || "—" }}</span>
            <button v-if="serverAddress(s)" class="copy-btn" @click="copy(serverAddress(s))" title="复制 IP">⎘</button>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">主机名</span>
          <div class="spec-val mono" :title="s.hostname || '—'">{{ s.hostname || '—' }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">系统与架构</span>
          <div class="spec-val" :title="`${s.os || '—'} · ${s.arch || '—'}`">
            {{ platformLabel(s) }} <span class="tag-arch">{{ s.arch || "—" }}</span>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">内核版本</span>
          <div class="spec-val mono" :title="hostInspect?.kernel || '—'">{{ hostInspect?.kernel || '—' }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">处理器规格</span>
          <div class="spec-val" :title="s.cpu_model || '—'">
            {{ s.cpu_cores ? `${s.cpu_cores} 核` : '—' }}
            <span v-if="s.cpu_model" class="sub-text">({{ s.cpu_model }})</span>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">物理内存总量</span>
          <div class="spec-val mono">{{ s.mem_total ? fmtBytes(s.mem_total) : "—" }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">开机运行时间</span>
          <div class="spec-val">{{ fmtUptime(s.boot_time) }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">Agent 版本</span>
          <div class="spec-val mono">
            <span class="agent-tag">v{{ s.agent_version || "—" }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 4 大核心资源指标卡片 -->
    <div class="metric-kpis">
      <!-- CPU 卡片 -->
      <div class="kpi-box kpi-cpu">
        <RingGauge :val="cpu" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">CPU 使用率</div>
          <div class="kpi-main" :class="heat(cpu)">{{ cpu.toFixed(1) }}%</div>
          <div v-if="!isWindows(s)" class="kpi-sub mono" title="1 / 5 / 15 分钟平均负载">
            负载 {{ lm ? `${lm.load1.toFixed(2)} / ${lm.load5.toFixed(2)}` : "—" }}
          </div>
        </div>
      </div>

      <!-- 内存卡片 -->
      <div class="kpi-box kpi-memory">
        <RingGauge :val="mem" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">内存占用</div>
          <div class="kpi-main" :class="heat(mem)">{{ mem.toFixed(1) }}%</div>
          <div class="kpi-sub mono">
            {{ lm ? `${fmtBytes(lm.mem_used)} / ${fmtBytes(lm.mem_total)}` : "—" }}
          </div>
        </div>
      </div>

      <!-- 磁盘卡片 -->
      <div class="kpi-box kpi-storage">
        <RingGauge :val="disk" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">系统根盘</div>
          <div class="kpi-main" :class="heat(disk)">{{ disk.toFixed(1) }}%</div>
          <div class="kpi-sub mono">
            {{ rootDisk ? `${fmtBytes(rootDisk.used)} / ${fmtBytes(rootDisk.total)}` : "—" }}
          </div>
        </div>
        <div class="disk-io-stat" title="实时磁盘读写速率">
          <div class="kpi-name">实时 I/O 速率</div>
          <div class="kpi-disk-speed mono">
            <span class="io-read">读 {{ lm && lm.disk_read_bps !== undefined ? fmtBps(lm.disk_read_bps) : "—" }}</span>
            <span class="io-write">写 {{ lm && lm.disk_write_bps !== undefined ? fmtBps(lm.disk_write_bps) : "—" }}</span>
          </div>
          <div class="kpi-sub mono" title="累计磁盘读写总量">
            累计 读{{ lm && lm.disk_total_read !== undefined ? fmtBytes(lm.disk_total_read) : "—" }} 写{{ lm && lm.disk_total_write !== undefined ? fmtBytes(lm.disk_total_write) : "—" }}
          </div>
        </div>
      </div>

      <!-- 实时网络与累计卡片 -->
      <div class="kpi-box kpi-network">
        <div class="net-icon-wrap">
          <Activity class="net-icon" />
        </div>
        <div class="kpi-detail">
          <div class="kpi-name">实时网络速率</div>
          <div class="kpi-net-speed mono">
            <span class="rx">↓ {{ lm ? fmtBps(lm.net_rx_bps) : "—" }}</span>
            <span class="tx">↑ {{ lm ? fmtBps(lm.net_tx_bps) : "—" }}</span>
          </div>
          <div class="kpi-sub mono" title="累计网络流量">
            累计 ↓{{ lm ? fmtBytes(lm.net_total_rx) : "—" }} ↑{{ lm ? fmtBytes(lm.net_total_tx) : "—" }}
          </div>
        </div>
      </div>
    </div>

    <!-- 三期：本机三网延迟 / 丢包（来自 s.probes） -->
    <div class="card probe-card">
      <div class="card-title-bar">
        <h3>三网延迟与丢包 <span class="muted">电信 / 联通 / 移动</span></h3>
        <span v-if="hasProbes" class="muted">最近一次 ICMP 采样汇总</span>
      </div>
      <div v-if="hasProbes" class="probe-grid">
        <div v-for="p in probeRows" :key="p.key" class="probe-item" :class="probeClass(p)">
          <div class="probe-name">{{ p.label }}</div>
          <div class="probe-value mono">{{ p.latency }}<small>ms</small></div>
          <div class="probe-extra">丢包 <span class="mono" :class="lossClass(p.lossVal)">{{ p.loss }}</span></div>
        </div>
      </div>
      <div v-else class="probe-empty">暂无三网探测数据，Agent 首次采样后自动展示</div>
    </div>

    <!-- 三期：本机监听端口一览 + 网卡明细 -->
    <div class="card host-inspect-card">
      <div class="card-title-bar">
        <h3>本机监听端口 <span class="muted" v-if="hostInspect && !hostUnsupported">共 {{ inspectPorts.length }} 项</span></h3>
        <div class="inspect-actions">
          <span v-if="hostInspect?.observed_at" class="muted">采样于 {{ fmtTime(hostInspect.observed_at) }}</span>
          <el-button size="small" :loading="inspectLoading" @click="loadHostInspect">刷新</el-button>
        </div>
      </div>
      <template v-if="!hostUnsupported && hostInspect">
        <div class="inspect-filter">
          <el-input v-model="portQuery" size="small" clearable placeholder="搜索端口 / 进程名 / PID / 监听地址" class="port-search" />
        </div>
        <el-table :data="inspectPortRows" size="small" v-loading="inspectLoading" class="port-table">
          <el-table-column label="协议" width="72">
            <template #default="{ row }"><span class="proto-tag">{{ row.protocol || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="addr" label="监听地址" min-width="110" show-overflow-tooltip>
            <template #default="{ row }"><span class="mono">{{ row.addr || '—' }}</span></template>
          </el-table-column>
          <el-table-column label="端口" width="72">
            <template #default="{ row }"><span class="mono port-val">{{ row.port }}</span></template>
          </el-table-column>
          <el-table-column label="PID" width="72">
            <template #default="{ row }"><span class="mono">{{ row.pid || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="process" label="进程名" min-width="100" show-overflow-tooltip>
            <template #default="{ row }">{{ row.process || '—' }}</template>
          </el-table-column>
        </el-table>
        <el-empty v-if="!inspectLoading && !inspectPortRows.length" :description="inspectPorts.length ? '没有匹配的监听端口' : '暂无监听端口数据'" />
      </template>
      <div v-else-if="hostUnsupported" class="inspect-tip">
        当前 Agent 版本不支持本机巡检，请升级 Agent 后重试
      </div>
      <div v-else class="inspect-tip">正在读取本机监听端口…</div>

      <!-- 网卡与内网 IP（可展开） -->
      <div v-if="hostInspect && !hostUnsupported" class="nic-section">
        <div class="nic-head" @click="nicExpanded = !nicExpanded">
          <span class="nic-toggle">{{ nicExpanded ? '▾' : '▸' }}</span>
          <strong>网卡与内网 IP</strong>
          <span class="muted">{{ hostInspect.nics?.length || 0 }} 张网卡</span>
        </div>
        <div v-show="nicExpanded" class="nic-list">
          <div v-for="nic in hostInspect.nics || []" :key="nic.name" class="nic-item">
            <div class="nic-title">
              <span class="nic-name mono">{{ nic.name }}</span>
              <span class="nic-state" :class="nic.up ? 'up' : 'down'">{{ nic.up ? 'UP' : 'DOWN' }}</span>
              <span v-if="nic.mac" class="nic-mac mono" :title="nic.mac">MAC {{ nic.mac }}</span>
            </div>
            <div class="nic-addrs">
              <button v-for="addr in nic.addrs || []" :key="addr" class="addr-chip mono" :title="'点击复制 ' + addr" @click="copy(addr)">{{ addr }} ⎘</button>
              <span v-if="!(nic.addrs || []).length" class="muted">无地址</span>
            </div>
          </div>
          <div v-if="!(hostInspect.nics || []).length" class="muted nic-empty">暂无网卡数据</div>
        </div>
      </div>
    </div>

    <!-- TLS 证书到期监控（有上报数据时展示） -->
    <div v-if="certRows.length" class="card cert-card">
      <div class="card-title-bar">
        <h3>TLS 证书到期监控 <span class="muted">共 {{ certRows.length }} 个域名</span></h3>
        <div class="cert-head-actions">
          <el-button size="small" :loading="certCheckBusy" @click="triggerCertCheck">立即检测</el-button>
          <el-button size="small" type="primary" plain @click="goManage('certs')">管理监控清单</el-button>
        </div>
      </div>
      <div class="cert-grid">
        <div v-for="row in certRows" :key="row.domain" class="cert-item" :class="certLevel(row.days)">
          <div class="cert-domain" :title="row.domain">{{ row.domain }}</div>
          <div class="cert-days mono">{{ row.daysLabel }}</div>
          <div class="cert-hint">{{ row.hint }}</div>
        </div>
      </div>
    </div>

    <!-- 历史监控图表 -->
    <div class="card chart-card">
      <div class="chart-head">
        <div class="chart-title">
          <h3>性能趋势 <span class="chart-title-tag">LIVE METRICS</span></h3>
          <span class="muted">实时指标与历史波动 · 按时间范围切换</span>
        </div>
        <div class="chart-radios">
          <el-radio-group v-model="metricType" size="small" @change="draw">
            <el-radio-button label="cpu_mem">CPU 与内存</el-radio-button>
            <el-radio-button v-if="!isWindows(s)" label="load">系统平均负载</el-radio-button>
            <el-radio-button label="net">网络速率吞吐</el-radio-button>
            <el-radio-button label="disk_io">磁盘读写速率</el-radio-button>
          </el-radio-group>
          <el-radio-group v-model="range" size="small" style="margin-left:10px" @change="draw">
            <el-radio-button label="1h">1小时</el-radio-button>
            <el-radio-button label="6h">6小时</el-radio-button>
            <el-radio-button label="24h">24小时</el-radio-button>
            <el-radio-button label="7d">7天</el-radio-button>
          </el-radio-group>
        </div>
      </div>
      <div class="trend-legend" aria-label="性能趋势图例">
        <span v-for="item in trendLegend" :key="item.name" class="legend-pill">
          <i class="legend-line" :style="{ '--legend-color': item.color }"></i>{{ item.name }}
        </span>
      </div>
      <div ref="chart" v-show="!trendError" class="performance-chart" role="img" :aria-label="'性能趋势：' + trendLegend.map(e => e.name).join('、')"></div>
        <div v-if="trendError" class="trend-placeholder">
          <span>趋势数据暂时无法读取</span>
          <el-button link type="primary" @click="draw">重试</el-button>
        </div>
      </div>

    <!-- 按小时累计的真实流量；不同于上方网络速率图 B/s -->
    <div class="card hourly-card">
      <div class="hourly-head">
        <div class="chart-title">
          <div class="hourly-heading"><span class="hourly-symbol">↗</span><h3>近 24 小时流量分布</h3><span class="chart-title-tag">RX / TX</span></div>
          <span class="muted">逐小时流量累计 · UTC 时区 · 不同于实时网络速率</span>
        </div>
        <div class="hourly-actions">
          <span class="hourly-period">过去 24 小时</span>
          <el-button size="small" :loading="hourlyLoading" @click="refreshHourly">刷新数据</el-button>
        </div>
      </div>
      <div class="hourly-stats">
        <div class="hourly-stat"><span class="hourly-stat-label"><i class="stat-dot rx-dot"></i>接收 RX</span><strong class="mono">{{ hourlyTotals.validHours ? fmtBytes(hourlyTotals.rx) : "—" }}</strong></div>
        <div class="hourly-stat"><span class="hourly-stat-label"><i class="stat-dot tx-dot"></i>发送 TX</span><strong class="mono">{{ hourlyTotals.validHours ? fmtBytes(hourlyTotals.tx) : "—" }}</strong></div>
        <div class="hourly-stat hourly-stat-muted"><span class="hourly-stat-label">有采样的小时</span><strong class="mono">{{ hourlyTotals.validHours }} <small>/ 24</small></strong></div>
      </div>
      <div class="hourly-graph-area" v-loading="hourlyLoading && !hourlyReport">
        <div v-show="hourlyHasData" ref="hourlyChart" class="hourly-chart" role="img" aria-label="最近24小时接收和发送流量面积图"></div>
        <div v-if="hourlyError" class="hourly-placeholder"><span>流量数据暂时无法读取</span><el-button link type="primary" @click="refreshHourly">重试</el-button></div>
        <div v-else-if="!hourlyHasData && !hourlyLoading" class="hourly-placeholder">这段时间暂无可用的流量采样数据</div>
      </div>
      <div class="hourly-note"><span>数据基于 Agent 累计流量计数器，按采样结束小时归属</span><span>未采样的时段不视作零流量</span></div>
    </div>

    <!-- 下半区：磁盘挂载分布 + 服务/进程 -->
    <div class="detail-two-col">
      <!-- 磁盘挂载列表 -->
      <div class="card sub-card">
        <div class="card-title-bar">
          <h3>磁盘挂载点</h3>
          <span class="muted">{{ (lm?.disks ?? []).length }} 个挂载分区</span>
        </div>
        <el-table :data="lm?.disks ?? []" size="small" v-loading="loading">
          <el-table-column prop="path" label="挂载路径" min-width="90" show-overflow-tooltip />
          <el-table-column label="文件系统" width="88">
            <template #default="{ row }"><span class="mono fs-tag">{{ row.fstype || '—' }}</span></template>
          </el-table-column>
          <el-table-column label="已用 / 总量" min-width="112">
            <template #default="{ row }">
              <span class="mono">{{ fmtBytes(row.used) }} / {{ fmtBytes(row.total) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="剩余可用" width="90">
            <template #default="{ row }"><span class="mono free-space">{{ fmtBytes(Math.max(0, row.total - row.used)) }}</span></template>
          </el-table-column>
          <el-table-column label="使用率" width="118">
            <template #default="{ row }">
              <div class="disk-bar-wrap">
                <span class="disk-val mono" :class="heat(row.usage)">{{ row.usage.toFixed(0) }}%</span>
                <div class="m-bar-bg">
                  <div class="m-bar-fill" :class="heat(row.usage)" :style="{ width: Math.min(row.usage, 100) + '%' }"></div>
                </div>
              </div>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-if="!loading && !(lm?.disks ?? []).length" description="暂无磁盘数据" />
      </div>

      <!-- 服务状态与进程切换卡 -->
      <div class="card sub-card">
        <div class="card-title-bar">
          <div class="tab-switch">
            <button class="switch-btn" :class="{ on: activeTab === 'svc' }" @click="activeTab = 'svc'">
              服务状态 ({{ svcRows.length }})
            </button>
            <button class="switch-btn" :class="{ on: activeTab === 'proc' }" @click="activeTab = 'proc'">
              进程 Top ({{ procRows.length }})
            </button>
          </div>
        </div>

        <!-- 服务状态列表 -->
        <div v-show="activeTab === 'svc'">
          <div class="svc-toolbar">
            <span class="muted">状态变更后自动校验（2s / 4.5s / 8s）</span>
          </div>
          <el-table :data="svcRows" size="small" v-loading="loading">
            <el-table-column prop="name" label="服务名称" min-width="105" show-overflow-tooltip />
            <el-table-column label="运行状态" width="80">
              <template #default="{ row }">
                <span class="st" :class="svcStateClass(row.status)">{{ row.status }}</span>
              </template>
            </el-table-column>
            <el-table-column v-if="unifiedSvcCap" label="自启" width="76">
              <template #default="{ row }">
                <span class="muted">{{ svcEnabledText(row.name) }}</span>
              </template>
            </el-table-column>
            <el-table-column v-if="svcControlEnabled" label="操作" width="220" align="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :loading="svcBusy === `${row.name}:restart`" @click="controlSvc(row.name, 'restart')">重启</el-button>
                <el-button v-if="!row.ok" link type="success" size="small" :loading="svcBusy === `${row.name}:start`" @click="controlSvc(row.name, 'start')">启动</el-button>
                <el-button v-if="row.ok" link type="danger" size="small" :loading="svcBusy === `${row.name}:stop`" @click="controlSvc(row.name, 'stop')">停止</el-button>
                <template v-if="!isWindows(s)">
                  <el-button link size="small" :loading="svcBusy === `${row.name}:enable`" @click="controlSvc(row.name, 'enable')">设为自启</el-button>
                  <el-button link size="small" :loading="svcBusy === `${row.name}:disable`" @click="controlSvc(row.name, 'disable')">取消自启</el-button>
                  <el-button link size="small" @click="viewServiceLogs(row.name)">查看日志</el-button>
                </template>
                <template v-else-if="unifiedSvcCap">
                  <el-button link size="small" :loading="svcBusy === `${row.name}:enable`" @click="controlSvc(row.name, 'enable')">设为自启</el-button>
                  <el-button link size="small" :loading="svcBusy === `${row.name}:disable`" @click="controlSvc(row.name, 'disable')">取消自启</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !svcRows.length" description="暂无服务上报数据" />
        </div>

        <!-- 进程 Top 列表 -->
        <div v-show="activeTab === 'proc'">
          <div class="proc-toolbar">
            <el-input v-model="procQuery" size="small" clearable placeholder="搜索进程名 / PID / User / Cmd" class="proc-search" />
            <div class="proc-sort">
              <button class="switch-btn" :class="{ on: procSort === 'cpu' }" @click="procSort = 'cpu'">按 CPU%</button>
              <button class="switch-btn" :class="{ on: procSort === 'mem' }" @click="procSort = 'mem'">按内存%</button>
            </div>
          </div>
          <el-table :data="procRows" size="small" v-loading="loading" :default-sort="{ prop: procSort, order: 'descending' }">
            <el-table-column prop="pid" label="PID" width="66" />
            <el-table-column prop="name" label="进程名" min-width="105" show-overflow-tooltip />
            <el-table-column prop="user" label="User" width="85" show-overflow-tooltip />
            <el-table-column label="Cmd" min-width="130">
              <template #default="{ row }">
                <span class="proc-cmd mono" :title="row.cmd || '—'">{{ row.cmd ? (row.cmd.length > 42 ? row.cmd.slice(0, 42) + '…' : row.cmd) : '—' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="CPU" width="72" prop="cpu" sortable>
              <template #default="{ row }"><span class="mono">{{ row.cpu.toFixed(1) }}%</span></template>
            </el-table-column>
            <el-table-column label="内存" width="72" prop="mem" sortable>
              <template #default="{ row }"><span class="mono">{{ row.mem.toFixed(1) }}%</span></template>
            </el-table-column>
            <el-table-column label="操作" width="145" align="right">
              <template #default="{ row }">
                <template v-if="row.pid > 1">
                  <el-button link type="warning" size="small" @click="killProc(row, false)">优雅终止</el-button>
                  <el-button link type="danger" size="small" @click="killProc(row, true)">强制结束</el-button>
                </template>
                <span v-else class="muted">受保护</span>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !procRows.length" description="暂无匹配的进程数据" />
        </div>
      </div>
    </div>
  </div>

  <div v-else-if="error" class="card"><el-empty description="加载失败，请刷新重试" /></div>
  <div v-else class="card"><el-empty description="正在读取服务器实时监控…" /></div>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Activity } from "lucide-vue-next";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import * as echarts from "echarts/core";
import { api, copyText, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type MetricRow } from "../api";
import { useServer } from "../composables/useServers";
import { usePolling } from "../composables/usePolling";
import { useECharts } from "../composables/useECharts";
import { useTheme } from "../composables/useTheme";
import { createRequestEpoch } from "../utils/requestEpoch";
import { makeHourlySeries, type HourlyTrafficReport } from "../utils/hourlyTraffic";
import { runExecAndWait } from "../utils/installScripts";
import { isWindows } from "../utils/nodePlatform";
import { serverAddress } from "../utils/serverAddress";
import RingGauge from "../components/RingGauge.vue";

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);

const route = useRoute();
const router = useRouter();
const { theme } = useTheme();
// 图表系列色固定（两套主题均保持高对比）；轴/网格/tooltip 颜色按主题读取 CSS 变量。
const chartPalette = {
  cpu: "#6366f1", mem: "#10b981", warn: "#f59e0b",
  net: "#06b6d4", rxDot: "#6366f1", txDot: "#10b981"
};
function cssVar(name: string, fallback: string) {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return v || fallback;
}
/** 每次绘制读取一次主题色，确保切换主题后重绘立即生效。 */
function chartColors() {
  const dark = theme.value === "dark";
  return {
    dark,
    text: cssVar("--ink-3", dark ? "#cbd5e1" : "#64748b"),
    label: cssVar("--ink-2", dark ? "#e2e8f0" : "#1e293b"),
    line: cssVar("--border", dark ? "#1e293b" : "#dce5f1"),
    split: dark ? cssVar("--border", "#1e293b") : "rgba(143,160,186,.17)",
    tipBg: cssVar("--surface", dark ? "#131b2e" : "#ffffff"),
    tipBorder: cssVar("--border", dark ? "#1e293b" : "#e2e8f0")
  };
}
/** 趋势图与流量图共用的轴/网格/tooltip 主题片段。 */
function chartBase(c: ReturnType<typeof chartColors>) {
  return {
    tooltip: {
      backgroundColor: c.tipBg,
      borderColor: c.tipBorder,
      borderWidth: 1,
      textStyle: { color: c.label }
    },
    xAxis: {
      axisLine: { lineStyle: { color: c.line } },
      axisTick: { show: false },
      axisLabel: { color: c.text, fontSize: 11 }
    },
    yAxis: {
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: { color: c.text, fontSize: 11 },
      splitLine: { lineStyle: { color: c.split } }
    }
  };
}
const { server: s, reload, error } = useServer(() => route.params.id as string);
const loading = ref(true);

/** 三期：host-inspect 回执结构（与 proto.HostInspectResult 对齐，只读引用）。 */
interface HostPortInfo { protocol: string; addr: string; port: number; pid?: number; process?: string }
interface HostNICInfo { name: string; mac?: string; addrs: string[]; up: boolean }
interface HostInspectResult {
  supported?: boolean;
  hostname?: string; os?: string; platform?: string; kernel?: string; arch?: string;
  ports: HostPortInfo[]; nics: HostNICInfo[]; observed_at?: string; error?: string;
}
const hostInspect = ref<HostInspectResult | null>(null);
const hostUnsupported = ref(false);
const inspectLoading = ref(false);
const hostEpoch = createRequestEpoch();
const portQuery = ref("");
const nicExpanded = ref(false);

const activeTab = ref<"svc" | "proc">("svc");
const chart = ref<HTMLElement>();

const trendApi = useECharts(chart);
const range = ref("24h");
const metricType = ref<"cpu_mem" | "load" | "net" | "disk_io">("cpu_mem");
// DOM legends avoid Canvas text rendering bugs caused by CSS var() strings.
const trendLegend = computed(() => ({
  cpu_mem: [{ name: "CPU 使用率", color: chartPalette.cpu }, { name: "内存占用", color: chartPalette.mem }],
  load: [{ name: "1分钟负载", color: chartPalette.cpu }, { name: "5分钟负载", color: chartPalette.warn }, { name: "15分钟负载", color: chartPalette.mem }],
  net: [{ name: "接收 RX", color: chartPalette.cpu }, { name: "发送 TX", color: chartPalette.mem }],
  disk_io: [{ name: "磁盘读取", color: chartPalette.net }, { name: "磁盘写入", color: chartPalette.warn }]
})[metricType.value]);
const hourlyChart = ref<HTMLElement>();
const hourlyApi = useECharts(hourlyChart);
const trendError = ref(false);
const hourlyReport = ref<HourlyTrafficReport | null>(null);
const hourlyLoading = ref(false);
const hourlyError = ref(false);
const hourlyTotals = computed(() => makeHourlySeries(hourlyReport.value).totals);
const hourlyHasData = computed(() => hourlyTotals.value.validHours > 0);
const hourlyEpoch = createRequestEpoch();
let hourlyAbort: AbortController | null = null;
// service-control / kill 后的多轮短轮询校验定时器（卸载、切机时必须清理）
const pendingTimers = new Set<number>();
/** 状态变更后 2s / 4.5s / 8s 三轮 reload；任一轮状态达到预期即停止。 */
function scheduleVerify(serverId: string, expect: Record<string, string>) {
  clearVerifyTimers();
  for (const delay of [2000, 4500, 8000]) {
    const id = window.setTimeout(() => {
      pendingTimers.delete(id);
      if (route.params.id !== serverId || s.value?.id !== serverId) return;
      void reload().then(() => {
        if (route.params.id !== serverId || s.value?.id !== serverId) return;
        const after = s.value?.last_metrics?.services ?? {};
        const ok = Object.entries(expect).every(([name, state]) => after[name] === state);
        if (ok) {
          clearVerifyTimers();
          ElMessage.success("状态已生效");
        }
      });
    }, delay);
    pendingTimers.add(id);
  }
}
function clearVerifyTimers() {
  for (const id of pendingTimers) window.clearTimeout(id);
  pendingTimers.clear();
}

const lm = computed(() => s.value?.last_metrics);
const cpu = computed(() => lm.value?.cpu_usage ?? 0);
const mem = computed(() => (s.value ? memPct(s.value) : 0));

function pseudoFS(fs: string) {
  return ["squashfs", "tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "fuse.snapfuse"].includes(fs);
}

const rootDisk = computed(() => {
  const ds = (lm.value?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  return ds.find((d) => d.path === "/") || ds[0] || null;
});

const disk = computed(() => {
  if (rootDisk.value) return rootDisk.value.usage;
  const ds = (lm.value?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  if (!ds.length) return 0;
  return Math.max(...ds.map((d) => d.usage));
});

const svcRows = computed(() =>
  Object.entries(lm.value?.services ?? {}).map(([name, status]) => ({
    name,
    status,
    ok: status === "active" || status === "running"
  }))
);

/** 服务状态五态（+unknown）徽标：active 绿 / inactive 灰 / failed 红 / paused 橙 / pending 蓝 / unknown 灰。 */
function svcStateClass(status: string) {
  const key = (status || "unknown").toLowerCase();
  if (key === "active" || key === "running") return "ok";
  if (key === "failed") return "bad";
  if (key === "paused") return "paused";
  if (key === "pending" || key === "activating" || key === "reloading") return "pending";
  return "idle";
}

function platformLabel(server: { os?: string }) {
  const os = server.os || "";
  return os.length > 28 ? os.slice(0, 28) + "…" : os || "—";
}

/** 证书剩余天数 → 展示文本与告警等级（-1 表示探测失败）。 */
const certRows = computed(() =>
  Object.entries(lm.value?.cert_expiry ?? {})
    .sort((a, b) => a[1] - b[1])
    .map(([domain, days]) => ({
      domain,
      days,
      daysLabel: days < 0 ? "探测失败" : days === 0 ? "今日到期" : `${days} 天`,
      hint: days < 0 ? "无法连接或证书无效" : days <= 7 ? "即将到期，请尽快续期" : days <= 30 ? "建议关注续期" : "有效期充足"
    }))
);
function certLevel(days: number) {
  return days < 0 ? "cert-bad" : days <= 7 ? "cert-bad" : days <= 30 ? "cert-warn" : "cert-ok";
}

/** 三期：host-inspect 端口过滤（端口/进程名/PID/监听地址）。 */
const inspectPorts = computed(() => hostInspect.value?.ports ?? []);
const inspectPortRows = computed(() => {
  const q = portQuery.value.trim().toLowerCase();
  if (!q) return inspectPorts.value;
  return inspectPorts.value.filter(p =>
    [String(p.port), p.process || "", String(p.pid || ""), p.addr || "", p.protocol || ""]
      .some(v => v.toLowerCase().includes(q))
  );
});

/** 三期：三网探测行（telecom/unicom/mobile）。 */
const probeRows = computed(() => {
  const probes = s.value?.probes || {};
  const carriers = [
    { key: "telecom", label: "电信" },
    { key: "unicom", label: "联通" },
    { key: "mobile", label: "移动" }
  ];
  return carriers.map(c => {
    const p = probes[c.key];
    const lat = p?.latency_ms;
    const loss = p?.loss_percent;
    const hasLat = typeof lat === "number" && Number.isFinite(lat);
    const lossVal = typeof loss === "number" && Number.isFinite(loss) ? loss : 0;
    return {
      ...c,
      present: !!p && (hasLat || (typeof loss === "number" && Number.isFinite(loss))),
      latency: hasLat ? lat.toFixed(1) : "—",
      loss: typeof loss === "number" && Number.isFinite(loss) ? `${loss.toFixed(1)}%` : "—",
      lossVal,
      latVal: hasLat ? (lat as number) : null
    };
  });
});
const hasProbes = computed(() => probeRows.value.some(p => p.present));
function lossClass(v: number) {
  return v > 5 ? "loss-bad" : v > 0 ? "loss-warn" : "loss-good";
}
function probeClass(p: { lossVal: number; latVal: number | null }) {
  if (p.lossVal > 5 || (p.latVal !== null && p.latVal > 250)) return "probe-bad";
  if (p.lossVal > 0 || (p.latVal !== null && p.latVal > 100)) return "probe-warn";
  return "probe-ok";
}

/** 三期：按需读取主机巡检快照；旧 Agent（supported:false）平滑提示。 */
async function loadHostInspect() {
  if (inspectLoading.value) return;
  const serverId = route.params.id as string;
  if (!serverId) return;
  const request = hostEpoch.issue();
  inspectLoading.value = true;
  try {
    const { data } = await api.get<HostInspectResult & { supported?: boolean }>(`/servers/${encodeURIComponent(serverId)}/host-inspect`);
    if (!hostEpoch.isCurrent(request) || route.params.id !== serverId) return;
    if (data?.supported === false || data?.error) {
      hostInspect.value = null;
      hostUnsupported.value = true;
      return;
    }
    hostUnsupported.value = false;
    hostInspect.value = data;
  } catch {
    if (!hostEpoch.isCurrent(request)) return;
    // 接口不存在（旧 Master/Agent）：同样按轻量升级提示处理，不报错。
    hostInspect.value = null;
    hostUnsupported.value = true;
  } finally {
    if (hostEpoch.isCurrent(request)) inspectLoading.value = false;
  }
}

/** 三期：电源操作仅在能力声明 + 在线时开放。 */
const canPower = computed(() => s.value?.status === "online" && s.value?.capabilities?.["agent.reboot.v1"] === true);
const powerBusy = ref<"" | "reboot" | "shutdown">("");
const powerReceipt = ref("");

async function powerAction(action: "reboot" | "shutdown") {
  const serverId = route.params.id as string;
  if (powerBusy.value || !canPower.value) return;
  const shutdown = action === "shutdown";
  try {
    if (shutdown) {
      await ElMessageBox.confirm(
        "即将关闭目标主机电源，主机及全部服务会立即停止，且无法通过面板远程恢复！\n请确认已保存全部数据并确认可以物理到场或经带外管理开机。",
        "危险：关机操作（二次确认）",
        {
          type: "error", confirmButtonText: "我确认，立即关机", cancelButtonText: "取消",
          confirmButtonClass: "el-button--danger",
          customClass: "power-shutdown-confirm"
        }
      );
    } else {
      await ElMessageBox.confirm(
        "即将重启目标主机，主机上的所有服务会短暂中断。请确认已保存数据并通知相关用户。",
        "确认重启系统",
        { type: "warning", confirmButtonText: "确认重启", cancelButtonText: "取消" }
      );
    }
  } catch {
    return;
  }
  if (route.params.id !== serverId || s.value?.id !== serverId || !canPower.value) {
    ElMessage.warning("服务器已切换或已离线，取消操作");
    return;
  }
  powerBusy.value = action;
  try {
    const { data } = await api.post(`/servers/${encodeURIComponent(serverId)}/power`, { action, confirm: true });
    if (data?.status && data.status !== "ok") throw new Error(data?.error || "电源操作未获确认");
    const msg = `${shutdown ? "关机" : "重启"}指令已下发${data?.error ? `（${data.error}）` : ""}`;
    powerReceipt.value = msg;
    ElMessage.success(msg);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, `${shutdown ? "关机" : "重启"}操作失败`));
  } finally {
    powerBusy.value = "";
  }
}

/** 二期：立即触发证书重测（Agent 收到后异步探测，数秒内随指标回传）。 */
const certCheckBusy = ref(false);
let certRefreshTimer = 0;
async function triggerCertCheck() {
  const serverId = route.params.id as string;
  if (certCheckBusy.value) return;
  certCheckBusy.value = true;
  try {
    const { data } = await api.post(`/servers/${encodeURIComponent(serverId)}/watchlist/certs/check`);
    if (data?.supported === false) throw new Error("该节点 Agent 不支持证书即时重测");
    ElMessage.success("已触发证书重测，数秒后自动刷新");
    window.clearTimeout(certRefreshTimer);
    certRefreshTimer = window.setTimeout(() => {
      certRefreshTimer = 0;
      if (route.params.id !== serverId || s.value?.id !== serverId) return;
      void reload();
    }, 5000);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "触发证书重测失败"));
  } finally {
    certCheckBusy.value = false;
  }
}

const procQuery = ref("");
const procSort = ref<"cpu" | "mem">("cpu");
const procRows = computed(() => {
  const q = procQuery.value.trim().toLowerCase();
  const rows = (lm.value?.procs ?? []).map((p) => ({
    ...p,
    user: p.user || "",
    cmd: p.cmd || ""
  }));
  const filtered = q
    ? rows.filter((p) =>
        [p.name, String(p.pid), p.user, p.cmd].some((v) => v.toLowerCase().includes(q)))
    : rows;
  return filtered.slice().sort((a, b) => procSort.value === "cpu" ? b.cpu - a.cpu : b.mem - a.mem);
});

function goManage(tab: string) {
  void router.push({ path: `/servers/${encodeURIComponent(String(route.params.id))}/manage`, query: { tab } });
}
function viewServiceLogs(name: string) {
  void router.push({ path: `/servers/${encodeURIComponent(String(route.params.id))}/logs`, query: { service: name } });
}

function heat(n: number) {
  return n >= 90 ? "hot" : n >= 75 ? "warm" : "";
}

async function copy(text: string) {
  if (!text) return;
  await copyText(text);
  ElMessage.success("已复制到剪贴板");
}

async function load() {
  loading.value = true;
  await reload();
  loading.value = false;
}

const svcBusy = ref("");
const SAFE_SVC_NAME = /^[A-Za-z0-9_@:.\\-]+$/;
/** 二期统一服务控制（Linux/Windows 通用）：旧 Agent 无此能力时平滑回退。 */
const unifiedSvcCap = computed(() => s.value?.capabilities?.["service_control.v1"] === true);
const svcControlEnabled = computed(() => unifiedSvcCap.value || !isWindows(s.value) || s.value?.capabilities?.["service_control.windows.v1"] === true);

/** 统一接口回传的自启状态（本地缓存，随服务器切换清空）。 */
const svcEnabled = ref<Record<string, string>>({});

/** 自启状态展示：仅展示统一接口最近一次回执，未知显示 —。 */
function svcEnabledText(name: string): string {
  const v = svcEnabled.value[name];
  if (!v) return "—";
  return ({ enabled: "已启用", disabled: "已禁用", static: "静态" } as Record<string, string>)[v] || v;
}

/** 读取统一接口回执的 { state, enabled } 并即时反馈；无法读取时返回 false。 */
function applyUnifiedState(name: string, data: { state?: string; enabled?: string } | undefined): boolean {
  const state = (data?.state || "").toLowerCase();
  const enabled = (data?.enabled || "").toLowerCase();
  if (enabled) svcEnabled.value = { ...svcEnabled.value, [name]: enabled };
  const metrics = s.value?.last_metrics;
  if (metrics && state) {
    metrics.services = { ...(metrics.services || {}), [name]: state };
  }
  return !!(state || enabled);
}

async function controlSvc(name: string, act: "start" | "stop" | "restart" | "enable" | "disable") {
  const serverId = route.params.id as string;
  const actNames = { start: "启动", stop: "停止", restart: "重启", enable: "设为自启", disable: "取消自启" };
  // 服务名必须严格白名单，避免注入到 systemctl 命令（含防换行、防参数注入）。
  if (!SAFE_SVC_NAME.test(name)) {
    ElMessage.error("服务名称包含非法字符，已拒绝操作");
    return;
  }
  try {
    await ElMessageBox.confirm(`确定${actNames[act]}服务 ${name}？`, `${actNames[act]}服务`, {
      type: act === "stop" || act === "disable" ? "warning" : "info",
      confirmButtonText: "确定",
      cancelButtonText: "取消"
    });
  } catch {
    return;
  }
  if (route.params.id !== serverId || s.value?.id !== serverId) {
    ElMessage.warning("服务器已切换，取消服务操作");
    return;
  }
  svcBusy.value = `${name}:${act}`;
  try {
    // 二期：统一服务控制接口优先（Linux systemd / Windows SCM 同一契约）。
    if (unifiedSvcCap.value) {
      try {
        const { data } = await api.post(
          `/servers/${encodeURIComponent(serverId)}/services/${encodeURIComponent(name)}/control`,
          { action: act, confirm: true },
        );
        if (data?.status && data.status !== "ok") throw new Error(data?.error || "服务操作未获确认");
        if (route.params.id !== serverId || s.value?.id !== serverId) return;
        if (applyUnifiedState(name, data)) {
          const state = (data?.state || "").toString();
          const enabled = (data?.enabled || "").toString();
          ElMessage.success(`服务 ${name} 已执行${actNames[act]}${state ? `，当前状态 ${state}` : ""}${enabled ? `，自启 ${enabled}` : ""}`);
        } else {
          ElMessage.success(`服务 ${name} 已执行${actNames[act]}，正在校验状态`);
        }
        // 启停/重启按旧节奏校验状态；自启变更不改变运行态，直接轻量刷新即可。
        if (act === "enable" || act === "disable") void reload();
        else scheduleVerify(serverId, { [name]: act === "stop" ? "inactive" : "active" });
        return;
      } catch (e: unknown) {
        const state = (e as { response?: { status?: number } })?.response?.status;
        // 接口不存在/未实现时才回退旧分支；其余（鉴权、校验失败等）直接报错。
        if (state !== 404 && state !== 405 && state !== 501) throw e;
      }
    }
    if (isWindows(s.value)) {
      if (act === "enable" || act === "disable") {
        ElMessage.warning("Windows 节点的自启管理请前往「管理服务」页面");
        return;
      }
      const { data } = await api.post(`/servers/${encodeURIComponent(serverId)}/service-control`, { name, action: act, confirm: true });
      if (data?.status !== "accepted") throw new Error("服务操作未获确认，请检查服务状态");
      ElMessage.success(`已向 Windows 提交${actNames[act]}请求，正在校验状态`);
      scheduleVerify(serverId, { [name]: act === "stop" ? "inactive" : "active" });
      return;
    }
    // Linux：systemctl 启停 / 重启 / 自启管理，systemctl 原生选项不接受以 - 开头的服务名，故用 -- 分隔。
    const q = (v: string) => `'${v.replace(/'/g, `'\\''`)}'`;
    const res = await runExecAndWait(serverId, `systemctl ${act} -- ${q(name)}`);
    if (res.ok) {
      ElMessage.success(`服务 ${name} 已执行${actNames[act]}，正在校验状态`);
      if (act === "start" || act === "restart") scheduleVerify(serverId, { [name]: "active" });
      else if (act === "stop") scheduleVerify(serverId, { [name]: "inactive" });
      else await load();
    } else {
      ElMessage.error(`执行失败: ${res.output}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  } finally {
    svcBusy.value = "";
  }
}

async function killProc(row: { pid: number; name: string; user?: string; cmd?: string }, force: boolean) {
  const serverId = route.params.id as string;
  // 严禁结束 PID <= 1（内核 / init）。
  if (!Number.isInteger(row.pid) || row.pid <= 1) {
    ElMessage.error("出于系统安全，禁止结束 PID <= 1 的进程");
    return;
  }
  const win = isWindows(s.value);
  const signal = force ? "KILL" : "TERM";
  const detail = `进程 ${row.name} (PID: ${row.pid}, User: ${row.user || "—"})`;
  try {
    await ElMessageBox.confirm(
      `${force ? "强制结束" : "优雅终止"} ${detail}？\n${force ? "强制结束将立即杀掉进程，可能导致未保存数据丢失。" : "将先发送 TERM 信号，给进程保存数据的机会。"}${win ? "\nWindows 节点将使用 taskkill 终止进程及其子进程。" : ""}`,
      force ? "强制结束进程（危险）" : "优雅终止进程",
      { type: force ? "error" : "warning", confirmButtonText: force ? "强制结束" : "优雅终止", cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  if (force) {
    // 强制结束二次确认：必须显式再次勾选。
    try {
      const { value } = await ElMessageBox.prompt("此操作不可撤销。请输入 YES 确认强制结束：", "再次确认强制结束", {
        type: "error", confirmButtonText: "确认强制结束", cancelButtonText: "取消", inputPattern: /^YES$/,
        inputErrorMessage: "请输入大写 YES"
      });
      if (value !== "YES") return;
    } catch {
      return;
    }
  }
  if (route.params.id !== serverId || s.value?.id !== serverId) {
    ElMessage.warning("服务器已切换，取消结束进程");
    return;
  }
  try {
    const script = win
      ? `taskkill /PID ${row.pid} /T${force ? " /F" : ""}`
      : `kill -${force ? "9" : "15"} -- ${row.pid}`;
    const res = await runExecAndWait(serverId, script);
    if (res.ok) {
      ElMessage.success(`已${force ? "强制结束" : "优雅终止"}进程 ${row.pid}（${signal}）`);
      if (force) {
        await load();
      } else {
        // 优雅终止后按 2s / 4.5s / 8s 校验进程是否退出，退出即提示已生效。
        const pid = row.pid;
        clearVerifyTimers();
        for (const delay of [2000, 4500, 8000]) {
          const id = window.setTimeout(() => {
            pendingTimers.delete(id);
            if (route.params.id !== serverId || s.value?.id !== serverId) return;
            void reload().then(() => {
              if (route.params.id !== serverId || s.value?.id !== serverId) return;
              if (!(s.value?.last_metrics?.procs ?? []).some((p) => p.pid === pid)) {
                clearVerifyTimers();
                ElMessage.success("进程已退出，已生效");
              }
            });
          }, delay);
          pendingTimers.add(id);
        }
      }
    } else {
      ElMessage.error(`结束失败: ${res.output}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  }
}

async function draw() {
  if (!s.value || document.hidden) return;
  const trend = trendApi.ensure();
  if (!trend) return;
  try {
    const serverID = s.value.id;
    const selectedRange = range.value;
    const selectedMetric = metricType.value;
    const m = await api.get(`/servers/${encodeURIComponent(serverID)}/metrics`, { params: { range: selectedRange } });
    if (s.value?.id !== serverID || selectedRange !== range.value || selectedMetric !== metricType.value) return;
    trendError.value = false;
    const rows = (m.data.items ?? []) as MetricRow[];
    const xData = rows.map((r) => fmtAxis(r.created_at));
    const c = chartColors();

    if (metricType.value === "cpu_mem") {
      trend.setOption({
        tooltip: { ...chartBase(c).tooltip, trigger: "axis" },
        legend: { show: false },
        grid: { left: 48, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { type: "value", max: 100, ...chartBase(c).yAxis },
        series: [
          {
            name: "CPU 使用率%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.cpu_usage.toFixed(1)),
            lineStyle: { color: chartPalette.cpu, width: 2 },
            areaStyle: { color: "rgba(99, 102, 241, 0.12)" }
          },
          {
            name: "内存占用%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.memory_usage.toFixed(1)),
            lineStyle: { color: chartPalette.mem, width: 2 },
            areaStyle: { color: "rgba(16, 185, 129, 0.08)" }
          }
        ]
      }, true);
    } else if (metricType.value === "load") {
      trend.setOption({
        tooltip: { ...chartBase(c).tooltip, trigger: "axis" },
        legend: { show: false },
        grid: { left: 48, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { type: "value", ...chartBase(c).yAxis },
        series: [
          { name: "1分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load1 || 0).toFixed(2)), lineStyle: { color: chartPalette.cpu, width: 2 } },
          { name: "5分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load5 || 0).toFixed(2)), lineStyle: { color: chartPalette.warn, width: 2 } },
          { name: "15分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load15 || 0).toFixed(2)), lineStyle: { color: chartPalette.mem, width: 2 } }
        ]
      }, true);
    } else if (metricType.value === "net") {
      const rxRates: number[] = [];
      const txRates: number[] = [];
      for (let i = 0; i < rows.length; i++) {
        const curr = rows[i];
        const prev = rows[i - 1];
        if (i === 0 || !curr || !prev) {
          rxRates.push(0);
          txRates.push(0);
          continue;
        }
        const dt = (new Date(curr.created_at).getTime() - new Date(prev.created_at).getTime()) / 1000;
        const curRx = curr.network_rx ?? 0;
        const prevRx = prev.network_rx ?? 0;
        const curTx = curr.network_tx ?? 0;
        const prevTx = prev.network_tx ?? 0;
        if (dt <= 0 || curRx < prevRx || curTx < prevTx) {
          rxRates.push(0);
          txRates.push(0);
        } else {
          rxRates.push(Math.round((curRx - prevRx) / dt));
          txRates.push(Math.round((curTx - prevTx) / dt));
        }
      }
      trend.setOption({
        tooltip: {
          ...chartBase(c).tooltip,
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { show: false },
        grid: { left: 56, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { ...chartBase(c).yAxis, type: "value", axisLabel: { ...chartBase(c).yAxis.axisLabel, formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          { name: "下行 Rx", type: "line", smooth: true, showSymbol: false, data: rxRates, lineStyle: { color: chartPalette.cpu, width: 2 }, areaStyle: { color: "rgba(99, 102, 241, 0.12)" } },
          { name: "上行 Tx", type: "line", smooth: true, showSymbol: false, data: txRates, lineStyle: { color: chartPalette.mem, width: 2 }, areaStyle: { color: "rgba(16, 185, 129, 0.08)" } }
        ]
      }, true);
    } else if (metricType.value === "disk_io") {
      const readRates: number[] = [];
      const writeRates: number[] = [];
      for (let i = 0; i < rows.length; i++) {
        const curr = rows[i];
        const prev = rows[i - 1];
        if (i === 0 || !curr || !prev) {
          readRates.push(0);
          writeRates.push(0);
          continue;
        }
        const dt = (new Date(curr.created_at).getTime() - new Date(prev.created_at).getTime()) / 1000;
        const curRead = curr.disk_read ?? 0;
        const prevRead = prev.disk_read ?? 0;
        const curWrite = curr.disk_write ?? 0;
        const prevWrite = prev.disk_write ?? 0;
        // 兼容历史老数据（原记录中 disk_read/write 为 0）以及计数器重置
        const readRate = (dt > 0 && prevRead > 0 && curRead >= prevRead) ? Math.round((curRead - prevRead) / dt) : 0;
        const writeRate = (dt > 0 && prevWrite > 0 && curWrite >= prevWrite) ? Math.round((curWrite - prevWrite) / dt) : 0;
        readRates.push(readRate);
        writeRates.push(writeRate);
      }
      trend.setOption({
        tooltip: {
          ...chartBase(c).tooltip,
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { show: false },
        grid: { left: 56, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { ...chartBase(c).yAxis, type: "value", axisLabel: { ...chartBase(c).yAxis.axisLabel, formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          {
            name: "磁盘读取",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: readRates,
            lineStyle: { color: chartPalette.net, width: 2 },
            areaStyle: { color: "rgba(6, 182, 212, 0.12)" }
          },
          {
            name: "磁盘写入",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: writeRates,
            lineStyle: { color: chartPalette.warn, width: 2 },
            areaStyle: { color: "rgba(245, 158, 11, 0.08)" }
          }
        ]
      }, true);
    }
  } catch (e: unknown) {
    // 指标接口偶发失败：展示轻量错误态与重试按钮，不再静默白屏。
    trendError.value = true;
    void e;
  }
}

function drawHourly() {
  if (!hourlyChart.value || !hourlyHasData.value || document.hidden) return;
  const series = makeHourlySeries(hourlyReport.value);
  const hourlyChartInstance = hourlyApi.ensure();
  if (!hourlyChartInstance) return;
  const c = chartColors();
  hourlyChartInstance.setOption({
    animationDuration: 400,
    color: [chartPalette.rxDot, chartPalette.txDot],
    tooltip: {
      ...chartBase(c).tooltip,
      trigger: "axis",
      axisPointer: { type: "line", lineStyle: { color: c.text } },
      valueFormatter: (v: unknown) => v === null || v === undefined ? "暂无采样" : fmtBytes(Number(v))
    },
    legend: { show: false },
    grid: { left: 18, right: 20, top: 18, bottom: 16, containLabel: true },
    xAxis: {
      type: "category", boundaryGap: false, data: series.labels,
      axisLine: { lineStyle: { color: c.line } },
      axisTick: { show: false },
      axisLabel: { color: c.text, interval: 3, fontSize: 11, margin: 14 }
    },
    yAxis: {
      type: "value", min: 0, splitNumber: 4,
      axisLine: { show: false }, axisTick: { show: false },
      splitLine: { lineStyle: { color: c.split } },
      axisLabel: { color: c.text, formatter: (v: number) => fmtBytes(v) }
    },
    series: [
      {
        name: "接收 RX", type: "line", smooth: 0.32, showSymbol: true, symbolSize: 5,
        connectNulls: false, data: series.rx, lineStyle: { width: 2.5 },
        itemStyle: { color: chartPalette.rxDot },
        areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: "rgba(99,102,241,.25)" },
          { offset: 1, color: "rgba(99,102,241,.015)" }
        ]) }
      },
      {
        name: "发送 TX", type: "line", smooth: 0.32, showSymbol: true, symbolSize: 5,
        connectNulls: false, data: series.tx, lineStyle: { width: 2.5 },
        itemStyle: { color: chartPalette.txDot },
        areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: "rgba(16,185,129,.20)" },
          { offset: 1, color: "rgba(16,185,129,.01)" }
        ]) }
      }
    ]
  }, true);
  hourlyChartInstance.resize();
}

async function loadHourly(id: string) {
  if (document.hidden || !id) return;
  hourlyAbort?.abort();
  hourlyAbort = new AbortController();
  const signal = hourlyAbort.signal;
  const request = hourlyEpoch.issue();
  hourlyLoading.value = true;
  hourlyError.value = false;
  try {
    const { data } = await api.get<HourlyTrafficReport>(`/servers/${encodeURIComponent(id)}/traffic/hourly`, {
      params: { hours: 24 }, timeout: 15000, signal
    });
    if (!hourlyEpoch.isCurrent(request) || s.value?.id !== id || signal.aborted) return;
    hourlyReport.value = data;
    await nextTick();
    drawHourly();
  } catch {
    if (!hourlyEpoch.isCurrent(request) || signal.aborted) return;
    hourlyError.value = true;
  } finally {
    if (hourlyEpoch.isCurrent(request)) hourlyLoading.value = false;
  }
}

function refreshHourly() {
  if (s.value) void loadHourly(s.value.id);
}

// 主题切换后无需刷新页面：复用已加载的数据立即重绘两张趋势图表。
watch(theme, () => {
  void draw();
  drawHourly();
});

// 切换服务器必须刷新 BOTH charts; the former chart only drew on
// the first mount and could keep displaying the previous server's history.
watch(() => s.value?.id, async (id, oldId) => {
  clearVerifyTimers();
  window.clearTimeout(certRefreshTimer);
  certRefreshTimer = 0;
  certCheckBusy.value = false;
  svcEnabled.value = {};
  trendError.value = false;
  // 切机时重置三期主机巡检状态，避免上一台数据残留。
  if (id !== oldId) {
    hostEpoch.invalidate();
    hostInspect.value = null;
    hostUnsupported.value = false;
    portQuery.value = "";
    nicExpanded.value = false;
    powerReceipt.value = "";
  }
  const request = hourlyEpoch.issue();
  hourlyAbort?.abort();
  hourlyReport.value = null;
  hourlyError.value = false;
  // 切机时清空旧图表，避免上一台的数据残留到新图表。
  hourlyApi.setOption({ series: [] }, true);
  trendApi.setOption({ series: [] }, true);
  if (!id) return;
  await nextTick();
  if (!hourlyEpoch.isCurrent(request) || s.value?.id !== id) return;
  void draw();
  void loadHourly(id);
  void loadHostInspect();
});

// 15s 实时指标刷新 + 120s 历史图表刷新。usePolling 自带可见性暂停与卸载清理。
usePolling(load, 15000);
usePolling(() => {
  void draw();
  refreshHourly();
}, 120000);

// 卸载时：中止在途流量请求、清理延迟刷新定时器（ECharts 由 useECharts 自动释放）。
onUnmounted(() => {
  hourlyEpoch.invalidate();
  hostEpoch.invalidate();
  hourlyAbort?.abort();
  clearVerifyTimers();
  window.clearTimeout(certRefreshTimer);
  certRefreshTimer = 0;
});
</script>

<style scoped>
.detail-container { display: flex; flex-direction: column; gap: 18px; }
/* Compact, responsive and deliberately blur-free for smooth painting. */
.detail-intro {
  display: flex; align-items: center; justify-content: space-between; gap: 18px;
  padding: 21px 25px; border-radius: 16px;
  background: linear-gradient(110deg, var(--surface) 0%, var(--surface) 60%, var(--brand-bg) 100%);
  border: 1px solid var(--card-border);
  box-shadow: 0 10px 28px -24px color-mix(in srgb, var(--ink) 22%, transparent);
}
.detail-eyebrow { font-size: 10px; letter-spacing: .17em; font-weight: 750; color: var(--brand); margin-bottom: 7px; }
.detail-intro h2 { margin: 0; font-size: 22px; font-weight: 760; color: var(--ink); letter-spacing: -.035em; }
.detail-intro h2 span { font-size: 12px; font-weight: 450; color: var(--ink-3); letter-spacing: 0; margin-left: 12px; }
.detail-intro-state { display: flex; align-items: center; gap: 12px; white-space: nowrap; }
.live-indicator { display: inline-flex; align-items: center; gap: 7px; padding: 7px 11px; border-radius: 99px; font-size: 12px; font-weight: 700; background: var(--ok-bg); color: var(--ok); }
.live-indicator.offline { background: var(--bad-bg); color: var(--bad); }
.live-dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; box-shadow: 0 0 0 3px color-mix(in srgb, currentColor 18%, transparent); }
.intro-refresh { color: var(--ink-3); font-size: 11px; }
.power-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
.power-receipt { font-size: 11px; color: var(--ink-3); max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.power-shutdown-confirm .el-message-box__title { color: var(--bad); }


/* 主机规格条卡 */
.host-spec-card { padding: 19px 24px; border-radius: 15px; }
.spec-grid { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 18px; }
.spec-item { display: flex; flex-direction: column; min-width: 0; gap: 5px; }
.spec-item:not(:first-child) { border-left: 1px solid var(--card-border); padding-left: 16px; }
.spec-label {
  font-size: 11px;
  color: var(--ink-3);
  font-weight: 500;
  margin-bottom: 2px;
}
.spec-val-row {
  display: flex;
  align-items: center;
  gap: 4px;
}
.spec-ip {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  cursor: copy;
}
.spec-ip:hover { color: var(--brand); }
.copy-btn {
  background: none;
  border: none;
  color: var(--ink-3);
  cursor: pointer;
  padding: 0 2px;
  font-size: 12px;
}
.copy-btn:hover { color: var(--brand); }
.spec-val {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tag-arch {
  font-size: 11px;
  background: var(--hover);
  color: var(--ink-2);
  padding: 1px 5px;
  border-radius: 4px;
  font-weight: 500;
  margin-left: 4px;
}
.sub-text {
  font-size: 11px;
  font-weight: 400;
  color: var(--ink-3);
  margin-left: 2px;
}
.agent-tag {
  background: var(--brand-bg);
  color: var(--brand);
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 4px;
  font-weight: 600;
}

/* 4 大核心 KPI 卡片 */
.metric-kpis { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
.kpi-box {
  --kpi-accent: var(--brand);
  position: relative; overflow: hidden;
  background: var(--surface); border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 16px; padding: 20px 19px; min-height: 135px;
  display: flex; align-items: center; gap: 15px;
  transition: border-color .18s ease, box-shadow .18s ease, transform .18s ease;
}
.kpi-box::before { content: ""; position: absolute; top: 0; inset-inline: 18px; height: 3px; border-radius: 0 0 5px 5px; background: var(--kpi-accent); opacity: .85; }
.kpi-cpu { --kpi-accent: var(--brand); }
.kpi-memory { --kpi-accent: var(--ok); }
.kpi-storage { --kpi-accent: var(--warn); }
.kpi-network { --kpi-accent: var(--info); }
.kpi-memory :deep(.gauge-bar.ok) { stroke: var(--ok); }
.kpi-storage :deep(.gauge-bar.ok) { stroke: var(--warn); }
.kpi-network .net-icon-wrap { color: var(--info); background: var(--info-bg); }
.kpi-box:hover { transform: translateY(-2px); border-color: color-mix(in srgb, var(--brand) 40%, transparent); box-shadow: var(--card-shadow-hover); }
.kpi-detail {
  flex: 1;
  min-width: 0;
}
.kpi-name {
  font-size: 12px;
  color: var(--ink-3);
  font-weight: 500;
}
.kpi-main {
  font-size: 25px;
  font-weight: 770;
  color: var(--ink);
  font-variant-numeric: tabular-nums;
  margin: 2px 0;
}
.kpi-main.warm { color: var(--warn); }
.kpi-main.hot { color: var(--bad); }
.kpi-sub {
  font-size: 11px;
  color: var(--ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.net-icon-wrap {
  width: 54px;
  height: 54px;
  border-radius: 50%;
  background: var(--info-bg);
  color: var(--brand);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.net-icon { width: 24px; height: 24px; }
.kpi-net-speed {
  display: flex;
  flex-direction: column;
  font-size: 13px;
  font-weight: 700;
  margin: 2px 0;
}
.kpi-net-speed .rx { color: var(--info); }
.kpi-net-speed .tx { color: var(--ok); }

.disk-io-stat {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  border-left: 1px solid var(--border);
  padding-left: 13px;
  flex-shrink: 0;
}
.kpi-disk-speed {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 12.5px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  margin: 3px 0;
}
.kpi-disk-speed .io-read { color: var(--info); }
.kpi-disk-speed .io-write { color: var(--warn); }

/* 趋势图卡片 */
.chart-card { padding: 22px 25px 16px; border-radius: 16px; }
.chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
  flex-wrap: wrap;
  gap: 8px;
}
.chart-title h3 { margin: 0; font-size: 16px; font-weight: 750; color: var(--ink); letter-spacing: -.02em; }
.chart-title-tag { vertical-align: 2px; display: inline-flex; margin-left: 6px; padding: 4px 6px; border-radius: 5px; background: var(--brand-bg); color: var(--brand); font-size: 9px; letter-spacing: .08em; font-weight: 800; }
.chart-title .muted {
  font-size: 11px;
}
.chart-radios { display: flex; align-items: center; flex-wrap: wrap; gap: 9px; }
.chart-radios :deep(.el-radio-group) { display: inline-flex; flex-wrap: wrap; gap: 2px; padding: 3px; border-radius: 9px; background: var(--hover); }
.chart-radios :deep(.el-radio-button__inner) { background: transparent; border: 0; border-radius: 6px !important; box-shadow: none !important; padding: 7px 10px; color: var(--ink-2); font-weight: 550; }
.chart-radios :deep(.el-radio-button__original-radio:checked + .el-radio-button__inner) { background: var(--surface); color: var(--brand); box-shadow: var(--card-shadow) !important; }
.trend-legend { display: flex; flex-wrap: wrap; justify-content: center; gap: 9px; min-height: 25px; margin: 4px 0 6px; }
.legend-pill { display: inline-flex; align-items: center; gap: 7px; font-size: 11px; font-weight: 600; color: var(--ink-2); padding: 5px 9px; border: 1px solid var(--card-border); border-radius: 99px; background: var(--surface); }
.legend-line { width: 17px; height: 3px; border-radius: 3px; background: var(--legend-color); position: relative; }
.legend-line::after { content: ""; width: 6px; height: 6px; border: 2px solid var(--legend-color); background: var(--surface); border-radius: 100%; position: absolute; left: 5px; top: -3.5px; }
.performance-chart { height: 270px; width: 100%; }
.trend-placeholder { min-height: 270px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 10px; color: var(--ink-3); font-size: 13px; }

/* 三期：三网延迟 / 丢包卡片 */
.probe-card { padding: 19px 24px; border-radius: 15px; }
.probe-card .muted { font-size: 11px; margin-left: 6px; font-weight: 400; }
.probe-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
.probe-item { display: flex; flex-direction: column; gap: 4px; padding: 12px 15px; border: 1px solid var(--card-border); border-left: 3px solid var(--ok); border-radius: 10px; background: var(--surface); min-width: 0; }
.probe-item.probe-warn { border-left-color: var(--warn); }
.probe-item.probe-bad { border-left-color: var(--bad); }
.probe-name { font-size: 12px; font-weight: 650; color: var(--ink-2); }
.probe-value { font-size: 22px; font-weight: 770; color: var(--ink); font-variant-numeric: tabular-nums; }
.probe-value small { font-size: 12px; font-weight: 500; color: var(--ink-3); margin-left: 3px; }
.probe-extra { font-size: 11px; color: var(--ink-3); }
.probe-extra .loss-good { color: var(--ok); }
.probe-extra .loss-warn { color: var(--warn); }
.probe-extra .loss-bad { color: var(--bad); }
.probe-empty { padding: 18px; text-align: center; color: var(--ink-3); font-size: 12px; border: 1px dashed var(--card-border); border-radius: 10px; }

/* 三期：本机监听端口与网卡明细 */
.host-inspect-card { padding: 19px 24px; border-radius: 15px; }
.host-inspect-card .muted { font-size: 11px; margin-left: 6px; font-weight: 400; }
.inspect-actions { display: flex; align-items: center; gap: 8px; }
.inspect-actions .muted { margin-left: 0; }
.inspect-filter { margin-bottom: 8px; }
.port-search { max-width: 320px; }
.port-val { color: var(--brand); font-weight: 700; }
.proto-tag { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--info-bg); color: var(--info); font-weight: 600; }
.inspect-tip { padding: 22px; text-align: center; color: var(--ink-3); font-size: 12px; border: 1px dashed var(--card-border); border-radius: 10px; }
.nic-section { margin-top: 14px; border-top: 1px solid var(--card-border); padding-top: 12px; }
.nic-head { display: flex; align-items: center; gap: 7px; cursor: pointer; user-select: none; font-size: 13px; color: var(--ink); }
.nic-head .muted { margin-left: auto; }
.nic-toggle { color: var(--brand); font-size: 12px; }
.nic-list { display: flex; flex-direction: column; gap: 9px; padding-top: 11px; }
.nic-item { padding: 10px 12px; border: 1px solid var(--card-border); border-radius: 9px; background: var(--surface); }
.nic-title { display: flex; align-items: center; gap: 9px; flex-wrap: wrap; }
.nic-name { font-size: 12px; font-weight: 700; color: var(--ink); }
.nic-state { font-size: 10px; font-weight: 750; padding: 1px 7px; border-radius: 4px; }
.nic-state.up { background: var(--ok-bg); color: var(--ok); }
.nic-state.down { background: var(--bad-bg); color: var(--bad); }
.nic-mac { font-size: 11px; color: var(--ink-3); }
.nic-addrs { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 7px; }
.addr-chip { font-size: 11px; padding: 2px 7px; border-radius: 5px; border: 1px solid var(--card-border); background: var(--hover); color: var(--ink-2); cursor: copy; }
.addr-chip:hover { color: var(--brand); border-color: var(--brand); }
.nic-empty { font-size: 11px; }

/* TLS 证书到期监控 */
.cert-card { padding: 19px 24px; border-radius: 15px; }
.cert-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(170px, 1fr)); gap: 12px; }
.cert-item { display: flex; flex-direction: column; gap: 5px; padding: 12px 14px; border: 1px solid var(--card-border); border-left: 3px solid var(--ok); border-radius: 10px; background: var(--surface); min-width: 0; }
.cert-item.cert-warn { border-left-color: var(--warn); }
.cert-item.cert-bad { border-left-color: var(--bad); }
.cert-domain { font-size: 12px; font-weight: 650; color: var(--ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cert-days { font-size: 19px; font-weight: 770; color: var(--ok); }
.cert-warn .cert-days { color: var(--warn); }
.cert-bad .cert-days { color: var(--bad); }
.cert-hint { font-size: 11px; color: var(--ink-3); }
.cert-bad .cert-hint { color: var(--bad); }
.cert-card .muted { font-size: 11px; font-weight: 400; margin-left: 6px; }
.cert-head-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }

/* The hourly traffic chart is cumulative bytes per UTC hour (not B/s). */
.hourly-card { padding: 23px 25px 17px; border-radius: 16px; }
.hourly-head { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 18px; flex-wrap: wrap; }
.hourly-heading { display: flex; align-items: center; gap: 10px; margin-bottom: 6px; }
.hourly-heading .chart-title-tag { margin-left: 0; }
.hourly-symbol { display: inline-flex; align-items: center; justify-content: center; width: 28px; height: 28px; border-radius: 9px; background: var(--brand-bg); color: var(--brand); font-size: 18px; font-weight: 700; }
.hourly-actions { display: inline-flex; align-items: center; gap: 12px; }
.hourly-period { font-size: 11px; font-weight: 650; padding: 7px 10px; color: var(--ink-2); background: var(--hover); border-radius: 8px; white-space: nowrap; }
.hourly-stats { display: flex; flex-wrap: wrap; gap: 10px; }
.hourly-stat { flex: 0 1 195px; min-width: 150px; display: flex; flex-direction: column; gap: 6px; border: 1px solid var(--card-border); border-radius: 11px; background: var(--surface); padding: 12px 15px; }
.hourly-stat-label { display: inline-flex; align-items: center; gap: 7px; font-size: 11px; color: var(--ink-3); }
.hourly-stat strong { font-size: 21px; font-weight: 770; color: var(--ink); letter-spacing: -.03em; line-height: 1.2; }
.hourly-stat strong small { font-size: 12px; font-weight: 500; color: var(--ink-3); }
.hourly-stat-muted { flex: 0 1 165px; }
.stat-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; }
.rx-dot { background: var(--brand); box-shadow: 0 0 0 3px color-mix(in srgb, var(--brand) 18%, transparent); }
.tx-dot { background: var(--ok); box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 18%, transparent); }
.hourly-graph-area { position: relative; min-height: 295px; margin-top: 12px; }
.hourly-chart { height: 295px; width: 100%; }
.hourly-placeholder { min-height: 295px; display: flex; flex-direction: column; gap: 12px; justify-content: center; align-items: center; color: var(--ink-3); font-size: 13px; }
.hourly-note { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding-top: 14px; margin-top: 2px; border-top: 1px solid var(--card-border); color: var(--ink-3); font-size: 11px; }
/* 磁盘与服务/进程二分栏 */
.detail-two-col { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; align-items: start; }
.sub-card { padding: 21px 22px; min-height: 205px; border-radius: 16px; }
.card-title-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.card-title-bar h3 {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.disk-bar-wrap {
  display: flex;
  align-items: center;
  gap: 6px;
}
.disk-val {
  width: 32px;
  font-size: 12px;
  font-weight: 600;
}
.disk-val.warm { color: var(--warn); }
.disk-val.hot { color: var(--bad); }
.m-bar-bg {
  flex: 1;
  height: 6px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
}
.m-bar-fill {
  height: 100%;
  border-radius: 99px;
  background: var(--brand);
}
.m-bar-fill.warm { background: var(--warn); }
.m-bar-fill.hot { background: var(--bad); }

.fs-tag { font-size: 11px; color: var(--ink-3); }
.free-space { color: var(--ok); font-size: 11.5px; }

/* 服务 / 进程工具栏 */
.svc-toolbar, .proc-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 8px; flex-wrap: wrap; }
.svc-toolbar .muted, .proc-toolbar .muted { font-size: 11px; }
.proc-search { flex: 1; min-width: 160px; max-width: 280px; }
.proc-sort { display: flex; gap: 2px; background: var(--hover); padding: 2px; border-radius: 8px; }
.proc-cmd { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: bottom; font-size: 11px; color: var(--ink-2); cursor: help; }
.st.paused { background: var(--warn-bg); color: var(--warn); }
.st.pending { background: var(--info-bg); color: var(--info); }
.st.idle { background: var(--hover); color: var(--ink-3); }
/* Tab 切换按纽 */
.tab-switch {
  display: flex;
  gap: 4px;
  background: var(--hover);
  padding: 2px;
  border-radius: 8px;
}
.switch-btn {
  background: transparent;
  border: none;
  font-size: 12px;
  color: var(--ink-3);
  padding: 4px 10px;
  border-radius: 6px;
  cursor: pointer;
  font-weight: 500;
  transition: background-color .15s ease, color .15s ease;
}
.switch-btn:hover { color: var(--ink); }
.switch-btn.on {
  background: var(--surface);
  color: var(--brand);
  font-weight: 600;
  box-shadow: var(--card-shadow);
}

/* 响应式适配 */
@media (max-width: 1240px) {
  .metric-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .spec-item:nth-child(4) { border-left: 0; padding-left: 0; }
}
@media (max-width: 1100px) {
  .spec-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; }
  .spec-item:nth-child(4) { border-left: 0; padding-left: 0; }
  .detail-two-col { grid-template-columns: 1fr; }
  .probe-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 700px) {
  .detail-container { gap: 12px; }
  .detail-intro { padding: 17px; flex-direction: column; align-items: flex-start; }
  .power-actions { justify-content: flex-start; }
  .probe-grid { grid-template-columns: 1fr; }
  .host-inspect-card, .probe-card { padding: 17px; }
  .detail-intro h2 { font-size: 19px; }
  .detail-intro h2 span { display: block; margin: 6px 0 0; }
  .detail-intro-state { flex-wrap: wrap; white-space: normal; }
  .host-spec-card { padding: 17px; }
  .spec-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .spec-item { border-left: 0 !important; padding-left: 0 !important; }
  .spec-item:nth-child(even) { border-left: 1px solid var(--card-border) !important; padding-left: 12px !important; }
  .metric-kpis { grid-template-columns: 1fr; gap: 10px; }
  .kpi-box { min-height: 111px; }
  .chart-card, .hourly-card, .sub-card { padding: 17px; }
  .chart-head, .hourly-head { flex-direction: column; align-items: stretch; }
  .chart-radios { flex-direction: column; align-items: stretch; gap: 6px; }
  .chart-radios .el-radio-group { margin-left: 0 !important; }
  .hourly-stats { gap: 8px; }
  .hourly-stat { flex: 1 1 45%; min-width: 130px; }
  .hourly-stat strong { font-size: 18px; }
  .hourly-stat-muted { flex-basis: 100%; }
  .performance-chart { height: 250px; }
  .hourly-chart, .hourly-graph-area, .hourly-placeholder { min-height: 245px; height: 245px; }
}
@media (prefers-reduced-motion: reduce) {
  .kpi-box { transition: none; }
  .kpi-box:hover { transform: none; }
}
</style>
