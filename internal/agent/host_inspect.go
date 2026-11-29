package agent

import (
	"encoding/json"
	"log"
	"math"
	"net"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
	gnet "github.com/shirou/gopsutil/v3/net"
	"github.com/shirou/gopsutil/v3/process"
)

// 主机只读巡检：监听端口 / 网卡 / 内核快照。
// 总耗时上限 8s：采集逻辑在后台 goroutine 内执行，主 goroutine 用定时器兜底。
const (
	hostInspectTimeout   = 8 * time.Second
	hostInspectMaxNICs   = 32
	hostInspectMaxPorts  = 200
	netDialDefaultMS     = 3000
	netDialMinMS         = 500
	netDialMaxMS         = 6000
	powerOpGracePeriod   = 1500 * time.Millisecond
)

// ss 的 Process 列形如 users:(("sshd",pid=1234,fd=3))；取第一组进程名与 PID。
var ssProcPattern = regexp.MustCompile(`"([^"]+)"\s*,\s*pid=(\d+)`)

// InspectHost 采集本机监听端口、非 loopback 网卡与内核信息。
// 任何单点失败都不致命：尽力返回已采集到的部分，错误写入 Result.Error。
func InspectHost() proto.HostInspectResult {
	ch := make(chan proto.HostInspectResult, 1)
	go func() { ch <- inspectHost() }()
	timer := time.NewTimer(hostInspectTimeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res
	case <-timer.C:
		res := proto.HostInspectResult{ObservedAt: time.Now().Format(time.RFC3339)}
		fillHostStatic(&res)
		res.Error = "host inspect timed out"
		return res
	}
}

// fillHostStatic 复用 HostInfo() 填充静态主机字段。
func fillHostStatic(res *proto.HostInspectResult) {
	hi := HostInfo()
	res.Hostname = hi.Hostname
	res.OS = hi.OS
	res.Platform = hi.Platform
	res.Kernel = hi.Kernel
	res.Arch = hi.Arch
}

func inspectHost() proto.HostInspectResult {
	res := proto.HostInspectResult{ObservedAt: time.Now().Format(time.RFC3339)}
	fillHostStatic(&res)
	res.NICs = collectNICs()
	ports, err := collectListeningPorts()
	res.Ports = ports
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

// collectNICs 收集全部非 loopback、有有效地址的网卡，最多 32 张。
func collectNICs() []proto.HostNICInfo {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]proto.HostNICInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		raw, err := iface.Addrs()
		if err != nil || len(raw) == 0 {
			continue
		}
		nic := proto.HostNICInfo{
			Name: iface.Name,
			MAC:  iface.HardwareAddr.String(),
			Up:   iface.Flags&net.FlagUp != 0,
			Addrs: make([]string, 0, len(raw)),
		}
		for _, a := range raw {
			if s := a.String(); s != "" {
				nic.Addrs = append(nic.Addrs, s)
			}
		}
		// 跳过空地址网卡（例如仅剩 down 掉的虚拟接口）。
		if len(nic.Addrs) == 0 {
			continue
		}
		out = append(out, nic)
		if len(out) >= hostInspectMaxNICs {
			break
		}
	}
	return out
}

// collectListeningPorts 优先用 gopsutil 读取 /proc/net（或等价接口），
// Linux 下无权限或结果为空时回退解析 ss -tlnp。返回按端口升序去重的列表。
func collectListeningPorts() ([]proto.HostPortInfo, error) {
	conns, err := gnet.Connections("inet")
	ports := make([]proto.HostPortInfo, 0, len(conns))
	if err == nil {
		for _, c := range conns {
			if !isListeningConn(c) {
				continue
			}
			ports = append(ports, connToHostPort(c))
		}
	}
	if runtime.GOOS == "linux" && (err != nil || len(ports) == 0) {
		if out, e := exec.Command("ss", "-tlnp").Output(); e == nil {
			if fallback := parseSSListening(string(out)); len(fallback) > 0 {
				ports = fallback
			}
		}
	}
	return normalizePorts(ports), err
}

// socket 类型常量（gopsutil 的 ConnectionStat.Type 是 SOCK_* 数值）。
const (
	sockStream = 1 // SOCK_STREAM -> TCP
	sockDgram  = 2 // SOCK_DGRAM  -> UDP
)

// isListeningConn 判定一条 gopsutil 连接是否属于本机监听。
// TCP 必须有 LISTEN 状态；UDP 没有 LISTEN 状态，远端地址为空视为本地绑定监听。
func isListeningConn(c gnet.ConnectionStat) bool {
	switch c.Type {
	case sockStream:
		return strings.EqualFold(c.Status, "LISTEN")
	case sockDgram:
		return c.Raddr.Port == 0 || c.Raddr.IP == "" || c.Raddr.IP == "0.0.0.0" || c.Raddr.IP == "::"
	}
	return false
}

func connToHostPort(c gnet.ConnectionStat) proto.HostPortInfo {
	protoName := "tcp"
	if c.Type == sockDgram {
		protoName = "udp"
	}
	if strings.Contains(c.Laddr.IP, ":") && !strings.HasSuffix(protoName, "6") {
		protoName += "6"
	}
	info := proto.HostPortInfo{
		Protocol: protoName,
		Addr:     c.Laddr.IP,
		Port:     int(c.Laddr.Port),
		PID:      c.Pid,
	}
	if c.Pid > 0 {
		if p, err := process.NewProcess(c.Pid); err == nil {
			if name, err := p.Name(); err == nil {
				info.Process = name
			}
		}
	}
	return info
}

// parseSSListening 是纯函数：解析 `ss -tlnp` 的文本输出为监听端口列表。
// 仅接受 LISTEN 行，从 Local Address:Port 末列拆分地址/端口，并尽力提取进程名与 PID。
func parseSSListening(out string) []proto.HostPortInfo {
	res := make([]proto.HostPortInfo, 0)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || !strings.EqualFold(fields[0], "LISTEN") {
			continue
		}
		local := fields[3]
		idx := strings.LastIndex(local, ":")
		if idx <= 0 || idx == len(local)-1 {
			continue
		}
		port, err := strconv.Atoi(local[idx+1:])
		if err != nil || port < 1 || port > 65535 {
			continue
		}
		addr := local[:idx]
		protoName := "tcp"
		if strings.HasPrefix(addr, "[") || strings.Contains(addr, ":") {
			protoName = "tcp6"
		}
		info := proto.HostPortInfo{Protocol: protoName, Addr: addr, Port: port}
		// -p 输出在最后一列；无 -p 或权限不足时该列可能是进程列占位符。
		if len(fields) >= 5 {
			if m := ssProcPattern.FindStringSubmatch(fields[len(fields)-1]); len(m) == 3 {
				info.Process = m[1]
				if pid, err := strconv.Atoi(m[2]); err == nil {
					info.PID = int32(pid)
				}
			}
		}
		res = append(res, info)
	}
	return res
}

// normalizePorts 按 (协议, 地址, 端口) 去重、按端口号升序排序，最多保留 200 条。
func normalizePorts(ports []proto.HostPortInfo) []proto.HostPortInfo {
	seen := make(map[string]bool, len(ports))
	out := make([]proto.HostPortInfo, 0, len(ports))
	for _, p := range ports {
		if p.Port < 1 || p.Port > 65535 {
			continue
		}
		key := p.Protocol + "|" + p.Addr + "|" + strconv.Itoa(p.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		if out[i].Protocol != out[j].Protocol {
			return out[i].Protocol < out[j].Protocol
		}
		return out[i].Addr < out[j].Addr
	})
	if len(out) > hostInspectMaxPorts {
		out = out[:hostInspectMaxPorts]
	}
	return out
}

// HandlePowerOp 校验 action 后立即回执；非法 action 直接回 fail。
// 合法请求先回 ok，再延迟 1.5s 启动系统电源命令（异步不占读循环）。
func HandlePowerOp(w *wsConn, serverID, traceID string, p proto.PowerOpPayload) {
	reply := func(r proto.PowerOpResult) {
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgPowerOpResult, ServerID: serverID,
			TraceID: traceID, Payload: r,
		})
		_ = w.write(websocket.TextMessage, b)
	}
	var args []string
	bin := "systemctl"
	switch p.Action {
	case "reboot":
		if runtime.GOOS == "windows" {
			bin, args = "shutdown", []string{"/r", "/t", "2"}
		} else {
			args = []string{"reboot"}
		}
	case "shutdown":
		if runtime.GOOS == "windows" {
			bin, args = "shutdown", []string{"/s", "/t", "2"}
		} else {
			args = []string{"poweroff"}
		}
	default:
		reply(proto.PowerOpResult{Status: "fail", Error: "invalid action"})
		return
	}
	reply(proto.PowerOpResult{Status: "ok"})
	go func() {
		time.Sleep(powerOpGracePeriod)
		if err := exec.Command(bin, args...).Start(); err != nil {
			log.Printf("agent: power op %s failed: %v", p.Action, err)
		}
	}()
}

// HandleNetDial 执行一次受控 TCP 拨测，回传连通性与毫秒延迟（1 位小数）。
func HandleNetDial(w *wsConn, serverID, traceID string, p proto.NetDialPayload) {
	res := doNetDial(p)
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgNetDialResult, ServerID: serverID,
		TraceID: traceID, Payload: res,
	})
	_ = w.write(websocket.TextMessage, b)
}

func doNetDial(p proto.NetDialPayload) proto.NetDialResult {
	network := strings.ToLower(strings.TrimSpace(p.Network))
	if network == "" {
		network = "tcp"
	}
	if network != "tcp" {
		return proto.NetDialResult{OK: false, Error: "only tcp is supported"}
	}
	host, portText, err := net.SplitHostPort(p.Address)
	if err != nil || host == "" {
		return proto.NetDialResult{OK: false, Error: "invalid address"}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return proto.NetDialResult{OK: false, Error: "invalid port"}
	}
	timeoutMS := p.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = netDialDefaultMS
	}
	if timeoutMS < netDialMinMS {
		timeoutMS = netDialMinMS
	}
	if timeoutMS > netDialMaxMS {
		timeoutMS = netDialMaxMS
	}

	start := time.Now()
	conn, err := net.DialTimeout("tcp", p.Address, time.Duration(timeoutMS)*time.Millisecond)
	if err != nil {
		return proto.NetDialResult{OK: false, Error: err.Error()}
	}
	latency := math.Round(float64(time.Since(start).Microseconds())/100.0) / 10.0
	_ = conn.Close()
	return proto.NetDialResult{OK: true, LatencyMS: latency}
}
