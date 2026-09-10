// Package agent 子服务器 Agent：指标采集 + WS 长连接 + 命令执行。
// 复用：shirou/gopsutil 采集（与哪吒同源），creack/pty 做终端，
// 防火墙/realm/frp 全部调用系统原生工具，不自研。
package agent

import (
	"sort"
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
	if vm, err := mem.VirtualMemory(); err == nil {
		h.MemTotal = vm.Total
	}
	if sm, err := mem.SwapMemory(); err == nil {
		h.SwapTotal = sm.Total
	}
	return h
}

var lastNet net.IOCountersStat
var lastNetAt time.Time

// Sample 采集一次动态指标（阻塞约 1s 取 CPU 瞬时值）。
func Sample() proto.MetricsPayload {
	m := proto.MetricsPayload{Timestamp: time.Now().Unix()}
	if pct, err := cpu.Percent(time.Second, false); err == nil && len(pct) > 0 {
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
		if !lastNetAt.IsZero() {
			dt := time.Since(lastNetAt).Seconds()
			if dt > 0 {
				m.NetRxBps = uint64(float64(cur.BytesRecv-lastNet.BytesRecv) / dt)
				m.NetTxBps = uint64(float64(cur.BytesSent-lastNet.BytesSent) / dt)
			}
		}
		lastNet, lastNetAt = cur, time.Now()
	}
	m.Procs = TopProcs(10)
	m.ServiceStatus = ServiceStatus()
	return m
}

// TopProcs 取 CPU 前 N 进程（截断防止 WS 包过大）。
func TopProcs(n int) []proto.ProcStat {
	pids, err := process.Pids()
	if err != nil {
		return nil
	}
	type item struct {
		p proto.ProcStat
	}
	var items []item
	for _, pid := range pids {
		p, err := process.NewProcess(pid)
		if err != nil {
			continue
		}
		name, _ := p.Name()
		user, _ := p.Username()
		cpct, _ := p.CPUPercent()
		mpct, _ := p.MemoryPercent()
		cmd, _ := p.Cmdline()
		items = append(items, item{proto.ProcStat{
			PID: pid, User: user, Name: name, Cmd: cmd,
			CPU: cpct, Mem: mpct,
		}})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].p.CPU > items[j].p.CPU })
	if len(items) > n {
		items = items[:n]
	}
	out := make([]proto.ProcStat, 0, len(items))
	for _, it := range items {
		out = append(out, it.p)
	}
	return out
}
