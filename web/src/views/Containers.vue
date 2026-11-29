<template>
  <div v-if="isEmbedded" class="embedded-head">
    <div class="embedded-title">
      <span class="sub-lead">Docker 容器</span>
      <span class="muted">当前节点容器状态监控与应用商店</span>
    </div>
    <div class="embedded-actions">
      <el-radio-group v-model="activeTab" size="small" @change="onTabChange">
        <el-radio-button value="list">容器列表</el-radio-button>
        <el-radio-button value="store">应用商店</el-radio-button>
      </el-radio-group>
      <el-button v-if="activeTab === 'list'" type="primary" size="small" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </div>
  </div>
  <PageHead v-else title="Docker 容器" desc="容器状态监控、生命周期管理与应用商店">
    <template #actions>
      <div class="head-controls">
        <el-radio-group v-model="activeTab" @change="onTabChange">
          <el-radio-button value="list">容器列表</el-radio-button>
          <el-radio-button value="store">应用商店</el-radio-button>
        </el-radio-group>
        <ServerPicker v-model="sid" placeholder="选择服务器" width="220px" :filter="s => s.status === 'online'" @change="onServerChange" />
        <el-button v-if="activeTab === 'list'" type="primary" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
      </div>
    </template>
  </PageHead>

  <div v-show="activeTab === 'list'">
    <template v-if="dockerUnsupported">
      <el-alert
        title="Windows 节点暂不支持 Docker 管理"
        type="info"
        show-icon
        :closable="false"
        description="当前选中的是 Windows 节点，容器、镜像、网络与 Compose 管理均不可用。面板不会向其下发必然失败的 Docker 请求，请切换到 Linux 节点后重试。"
      />
      <div class="card empty-container-card"><el-empty description="请切换到 Linux 节点管理 Docker 资源" /></div>
    </template>

    <template v-else>
      <div v-if="dockerStatus" class="docker-status">
        <el-tag :type="dockerStatus.installed === false ? 'danger' : dockerStatus.running === false ? 'warning' : 'success'" size="small">
          {{ dockerStatus.installed === false ? "未安装 Docker" : dockerStatus.running === false ? "Docker 未运行" : "Docker 运行中" }}
        </el-tag>
        <span v-if="dockerStatus.version" class="muted mono">{{ dockerStatus.version }}</span>
        <el-tooltip :content="dockerOpCap ? '新 Agent 支持结构化 Docker 操作（docker_op.v1）：更稳更快，直接返回执行结果' : '当前 Agent 未声明 docker_op.v1，操作已自动回退到 exec 通道'" placement="top">
          <span class="muted font-13">操作通道：{{ dockerOpCap ? "结构化 docker_op" : "exec 回退" }}</span>
        </el-tooltip>
      </div>
      <div v-if="dockerProblem !== 'other'" class="docker-guide">
        <div class="docker-guide-main">
          <strong>{{ dockerProblem === "missing" ? "未检测到 Docker" : "Docker 守护进程未运行" }}</strong>
          <p class="muted">
            {{ dockerProblem === "missing"
              ? "目标节点未安装 Docker CLI（或 docker 不在 PATH 中）。可一键安装 docker.io 并配置开机自启。"
              : "已检测到 Docker CLI，但守护进程未启动或当前权限不足。可尝试启动 Docker 服务后重新检测。" }}
          </p>
        </div>
        <div class="dockact">
          <el-button v-if="dockerProblem === 'missing'" type="primary" :loading="instBusy" @click="installDocker">一键安装 Docker</el-button>
          <el-button v-if="dockerProblem === 'daemon'" type="primary" :loading="instBusy" @click="startDocker">启动 Docker 服务</el-button>
          <el-button v-if="installing" @click="showProgress">安装进度</el-button>
          <el-button :loading="loading" @click="refresh">重新检测</el-button>
        </div>
      </div>
      <el-alert v-for="(w, i) in warnings" :key="i" :title="w" type="warning" :closable="false" show-icon style="margin-bottom:12px" />
      <el-alert v-if="error && dockerProblem === 'other'" :title="error" type="error" :closable="false" show-icon style="margin-bottom:12px" />

      <el-tabs v-model="managerTab" class="manager-tabs" @tab-change="onManagerTabChange">
      <el-tab-pane label="容器" name="containers">
        <div class="card table-wrap">
          <div class="table-top-bar">
            <span class="muted font-13">共 {{ filteredRows.length }} / {{ rows.length }} 个容器</span>
            <div class="table-tools">
              <el-select v-model="stateFilter" size="small" style="width: 120px">
                <el-option value="all" label="全部状态" />
                <el-option value="running" label="运行中" />
                <el-option value="exited" label="已退出" />
              </el-select>
              <el-input v-model="keyword" size="small" clearable placeholder="搜索名称 / 镜像 / ID" style="width: 210px" />
              <el-checkbox v-model="autoRefresh" size="small" @change="onAutoRefreshChange">15s 自动刷新</el-checkbox>
              <el-button link type="primary" size="small" @click="activeTab = 'store'; onTabChange('store')">＋ 前往应用商店安装应用</el-button>
            </div>
          </div>
          <div v-if="selectedRows.length" class="batch-bar">
            <span class="muted">已选 {{ selectedRows.length }} 项：</span>
            <el-button size="small" type="success" plain :loading="batchBusy" @click="batchControl('start')">批量启动</el-button>
            <el-button size="small" type="warning" plain :loading="batchBusy" @click="batchControl('stop')">批量停止</el-button>
            <el-button size="small" type="danger" plain :loading="batchBusy" @click="batchControl('delete')">批量删除</el-button>
            <el-button link size="small" @click="selectionRef?.clearSelection()">清空选择</el-button>
            <span class="batch-force">
              <el-checkbox v-model="batchForceDelete" size="small">强制删除运行中容器 (-f)</el-checkbox>
              <span class="muted hint">{{ batchForceDelete ? "运行中的容器会被立即停止并删除" : "默认仅删除已停止容器，运行中的会失败" }}</span>
            </span>
          </div>
          <el-table ref="selectionRef" v-loading="loading" :data="filteredRows" empty-text="该机器没有容器或尚未采集" stripe @selection-change="onSelectionChange">
            <el-table-column type="selection" width="42" />
            <el-table-column label="容器" min-width="210">
              <template #default="{ row }"><strong>{{ row.name }}</strong><div class="mono muted">{{ shortId(row.id) }}</div></template>
            </el-table-column>
            <el-table-column prop="image" label="镜像" min-width="140" show-overflow-tooltip />
            <el-table-column label="状态" width="140">
              <template #default="{ row }">
                <el-tag :type="stateType(row.state)" size="small">{{ row.state }}</el-tag>
                <el-tag v-if="row.health && row.health !== 'none'" :type="row.health === 'healthy' ? 'success' : 'warning'" size="small" class="taggap">{{ row.health }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="CPU / 内存" min-width="150">
              <template #default="{ row }">
                <template v-if="row.stats">{{ row.stats.CPUPerc }} · {{ row.stats.MemUsage }}（{{ row.stats.MemPerc }}）</template>
                <span v-else class="muted">— {{ row.state === "running" ? "（Agent 未返回）" : "未运行" }}</span>
              </template>
            </el-table-column>
            <el-table-column label="端口映射" min-width="180">
              <template #default="{ row }">
                <span v-if="portItems(row).length" class="ports-wrap">
                  <template v-for="(p, pi) in portItems(row)" :key="pi">
                    <a v-if="p.url" :href="p.url" target="_blank" rel="noopener noreferrer" class="port-link" :title="`打开 ${p.url}`">{{ p.text }}</a>
                    <span v-else class="port-text">{{ p.text }}</span>
                  </template>
                </span>
                <span v-else class="muted">无</span>
              </template>
            </el-table-column>
            <el-table-column label="启动时间（UTC）" min-width="160"><template #default="{ row }">{{ utc(row.started_at) }}</template></el-table-column>
            <el-table-column prop="restart_count" label="重启" width="60" align="right" />
            <el-table-column label="操作" width="340" fixed="right">
              <template #default="{ row }">
                <el-button v-if="row.state !== 'running'" link type="success" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'start')">启动</el-button>
                <el-button v-if="row.state === 'running'" link type="warning" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'stop')">停止</el-button>
                <el-button link type="primary" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'restart')">重启</el-button>
                <el-button link type="primary" size="small" @click="openInteractiveTerminal(row)">交互终端</el-button>
                <el-dropdown trigger="click" @command="(cmd: string) => onRowCommand(cmd, row)">
                  <el-button link size="small">更多 ▾</el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item v-if="row.state === 'running'" command="pause">暂停</el-dropdown-item>
                      <el-dropdown-item v-if="row.state === 'paused'" command="unpause">恢复</el-dropdown-item>
                      <el-dropdown-item command="logs">实时日志</el-dropdown-item>
                      <el-dropdown-item command="follow">实时跟踪日志</el-dropdown-item>
                      <el-dropdown-item command="inspect">详情 Inspect</el-dropdown-item>
                      <el-dropdown-item command="shell">进入容器 Shell</el-dropdown-item>
                      <el-dropdown-item command="tty">打开交互终端 (TTY)</el-dropdown-item>
                      <el-dropdown-item command="recreate" divided>重建容器（保留配置）</el-dropdown-item>
                      <el-dropdown-item command="delete" divided>删除（强制清除）</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </template>
            </el-table-column>
          </el-table>
        </div>
        <p v-if="snapshot" class="muted">
          采集时间（UTC）：{{ utc(snapshot.collected_at) }}
          <template v-if="snapshot.truncated"> · 快照被截断，仅显示采集到的 {{ rows.length }} 个容器；请缩小范围或稍后重试</template>
        </p>
        <div v-else-if="!loading && !error" class="card empty-container-card">
          <el-empty description="选择在线服务器查看容器快照或前往应用商店一键部署">
            <el-button type="primary" @click="activeTab = 'store'; onTabChange('store')">前往应用商店一键部署</el-button>
          </el-empty>
        </div>
      </el-tab-pane>

      <!-- 镜像管理 -->
      <el-tab-pane label="镜像" name="images">
        <div class="card table-wrap">
          <div class="table-top-bar">
            <span class="muted font-13">共 {{ images.length }} 个镜像<template v-if="imagesFetchedAt"> · {{ imagesFetchedAt }} 刷新</template></span>
            <div class="table-tools">
              <el-input v-model="newImage" size="small" clearable placeholder="镜像名:Tag，如 nginx:alpine" style="width: 260px" />
              <el-button size="small" type="primary" :loading="imageBusy" :disabled="!sid || !newImage.trim()" @click="pullImage">拉取镜像</el-button>
              <el-button size="small" type="danger" plain :loading="imageBusy" :disabled="!sid" @click="pruneImages">清理悬空镜像</el-button>
              <el-button size="small" :loading="imageBusy" :disabled="!sid" @click="fetchImages(true)">刷新</el-button>
            </div>
          </div>
          <el-table v-loading="imageBusy" :data="images" empty-text="暂无镜像" stripe>
            <el-table-column prop="Repository" label="仓库" min-width="200" show-overflow-tooltip />
            <el-table-column prop="Tag" label="标签" width="160" />
            <el-table-column prop="ID" label="ID" min-width="130" />
            <el-table-column prop="CreatedSince" label="创建时间" min-width="150" />
            <el-table-column prop="Size" label="大小" width="120" />
            <el-table-column label="操作" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" :loading="imageBusy" @click="removeImage(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <!-- 网络与存储卷 -->
      <el-tab-pane label="网络与存储卷" name="networks">
        <div class="split-grid">
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">网络（{{ networks.length }}）<template v-if="networksBusy"> · 加载中…</template></span>
              <div class="table-tools">
                <el-input v-model="newNetwork" size="small" clearable placeholder="新网络名称" style="width: 150px" />
                <el-button size="small" type="primary" :disabled="!sid || !newNetwork.trim()" @click="createNetwork">新建</el-button>
                <el-button size="small" :loading="networksBusy" :disabled="!sid" @click="fetchNetworksVolumes(true)">刷新</el-button>
              </div>
            </div>
            <el-table :data="networks" empty-text="暂无网络" stripe size="small">
              <el-table-column prop="Name" label="名称" min-width="140" />
              <el-table-column prop="Driver" label="驱动" width="100" />
              <el-table-column prop="Scope" label="作用域" width="90" />
              <el-table-column prop="Subnet" label="子网" min-width="130" />
              <el-table-column label="操作" width="70" fixed="right">
                <template #default="{ row }"><el-button link type="danger" size="small" @click="removeNetwork(row)">删除</el-button></template>
              </el-table-column>
            </el-table>
          </div>
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">存储卷（{{ volumes.length }}）<template v-if="networksBusy"> · 加载中…</template></span>
              <div class="table-tools">
                <el-input v-model="newVolume" size="small" clearable placeholder="新卷名称" style="width: 150px" />
                <el-button size="small" type="primary" :disabled="!sid || !newVolume.trim()" @click="createVolume">新建</el-button>
                <el-button size="small" :loading="networksBusy" :disabled="!sid" @click="fetchNetworksVolumes(true)">刷新</el-button>
              </div>
            </div>
            <el-table :data="volumes" empty-text="暂无存储卷" stripe size="small">
              <el-table-column prop="Name" label="名称" min-width="170" />
              <el-table-column prop="Driver" label="驱动" width="100" />
              <el-table-column prop="Mountpoint" label="挂载点" min-width="180" show-overflow-tooltip />
              <el-table-column label="操作" width="70" fixed="right">
                <template #default="{ row }"><el-button link type="danger" size="small" @click="removeVolume(row)">删除</el-button></template>
              </el-table-column>
            </el-table>
          </div>
        </div>
      </el-tab-pane>

      <!-- Compose 部署 -->
      <el-tab-pane label="Compose 部署" name="compose">
        <div class="split-grid">
          <div class="card compose-card">
            <h3>新建 Compose 项目</h3>
            <el-form label-position="top" size="small">
              <el-form-item label="项目名称"><el-input v-model="composeProject" placeholder="例如 my-stack" /></el-form-item>
              <el-form-item label="docker-compose.yml">
                <el-input v-model="composeYaml" type="textarea" :rows="16" class="mono" placeholder="services:&#10;  web:&#10;    image: nginx:alpine&#10;    ports: ['8080:80']" />
              </el-form-item>
              <el-button type="primary" :loading="composeBusy" :disabled="!sid" @click="deployCompose">写入目录并 up -d</el-button>
            </el-form>
          </div>
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">运行中的 Compose 项目（{{ composeProjects.length }}）<template v-if="composeBusy"> · 执行中…</template></span>
              <el-button size="small" :loading="composeBusy" :disabled="!sid" @click="fetchComposeProjects">刷新</el-button>
            </div>
            <el-table :data="composeProjects" empty-text="暂无 Compose 项目" stripe size="small">
              <el-table-column prop="Name" label="项目名" min-width="130" />
              <el-table-column prop="Status" label="状态" min-width="150" show-overflow-tooltip />
              <el-table-column prop="ConfigFiles" label="配置文件" min-width="180" show-overflow-tooltip />
              <el-table-column label="操作" width="240" fixed="right">
                <template #default="{ row }">
                  <el-button link type="success" size="small" :loading="composeRowBusy === row.Name" @click="composeAction(row, 'up')">up -d</el-button>
                  <el-button link type="primary" size="small" :loading="composeRowBusy === row.Name" @click="composeAction(row, 'restart')">重启</el-button>
                  <el-button link size="small" :loading="composeRowBusy === row.Name" @click="composeAction(row, 'pull')">拉取</el-button>
                  <el-button link type="danger" size="small" :loading="composeRowBusy === row.Name" @click="composeAction(row, 'down')">down</el-button>
                </template>
              </el-table-column>
            </el-table>
            <div v-if="composeResult" class="compose-result" :class="composeResult?.ok ? 'ok' : 'fail'">
              <div class="compose-result-head">
                <span>{{ composeResult?.ok ? "执行成功" : "执行失败" }} · {{ composeResult?.label }}</span>
                <el-button link size="small" @click="composeResult = null">收起</el-button>
              </div>
              <pre class="compose-result-body mono">{{ composeResult?.output }}</pre>
            </div>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="logShow" title="Docker 安装进度" width="560px" class="log-dialog">
      <p class="muted dialog-note">后台安装日志（/tmp/docker-install.log）：</p>
      <el-input v-model="logText" type="textarea" :rows="12" readonly class="log-textarea mono" />
      <template #footer>
        <el-button :loading="logBusy" @click="showProgress">刷新</el-button>
        <el-button type="primary" @click="logShow = false; refresh()">刷新快照</el-button>
      </template>
    </el-dialog>

    <!-- 容器实时日志 -->
    <el-dialog v-model="cLogShow" :title="`容器日志 · ${cLogName}`" width="68%" destroy-on-close class="log-dialog" @closed="stopLogAutoRefresh">
      <div class="log-dialog-toolbar">
        <span class="muted">最近 {{ logLines }} 行日志<template v-if="cLogAutoSec"> · 每 {{ cLogAutoSec }}s 自动刷新</template></span>
        <div class="log-tools">
          <el-button size="small" type="primary" @click="followContainerLogs">实时跟踪日志</el-button>
          <el-select v-model="logLines" size="small" style="width: 100px" @change="fetchContainerLogs(cLogId)">
            <el-option :value="100" label="100 行" /><el-option :value="500" label="500 行" />
          </el-select>
          <el-select v-model="cLogAutoSec" size="small" style="width: 140px" aria-label="日志自动刷新间隔" @change="onLogAutoRefreshChange">
            <el-option :value="0" label="自动刷新：关闭" />
            <el-option :value="3" label="自动刷新：3s" />
            <el-option :value="5" label="自动刷新：5s" />
          </el-select>
          <el-input v-model="cLogKeyword" size="small" clearable placeholder="高亮关键词" style="width: 170px" />
          <el-button size="small" :loading="cLogLoading" @click="fetchContainerLogs(cLogId)">刷新日志</el-button>
        </div>
      </div>
      <div class="log-view">
        <pre v-if="cLogText" class="log-pre mono" v-html="highlightedLog"></pre>
        <div v-else class="log-empty muted">{{ cLogLoading ? "正在读取日志…" : "（无日志输出）" }}</div>
      </div>
      <div v-if="cLogKeyword.trim()" class="log-match muted">匹配到 {{ logMatchCount }} 处关键词</div>
      <template #footer>
        <el-button @click="cLogShow = false">关闭</el-button>
        <el-button :disabled="!cLogText" @click="downloadLog">下载日志</el-button>
        <el-button type="primary" :disabled="!cLogText" @click="copyStr(cLogText)">复制日志</el-button>
      </template>
    </el-dialog>

    <!-- Inspect 详情 -->
    <el-dialog v-model="inspectShow" :title="`容器详情 · ${inspectName}`" width="70%" destroy-on-close class="log-dialog">
      <div v-if="inspectLoading" class="muted">正在读取 docker inspect…</div>
      <div v-else class="inspect-grid">
        <div class="inspect-section">
          <h4>基本信息</h4>
          <p><span class="muted">ID：</span><span class="mono">{{ inspectData.Id || '—' }}</span></p>
          <p><span class="muted">镜像：</span><span class="mono">{{ inspectData.Image || '—' }}</span></p>
          <p><span class="muted">状态：</span>{{ inspectData.Status || '—' }}</p>
        </div>
        <div class="inspect-section">
          <h4>环境变量</h4>
          <div v-if="inspectData.Env.length" class="mono inspect-list">
            <div v-for="(e, i) in inspectData.Env" :key="i">{{ e }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>端口映射</h4>
          <div v-if="Object.keys(inspectData.Ports).length" class="mono inspect-list">
            <div v-for="(items, p) in inspectData.Ports" :key="p">{{ p }} → {{ items.join(', ') }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>卷挂载</h4>
          <div v-if="inspectData.Mounts.length" class="mono inspect-list">
            <div v-for="(m, i) in inspectData.Mounts" :key="i">{{ m.Source }} → {{ m.Destination }} ({{ m.Mode }})</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>网络</h4>
          <div v-if="Object.keys(inspectData.Networks).length" class="mono inspect-list">
            <div v-for="(n, name) in inspectData.Networks" :key="name">{{ name }}：{{ n.IPAddress || '—' }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>启动命令</h4>
          <p class="mono">{{ inspectData.Cmd || '—' }}</p>
          <p class="mono">{{ inspectData.Entrypoint || '' }}</p>
        </div>
      </div>
      <template #footer>
        <el-button @click="inspectShow = false">关闭</el-button>
        <el-button type="primary" @click="copyStr(JSON.stringify(inspectData, null, 2))">复制 JSON</el-button>
      </template>
    </el-dialog>

    <!-- 容器内命令执行（Shell） -->
    <el-dialog v-model="shellShow" :title="`容器 Shell · ${shellName}`" width="68%" destroy-on-close class="log-dialog">
      <p class="muted dialog-note">在容器内执行命令（docker exec，非交互会话；默认 sh）。</p>
      <div class="shell-input-row">
        <el-input v-model="shellCommand" class="mono" placeholder="例如：ls -la /app" @keyup.enter="runShellCommand" />
        <el-button type="primary" :loading="shellBusy" @click="runShellCommand">执行</el-button>
      </div>
      <el-input v-model="shellOutput" type="textarea" :rows="16" readonly class="log-textarea mono" />
      <template #footer>
        <el-button @click="shellShow = false">关闭</el-button>
        <el-button type="primary" @click="openInteractiveTerminalByName(shellName)">打开交互终端 (TTY)</el-button>
      </template>
    </el-dialog>

    <!-- 保留配置重建容器向导 -->
    <el-dialog v-model="recreateShow" :title="`重建容器 · ${recreateName}`" width="640px" destroy-on-close class="log-dialog">
      <div v-if="recreateLoading" class="muted">正在读取容器配置（镜像 / 端口 / 环境变量 / 挂载）…</div>
      <template v-else>
        <el-alert type="info" :closable="false" show-icon style="margin-bottom:12px"
          description="将按原配置创建新容器：先拉取镜像（确认成功后）→ 停旧容器 → 重命名备份 → 启动新容器；任一步失败自动回滚旧容器。" />
        <el-form label-position="top" size="small">
          <el-form-item label="镜像 Tag（可修改，例如把 nginx:1.25 改为 nginx:latest）">
            <el-input v-model="recreateForm.image" class="mono" :disabled="!recreateForm.image" />
          </el-form-item>
          <el-form-item label="端口映射">
            <div class="mono inspect-list">{{ recreateForm.ports.length ? recreateForm.ports.join(', ') : '无' }}</div>
          </el-form-item>
          <el-form-item label="环境变量">
            <div class="mono inspect-list">{{ recreateForm.env.length ? recreateForm.env.join('\n') : '无' }}</div>
          </el-form-item>
          <el-form-item label="挂载">
            <div class="mono inspect-list">{{ recreateForm.mounts.length ? recreateForm.mounts.join('\n') : '无' }}</div>
          </el-form-item>
          <el-form-item>
            <el-checkbox v-model="recreateForm.pullLatest">拉取最新镜像（重建前先 docker pull）</el-checkbox>
          </el-form-item>
        </el-form>
      </template>
      <template #footer>
        <el-button @click="recreateShow = false">取消</el-button>
        <el-button type="primary" :loading="recreateBusy" :disabled="recreateLoading || !recreateForm.image" @click="confirmRecreate">二次确认并重建</el-button>
      </template>
    </el-dialog>
    </template>
  </div>

  <div v-show="activeTab === 'store'">
    <template v-if="dockerUnsupported">
      <el-alert
        title="Windows 节点暂不支持 Docker 管理"
        type="info"
        show-icon
        :closable="false"
        description="应用商店的部署与管理依赖 Linux 版 Docker，当前 Windows 节点无法使用。请切换到 Linux 节点。"
      />
      <div class="card empty-container-card"><el-empty description="请切换到 Linux 节点后再使用应用商店" /></div>
    </template>
    <DockerStore
      v-else
      :server-id="sid"
      :containers="rows"
      hide-head
      @update:server-id="onStoreServerChange"
      @go-to-containers="activeTab = 'list'; onTabChange('list')"
      @deployed="refresh"
    />
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg } from "../api";
import PageHead from "../components/PageHead.vue";
import ServerPicker from "../components/ServerPicker.vue";
import DockerStore from "./DockerStore.vue";
import { useServers } from "../composables/useServers";
import { createRequestEpoch } from "../utils/requestEpoch";
import { isWindows } from "../utils/nodePlatform";
import { DOCKER_INSTALL_SCRIPT, DOCKER_LOG, DOCKER_START_SCRIPT, dockerProblemKind, runExecAndWait, tailInstallLog } from "../utils/installScripts";
import {
  buildDockerBackgroundJob, composeCommand, containerControlCommand, escapedCommand,
  isValidDockerPath, shellArg, writeComposeFileScript
} from "../utils/dockerDeploy";
const route = useRoute();
const router = useRouter();
const activeTab = ref<"list" | "store">((route.query.tab as string) === "store" ? "store" : "list");

function onTabChange(tab: string | number | boolean | undefined) {
  const query = { ...route.query };
  if (tab === "store") query.tab = "store"; else delete query.tab;
  router.replace({ query });
}
function onServerChange() {
  // 切换节点时清理上一节点的资源与弹窗，避免误操作落到错误机器。
  stopLogAutoRefresh();
  cLogShow.value = false;
  images.value = []; imagesFetchedAt.value = "";
  networks.value = []; volumes.value = [];
  composeProjects.value = []; composeResult.value = null;
  selectedRows.value = []; batchForceDelete.value = false;
  refresh();
}
function onStoreServerChange(newSid: string) { sid.value = newSid; refresh(); }
watch(() => route.query.tab, tab => {
  if (tab === "store" && activeTab.value !== "store") activeTab.value = "store";
  else if (tab !== "store" && activeTab.value !== "list") activeTab.value = "list";
});

const isEmbedded = computed(() => !!route.params.id);
interface DockerPort { HostIp: string; HostPort: string }
interface Stats { ID: string; CPUPerc: string; MemUsage: string; MemPerc: string; NetIO: string; BlockIO: string; PIDs: string }
interface Container { id: string; name: string; image: string; state: string; health: string; started_at: string; restart_count: number; ports?: Record<string, DockerPort[] | null>; stats?: Stats | null }
interface Snapshot { collected_at: string; containers: Container[]; truncated: boolean; warnings: string[]; status?: DockerStatus }
interface DockerStatus { installed: boolean; running: boolean; version?: string }
const { servers, ready: serversReady } = useServers();
const sid = ref("");
const dockerOpCap = computed(() => currentServer.value?.capabilities?.["docker_op.v1"] === true);
interface DockerOpPayload { target?: string; force?: boolean; project_dir?: string; compose_yaml?: string }
/** 结构化 Docker 操作：新 Agent 直接返回 {status, output, error}，离线/超时按失败处理，由调用方决定是否回退。 */
async function runDockerOp(action: string, payload?: DockerOpPayload): Promise<{ ok: boolean; output: string }> {
  if (!sid.value) return { ok: false, output: "未选择服务器" };
  try {
    const { data } = await api.post<{ status?: string; output?: string; error?: string }>(
      `/servers/${encodeURIComponent(sid.value)}/docker/op`,
      { action, ...payload, confirm: true }
    );
    const result = data && typeof data === "object" ? data : {};
    return { ok: result.status === "ok", output: (result.output || result.error || "").trim() };
  } catch (e: unknown) { return { ok: false, output: errMsg(e, "结构化 Docker 操作失败") }; }
}
const snapshot = ref<Snapshot | null>(null);
const loading = ref(false);
const error = ref("");
const requestEpoch = createRequestEpoch();
let controller: AbortController | undefined;
let snapshotServerId = "";
const rows = computed(() => snapshot.value?.containers ?? []);
const warnings = computed(() => snapshot.value?.warnings ?? []);
const dockerStatus = computed<DockerStatus | null>(() => snapshot.value?.status ?? null);
const dockerProblem = computed(() => {
  const fromErr = dockerProblemKind(error.value);
  if (error.value || fromErr !== "other") return fromErr;
  // 快照 status 字段（{installed, running, version}）比错误串更权威地描述现状。
  const st = dockerStatus.value;
  if (st && st.installed === false) return "missing";
  if (st && st.running === false) return "daemon";
  return "other";
});
const instBusy = ref(false);
const installing = ref(false);
const logShow = ref(false);
const logText = ref("");
const logBusy = ref(false);

async function installDocker() {
  const serverId = sid.value;
  if (!serverId) return;
  try {
    await ElMessageBox.confirm("在该机器后台安装 Docker（系统软件源 docker.io，含服务自启）？需要 root 和外网，约 1-3 分钟。", "安装 Docker", { type: "info", confirmButtonText: "开始安装", cancelButtonText: "取消" });
  } catch { return; }
  if (sid.value !== serverId) { ElMessage.warning("服务器已切换，取消安装 Docker"); return; }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(serverId, DOCKER_INSTALL_SCRIPT);
    if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("Docker 已安装，正在刷新快照"); refresh(); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!/INSTALL_STARTED/.test(r.output)) { ElMessage.error("未确认 Docker 安装任务启动"); return; }
    installing.value = true;
    ElMessage.success("安装已在后台开始，2-3 分钟后点“安装进度”查看");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "安装失败")); }
  finally { instBusy.value = false; }
}
async function startDocker() {
  if (!sid.value) return;
  instBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, DOCKER_START_SCRIPT);
    if (!r.ok || /DOCKER_START_FAILED|DOCKER_MISSING/.test(r.output)) { ElMessage.error(errMsg(new Error(r.output), "启动失败")); return; }
    ElMessage.success("Docker 服务已启动"); refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "启动失败")); }
  finally { instBusy.value = false; }
}
async function showProgress() {
  logShow.value = true; logBusy.value = true;
  try {
    logText.value = await tailInstallLog(sid.value, DOCKER_LOG);
    if (/Hello from Docker|Server Version/i.test(logText.value)) { installing.value = false; ElMessage.success("Docker 安装完成"); refresh(); }
  } catch (e: unknown) { logText.value = errMsg(e, "读取进度失败"); }
  finally { logBusy.value = false; }
}

const currentServer = computed(() => servers.value.find(s => s.id === sid.value));
const curServer = currentServer;
// Windows 节点没有 Docker 管理能力：提前拦截，避免下发必然失败的请求。
const dockerUnsupported = computed(() => isWindows(curServer.value));
const cBusy = ref("");
const cLogShow = ref(false);
const cLogName = ref("");
const cLogId = ref("");
const cLogText = ref("");
const cLogLoading = ref(false);
const logLines = ref(100);
interface PortItem { text: string; url?: string }
function portItems(row: Container): PortItem[] {
  const entries = Object.entries(row.ports || {});
  if (!entries.length) return [];
  const res: PortItem[] = [];
  const hostIp = curServer.value?.ipv4 || "127.0.0.1";
  for (const [containerPort, list] of entries) {
    if (!list || !list.length) { res.push({ text: containerPort }); continue; }
    for (const p of list) {
      const hp = p.HostPort;
      const text = `${p.HostIp || "0.0.0.0"}:${hp}->${containerPort}`;
      const proto = containerPort.startsWith("443") ? "https" : "http";
      const targetHost = p.HostIp && p.HostIp !== "0.0.0.0" && p.HostIp !== "::" ? p.HostIp : hostIp;
      res.push({ text, url: hp ? `${proto}://${targetHost}:${hp}` : undefined });
    }
  }
  return res;
}

async function controlContainer(row: Container, action: "start" | "stop" | "restart" | "pause" | "unpause") {
  if (!sid.value) return;
  const actText = { start: "启动", stop: "停止", restart: "重启", pause: "暂停", unpause: "恢复" }[action];
  try {
    await ElMessageBox.confirm(`确认对容器 “${row.name}” 执行 [${actText}] 操作？`, `${actText}容器`, {
      type: action === "stop" ? "warning" : "info", confirmButtonText: `确认${actText}`, cancelButtonText: "取消"
    });
  } catch { return; }
  if (!sid.value) return;
  cBusy.value = row.id;
  try {
    const r = await runExecAndWait(sid.value, containerControlCommand(action, row.name));
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), `${actText}失败`));
    else { ElMessage.success(`容器 “${row.name}” 已${actText}`); void refresh(); }
  } catch (e: unknown) { ElMessage.error(errMsg(e, `${actText}失败`)); }
  finally { cBusy.value = ""; }
}

async function deleteContainer(row: Container, force: boolean): Promise<boolean> {
  if (!sid.value) return false;
  const tip = force
    ? `强制删除容器 “${row.name}”（docker rm -f）。运行中的容器会被立即停止且无法恢复，请确认！`
    : `确认删除容器 “${row.name}”？仅能删除已停止的容器。`;
  try { await ElMessageBox.confirm(tip, force ? "强制删除容器" : "删除容器", { type: "error", confirmButtonText: force ? "确认强制删除" : "确认删除", cancelButtonText: "取消" }); }
  catch { return false; }
  const r = await runExecAndWait(sid.value, containerControlCommand(force ? "rm -f" : "rm", row.name));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "删除失败")); return false; }
  ElMessage.success(`容器 “${row.name}” 已删除`);
  return true;
}

async function viewLogs(row: Container) {
  cLogName.value = row.name; cLogId.value = row.name; cLogText.value = ""; cLogShow.value = true;
  cLogKeyword.value = ""; cLogAutoSec.value = 0; stopLogAutoRefresh();
  await fetchContainerLogs(row.name);
}
function followContainerLogs() {
  if (!sid.value || !cLogName.value) return;
  stopLogAutoRefresh();
  cLogShow.value = false;
  void router.push({
    path: `/servers/${encodeURIComponent(sid.value)}/logs`,
    query: { source: "docker", service: cLogName.value },
  });
}
async function fetchContainerLogs(name: string) {
  if (!sid.value || !name) return;
  cLogLoading.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "logs", `--tail=${logLines.value}`, name]));
    if (!r.ok) throw new Error(r.output || "Agent 未确认日志读取成功");
    cLogText.value = r.output || "（无日志输出）";
  } catch (e: unknown) { cLogText.value = errMsg(e, "获取日志失败"); }
  finally { cLogLoading.value = false; }
}

// ---- 日志自动刷新 / 高亮 / 下载 ----
const cLogAutoSec = ref(0); // 0=关闭，3=3s，5=5s
const cLogKeyword = ref("");
let logTimer: number | undefined;
function stopLogAutoRefresh() {
  if (logTimer) { window.clearInterval(logTimer); logTimer = undefined; }
}
function startLogAutoRefresh() {
  stopLogAutoRefresh();
  const sec = cLogAutoSec.value;
  if (!sec || !cLogShow.value) return;
  logTimer = window.setInterval(() => {
    if (!cLogShow.value || !cLogId.value || cLogLoading.value) return;
    void fetchContainerLogs(cLogId.value);
  }, sec * 1000);
}
function onLogAutoRefreshChange() {
  if (cLogAutoSec.value) startLogAutoRefresh(); else stopLogAutoRefresh();
}
const escapeHtml = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const highlightedLog = computed(() => {
  const text = cLogText.value;
  const kw = cLogKeyword.value.trim();
  if (!kw) return escapeHtml(text);
  const re = new RegExp(kw.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
  let out = ""; let last = 0; let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    out += escapeHtml(text.slice(last, m.index)) + `<mark class="log-hit">${escapeHtml(m[0])}</mark>`;
    last = m.index + m[0].length;
    if (m[0].length === 0) re.lastIndex++;
  }
  return out + escapeHtml(text.slice(last));
});
const logMatchCount = computed(() => {
  const kw = cLogKeyword.value.trim();
  if (!kw || !cLogText.value) return 0;
  const re = new RegExp(kw.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
  return (cLogText.value.match(re) || []).length;
});
function downloadLog() {
  if (!cLogText.value) return;
  const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
  const safeName = (cLogName.value || "container").replace(/[^a-zA-Z0-9_.-]/g, "_");
  const blob = new Blob([cLogText.value], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url; a.download = `${safeName}-${stamp}.log`;
  document.body.appendChild(a); a.click(); a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// ---- Inspect ----
interface InspectData {
  Id: string; Image: string; Status: string; Env: string[]; Ports: Record<string, string[]>;
  Mounts: { Source: string; Destination: string; Mode: string }[];
  Networks: Record<string, { IPAddress?: string }>; Cmd: string; Entrypoint: string;
}
const inspectShow = ref(false);
const inspectLoading = ref(false);
const inspectName = ref("");
const inspectData = ref<InspectData>({ Id: "", Image: "", Status: "", Env: [], Ports: {}, Mounts: [], Networks: {}, Cmd: "", Entrypoint: "" });
async function viewInspect(row: Container) {
  if (!sid.value) return;
  inspectName.value = row.name;
  inspectShow.value = true;
  inspectLoading.value = true;
  const script = [
    "set -eu",
    `docker inspect ${shellArg(row.name)} > /tmp/panel-inspect.json`,
    "cat /tmp/panel-inspect.json",
    "rm -f /tmp/panel-inspect.json"
  ].join("\n");
  try {
    const r = await runExecAndWait(sid.value, script, 8);
    if (!r.ok) throw new Error(r.output || "docker inspect 失败");
    const arr = JSON.parse(r.output.slice(r.output.indexOf("["), r.output.lastIndexOf("]") + 1)) as Record<string, unknown>[];
    const raw = arr[0] || {};
    const cfg = (raw.Config || {}) as Record<string, unknown>;
    const state = (raw.State || {}) as Record<string, unknown>;
    const net = (raw.NetworkSettings || {}) as Record<string, unknown>;
    const ports: Record<string, string[]> = {};
    for (const [k, v] of Object.entries((net.Ports || {}) as Record<string, unknown>)) {
      ports[k] = Array.isArray(v) ? (v as { HostIp?: string; HostPort?: string }[]).map(p => `${p.HostIp || "0.0.0.0"}:${p.HostPort || ""}`) : [];
    }
    const cmd = cfg.Cmd as string[] | undefined;
    const entry = cfg.Entrypoint as string[] | undefined;
    inspectData.value = {
      Id: String(raw.Id || ""), Image: String(cfg.Image || ""), Status: String(state.Status || ""),
      Env: Array.isArray(cfg.Env) ? cfg.Env as string[] : [], Ports: ports,
      Mounts: Array.isArray(raw.Mounts) ? (raw.Mounts as InspectData["Mounts"]) : [],
      Networks: (net.Networks || {}) as InspectData["Networks"],
      Cmd: cmd?.join(" ") || "", Entrypoint: entry?.join(" ") || ""
    };
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "读取容器详情失败"));
    inspectData.value = { Id: "", Image: "", Status: "", Env: [], Ports: {}, Mounts: [], Networks: {}, Cmd: "", Entrypoint: "" };
  } finally { inspectLoading.value = false; }
}

// ---- 交互终端 (TTY) ----
// 直接跳转终端页并由 ?cmd= 在 WS 连接成功后一次性下发 docker exec -it ...。
function openInteractiveTerminalByName(name: string) {
  if (!sid.value || !name) return;
  const cmd = `docker exec -it ${name} sh -c 'command -v bash >/dev/null && exec bash || exec sh'`;
  shellShow.value = false;
  void router.push({ path: `/servers/${encodeURIComponent(sid.value)}/terminal`, query: { cmd } });
}
function openInteractiveTerminal(row: Container) { openInteractiveTerminalByName(row.name); }

// ---- 容器 Shell ----
const shellShow = ref(false);
const shellName = ref("");
const shellCommand = ref("");
const shellOutput = ref("");
const shellBusy = ref(false);
function openShell(row: Container) { shellName.value = row.name; shellCommand.value = ""; shellOutput.value = ""; shellShow.value = true; }
async function runShellCommand() {
  const cmd = shellCommand.value.trim();
  if (!cmd || !sid.value) return;
  shellBusy.value = true;
  try {
    // 命令作为单个 shell 参数传入 sh -c，避免命令串进入外层脚本。
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "exec", shellName.value, "sh", "-c", cmd]));
    shellOutput.value = r.ok ? (r.output || "（无输出）") : errMsg(new Error(r.output), "执行失败");
  } catch (e: unknown) { shellOutput.value = errMsg(e, "执行失败"); }
  finally { shellBusy.value = false; }
}

// ---- 保留配置重建容器 ----
interface RecreateConfig {
  image: string; ports: string[]; env: string[]; mounts: string[];
  cmd: string[]; entrypoint: string[]; networkMode: string; restartPolicy: string; pullLatest?: boolean;
}
const recreateShow = ref(false);
const recreateLoading = ref(false);
const recreateBusy = ref(false);
const recreateName = ref("");
const recreateForm = ref<RecreateConfig>({ image: "", ports: [], env: [], mounts: [], cmd: [], entrypoint: [], networkMode: "", restartPolicy: "", pullLatest: true });

function emptyRecreate(): RecreateConfig {
  return { image: "", ports: [], env: [], mounts: [], cmd: [], entrypoint: [], networkMode: "", restartPolicy: "", pullLatest: true };
}
async function openRecreate(row: Container) {
  if (!sid.value) return;
  const serverId = sid.value;
  recreateName.value = row.name;
  recreateForm.value = { ...emptyRecreate(), image: row.image };
  recreateShow.value = true;
  recreateLoading.value = true;
  const script = ["set -eu", `docker inspect ${shellArg(row.name)}`].join("\n");
  try {
    const r = await runExecAndWait(serverId, script, 10);
    if (!r.ok) throw new Error(r.output || "docker inspect 失败");
    const begin = r.output.indexOf("[");
    const end = r.output.lastIndexOf("]");
    if (begin < 0 || end <= begin) throw new Error("docker inspect 返回格式异常");
    const arr = JSON.parse(r.output.slice(begin, end + 1)) as Record<string, any>[];
    const raw = arr[0] || {};
    const cfg = (raw.Config || {}) as Record<string, any>;
    const hc = (raw.HostConfig || {}) as Record<string, any>;
    const ports: string[] = [];
    for (const [key, bindings] of Object.entries((hc.PortBindings || {}) as Record<string, any[]>)) {
      for (const b of bindings || []) {
        ports.push(`${b.HostIp ? `${b.HostIp}:` : ""}${b.HostPort || ""}:${key}`);
      }
    }
    const mounts: string[] = [];
    for (const m of (raw.Mounts || []) as Record<string, any>[]) {
      mounts.push(`${m.Source}:${m.Destination}${m.RW === false ? ":ro" : ""}`);
    }
    if (sid.value !== serverId) return;
    recreateForm.value = {
      image: String(cfg.Image || row.image),
      ports,
      env: Array.isArray(cfg.Env) ? cfg.Env as string[] : [],
      mounts,
      cmd: Array.isArray(cfg.Cmd) ? cfg.Cmd as string[] : [],
      entrypoint: Array.isArray(cfg.Entrypoint) ? cfg.Entrypoint as string[] : [],
      networkMode: String(hc.NetworkMode || ""),
      restartPolicy: String((hc.RestartPolicy || {}).Name || ""),
    };
  } catch (e) {
    ElMessage.error(errMsg(e, "读取容器配置失败，无法重建"));
    recreateShow.value = false;
  } finally { recreateLoading.value = false; }
}

/** 构造安全重建脚本：pull → 停旧 → 备份 → 按原配置启动 → 校验；失败自动回滚。 */
function buildRecreateScript(name: string, cfg: RecreateConfig): string {
  const bak = `${name}_bak_${Date.now()}`;
  const args: string[] = ["docker", "run", "-d", "--name", shellArg(name)];
  if (cfg.networkMode && cfg.networkMode !== "default" && cfg.networkMode !== "bridge") {
    args.push("--network", shellArg(cfg.networkMode));
  }
  if (cfg.restartPolicy && cfg.restartPolicy !== "no") args.push("--restart", shellArg(cfg.restartPolicy));
  for (const p of cfg.ports) args.push("-p", shellArg(p));
  for (const v of cfg.mounts) args.push("-v", shellArg(v));
  for (const e of cfg.env) args.push("-e", shellArg(e));
  if (cfg.entrypoint.length) args.push("--entrypoint", shellArg(cfg.entrypoint[0]), ...cfg.entrypoint.slice(1).map(shellArg));
  args.push(shellArg(cfg.image));
  for (const c of cfg.cmd) args.push(shellArg(c));
  const pull = "true"; // pull 在 confirmRecreate 中独立执行并确认成功，避免长耗时操作阻塞重建脚本。
  return [
    "set -eu",
    `OLD=${shellArg(name)}`,
    `BAK=${shellArg(bak)}`,
    `WASRUN=$(docker inspect -f '{{.State.Running}}' "$OLD" 2>/dev/null || echo false)`,
    pull,
    'docker stop "$OLD" >/dev/null 2>&1 || true',
    'if ! docker rename "$OLD" "$BAK" >/dev/null 2>&1; then echo "RECREATE_FAIL:rename"; exit 1; fi',
    'rollback() { docker rm -f "$OLD" >/dev/null 2>&1 || true; docker rename "$BAK" "$OLD" >/dev/null 2>&1 || true; if [ "$WASRUN" = true ]; then docker start "$OLD" >/dev/null 2>&1 || true; fi; }',
    `if ! NEWID=$(${args.join(" ")} 2>&1); then echo "RUN_OUTPUT:$NEWID"; rollback; echo 'RECREATE_FAIL:run'; exit 1; fi`,
    'sleep 1',
    `if ! docker inspect -f '{{.State.Running}}' "$OLD" 2>/dev/null | grep -q true; then echo 'RECREATE_FAIL:verify'; rollback; exit 1; fi`,
    'echo "RECREATE_OK:$NEWID"',
  ].join("\n");
}

async function confirmRecreate() {
  const cfg = recreateForm.value;
  if (!sid.value || !cfg.image) return;
  if (!/^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$/.test(cfg.image)) { ElMessage.error("镜像名:Tag 不合法"); return; }
  try {
    await ElMessageBox.confirm(
      `确认将容器「${recreateName.value}」按原配置重建为镜像 ${cfg.image}${cfg.pullLatest ? '（先拉取最新镜像）' : ''}？旧容器会先停止并改名备份，任一步失败自动回滚。`,
      "二次确认：重建容器", { type: "warning", confirmButtonText: "确认重建", cancelButtonText: "取消" }
    );
  } catch { return; }
  const serverId = sid.value;
  recreateBusy.value = true;
  try {
    if (cfg.pullLatest) {
      ElMessage.info("正在拉取最新镜像，成功后才开始重建…");
      const pull = await runExecAndWait(serverId, escapedCommand(["docker", "pull", cfg.image]), 25);
      if (!pull.ok) {
        ElMessage.error(`镜像拉取失败，已中止重建（旧容器未改动）：${pull.output.slice(-300)}`);
        return;
      }
    }
    const r = await runExecAndWait(serverId, buildRecreateScript(recreateName.value, cfg), 25);
    if (/RECREATE_OK/.test(r.output)) {
      ElMessage.success(`容器「${recreateName.value}」已按原配置重建`);
      recreateShow.value = false;
    } else {
      const reason = (r.output.match(/RECREATE_FAIL:\w+/) || ["未知原因"])[0];
      ElMessage.error(`重建失败（${reason}），旧容器已尝试回滚：${r.output.slice(-300)}`);
    }
    if (sid.value === serverId) void refresh();
  } catch (e) { ElMessage.error(errMsg(e, "重建失败")); }
  finally { recreateBusy.value = false; }
}

async function onRowCommand(cmd: string, row: Container) {
  if (cmd === "pause" || cmd === "unpause") await controlContainer(row, cmd);
  else if (cmd === "logs") await viewLogs(row);
  else if (cmd === "inspect") await viewInspect(row);
  else if (cmd === "shell") openShell(row);
  else if (cmd === "tty") openInteractiveTerminal(row);
  else if (cmd === "recreate") await openRecreate(row);
  else if (cmd === "delete") {
    const force = row.state === "running";
    if (await deleteContainer(row, force)) void refresh();
  }
}

// ---- 批量操作 ----
const selectionRef = ref<{ clearSelection(): void } | null>(null);
const selectedRows = ref<Container[]>([]);
const batchBusy = ref(false);
const batchForceDelete = ref(false);
function onSelectionChange(rows: Container[]) {
  selectedRows.value = rows;
  // 选择清空后恢复默认（非强制），避免「强制删除」状态被无意带到下一批操作。
  if (!rows.length) batchForceDelete.value = false;
}
async function batchControl(action: "start" | "stop" | "delete") {
  if (!selectedRows.value.length || !sid.value) return;
  const list = [...selectedRows.value];
  const label = { start: "启动", stop: "停止", delete: "删除" }[action];
  const force = action === "delete" && batchForceDelete.value;
  const running = action === "delete" ? list.filter(c => c.state === "running").length : 0;
  const tip = action !== "delete"
    ? `确认批量${label} ${list.length} 个容器？`
    : force
      ? `将以 rm -f 强制删除 ${list.length} 个容器${running ? `（其中 ${running} 个正在运行，会被立即停止）` : ""}，无法恢复，请确认！`
      : `将删除 ${list.length} 个容器（仅限已停止容器${running ? `，当前有 ${running} 个运行中，会删除失败` : ""}）。如需删除运行中容器，请勾选「强制删除」。`;
  try {
    await ElMessageBox.confirm(tip, `批量${label}`, { type: action === "delete" ? "error" : "warning", confirmButtonText: force ? "确认强制删除" : `确认${label}`, cancelButtonText: "取消" });
  } catch { return; }
  batchBusy.value = true;
  const serverId = sid.value;
  let ok = 0;
  const failures: string[] = [];
  try {
    for (const row of list) {
      if (sid.value !== serverId) { ElMessage.warning("服务器已切换，已中止批量操作"); break; }
      if (action === "delete") {
        const r = await runExecAndWait(serverId, containerControlCommand(force ? "rm -f" : "rm", row.name));
        if (r.ok) ok++; else failures.push(`${row.name}：${r.output.trim().slice(0, 120) || "失败"}`);
      } else {
        const r = await runExecAndWait(serverId, containerControlCommand(action, row.name));
        if (r.ok) ok++; else failures.push(`${row.name}：${r.output.trim().slice(0, 120) || "失败"}`);
      }
    }
    ElMessage[ok === list.length ? "success" : "warning"](`批量${label}完成：${ok}/${list.length} 个成功`);
    if (failures.length) {
      // 失败明细可复制排查：常见原因是运行中容器未强制删除。
      void ElMessageBox.alert(failures.slice(0, 12).join("\n") + (failures.length > 12 ? `\n… 另有 ${failures.length - 12} 条` : ""), `批量${label}失败明细`, { type: "warning" }).catch(() => {});
    }
    selectionRef.value?.clearSelection();
    void refresh();
  } finally { batchBusy.value = false; }
}

// ---- 过滤与自动刷新 ----
const stateFilter = ref("all");
const keyword = ref("");
const autoRefresh = ref(false);
let refreshTimer: number | undefined;
const filteredRows = computed(() => {
  const q = keyword.value.trim().toLowerCase();
  return rows.value.filter(c => {
    if (stateFilter.value === "running" && c.state !== "running") return false;
    if (stateFilter.value === "exited" && c.state !== "exited" && c.state !== "dead") return false;
    return !q || c.name.toLowerCase().includes(q) || c.image.toLowerCase().includes(q) || c.id.toLowerCase().includes(q);
  });
});
function onAutoRefreshChange(on: boolean) {
  if (refreshTimer) { window.clearInterval(refreshTimer); refreshTimer = undefined; }
  if (on) refreshTimer = window.setInterval(() => { if (activeTab.value === "list" && sid.value) void refresh(false); }, 15000);
}

// ---- 镜像管理 ----
interface ImageRow { Repository: string; Tag: string; ID: string; CreatedSince: string; Size: string }
const images = ref<ImageRow[]>([]);
const newImage = ref("");
const imageBusy = ref(false);
const imagesFetchedAt = ref("");
async function fetchImages(manual = false) {
  if (!sid.value) return;
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker images --format '{{json .}}'", 8);
    if (!r.ok) throw new Error(r.output);
    images.value = r.output.split(/\r?\n/).filter(Boolean).map(line => {
      try { return JSON.parse(line) as ImageRow; } catch { return null; }
    }).filter((x): x is ImageRow => !!x);
    imagesFetchedAt.value = new Date().toLocaleTimeString();
    if (manual) ElMessage.success(`镜像列表已刷新（${images.value.length} 个）`);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "获取镜像列表失败")); }
  finally { imageBusy.value = false; }
}
async function pullImage() {
  const name = newImage.value.trim();
  if (!sid.value || !name || !/^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$/.test(name)) { ElMessage.error("镜像名:Tag 不合法"); return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "pull", name]), 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "拉取失败"));
    else { ElMessage.success("镜像已拉取"); newImage.value = ""; await fetchImages(); }
  } finally { imageBusy.value = false; }
}
async function removeImage(row: ImageRow) {
  if (!sid.value) return;
  const refName = `${row.Repository}:${row.Tag}`;
  try { await ElMessageBox.confirm(`确认删除镜像 “${refName}”？如有容器正在使用将失败。`, "删除镜像", { type: "warning" }); }
  catch { return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "rmi", row.ID]));
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
    else { ElMessage.success("镜像已删除"); await fetchImages(); }
  } finally { imageBusy.value = false; }
}
async function pruneImages() {
  if (!sid.value) return;
  try { await ElMessageBox.confirm("确认清理所有无用悬空镜像（docker image prune -f）？", "清理镜像", { type: "warning" }); }
  catch { return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker image prune -f", 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "清理失败"));
    else { ElMessage.success(r.output.trim() || "清理完成"); await fetchImages(); }
  } finally { imageBusy.value = false; }
}

// ---- 网络与存储卷 ----
interface NetworkRow { Name: string; Driver: string; Scope: string; Subnet?: string }
interface VolumeRow { Name: string; Driver: string; Mountpoint: string }
const networks = ref<NetworkRow[]>([]);
const volumes = ref<VolumeRow[]>([]);
const newNetwork = ref("");
const newVolume = ref("");
function validResourceName(name: string): boolean { return /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(name); }
const networksBusy = ref(false);
async function fetchNetworksVolumes(manual = false) {
  if (!sid.value) return;
  const serverId = sid.value;
  networksBusy.value = true;
  try {
    const r1 = await runExecAndWait(serverId, 'ids=$(docker network ls -q) || exit; if [ -n "$ids" ]; then docker network inspect $ids; else printf "[]\\n"; fi', 8);
    const r2 = await runExecAndWait(serverId, "docker volume ls --format '{{json .}}'", 8);
    if (sid.value !== serverId) return;
    if (r1.ok) {
      try {
        const rows = JSON.parse(r1.output) as (NetworkRow & { IPAM?: { Config?: { Subnet?: string }[] } })[];
        networks.value = rows.map(row => ({ Name: row.Name, Driver: row.Driver, Scope: row.Scope, Subnet: row.IPAM?.Config?.map(c => c.Subnet).filter(Boolean).join(", ") || "" }));
      } catch (e) { ElMessage.error(errMsg(e, "读取 Docker 网络失败")); }
    }
    if (r2.ok) volumes.value = r2.output.split(/\r?\n/).filter(Boolean).map(line => {
      try { return JSON.parse(line) as VolumeRow; } catch { return null; }
    }).filter((x): x is VolumeRow => !!x);
    if (manual) ElMessage.success(`已刷新：${networks.value.length} 个网络 / ${volumes.value.length} 个存储卷`);
  } finally { networksBusy.value = false; }
}
async function createNetwork() {
  const name = newNetwork.value.trim();
  if (!validResourceName(name)) { ElMessage.error("网络名称不合法"); return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "network", "create", name]));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "创建网络失败")); return; }
  newNetwork.value = ""; ElMessage.success("网络已创建"); await fetchNetworksVolumes();
}
async function removeNetwork(row: NetworkRow) {
  try { await ElMessageBox.confirm(`确认删除网络 “${row.Name}”？`, "删除网络", { type: "warning" }); } catch { return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "network", "rm", row.Name]));
  if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
  else { ElMessage.success("网络已删除"); await fetchNetworksVolumes(); }
}
async function createVolume() {
  const name = newVolume.value.trim();
  if (!validResourceName(name)) { ElMessage.error("卷名称不合法"); return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "volume", "create", name]));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "创建卷失败")); return; }
  newVolume.value = ""; ElMessage.success("存储卷已创建"); await fetchNetworksVolumes();
}
async function removeVolume(row: VolumeRow) {
  try { await ElMessageBox.confirm(`确认删除存储卷 “${row.Name}”？卷内数据将无法恢复。`, "删除存储卷", { type: "error" }); } catch { return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "volume", "rm", row.Name]));
  if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
  else { ElMessage.success("存储卷已删除"); await fetchNetworksVolumes(); }
}

// ---- Compose ----
interface ComposeRow { Name: string; Status: string; ConfigFiles: string }
const composeProjects = ref<ComposeRow[]>([]);
const composeProject = ref("");
const composeYaml = ref("");
const composeBusy = ref(false);
const composeRowBusy = ref("");
interface ComposeResult { ok: boolean; label: string; output: string }
const composeResult = ref<ComposeResult | null>(null);
async function fetchComposeProjects() {
  if (!sid.value) return;
  composeBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker compose ls --format json", 8);
    if (!r.ok) throw new Error(r.output);
    composeProjects.value = r.output.split(/\r?\n/).filter(Boolean).map(line => {
      try {
        const o = JSON.parse(line) as ComposeRow;
        return { Name: o.Name || "", Status: o.Status || "", ConfigFiles: o.ConfigFiles || "" };
      } catch { return null; }
    }).filter((x): x is ComposeRow => !!x);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "获取 Compose 项目失败")); }
  finally { composeBusy.value = false; }
}

/** 从 compose ls 的 ConfigFiles 中取出第一个合法绝对路径；多文件时取首个即可定位项目。 */
function composeFileOf(row: ComposeRow): string | null {
  const first = (row.ConfigFiles || "").split(",").map(s => s.trim()).filter(Boolean)[0];
  return first && isValidDockerPath(first) ? first : null;
}

type ComposeAction = "up" | "restart" | "pull" | "down";
async function composeAction(row: ComposeRow, action: ComposeAction) {
  if (!sid.value || composeRowBusy.value) return;
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(row.Name)) { ElMessage.error("项目名称不合法，已阻止操作"); return; }
  const file = composeFileOf(row);
  if (!file) { ElMessage.error("未找到该项目合法的 docker-compose.yml 路径"); return; }
  const label = { up: "up -d（启动/更新）", restart: "restart（重启）", pull: "pull（拉取镜像）", down: "down（停止并移除）" }[action];
  if (action === "down") {
    try {
      await ElMessageBox.confirm(
        `确认对 Compose 项目 “${row.Name}” 执行 down？将停止并移除该项目创建的所有容器与网络（命名卷默认保留），无法自动撤销。`,
        "停止并移除 Compose 项目",
        { type: "error", confirmButtonText: "确认 down", cancelButtonText: "取消" }
      );
    } catch { return; }
  }
  const serverId = sid.value;
  composeRowBusy.value = row.Name;
  composeResult.value = null;
  try {
    const cmd = action === "up" || action === "down"
      ? composeCommand(action === "up" ? "up -d" : "down", file)
      : escapedCommand(["docker", "compose", "-f", file, action]);
    const r = await runExecAndWait(serverId, cmd, 20);
    composeResult.value = { ok: r.ok, label: `${row.Name} · ${label}`, output: (r.output || "").trim().slice(-4000) || (r.ok ? "（无输出）" : "命令未返回输出") };
    if (r.ok) ElMessage.success(`Compose 项目 “${row.Name}” 已执行 ${label}`);
    else ElMessage.error(errMsg(new Error(r.output), `Compose ${action} 失败`));
    if (sid.value !== serverId) return;
    await fetchComposeProjects();
    void refresh(false);
  } catch (e: unknown) {
    composeResult.value = { ok: false, label: `${row.Name} · ${label}`, output: errMsg(e, "执行失败") };
    ElMessage.error(errMsg(e, `Compose ${action} 失败`));
  } finally { composeRowBusy.value = ""; }
}
async function deployCompose() {
  const project = composeProject.value.trim();
  const yaml = composeYaml.value.trim();
  if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(project)) { ElMessage.error("项目名称只允许小写字母、数字和连字符"); return; }
  if (!yaml) { ElMessage.error("请填写 docker-compose.yml 内容"); return; }
  if (!isValidDockerPath(`/opt/server-panel/compose/${project}/docker-compose.yml`)) { ElMessage.error("项目路径不合法"); return; }
  const file = `/opt/server-panel/compose/${project}/docker-compose.yml`;
  composeBusy.value = true;
  try {
    const script = [writeComposeFileScript(file, yaml), composeCommand("up -d", file), "echo 'COMPOSE_DEPLOYED'"].join("\n");
    const r = await runExecAndWait(sid.value, script, 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "Compose 部署失败"));
    else { ElMessage.success("Compose 项目已启动"); await fetchComposeProjects(); void refresh(); }
  } catch (e: unknown) { ElMessage.error(errMsg(e, "Compose 部署失败")); }
  finally { composeBusy.value = false; }
}

const managerTab = ref("containers");
async function onManagerTabChange(tab: string | number) {
  // Windows 节点跳转 Tab 时直接提示，不发必败请求。
  if (dockerUnsupported.value) { ElMessage.info("Windows 节点暂不支持 Docker 管理"); return; }
  if (!sid.value) return;
  if (tab === "images") await fetchImages();
  if (tab === "networks") await fetchNetworksVolumes();
  if (tab === "compose") await fetchComposeProjects();
}

async function copyStr(text: string) {
  if (!text) return;
  try { await navigator.clipboard.writeText(text); ElMessage.success("已复制到剪贴板"); }
  catch { ElMessage.warning("复制失败，请手动选择复制"); }
}
function shortId(id: string): string { return id.length === 64 ? id.slice(0, 12) : id; }
function stateType(state: string): "success" | "danger" | "warning" | "info" {
  return state === "running" ? "success" : state === "restarting" || state === "paused" ? "warning" : state === "dead" ? "danger" : "info";
}
function utc(value?: string): string { return value && !value.startsWith("0001-") ? new Date(value).toISOString().replace("T", " ").slice(0, 19) : "—"; }

async function refresh(clear = true) {
  const serverId = sid.value;
  if (!serverId) return;
  // Windows 节点不发起 Docker 快照请求，直接给出明确提示。
  if (isWindows(curServer.value)) {
    controller?.abort();
    snapshot.value = null;
    snapshotServerId = serverId;
    loading.value = false;
    error.value = "";
    return;
  }
  if (loading.value && snapshotServerId === serverId) return;
  const request = requestEpoch.issue();
  controller?.abort();
  const active = new AbortController();
  controller = active;
  if (clear && snapshotServerId !== serverId) snapshot.value = null;
  snapshotServerId = serverId;
  error.value = "";
  loading.value = true;
  const deadline = Date.now() + 120000;
  let trace: string | undefined;
  try {
    while (requestEpoch.isCurrent(request) && !active.signal.aborted && Date.now() < deadline) {
      const res = await api.get<Snapshot | { trace: string; status: string }>(`/servers/${encodeURIComponent(serverId)}/docker`, {
        signal: active.signal, timeout: 25000, params: trace ? { trace } : undefined
      });
      if (!requestEpoch.isCurrent(request)) return;
      if (res.status === 202 && "trace" in res.data) {
        trace = res.data.trace;
        continue;
      }
      if ("containers" in res.data) snapshot.value = res.data;
      return;
    }
    if (requestEpoch.isCurrent(request) && !active.signal.aborted) error.value = "容器快照采集超时，请刷新重试";
  } catch (e) { if (requestEpoch.isCurrent(request) && !active.signal.aborted) error.value = errMsg(e, "容器快照获取失败"); }
  finally { if (requestEpoch.isCurrent(request)) loading.value = false; }
}
onMounted(() => {
  if (route.params.id && typeof route.params.id === "string") { sid.value = route.params.id; void refresh(); }
});
watch([servers, serversReady], ([list, ready]) => {
  if (!ready || sid.value || !list.length) return;
  const first = list.find(s => s.status === "online");
  if (first) { sid.value = first.id; void refresh(); }
}, { immediate: true });
watch(() => route.params.id, newId => {
  if (newId && typeof newId === "string" && newId !== sid.value) { sid.value = newId; void refresh(); }
});
// 服务器元数据晚于快照请求到达时，若发现是 Windows 节点则立刻中止并清理，避免留下必败请求的错误。
watch(curServer, s => {
  if (!s || !isWindows(s)) return;
  requestEpoch.invalidate();
  controller?.abort();
  snapshot.value = null;
  error.value = "";
  loading.value = false;
  stopLogAutoRefresh();
  cLogShow.value = false;
});
watch(() => managerTab.value, () => {});
onUnmounted(() => {
  requestEpoch.invalidate(); controller?.abort();
  if (refreshTimer) window.clearInterval(refreshTimer);
  stopLogAutoRefresh();
});
// 日志弹窗关闭（含 v-model 置 false）时立即清理自动刷新定时器。
watch(cLogShow, show => { if (!show) stopLogAutoRefresh(); });
</script>
<style scoped>
.embedded-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; gap: 12px; flex-wrap: wrap; }
.embedded-title { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.embedded-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.head-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sub-lead { font-size: 16px; font-weight: 700; color: var(--ink); }
.dockact { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.docker-guide { display: flex; justify-content: space-between; align-items: center; gap: 14px; flex-wrap: wrap; padding: 12px 16px; margin-bottom: 12px; border: 1px solid var(--border); border-left: 3px solid var(--warning, #e6a23c); border-radius: 8px; background: var(--hover); }
.docker-guide-main strong { display: block; font-size: 14px; margin-bottom: 4px; }
.docker-guide-main p { margin: 0; font-size: 12px; max-width: 640px; }
.batch-force { display: inline-flex; align-items: center; gap: 6px; margin-left: auto; }
.batch-force .hint { font-size: 12px; }
.table-wrap { overflow-x: auto; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
.taggap { margin-left: 6px; }
:deep(.el-table .el-tag) { border: 1px solid var(--card-border); font-weight: 600; }
.ports-wrap { display: flex; flex-direction: column; gap: 4px; }
.port-link { color: var(--brand); text-decoration: none; font-weight: 600; font-size: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.port-link:hover { color: var(--info); text-decoration: underline; }
.port-text { font-size: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--ink-2); }
.table-top-bar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; padding: 8px 14px; border-bottom: 1px solid var(--border); }
.font-13 { font-size: 13px; }
.table-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.empty-container-card { padding: 24px 0; margin-top: 12px; }
.batch-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 8px 14px; background: var(--hover); border-bottom: 1px solid var(--border); }
.manager-tabs :deep(.el-tabs__content) { padding-top: 4px; }
.split-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
@media (max-width: 1100px) { .split-grid { grid-template-columns: 1fr; } }
.compose-card { padding: 14px 18px; }
.compose-card h3 { margin: 0 0 12px; font-size: 13px; color: var(--ink-3); font-weight: 600; }
.log-dialog :deep(.el-dialog__body) { padding: 12px 20px 16px; }
.log-dialog-toolbar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; }
.log-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.log-view { max-height: 52vh; overflow: auto; background: var(--term-bg); border: 1px solid var(--border); border-radius: 6px; }
.log-pre { margin: 0; padding: 10px 12px; color: var(--term-fg); line-height: 1.6; white-space: pre-wrap; word-break: break-all; font-size: 12px; }
.log-empty { padding: 14px; font-size: 12px; }
.log-match { margin-top: 6px; font-size: 12px; }
.log-view :deep(.log-hit), .log-hit { background: #f7b500; color: #1a1a1a; border-radius: 2px; padding: 0 1px; }
.compose-result { margin-top: 10px; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; }
.compose-result.ok { border-left: 3px solid var(--success, #67c23a); }
.compose-result.fail { border-left: 3px solid var(--danger, #f56c6c); }
.compose-result-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 6px 10px; background: var(--hover); font-size: 12px; font-weight: 600; }
.compose-result-body { margin: 0; padding: 8px 10px; max-height: 220px; overflow: auto; background: var(--term-bg); color: var(--term-fg); white-space: pre-wrap; word-break: break-all; font-size: 12px; }
.dialog-note { margin: 0 0 10px; }
.log-textarea :deep(.el-textarea__inner) { background: var(--term-bg); color: var(--term-fg); border-color: var(--border); line-height: 1.6; }
.inspect-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px 20px; max-height: 60vh; overflow: auto; }
.inspect-section { background: var(--hover); border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; }
.inspect-section h4 { margin: 0 0 8px; font-size: 13px; color: var(--ink); }
.inspect-section p { margin: 4px 0; font-size: 12px; }
.inspect-list { max-height: 160px; overflow: auto; line-height: 1.6; word-break: break-all; white-space: pre-wrap; }
.shell-input-row { display: flex; gap: 8px; margin-bottom: 10px; }
</style>
