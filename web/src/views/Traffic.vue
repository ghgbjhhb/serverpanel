<template>
  <PageHead title="流量报表" desc="网卡流量吞吐全网透视、单机深度统计与历史趋势分析">
    <template #icon><Activity class="hicon" /></template>
    <template #actions>
      <el-radio-group v-model="viewMode" size="small" @change="onModeChange">
        <el-radio-button label="overview">
          <Layers :size="13" style="margin-right: 4px; vertical-align: -1px;" />全网总览
        </el-radio-button>
        <el-radio-button label="detail">
          <Server :size="13" style="margin-right: 4px; vertical-align: -1px;" />单机分析
        </el-radio-button>
      </el-radio-group>
      <el-button size="small" :loading="loading" @click="refreshCurrent">
        <RefreshCw :size="13" style="margin-right: 4px; vertical-align: -1px;" />刷新
      </el-button>
    </template>
  </PageHead>

  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon style="margin-bottom: 16px;" />
  <BandwidthTrend :server-id="viewMode === 'detail' ? sid : ''" />

  <!-- ==================== 视图一：全网流量总览 (OVERVIEW) ==================== -->
  <template v-if="viewMode === 'overview'">
    <!-- 全网宏观指标卡片 -->
    <div class="traffic-kpis">
      <div class="kpi-card">
        <div class="kpi-icon-wrap brand">
          <ArrowUpDown :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">今日全网总吞吐 (UTC)</div>
          <div class="kpi-value text-brand">{{ fmtBytes(clusterTodayTotal) }}</div>
          <div class="kpi-desc">
            <span class="sub-pill down">↓ {{ fmtBytes(clusterTodayRx) }}</span>
            <span class="sub-pill up">↑ {{ fmtBytes(clusterTodayTx) }}</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap ok">
          <HardDrive :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">本月全网总吞吐 (UTC)</div>
          <div class="kpi-value text-ok">{{ fmtBytes(clusterMonthTotal) }}</div>
          <div class="kpi-desc">
            <span class="muted">历史累计 {{ fmtBytes(clusterAllTimeTotal) }}</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap warn">
          <TrendingUp :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">今日消耗最高节点</div>
          <div class="kpi-value text-warn truncate" :title="topServerToday?.name || '—'">
            {{ topServerToday?.name || '—' }}
          </div>
          <div class="kpi-desc">
            <span v-if="topServerToday" class="text-warn font-medium">
              {{ fmtBytes(topServerToday.todayTotal) }} (占比 {{ topServerSharePct }}%)
            </span>
            <span v-else class="muted">暂无流量数据</span>
          </div>
        </div>
      </div>

      <div class="kpi-card kpi-clickable" :class="{ 'kpi-active': overviewStatusFilter === 'alert' }"
        title="点击直接筛选超额/预警节点，再次点击恢复全部" @click="toggleAlertFilter">
        <div class="kpi-icon-wrap" :class="alertServersCount > 0 ? 'warn' : 'info'">
          <Server :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">流量监控与限额</div>
          <div class="kpi-value" :class="alertServersCount > 0 ? 'text-warn' : 'text-info'">
            <span v-if="alertServersCount > 0">{{ alertServersCount }} 台超额/预警</span>
            <span v-else>{{ serversWithTrafficCount }} <span class="unit">/ {{ servers.length }} 台</span></span>
          </div>
          <div class="kpi-desc">
            <span v-if="alertServersCount > 0" class="text-warn font-medium">请关注超额或预警节点</span>
            <span v-else class="muted">自动接入月度限额巡检保护</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 全网排行图表 -->
    <div class="card chart-card">
      <div class="chart-header">
        <div class="chart-title">
          <BarChart2 :size="16" class="title-icon" />
          <span>今日服务器流量消耗排行 (RX 下行 vs TX 上行)</span>
        </div>
        <div class="chart-actions">
          <span class="muted tip-text">点击柱状图节点可直接进入单机分析</span>
        </div>
      </div>
      <div ref="overviewChartRef" style="height: 320px; width: 100%;"></div>
    </div>

    <!-- 全网服务器流量表格 -->
    <div class="card table-card">
      <div class="table-header">
        <div class="table-title">
          <span>服务器流量明细列表</span>
          <span class="count-tag">{{ filteredOverviewServers.length }} 台</span>
        </div>
        <div class="table-filter">
          <el-select v-model="overviewStatusFilter" size="small" style="width: 130px" placeholder="在线状态">
            <el-option label="全部状态" value="all" />
            <el-option label="仅在线" value="online" />
            <el-option label="仅离线" value="offline" />
            <el-option label="超额/预警" value="alert" />
          </el-select>
          <el-input
            v-model="overviewFilter"
            placeholder="搜索名称 / IP / 主机名…"
            prefix-icon="Search"
            size="small"
            clearable
            style="width: 220px;"
          />
          <el-button size="small" @click="exportOverviewCSV">
            <Download :size="13" style="margin-right: 4px; vertical-align: -1px;" />导出 CSV
          </el-button>
        </div>
      </div>

      <el-table
        :data="pagedOverviewServers"
        style="width: 100%"
        :default-sort="{ prop: 'todayTotal', order: 'descending' }"
        stripe
      >
        <el-table-column label="服务器" min-width="170" sortable :sort-by="['name', 'hostname']">
          <template #default="{ row }">
            <div class="server-cell">
              <span class="st-dot" :class="row.status === 'online' ? 'ok' : 'bad'"></span>
              <div class="server-names">
                <span class="s-name">{{ row.name }}</span>
                <span class="s-ip muted mono">{{ serverAddress(row) || row.hostname || row.id.slice(0, 8) }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="今日总吞吐 (RX+TX)" min-width="160" prop="todayTotal" sortable>
          <template #default="{ row }">
            <span class="font-bold text-ink mono">{{ fmtBytes(row.todayTotal) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="今日流量分布 (RX / TX)" min-width="180">
          <template #default="{ row }">
            <div class="ratio-cell">
              <div class="ratio-track">
                <div
                  class="ratio-rx"
                  :style="{ width: calcRatio(row.todayRx, row.todayTotal) + '%' }"
                  :title="'接收 RX: ' + fmtBytes(row.todayRx)"
                ></div>
                <div
                  class="ratio-tx"
                  :style="{ width: calcRatio(row.todayTx, row.todayTotal) + '%' }"
                  :title="'发送 TX: ' + fmtBytes(row.todayTx)"
                ></div>
              </div>
              <div class="ratio-labels mono">
                <span class="rx-text">↓ {{ fmtBytes(row.todayRx) }}</span>
                <span class="tx-text">↑ {{ fmtBytes(row.todayTx) }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="当期已用 / 限额预警" min-width="210" prop="monthTotal" sortable>
          <template #default="{ row }">
            <div class="cap-cell">
              <div class="cap-meta">
                <span class="cap-used font-bold mono text-ink" :title="`周期原始用量(双向) ${fmtBytes(row.monthTotal)}`">
                  {{ capUsedGB(row).toFixed(2) }} GB
                </span>
                <span v-if="row.trafficLimitGB > 0" class="cap-limit muted mono">/ {{ row.trafficLimitGB }} GB</span>
                <span v-else class="cap-limit muted font-xs">/ 不限额</span>
                <el-button link type="primary" size="small" style="margin-left: auto;" @click="openCapDialog(row)">
                  {{ row.trafficLimitGB > 0 ? '调整' : '设置' }}
                </el-button>
              </div>
              <div v-if="row.billingMode !== 'rx_tx' || row.resetDay !== 1 || row.offsetGB > 0" class="cap-sub font-xs muted">
                <span :title="`计费口径：${billingModeLabel(row.billingMode)}`">{{ billingModeLabel(row.billingMode) }}</span>
                <span v-if="row.resetDay !== 1">· {{ resetDayLabel(row.resetDay) }}</span>
                <span v-if="row.offsetGB > 0">· 校准 +{{ row.offsetGB }}GB</span>
              </div>
              <div v-if="row.trafficLimitGB > 0" class="cap-progress-wrap">
                <el-progress
                  :percentage="calcCapPercent(row)"
                  :status="calcCapStatus(row)"
                  :stroke-width="6"
                  :show-text="false"
                />
                <div class="cap-pct-row font-xs mono">
                  <span :class="calcCapTextClass(row)">
                    已用 {{ calcCapPercent(row).toFixed(1) }}%
                    <span v-if="calcCapPercent(row) >= 100">(已超额)</span>
                    <span v-else-if="calcCapPercent(row) >= row.trafficAlertPct">(已达{{ row.trafficAlertPct }}%预警线)</span>
                  </span>
                </div>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="历史累计总流量" min-width="150" prop="allTimeTotal" sortable>
          <template #default="{ row }">
            <span class="mono text-muted">{{ fmtBytes(row.allTimeTotal) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="110" align="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="switchToDetail(row.id)">
              单机分析 ➔
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="table-pagination">
        <el-pagination
          v-model:current-page="overviewPage"
          :page-size="overviewPageSize"
          :total="filteredOverviewServers.length"
          layout="total, prev, pager, next, jumper"
          background
          small
        />
      </div>
    </div>
  </template>

  <!-- ==================== 视图二：单机深度分析 (DETAIL) ==================== -->
  <template v-else>
    <!-- 控制过滤栏 -->
    <div class="filter-bar card">
      <div class="filter-left">
        <div class="filter-item">
          <span class="filter-label">目标服务器</span>
          <ServerPicker v-model="sid" placeholder="请选择服务器" width="240px" @change="loadDetail" />
        </div>

        <div class="filter-item">
          <span class="filter-label">分析维度</span>
          <el-radio-group v-model="dim" size="small" @change="onDimChange">
            <el-radio-button label="day">
              <Calendar :size="13" style="margin-right: 3px; vertical-align: -1px;" />按月每日
            </el-radio-button>
            <el-radio-button label="hour">
              <Clock :size="13" style="margin-right: 3px; vertical-align: -1px;" />近期按时
            </el-radio-button>
          </el-radio-group>
        </div>

        <!-- 每日维度的月份选择 -->
        <div v-if="dim === 'day'" class="filter-item">
          <span class="filter-label">报表月份</span>
          <el-date-picker
            v-model="month"
            type="month"
            value-format="YYYY-MM"
            :clearable="false"
            placeholder="选择月份"
            style="width: 130px"
            @change="loadDetail"
          />
          <div class="quick-btns">
            <el-button size="small" text bg @click="setMonthOffset(0)">当月</el-button>
            <el-button size="small" text bg @click="setMonthOffset(-1)">上月</el-button>
          </div>
        </div>

        <!-- 小时维度的时间跨度 -->
        <div v-if="dim === 'hour'" class="filter-item">
          <span class="filter-label">时间范围</span>
          <el-select v-model="hours" style="width: 140px" @change="loadDetail">
            <el-option :value="12" label="最近 12 小时" />
            <el-option :value="24" label="最近 24 小时" />
            <el-option :value="72" label="最近 3 天 (72h)" />
            <el-option :value="168" label="最近 7 天 (168h)" />
          </el-select>
        </div>
      </div>
    </div>

    <!-- 单机月度指标卡片 -->
    <div v-if="dim === 'day' && report" class="traffic-kpis">
      <div class="kpi-card">
        <div class="kpi-icon-wrap brand">
          <ArrowUpDown :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">{{ report.month }} 月总吞吐</div>
          <div class="kpi-value text-brand">{{ fmtBytes(dayTotalBytes) }}</div>
          <div class="kpi-desc">
            <span class="sub-pill down">↓ {{ fmtBytes(Number(report.rx_bytes)) }}</span>
            <span class="sub-pill up">↑ {{ fmtBytes(Number(report.tx_bytes)) }}</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap ok">
          <ArrowDown :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">入站接收流量 (RX)</div>
          <div class="kpi-value text-ok">{{ fmtBytes(Number(report.rx_bytes)) }}</div>
          <div class="kpi-desc">
            <span class="font-medium text-ok">占总吞吐 {{ calcRatio(Number(report.rx_bytes), dayTotalBytes) }}%</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap info">
          <ArrowUp :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">出站发送流量 (TX)</div>
          <div class="kpi-value text-info">{{ fmtBytes(Number(report.tx_bytes)) }}</div>
          <div class="kpi-desc">
            <span class="font-medium text-info">占总吞吐 {{ calcRatio(Number(report.tx_bytes), dayTotalBytes) }}%</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap warn">
          <Zap :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">单日最高吞吐</div>
          <div class="kpi-value text-warn">{{ fmtBytes(peakDayBytes) }}</div>
          <div class="kpi-desc">
            <span v-if="peakDayLabel" class="muted">峰值于 {{ peakDayLabel }}</span>
            <span v-else class="muted">暂无峰值</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 单机小时指标卡片 -->
    <div v-if="dim === 'hour' && hourly" class="traffic-kpis">
      <div class="kpi-card">
        <div class="kpi-icon-wrap brand">
          <ArrowUpDown :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">近 {{ hours }} 小时累计吞吐</div>
          <div class="kpi-value text-brand">{{ fmtBytes(hourlyTotalBytes) }}</div>
          <div class="kpi-desc">
            <span class="sub-pill down">↓ {{ fmtBytes(hourlyRxBytes) }}</span>
            <span class="sub-pill up">↑ {{ fmtBytes(hourlyTxBytes) }}</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap ok">
          <ArrowDown :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">时段入站流量 (RX)</div>
          <div class="kpi-value text-ok">{{ fmtBytes(hourlyRxBytes) }}</div>
          <div class="kpi-desc">
            <span class="font-medium text-ok">占时段 {{ calcRatio(hourlyRxBytes, hourlyTotalBytes) }}%</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap info">
          <ArrowUp :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">时段出站流量 (TX)</div>
          <div class="kpi-value text-info">{{ fmtBytes(hourlyTxBytes) }}</div>
          <div class="kpi-desc">
            <span class="font-medium text-info">占时段 {{ calcRatio(hourlyTxBytes, hourlyTotalBytes) }}%</span>
          </div>
        </div>
      </div>

      <div class="kpi-card">
        <div class="kpi-icon-wrap warn">
          <Zap :size="20" />
        </div>
        <div class="kpi-info">
          <div class="kpi-title">时段峰值吞吐</div>
          <div class="kpi-value text-warn">{{ fmtBytes(peakHourBytes) }}</div>
          <div class="kpi-desc">
            <span v-if="peakHourLabel" class="muted">峰值于 {{ peakHourLabel }}</span>
            <span v-else class="muted">暂无峰值</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 单机图表卡片 -->
    <div v-if="(dim === 'day' && report) || (dim === 'hour' && hourly)" class="card chart-card">
      <div class="chart-header">
        <div class="chart-title">
          <BarChart2 :size="16" class="title-icon" />
          <span>{{ currentServerName }} — {{ dim === 'day' ? `${month} 每日流量趋势 (UTC)` : `近 ${hours} 小时流量分布 (UTC)` }}</span>
        </div>
        <div class="chart-actions">
          <el-radio-group v-model="chartType" size="small" @change="renderDetailChart">
            <el-radio-button label="bar">柱状图</el-radio-button>
            <el-radio-button label="line">面积图</el-radio-button>
          </el-radio-group>
        </div>
      </div>
      <div ref="detailChartRef" style="height: 330px; width: 100%;"></div>
    </div>

    <!-- 单机按日数据表格 -->
    <div v-if="dim === 'day' && report" class="card table-card">
      <div class="table-header">
        <div class="table-title">
          <span>{{ month }} 每日数据明细</span>
          <span class="count-tag">{{ days.length }} 天</span>
          <span class="muted header-note">整月观测覆盖率: {{ report.coverage_percent.toFixed(2) }}% ({{ duration(report.observed_seconds) }})</span>
        </div>
      </div>

      <el-table
        :data="days"
        style="width: 100%"
        stripe
        :default-sort="{ prop: 'day', order: 'descending' }"
      >
        <el-table-column prop="day" label="日期 (UTC)" width="150" sortable>
          <template #default="{ row }">
            <span class="font-medium mono text-ink">{{ row.day }}</span>
            <span class="muted small-week">{{ getWeekday(row.day) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="当日总吞吐 (RX+TX)" min-width="160" sortable :sort-by="(row: Day) => Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)">
          <template #default="{ row }">
            <span v-if="row.samples" class="font-bold text-ink mono">
              {{ fmtBytes(Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) }}
            </span>
            <span v-else class="muted">无观测</span>
          </template>
        </el-table-column>

        <el-table-column label="流量分布比例" min-width="180">
          <template #default="{ row }">
            <div v-if="row.samples" class="ratio-cell">
              <div class="ratio-track">
                <div
                  class="ratio-rx"
                  :style="{ width: calcRatio(Number(row.rx_bytes || 0), Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) + '%' }"
                ></div>
                <div
                  class="ratio-tx"
                  :style="{ width: calcRatio(Number(row.tx_bytes || 0), Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) + '%' }"
                ></div>
              </div>
              <div class="ratio-labels mono">
                <span class="rx-text">↓ {{ fmtBytes(Number(row.rx_bytes || 0)) }}</span>
                <span class="tx-text">↑ {{ fmtBytes(Number(row.tx_bytes || 0)) }}</span>
              </div>
            </div>
            <span v-else class="muted text-xs">—</span>
          </template>
        </el-table-column>

        <el-table-column label="观测采样" min-width="160">
          <template #default="{ row }">
            <span v-if="row.samples" class="text-xs text-ink-3">
              {{ duration(row.observed_seconds) }} <span class="muted">({{ row.samples }} 次采样)</span>
            </span>
            <span v-else class="muted text-xs">暂无采样</span>
          </template>
        </el-table-column>

        <el-table-column label="数据状态" width="120">
          <template #default="{ row }">
            <el-tag v-if="row.samples && row.observed_seconds >= 80000" size="small" type="success" effect="light">全日覆盖</el-tag>
            <el-tag v-else-if="row.samples" size="small" type="warning" effect="light">部分采样</el-tag>
            <el-tag v-else size="small" type="info" effect="light">无数据</el-tag>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 单机按小时数据表格 -->
    <div v-if="dim === 'hour' && hourly" class="card table-card">
      <div class="table-header">
        <div class="table-title">
          <span>小时时段流量明细</span>
          <span class="count-tag">{{ hourlyBuckets.length }} 个时段</span>
        </div>
      </div>

      <el-table
        :data="hourlyBuckets"
        style="width: 100%"
        stripe
        :default-sort="{ prop: 'hour', order: 'descending' }"
      >
        <el-table-column prop="hour" label="时间 (UTC)" width="160" sortable>
          <template #default="{ row }">
            <span class="font-medium mono text-ink">{{ formatHour(row.hour) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="时段总吞吐 (RX+TX)" min-width="160" sortable :sort-by="(row: HourBucket) => Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)">
          <template #default="{ row }">
            <span class="font-bold text-ink mono">
              {{ fmtBytes(Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) }}
            </span>
          </template>
        </el-table-column>

        <el-table-column label="流量分布比例" min-width="180">
          <template #default="{ row }">
            <div class="ratio-cell">
              <div class="ratio-track">
                <div
                  class="ratio-rx"
                  :style="{ width: calcRatio(Number(row.rx_bytes || 0), Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) + '%' }"
                ></div>
                <div
                  class="ratio-tx"
                  :style="{ width: calcRatio(Number(row.tx_bytes || 0), Number(row.rx_bytes || 0) + Number(row.tx_bytes || 0)) + '%' }"
                ></div>
              </div>
              <div class="ratio-labels mono">
                <span class="rx-text">↓ {{ fmtBytes(Number(row.rx_bytes || 0)) }}</span>
                <span class="tx-text">↑ {{ fmtBytes(Number(row.tx_bytes || 0)) }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="采样点数" width="130" prop="samples" sortable>
          <template #default="{ row }">
            <span class="text-xs text-ink-3 mono">{{ row.samples }} 次采样</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-empty
      v-if="!loading && !error && !report && !hourly"
      description="未获取到该服务器的流量记录，请选择有效服务器或切换时间范围"
      style="margin-top: 30px"
    />
  </template>

  <!-- 设置月流量限额与预警弹窗 -->
  <el-dialog
    v-model="capDialogShow"
    :title="`配置账单周期与流量预警 - ${targetCapRow?.name || targetCapRow?.id || ''}`"
    width="560px"
    class="cap-dialog"
  >
    <el-form label-position="top">
      <el-form-item label="流量限额 (GB)">
        <el-input-number
          v-model="targetCapForm.limitGB"
          :min="0"
          :max="100000"
          :step="100"
          controls-position="right"
          style="width: 100%;"
        />
        <div class="muted font-xs" style="margin-top: 4px;">
          设为 0 表示不限制；大于 0 时启用限额保护（按下方计费口径统计当前账单周期已用）。
        </div>
      </el-form-item>

      <el-form-item label="预警告警阈值 (%)">
        <el-slider
          v-model="targetCapForm.alertPct"
          :min="50"
          :max="95"
          :step="5"
          show-input
          :disabled="targetCapForm.limitGB <= 0"
        />
        <div class="muted font-xs" style="margin-top: 4px;">
          当本期已用达到限额的 {{ targetCapForm.alertPct }}% 时，自动触发系统告警并通过 Telegram/Bark/飞书/企微推送预警消息。达到 100% 触发严重告警。
        </div>
      </el-form-item>

      <el-form-item label="月流量重置日">
        <el-input-number
          v-model="targetCapForm.resetDay"
          :min="1"
          :max="31"
          :step="1"
          controls-position="right"
          style="width: 100%;"
        />
        <div class="muted font-xs" style="margin-top: 4px;">
          每月哪一天开启新账期（1–31，默认每月 1 日）。按 UTC 日历计算，遇短月自动月底对齐。
        </div>
      </el-form-item>

      <el-form-item label="计费口径">
        <el-select v-model="targetCapForm.billingMode" style="width: 100%;">
          <el-option label="双向 (RX + TX)" value="rx_tx" />
          <el-option label="仅出站 (TX)" value="tx" />
          <el-option label="取 RX 与 TX 较大值" value="max" />
        </el-select>
        <div class="muted font-xs" style="margin-top: 4px;">
          决定当期已用与限额进度按哪种口径统计；商家按单向计费时可改为「仅出站」或「取最大」。
        </div>
      </el-form-item>

      <el-form-item label="校准已用偏移 (GB)">
        <el-input-number
          v-model="targetCapForm.offsetGB"
          :min="0"
          :step="0.1"
          :precision="2"
          controls-position="right"
          style="width: 100%;"
        />
        <div class="muted font-xs" style="margin-top: 4px;">
          在面板已用基础上额外叠加的 GB（≥ 0）。半途接入面板时可用下方工具与商家后台对齐。
        </div>
        <div class="cap-offset-tool">
          <el-input
            v-model="merchantUsedInput"
            type="number"
            :min="0"
            :step="0.1"
            placeholder="商家后台当前已用 (GB)"
            size="small"
            style="width: 190px;"
          />
          <el-button size="small" @click="calcMerchantOffset">计算偏移</el-button>
          <span class="muted font-xs">按 max(0, 商家已用 − 面板当期已用) 自动填入</span>
        </div>
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="capDialogShow = false">取消</el-button>
      <el-button type="primary" :loading="savingCap" @click="saveCapLimit">保存配置</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { BarChart, LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent, DataZoomComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import * as echarts from "echarts/core";
import {
  Activity, ArrowDown, ArrowUp, ArrowUpDown, BarChart2, Calendar, Clock,
  Download, HardDrive, Layers, RefreshCw, Server, TrendingUp, Zap
} from "lucide-vue-next";
import { api, errMsg, fmtBytes } from "../api";
import PageHead from "../components/PageHead.vue";
import BandwidthTrend from "../components/BandwidthTrend.vue";
import ServerPicker from "../components/ServerPicker.vue";
import { escapeHTML } from "../utils/escapeHTML";
import { serverAddress } from "../utils/serverAddress";
import { useServers } from "../composables/useServers";
import { useECharts } from "../composables/useECharts";
import { useTheme } from "../composables/useTheme";

echarts.use([BarChart, LineChart, GridComponent, TooltipComponent, LegendComponent, DataZoomComponent, CanvasRenderer]);

interface Day {
  day: string;
  rx_bytes: string;
  tx_bytes: string;
  samples: number;
  first_sample?: string;
  last_sample?: string;
  observed_seconds: number;
  resets: number;
  gaps: number;
  boundary_intervals: number;
}

interface Report {
  month: string;
  rx_bytes: string;
  tx_bytes: string;
  coverage_percent: number;
  observed_seconds: number;
  first_sample: string | null;
  last_sample: string | null;
  days: Day[];
}

interface HourBucket {
  hour: string;
  rx_bytes: string;
  tx_bytes: string;
  samples: number;
  resets: number;
}

interface Hourly {
  server_id: string;
  hours: number;
  buckets: HourBucket[];
}

interface TrafficSummaryItem {
  server_id: string;
  day: string;
  today_rx_bytes: string;
  today_tx_bytes: string;
  month_rx_bytes?: string;
  month_tx_bytes?: string;
  // 新后端：按账单周期裁剪后的真实用量与周期信息（老接口无此字段，按 RX+TX 回退）。
  cycle_start?: string;
  cycle_end?: string;
  cycle_rx_bytes?: string;
  cycle_tx_bytes?: string;
  used_bytes?: string;
  used_gb?: number;
  traffic_reset_day?: number;
  traffic_billing_mode?: string;
  traffic_offset_gb?: number;
  total_rx_bytes: string;
  total_tx_bytes: string;
  traffic_limit_gb?: number;
  traffic_alert_pct?: number;
}

interface TrafficSummaryResponse {
  day: string;
  timezone: string;
  items: TrafficSummaryItem[];
}

const route = useRoute();
const router = useRouter();
const { servers, refresh: refreshServers } = useServers();
const { theme } = useTheme();

// 模式：overview (全网总览) vs detail (单机深度分析)
const initialSid = String(route.params.id || route.query.server_id || "");
const viewMode = ref<"overview" | "detail">(initialSid ? "detail" : "overview");
const sid = ref(initialSid);

// 单机分析选项
const month = ref(String(route.query.month || new Date().toISOString().slice(0, 7)));
const dim = ref<"day" | "hour">("day");
const hours = ref(24);
const chartType = ref<"bar" | "line">("bar");

// 全网总览过滤
const overviewFilter = ref("");
const overviewStatusFilter = ref<"all" | "online" | "offline" | "alert">("all");
const overviewPage = ref(1);
const overviewPageSize = 20;
const summaryItems = ref<TrafficSummaryItem[]>([]);

// 数据集
const report = ref<Report | null>(null);
const hourly = ref<Hourly | null>(null);
const loading = ref(false);
const error = ref("");

// DOM 与 ECharts 实例引用（实例管理由 useECharts 统一负责）
const overviewChartRef = ref<HTMLElement>();
const detailChartRef = ref<HTMLElement>();
const overviewChart = useECharts(overviewChartRef);
const detailChart = useECharts(detailChartRef);
let controller: AbortController | undefined;
let generation = 0;

// 是否为深色模式
const isDark = () => document.documentElement.getAttribute("data-theme") === "dark";

// ==================== 全网总览计算属性 ====================
const overviewServers = computed(() => {
  const sumMap = new Map(summaryItems.value.map(i => [i.server_id, i]));
  return servers.value.map(s => {
    const sum = sumMap.get(s.id);
    const todayRx = Number(sum?.today_rx_bytes || 0);
    const todayTx = Number(sum?.today_tx_bytes || 0);
    const todayTotal = todayRx + todayTx;
    const monthRx = Number(sum?.month_rx_bytes || 0);
    const monthTx = Number(sum?.month_tx_bytes || 0);
    // 优先使用后端按账单周期裁剪后的真实用量；老接口回退为月 RX+TX。
    const cycleRx = Number(sum?.cycle_rx_bytes ?? sum?.month_rx_bytes ?? 0);
    const cycleTx = Number(sum?.cycle_tx_bytes ?? sum?.month_tx_bytes ?? 0);
    const monthTotal = Number(sum?.used_bytes ?? (cycleRx + cycleTx));
    const trafficLimitGB = sum?.traffic_limit_gb ?? s.traffic_limit_gb ?? 0;
    const trafficAlertPct = sum?.traffic_alert_pct || s.traffic_alert_pct || 80;
    const billingMode = sum?.traffic_billing_mode ?? s.traffic_billing_mode ?? "rx_tx";
    const resetDay = sum?.traffic_reset_day ?? s.traffic_reset_day ?? 1;
    const offsetGB = sum?.traffic_offset_gb ?? s.traffic_offset_gb ?? 0;
    // 计费口径 + 校准偏移：主数字展示的当期已用（与限额进度一致）。
    const billedBytes = billingMode === "tx" ? cycleTx : billingMode === "max" ? Math.max(cycleRx, cycleTx) : cycleRx + cycleTx;
    const billedUsedGB = Math.max(0, billedBytes / (1024 ** 3) + Number(offsetGB || 0));
    const allTimeTotal = Number(sum?.total_rx_bytes || 0) + Number(sum?.total_tx_bytes || 0);
    return {
      id: s.id,
      name: s.name || s.hostname || s.id,
      hostname: s.hostname,
      ipv4: s.ipv4,
      ipv6: s.ipv6,
      status: s.status,
      todayRx,
      todayTx,
      todayTotal,
      monthRx,
      monthTx,
      cycleRx,
      cycleTx,
      monthTotal,
      billedUsedGB,
      billingMode,
      resetDay,
      offsetGB,
      trafficLimitGB,
      trafficAlertPct,
      allTimeTotal,
      hasData: !!sum
    };
  });
});

function capUsedGB(row: any): number {
  return Number(row.billedUsedGB ?? 0);
}

function capPercent(row: any): number {
  if (!row.trafficLimitGB || row.trafficLimitGB <= 0) return 0;
  return Math.min(100, (capUsedGB(row) / row.trafficLimitGB) * 100);
}

function calcCapPercent(row: any): number {
  return capPercent(row);
}

const BILLING_MODE_LABELS: Record<string, string> = {
  rx_tx: "双向",
  tx: "仅出站",
  max: "取最大"
};

function billingModeLabel(mode: string): string {
  return BILLING_MODE_LABELS[mode] || "双向";
}

function resetDayLabel(day: number): string {
  return `每月${day}日`;
}

function calcCapStatus(row: any): "" | "success" | "warning" | "exception" {
  const pct = calcCapPercent(row);
  if (pct >= 100) return "exception";
  if (pct >= (row.trafficAlertPct || 80)) return "warning";
  return "success";
}

function calcCapTextClass(row: any): string {
  const pct = calcCapPercent(row);
  if (pct >= 100) return "text-bad font-bold";
  if (pct >= (row.trafficAlertPct || 80)) return "text-warn font-medium";
  return "text-muted";
}

const clusterMonthTotal = computed(() => overviewServers.value.reduce((acc, s) => acc + s.monthTotal, 0));
const alertServersCount = computed(() => overviewServers.value.filter(s => s.trafficLimitGB > 0 && calcCapPercent(s) >= (s.trafficAlertPct || 80)).length);

const capDialogShow = ref(false);
const savingCap = ref(false);
const targetCapRow = ref<any>(null);
const targetCapForm = ref({ limitGB: 0, alertPct: 80, resetDay: 1, billingMode: "rx_tx", offsetGB: 0 });
const merchantUsedInput = ref("");

function openCapDialog(row: any) {
  targetCapRow.value = row;
  targetCapForm.value = {
    limitGB: row.trafficLimitGB || 0,
    alertPct: row.trafficAlertPct || 80,
    resetDay: Number(row.resetDay ?? 1),
    billingMode: row.billingMode || "rx_tx",
    offsetGB: Number(row.offsetGB ?? 0)
  };
  merchantUsedInput.value = "";
  capDialogShow.value = true;
}

// 半途接入面板：按商家后台当前已用与面板当期已用的差值反推校准偏移。
function calcMerchantOffset() {
  const merchantUsedGB = Number(merchantUsedInput.value);
  if (!Number.isFinite(merchantUsedGB) || merchantUsedGB < 0) {
    ElMessage.warning("请输入有效的商家后台已用 GB");
    return;
  }
  const rawPanelCycleGB = Number(targetCapRow.value?.billedUsedGB ?? 0);
  targetCapForm.value.offsetGB = Number(Math.max(0, merchantUsedGB - rawPanelCycleGB).toFixed(2));
}

async function saveCapLimit() {
  if (!targetCapRow.value) return;
  savingCap.value = true;
  try {
    await api.patch(`/servers/${targetCapRow.value.id}`, {
      traffic_limit_gb: targetCapForm.value.limitGB,
      traffic_alert_pct: targetCapForm.value.alertPct,
      traffic_reset_day: targetCapForm.value.resetDay,
      traffic_billing_mode: targetCapForm.value.billingMode,
      traffic_offset_gb: targetCapForm.value.offsetGB
    });
    ElMessage.success("账单周期与流量预警配置已保存");
    capDialogShow.value = false;
    // 立即同步 useServers 共享缓存，避免其它页面仍展示旧配置。
    await refreshServers(true);
    await loadOverview();
  } catch (e) {
    ElMessage.error(errMsg(e, "保存流量配置失败"));
  } finally {
    savingCap.value = false;
  }
}

const filteredOverviewServers = computed(() => {
  let list = overviewServers.value;
  const status = overviewStatusFilter.value;
  if (status === "online" || status === "offline") {
    list = list.filter(s => (s.status || "") === status);
  } else if (status === "alert") {
    list = list.filter(s => s.trafficLimitGB > 0 && calcCapPercent(s) >= (s.trafficAlertPct || 80));
  }
  const q = overviewFilter.value.trim().toLowerCase();
  if (!q) return list;
  return list.filter(s =>
    s.name.toLowerCase().includes(q) ||
    (s.ipv4 && s.ipv4.toLowerCase().includes(q)) ||
    (s.ipv6 && s.ipv6.toLowerCase().includes(q)) ||
    (s.hostname && s.hostname.toLowerCase().includes(q))
  );
});

const pagedOverviewServers = computed(() => {
  const start = (overviewPage.value - 1) * overviewPageSize;
  return filteredOverviewServers.value.slice(start, start + overviewPageSize);
});

// 筛选条件变化时回到第一页
watch([overviewFilter, overviewStatusFilter], () => { overviewPage.value = 1; });

function toggleAlertFilter() {
  overviewStatusFilter.value = overviewStatusFilter.value === "alert" ? "all" : "alert";
}

// 导出总览明细 CSV（带 UTF-8 BOM，Excel 直接打开不乱码）
function exportOverviewCSV() {
  const header = [
    "服务器", "IP", "主机名", "状态", "今日总吞吐(RX+TX)", "今日RX", "今日TX",
    "当期已用(GB)", "限额(GB)", "已用百分比", "历史累计总流量"
  ];
  const rows = filteredOverviewServers.value.map(s => [
    s.name,
    serverAddress(s) || s.ipv4 || s.ipv6 || "",
    s.hostname || "",
    s.status === "online" ? "在线" : "离线",
    fmtBytes(s.todayTotal),
    fmtBytes(s.todayRx),
    fmtBytes(s.todayTx),
    capUsedGB(s).toFixed(2),
    s.trafficLimitGB > 0 ? String(s.trafficLimitGB) : "不限额",
    s.trafficLimitGB > 0 ? `${calcCapPercent(s).toFixed(1)}%` : "—",
    fmtBytes(s.allTimeTotal)
  ]);
  const escape = (v: string) => `"${String(v).replace(/"/g, '""')}"`;
  const csv = [header, ...rows].map(row => row.map(escape).join(",")).join("\r\n");
  const blob = new Blob(["﻿" + csv], { type: "text/csv;charset=utf-8;" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `traffic-overview-${new Date().toISOString().slice(0, 10)}.csv`;
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  URL.revokeObjectURL(url);
}

const clusterTodayRx = computed(() => overviewServers.value.reduce((acc, s) => acc + s.todayRx, 0));
const clusterTodayTx = computed(() => overviewServers.value.reduce((acc, s) => acc + s.todayTx, 0));
const clusterTodayTotal = computed(() => clusterTodayRx.value + clusterTodayTx.value);

const clusterAllTimeRx = computed(() => {
  const sumMap = new Map(summaryItems.value.map(i => [i.server_id, i]));
  return servers.value.reduce((acc, s) => acc + Number(sumMap.get(s.id)?.total_rx_bytes || 0), 0);
});
const clusterAllTimeTotal = computed(() => overviewServers.value.reduce((acc, s) => acc + s.allTimeTotal, 0));

const topServerToday = computed(() => {
  const list = [...overviewServers.value].filter(s => s.todayTotal > 0);
  if (!list.length) return null;
  list.sort((a, b) => b.todayTotal - a.todayTotal);
  return list[0];
});

const topServerSharePct = computed(() => {
  if (!topServerToday.value || !clusterTodayTotal.value) return "0.0";
  return ((topServerToday.value.todayTotal / clusterTodayTotal.value) * 100).toFixed(1);
});

const serversWithTrafficCount = computed(() => overviewServers.value.filter(s => s.todayTotal > 0).length);

// ==================== 单机深度分析计算属性 ====================
const currentServer = computed(() => servers.value.find(s => s.id === sid.value));
const currentServerName = computed(() => currentServer.value?.name || currentServer.value?.hostname || sid.value);

const days = computed(() => {
  if (!report.value) return [];
  const [year, m] = report.value.month.split("-").map(Number);
  const count = new Date(Date.UTC(year, m, 0)).getUTCDate();
  const byDay = new Map(report.value.days.map(d => [d.day, d]));
  return Array.from({ length: count }, (_, i) => {
    const day = `${report.value!.month}-${String(i + 1).padStart(2, "0")}`;
    return byDay.get(day) || {
      day,
      rx_bytes: "0",
      tx_bytes: "0",
      samples: 0,
      observed_seconds: 0,
      resets: 0,
      gaps: 0,
      boundary_intervals: 0
    };
  });
});

const dayTotalBytes = computed(() => {
  if (!report.value) return 0;
  return Number(report.value.rx_bytes || 0) + Number(report.value.tx_bytes || 0);
});

const peakDay = computed(() => {
  if (!days.value.length) return null;
  let max = -1;
  let res: Day | null = null;
  for (const d of days.value) {
    const tot = Number(d.rx_bytes || 0) + Number(d.tx_bytes || 0);
    if (tot > max && d.samples > 0) {
      max = tot;
      res = d;
    }
  }
  return res;
});
const peakDayBytes = computed(() => peakDay.value ? Number(peakDay.value.rx_bytes || 0) + Number(peakDay.value.tx_bytes || 0) : 0);
const peakDayLabel = computed(() => peakDay.value?.day || "");

// 小时维度
const hourlyBuckets = computed(() => hourly.value?.buckets || []);
const hourlyRxBytes = computed(() => hourlyBuckets.value.reduce((acc, b) => acc + Number(b.rx_bytes || 0), 0));
const hourlyTxBytes = computed(() => hourlyBuckets.value.reduce((acc, b) => acc + Number(b.tx_bytes || 0), 0));
const hourlyTotalBytes = computed(() => hourlyRxBytes.value + hourlyTxBytes.value);

const peakHour = computed(() => {
  if (!hourlyBuckets.value.length) return null;
  let max = -1;
  let res: HourBucket | null = null;
  for (const b of hourlyBuckets.value) {
    const tot = Number(b.rx_bytes || 0) + Number(b.tx_bytes || 0);
    if (tot > max) {
      max = tot;
      res = b;
    }
  }
  return res;
});
const peakHourBytes = computed(() => peakHour.value ? Number(peakHour.value.rx_bytes || 0) + Number(peakHour.value.tx_bytes || 0) : 0);
const peakHourLabel = computed(() => peakHour.value ? formatHour(peakHour.value.hour) : "");

// ==================== 辅助格式化函数 ====================
function duration(seconds: number): string {
  if (!seconds || seconds <= 0) return "0 小时";
  return `${(seconds / 3600).toFixed(1)} 小时`;
}

function calcRatio(part: number, total: number): string {
  if (!total || total <= 0) return "0.0";
  return Math.min(100, Math.max(0, (part / total) * 100)).toFixed(1);
}

function formatHour(hourStr: string): string {
  // hourStr format: "2026-10-15T04" or similar
  return hourStr.slice(5).replace("T", " ") + ":00";
}

function getWeekday(dayStr: string): string {
  try {
    const d = new Date(dayStr + "T00:00:00Z");
    const names = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];
    return names[d.getUTCDay()] || "";
  } catch {
    return "";
  }
}

// 单机上下文写回 URL：刷新浏览器不丢服务器与月份
function syncDetailQuery() {
  if (viewMode.value !== "detail") return;
  const query: Record<string, string> = { ...(route.query as Record<string, string>) };
  if (sid.value) query.server_id = sid.value;
  if (dim.value === "day") query.month = month.value;
  void router.replace({ query });
}

function setMonthOffset(offset: number) {
  const d = new Date();
  d.setMonth(d.getMonth() + offset);
  month.value = d.toISOString().slice(0, 7);
  syncDetailQuery();
  loadDetail();
}

// ==================== 数据加载逻辑 ====================
function onModeChange() {
  if (viewMode.value === "overview") {
    loadOverview();
  } else {
    if (!sid.value && servers.value.length) {
      sid.value = servers.value[0].id;
    }
    loadDetail();
  }
}

function switchToDetail(targetSid: string) {
  sid.value = targetSid;
  viewMode.value = "detail";
  loadDetail();
}

function onDimChange() {
  loadDetail();
}

function refreshCurrent() {
  if (viewMode.value === "overview") {
    loadOverview();
  } else {
    loadDetail();
  }
}

async function loadOverview() {
  const seq = ++generation;
  controller?.abort();
  controller = new AbortController();
  loading.value = true;
  error.value = "";

  try {
    const { data } = await api.get<TrafficSummaryResponse>("/traffic/summary", {
      signal: controller.signal,
      timeout: 15000
    });
    if (seq === generation) {
      summaryItems.value = data.items || [];
      await nextTick();
      renderOverviewChart();
    }
  } catch (e) {
    if (seq === generation && !controller.signal.aborted) {
      error.value = errMsg(e, "全网流量数据获取失败");
    }
  } finally {
    if (seq === generation) loading.value = false;
  }
}

async function loadDetail() {
  if (!sid.value) return;
  syncDetailQuery();
  const seq = ++generation;
  controller?.abort();
  controller = new AbortController();
  loading.value = true;
  error.value = "";
  report.value = null;
  hourly.value = null;

  try {
    if (dim.value === "day") {
      const { data } = await api.get<Report>(`/servers/${encodeURIComponent(sid.value)}/traffic`, {
        params: { month: month.value },
        signal: controller.signal,
        timeout: 15000
      });
      if (seq === generation) {
        report.value = data;
        await nextTick();
        renderDetailChart();
      }
    } else {
      const { data } = await api.get<Hourly>(`/servers/${encodeURIComponent(sid.value)}/traffic/hourly`, {
        params: { hours: hours.value },
        signal: controller.signal,
        timeout: 15000
      });
      if (seq === generation) {
        hourly.value = data;
        await nextTick();
        renderDetailChart();
      }
    }
  } catch (e) {
    if (seq === generation && !controller.signal.aborted) {
      error.value = errMsg(e, "服务器流量数据获取失败");
    }
  } finally {
    if (seq === generation) loading.value = false;
  }
}

// ==================== 图表绘制 ====================
function renderOverviewChart() {
  const chart = overviewChart.ensure();
  if (!chart) return;
  if (!(chart as any).__trafficClickBound) {
    (chart as any).__trafficClickBound = true;
    chart.on("click", (params) => {
      // 直接取 series 数据项上的 server_id，避免重名服务器跳错机器
      const data = params.data as { value?: number; server_id?: string } | number | undefined;
      const serverId = data && typeof data === "object" ? data.server_id : undefined;
      if (serverId) switchToDetail(serverId);
    });
  }
  const dark = isDark();

  // 排序前 15 台机器展示在图表中
  const sorted = [...overviewServers.value]
    .sort((a, b) => b.todayTotal - a.todayTotal)
    .slice(0, 15)
    .reverse();

  const names = sorted.map(s => s.name);
  // 数据项携带 server_id，图表点击时直接定位，杜绝重名节点跳错机
  const rxData = sorted.map(s => ({ value: s.todayRx, server_id: s.id }));
  const txData = sorted.map(s => ({ value: s.todayTx, server_id: s.id }));

  overviewChart.setOption({
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "shadow" },
      backgroundColor: dark ? "rgba(19,27,46,0.97)" : "rgba(255,255,255,0.98)",
      borderColor: dark ? "rgba(255,255,255,0.1)" : "rgba(0,0,0,0.08)",
      textStyle: { color: dark ? "#f8fafc" : "#0f172a" },
      extraCssText: "box-shadow: 0 6px 20px rgba(0,0,0,.18); border-radius: 8px; padding: 10px 12px;",
      formatter: (params: any) => {
        if (!Array.isArray(params) || !params.length) return "";
        const name = escapeHTML(params[0].name);
        const rx = params.find((p: any) => p.seriesName === "接收 RX")?.value || 0;
        const tx = params.find((p: any) => p.seriesName === "发送 TX")?.value || 0;
        const total = rx + tx;
        const labelColor = dark ? "#cbd5e1" : "#475569";
        const totalColor = dark ? "#a5b4fc" : "#4f46e5";
        const hintColor = dark ? "#94a3b8" : "#64748b";
        return `
          <div style="font-weight: 600; margin-bottom: 6px;">${name}</div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin: 3px 0;">
            <span style="color: #818cf8;">↓ 接收 (RX):</span>
            <span style="font-weight: 600;">${fmtBytes(rx)}</span>
          </div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin: 3px 0;">
            <span style="color: #34d399;">↑ 发送 (TX):</span>
            <span style="font-weight: 600;">${fmtBytes(tx)}</span>
          </div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin-top: 6px; padding-top: 4px; border-top: 1px dashed ${dark ? '#334155' : '#e2e8f0'};">
            <span style="color: ${labelColor};">今日总吞吐:</span>
            <span style="font-weight: 700; color: ${totalColor};">${fmtBytes(total)}</span>
          </div>
          <div style="font-size: 11px; color: ${hintColor}; margin-top: 6px;">点击柱体查看单机深度报表</div>
        `;
      }
    },
    legend: {
      data: ["接收 RX", "发送 TX"],
      textStyle: { color: dark ? "#cbd5e1" : "#475569" },
      top: 0,
      right: 10
    },
    grid: {
      left: 120,
      right: 30,
      top: 36,
      bottom: 20
    },
    xAxis: {
      type: "value",
      axisLabel: {
        formatter: (v: number) => fmtBytes(v),
        color: dark ? "#94a3b8" : "#64748b"
      },
      splitLine: {
        lineStyle: { color: dark ? "rgba(255,255,255,0.06)" : "rgba(0,0,0,0.05)" }
      }
    },
    yAxis: {
      type: "category",
      data: names,
      axisLabel: {
        color: dark ? "#cbd5e1" : "#1e293b",
        fontWeight: 500
      },
      axisTick: { show: false }
    },
    series: [
      {
        name: "接收 RX",
        type: "bar",
        stack: "total",
        data: rxData,
        itemStyle: { color: "#6366f1" }
      },
      {
        name: "发送 TX",
        type: "bar",
        stack: "total",
        data: txData,
        itemStyle: { color: "#10b981", borderRadius: [0, 4, 4, 0] }
      }
    ]
  }, true);
}

function renderDetailChart() {
  if (!detailChart.ensure()) return;
  const dark = isDark();

  let labels: string[] = [];
  let rxData: number[] = [];
  let txData: number[] = [];

  if (dim.value === "day") {
    labels = days.value.map(d => d.day.slice(5));
    rxData = days.value.map(d => Number(d.rx_bytes || 0));
    txData = days.value.map(d => Number(d.tx_bytes || 0));
  } else {
    labels = hourlyBuckets.value.map(b => formatHour(b.hour));
    rxData = hourlyBuckets.value.map(b => Number(b.rx_bytes || 0));
    txData = hourlyBuckets.value.map(b => Number(b.tx_bytes || 0));
  }

  const isBar = chartType.value === "bar";

  detailChart.setOption({
    tooltip: {
      trigger: "axis",
      axisPointer: { type: isBar ? "shadow" : "cross" },
      backgroundColor: dark ? "rgba(19,27,46,0.97)" : "rgba(255,255,255,0.98)",
      borderColor: dark ? "rgba(255,255,255,0.1)" : "rgba(0,0,0,0.08)",
      textStyle: { color: dark ? "#f8fafc" : "#0f172a" },
      extraCssText: "box-shadow: 0 6px 20px rgba(0,0,0,.18); border-radius: 8px; padding: 10px 12px;",
      formatter: (params: any) => {
        if (!Array.isArray(params) || !params.length) return "";
        const title = escapeHTML(params[0].name);
        const rx = params.find((p: any) => p.seriesName === "接收 RX")?.value || 0;
        const tx = params.find((p: any) => p.seriesName === "发送 TX")?.value || 0;
        const total = rx + tx;
        const rxPercent = total > 0 ? ((rx / total) * 100).toFixed(1) : "0.0";
        const txPercent = total > 0 ? ((tx / total) * 100).toFixed(1) : "0.0";
        const labelColor = dark ? "#cbd5e1" : "#475569";
        const totalColor = dark ? "#a5b4fc" : "#4f46e5";
        return `
          <div style="font-weight: 600; margin-bottom: 6px;">时间: ${title}</div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin: 3px 0;">
            <span style="color: #818cf8;">↓ 接收 (RX):</span>
            <span style="font-weight: 600;">${fmtBytes(rx)} (${rxPercent}%)</span>
          </div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin: 3px 0;">
            <span style="color: #34d399;">↑ 发送 (TX):</span>
            <span style="font-weight: 600;">${fmtBytes(tx)} (${txPercent}%)</span>
          </div>
          <div style="font-size: 12px; display: flex; justify-content: space-between; gap: 16px; margin-top: 6px; padding-top: 4px; border-top: 1px dashed ${dark ? '#334155' : '#e2e8f0'};">
            <span style="color: ${labelColor};">总吞吐:</span>
            <span style="font-weight: 700; color: ${totalColor};">${fmtBytes(total)}</span>
          </div>
        `;
      }
    },
    legend: {
      data: ["接收 RX", "发送 TX"],
      textStyle: { color: dark ? "#cbd5e1" : "#475569" },
      top: 0,
      right: 10
    },
    grid: {
      left: 60,
      right: 20,
      top: 36,
      bottom: 24
    },
    xAxis: {
      type: "category",
      data: labels,
      axisLabel: {
        color: dark ? "#94a3b8" : "#64748b",
        interval: dim.value === "hour" && labels.length > 24 ? Math.floor(labels.length / 12) : 0
      },
      axisTick: { alignWithLabel: true }
    },
    yAxis: {
      type: "value",
      axisLabel: {
        formatter: (v: number) => fmtBytes(v),
        color: dark ? "#94a3b8" : "#64748b"
      },
      splitLine: {
        lineStyle: { color: dark ? "rgba(255,255,255,0.06)" : "rgba(0,0,0,0.05)" }
      }
    },
    series: [
      {
        name: "接收 RX",
        type: chartType.value,
        data: rxData,
        smooth: !isBar,
        itemStyle: { color: "#6366f1", borderRadius: isBar ? [4, 4, 0, 0] : undefined },
        areaStyle: !isBar ? {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(99, 102, 241, 0.4)" },
            { offset: 1, color: "rgba(99, 102, 241, 0.02)" }
          ])
        } : undefined
      },
      {
        name: "发送 TX",
        type: chartType.value,
        data: txData,
        smooth: !isBar,
        itemStyle: { color: "#10b981", borderRadius: isBar ? [4, 4, 0, 0] : undefined },
        areaStyle: !isBar ? {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(16, 185, 129, 0.4)" },
            { offset: 1, color: "rgba(16, 185, 129, 0.02)" }
          ])
        } : undefined
      }
    ]
  }, true);
}

// 首帧如果没有 sid，但 servers 加载出来了，赋默认值
watch(servers, () => {
  if (!sid.value && servers.value.length) {
    sid.value = servers.value[0].id;
  }
  if (viewMode.value === "overview" && !summaryItems.value.length) {
    void loadOverview();
  }
}, { immediate: true });

// 主题切换时立即按当前配色重绘图表（坐标轴/网格/Tooltip/面积渐变）
watch(theme, () => {
  if (viewMode.value === "overview") {
    renderOverviewChart();
  } else {
    renderDetailChart();
  }
});

onMounted(() => {
  if (viewMode.value === "overview") {
    loadOverview();
  } else if (sid.value) {
    loadDetail();
  }
});

onUnmounted(() => {
  generation++;
  controller?.abort();
});
</script>

<style scoped>
/* 统计指标卡片 */
.traffic-kpis {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  margin-bottom: 18px;
}
.kpi-card {
  background: var(--surface);
  border: 1px solid var(--card-border);
  border-radius: 12px;
  padding: 16px 18px;
  display: flex;
  align-items: center;
  gap: 14px;
  box-shadow: var(--card-shadow);
  transition: transform .2s ease, box-shadow .2s ease;
}
.kpi-card:hover {
  box-shadow: var(--card-shadow-hover);
}
.kpi-card.kpi-clickable { cursor: pointer; }
.kpi-card.kpi-clickable:hover { border-color: var(--brand); }
.kpi-card.kpi-active { border-color: var(--brand); box-shadow: 0 0 0 1px var(--brand), var(--card-shadow); }
.kpi-icon-wrap {
  width: 44px;
  height: 44px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.kpi-icon-wrap.brand { background: var(--brand-bg); color: var(--brand); }
.kpi-icon-wrap.ok { background: var(--ok-bg); color: var(--ok); }
.kpi-icon-wrap.warn { background: var(--warn-bg); color: var(--warn); }
.kpi-icon-wrap.info { background: var(--info-bg); color: var(--info); }

.kpi-info { min-width: 0; flex: 1; }
.kpi-title { font-size: 13px; color: var(--ink-3); margin-bottom: 4px; font-weight: 500; }
.kpi-value {
  font-size: 24px;
  font-weight: 700;
  color: var(--ink);
  line-height: 1.2;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  letter-spacing: -0.5px;
}
.kpi-value .unit { font-size: 14px; font-weight: normal; color: var(--ink-3); }
.kpi-desc { font-size: 12px; color: var(--ink-3); margin-top: 6px; display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }

.sub-pill {
  display: inline-flex;
  align-items: center;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  padding: 1px 7px;
  border-radius: 99px;
  white-space: nowrap;
  border: 1px solid transparent;
}
.sub-pill.down { background: var(--brand-bg); color: var(--brand); border-color: color-mix(in srgb, var(--brand) 20%, transparent); }
.sub-pill.up { background: var(--ok-bg); color: var(--ok); border-color: color-mix(in srgb, var(--ok) 20%, transparent); }

.text-brand { color: var(--brand); }
.text-ok { color: var(--ok); }
.text-warn { color: var(--warn); }
.text-info { color: var(--info); }
.text-ink { color: var(--ink); }

/* 控制过滤栏 */
.filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 14px;
  padding: 12px 18px;
  margin-bottom: 18px;
}
.filter-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 16px;
}
.filter-item {
  display: flex;
  align-items: center;
  gap: 8px;
}
.filter-label {
  font-size: 13px;
  color: var(--ink-3);
  font-weight: 500;
  white-space: nowrap;
}
.quick-btns {
  display: flex;
  gap: 4px;
}

/* 图表卡片 */
.chart-card {
  margin-bottom: 18px;
  padding: 16px 20px;
}
.chart-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
}
.chart-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink);
}
.title-icon { color: var(--brand); }
.tip-text { font-size: 12px; }

/* 表格卡片 */
.table-card {
  padding: 16px 20px;
}
.table-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}
.table-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink);
}
.table-filter {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.table-pagination {
  display: flex;
  justify-content: flex-end;
  margin-top: 14px;
}
.count-tag {
  background: var(--hover);
  color: var(--ink-3);
  font-size: 11px;
  padding: 1px 7px;
  border-radius: 99px;
  font-weight: normal;
}
.header-note { font-size: 12px; font-weight: normal; margin-left: 10px; }

/* 表格内元素 */
.server-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}
.server-names {
  display: flex;
  flex-direction: column;
}
.s-name { font-weight: 600; color: var(--ink); font-size: 13px; }
.s-ip { font-size: 11px; }

.st-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}
.st-dot.ok { background: var(--ok); box-shadow: 0 0 6px rgba(22, 163, 74, 0.4); }
.st-dot.bad { background: var(--bad); }

.st-dot-mini {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
}
.st-dot-mini.ok { background: var(--ok); }
.st-dot-mini.bad { background: var(--bad); }

.srv-opt {
  display: flex;
  align-items: center;
  gap: 8px;
}
.opt-ip { margin-left: auto; font-size: 11px; }

.ratio-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
  max-width: 170px;
}
.ratio-track {
  height: 6px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
  display: flex;
}
.ratio-rx { height: 100%; background: #6366f1; transition: width .3s ease; }
.ratio-tx { height: 100%; background: #10b981; transition: width .3s ease; }

.ratio-labels {
  display: flex;
  justify-content: space-between;
  font-size: 11px;
}
.rx-text { color: #6366f1; font-weight: 500; }
.tx-text { color: #10b981; font-weight: 500; }

.small-week {
  font-size: 11px;
  margin-left: 6px;
}

.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.cap-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.cap-meta {
  display: flex;
  align-items: baseline;
  gap: 6px;
}
.cap-used {
  font-size: 13px;
}
.cap-limit {
  font-size: 11px;
}
.cap-progress-wrap {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.cap-sub {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-wrap: wrap;
  color: var(--ink-3);
  font-size: 10px;
  line-height: 1.6;
}
.cap-sub span {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 99px;
  background: var(--hover);
  white-space: nowrap;
}
.cap-offset-tool {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
  flex-wrap: wrap;
}
.cap-pct-row {
  display: flex;
  justify-content: flex-start;
  font-size: 11px;
}
.font-xs {
  font-size: 11px;
}
.text-bad {
  color: var(--bad, #ef4444);
}
.text-warn {
  color: var(--warn, #f59e0b);
}

@media (max-width: 1100px) {
  .traffic-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 640px) {
  .traffic-kpis { grid-template-columns: 1fr; }
  .filter-bar { flex-direction: column; align-items: stretch; }
  .filter-left { flex-direction: column; align-items: stretch; }
  .table-header { flex-direction: column; align-items: flex-start; gap: 8px; }
}
</style>
