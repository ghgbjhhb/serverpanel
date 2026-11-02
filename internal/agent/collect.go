// Package agent 子服务器 Agent：指标采集 + WS 长连接 + 命令执行。
// 复用：shirou/gopsutil 采集（与哪吒同源），creack/pty 做终端，
// 防火墙/realm/frp 全部调用系统原生工具，不自研。
package agent

import (
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/load"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/net"
	"github.com/shirou/gopsutil/v3/process"
)

// HostInfo 采集主机静态信息。
func HostInfo() proto.HostInfo {
	h := proto.HostInfo{}
	if hi, err := host.Info(); err == nil {
		h.Hostname = hi.Hostname
		h.OS = hi.OS
		h.Platform = hi.Platform
		h.Kernel = hi.KernelVersion
		h.Arch = hi.KernelArch
		h.BootTime = hi.BootTime
	}
	if ci, err := cpu.Info(); err == nil && len(ci) > 0 {
		h.CPUModel = ci[0].ModelName
		h.CPUCores = int(ci[0].Cores)
	}
	if n, err := cpu.Counts(true); err == nil {
		h.CPUCores = n
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		h.MemTotal = vm.Total
	}
	if sm, err := mem.SwapMemory(); err == nil {
		h.SwapTotal = sm.Total
	}
	return h
}

var (
	netMu     sync.Mutex
	lastNet   net.IOCountersStat
	lastNetAt time.Time

	diskMu        sync.Mutex
	lastDiskRead  uint64
	lastDiskWrite uint64
	lastDiskAt    time.Time
)

// Sample 采集一次动态指标（cpu.Percent(0) 相对上次调用，不阻塞 1s）。
// 线程安全：net/disk 基线受互斥锁保护，gopsutil 调用本身无共享状态。
func Sample() proto.MetricsPayload {
	m := proto.MetricsPayload{Timestamp: time.Now().Unix()}
	if pct, err := cpu.Percent(0, false); err == nil && len(pct) > 0 {
		m.CPUUsage = pct[0]
	}
	if avg, err := load.Avg(); err == nil {
		m.Load1, m.Load5, m.Load15 = avg.Load1, avg.Load5, avg.Load15
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		m.MemTotal, m.MemUsed, m.MemAvail = vm.Total, vm.Used, vm.Available
	}
	if sm, err := mem.SwapMemory(); err == nil {
		m.SwapUsed = sm.Used
	}
	if parts, err := disk.Partitions(false); err == nil {
		for _, p := range parts {
			if proto.PseudoFS(p.Fstype) || (p.Fstype == "overlay" && p.Mountpoint != "/") {
				continue
			}
			if u, err := disk.Usage(p.Mountpoint); err == nil {
				m.Disks = append(m.Disks, proto.DiskStat{
					Path: p.Mountpoint, FSType: p.Fstype,
					Total: u.Total, Used: u.Used, Free: u.Free,
					Usage: u.UsedPercent,
				})
			}
		}
	}
	if ios, err := net.IOCounters(false); err == nil && len(ios) > 0 {
		cur := ios[0]
		m.NetTotalRx, m.NetTotalTx = cur.BytesRecv, cur.BytesSent
		netMu.Lock()
		if !lastNetAt.IsZero() {
			dt := time.Since(lastNetAt).Seconds()
			// 计数器重置（重启/网卡重建）时 cur < last：直接丢弃该区间速率，
			// 否则 uint64 相减绕回会算出极大 Bps 误报。
			if dt > 0 && cur.BytesRecv >= lastNet.BytesRecv && cur.BytesSent >= lastNet.BytesSent {
				m.NetRxBps = uint64(float64(cur.BytesRecv-lastNet.BytesRecv) / dt)
				m.NetTxBps = uint64(float64(cur.BytesSent-lastNet.BytesSent) / dt)
			}
		}
		lastNet, lastNetAt = cur, time.Now()
		netMu.Unlock()
	}
	if ioMap, err := disk.IOCounters(); err == nil && len(ioMap) > 0 {
		var curRead, curWrite uint64
		hasSysBlock := false
		if st, err := os.Stat("/sys/block"); err == nil && st.IsDir() {
			hasSysBlock = true
		}
		for name, stat := range ioMap {
			if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "sr") || strings.HasPrefix(name, "ram") {
				continue
			}
			if hasSysBlock {
				if _, err := os.Stat("/sys/block/" + name); err != nil {
					continue
				}
			}
			curRead += stat.ReadBytes
			curWrite += stat.WriteBytes
		}
		m.DiskTotalRead, m.DiskTotalWrite = curRead, curWrite
		diskMu.Lock()
		if !lastDiskAt.IsZero() {
			dt := time.Since(lastDiskAt).Seconds()
			if dt > 0 && curRead >= lastDiskRead && curWrite >= lastDiskWrite {
				m.DiskReadBps = uint64(float64(curRead-lastDiskRead) / dt)
				m.DiskWriteBps = uint64(float64(curWrite-lastDiskWrite) / dt)
			}
		}
		lastDiskRead, lastDiskWrite, lastDiskAt = curRead, curWrite, time.Now()
		diskMu.Unlock()
	}
	m.Procs = TopProcs(10)
	m.ServiceStatus = ServiceStatus()
	m.CertExpiry = CertExpirySnapshot()
	return m
}

// TopProcs 取 CPU 前 N 进程（截断防止 WS 包过大）。
// 两次采样取差值：首次 CPUPercent 无意义，兼容旧行为做单次采样排序。
func TopProcs(n int) []proto.ProcStat {
	procs, err := process.Processes()
	if err != nil {
		return nil
	}
	type item struct {
		proc *process.Process
		cpu  float64
		mem  float32
	}
	items := make([]item, 0, len(procs))
	for _, p := range procs {
		cpct, _ := p.CPUPercent()
		mpct, _ := p.MemoryPercent()
		items = append(items, item{proc: p, cpu: cpct, mem: mpct})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].cpu > items[j].cpu })
	if len(items) > n {
		items = items[:n]
	}
	out := make([]proto.ProcStat, 0, len(items))
	for _, it := range items {
		name, _ := it.proc.Name()
		user, _ := it.proc.Username()
		cmd, _ := it.proc.Cmdline()
		if len(cmd) > 256 {
			cmd = cmd[:256] + "…"
		}
		if len(name) > 128 {
			name = name[:128]
		}
		out = append(out, proto.ProcStat{
			PID: it.proc.Pid, User: user, Name: name, Cmd: cmd,
			CPU: it.cpu, Mem: it.mem,
		})
	}
	return out
}
