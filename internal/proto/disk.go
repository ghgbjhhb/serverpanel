package proto

// PseudoFS excludes virtual and read-only image mounts from disk capacity metrics.
func PseudoFS(fs string) bool {
	switch fs {
	case "squashfs", "tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "cgroup", "cgroup2", "nsfs", "mqueue", "tracefs", "fusectl", "configfs", "bpf", "debugfs", "securityfs", "hugetlbfs", "efivarfs", "pstore", "autofs", "binfmt_misc", "fuse.snapfuse":
		return true
	}
	return false
}

func DiskUsage(disks []DiskStat, preferRoot bool) float64 {
	top := 0.0
	for _, d := range disks {
		if PseudoFS(d.FSType) || (d.FSType == "overlay" && d.Path != "/") {
			continue
		}
		if preferRoot && d.Path == "/" {
			return d.Usage
		}
		if d.Usage > top {
			top = d.Usage
		}
	}
	return top
}
