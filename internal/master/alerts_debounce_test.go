package master

import "testing"

func TestAlertStreaksDebounce(t *testing.T) {
	var s alertStreaks
	// 连续超限：第 1 次不触发（默认阈值 2），第 2 次触发
	if got := s.bump("a|cpu", true); got != 1 {
		t.Fatalf("first breach streak = %d, want 1", got)
	}
	if got := s.bump("a|cpu", true); got != 2 {
		t.Fatalf("second breach streak = %d, want 2", got)
	}
	// 中途一次恢复：计数翻转为 -1（重新累计）
	if got := s.bump("a|cpu", false); got != -1 {
		t.Fatalf("ok streak = %d, want -1", got)
	}
	if got := s.bump("a|cpu", true); got != 1 {
		t.Fatalf("breach after ok = %d, want 1", got)
	}
	// 恢复连续累计
	for i := 0; i < 3; i++ {
		s.bump("b|mem", false)
	}
	if got := s.load()["b|mem"]; got != -3 {
		t.Fatalf("ok accumulate = %d, want -3", got)
	}
}

func TestThresholdDebounce(t *testing.T) {
	a := &App{} // 仅用到内存计数器，不触 DB
	// 前 1 次超限不 fire（默认 streak 2）：fireAlert 在 mute 检查前就 return？
	// App{} 的 loadSettings 无 DB —— threshold 只在 streak>=n 时才调 fireAlert，
	// 所以这里只验证 streak 门限逻辑：构造 mute 生效的 settings 不必要。
	a.alertStreaks = alertStreaks{}
	if got := a.alertStreaks.bump("s1|cpu", true); got >= 2 {
		t.Fatalf("unexpected early trigger streak %d", got)
	}
	if got := a.alertStreaks.bump("s1|cpu", true); got != 2 {
		t.Fatalf("streak = %d, want 2", got)
	}
}
