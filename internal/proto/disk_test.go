package proto

import "testing"

func TestDiskUsageSnapAndRoot(t *testing.T) {
	ds := []DiskStat{{Path: "/snap/core", FSType: "squashfs", Usage: 100}, {Path: "/", FSType: "ext4", Usage: 12.25}}
	if got := DiskUsage(ds, true); got != 12.25 {
		t.Fatal(got)
	}
	if got := DiskUsage(ds, false); got != 12.25 {
		t.Fatal(got)
	}
	ds = append(ds, DiskStat{Path: "/data", FSType: "xfs", Usage: 97})
	if got := DiskUsage(ds, true); got != 12.25 {
		t.Fatal(got)
	}
	if got := DiskUsage(ds, false); got != 97 {
		t.Fatal("data disk must still alert", got)
	}
	if got := DiskUsage(ds[2:], true); got != 97 {
		t.Fatal(got)
	}
	if got := DiskUsage(nil, true); got != 0 {
		t.Fatal(got)
	}
	if got := DiskUsage([]DiskStat{{Path: "/", FSType: "overlay", Usage: 40}}, true); got != 40 {
		t.Fatal(got)
	}
}
