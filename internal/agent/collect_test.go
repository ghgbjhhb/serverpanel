package agent

import (
	"testing"
	"time"
)

func TestSampleFast(t *testing.T) {
	t0 := time.Now()
	_ = Sample()
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatalf("sample too slow: %s", d)
	}
}

func TestSlimTopProcsCap(t *testing.T) {
	got := TopProcs(3)
	if len(got) > 3 {
		t.Fatalf("len %d", len(got))
	}
}
