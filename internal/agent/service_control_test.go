package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestWindowsServiceControlDispatch(t *testing.T) {
	calls := 0
	control := func(name, action string) error {
		calls++
		if name != "Example Service" || action != "start" {
			t.Fatalf("unexpected control %q %q", name, action)
		}
		return nil
	}
	restartErr := errors.New("restart failed")
	restart := func(_ context.Context, name string) error {
		calls++
		if name != "Example Service" {
			t.Fatalf("unexpected restart %q", name)
		}
		return restartErr
	}
	if err := runWindowsServiceControl(context.Background(), proto.WindowsServiceControlPayload{Name: "Example Service", Action: "start"}, control, restart); err != nil {
		t.Fatal(err)
	}
	if err := runWindowsServiceControl(context.Background(), proto.WindowsServiceControlPayload{Name: "Example Service", Action: "restart"}, control, restart); !errors.Is(err, restartErr) {
		t.Fatalf("restart error lost: %v", err)
	}
	if err := runWindowsServiceControl(context.Background(), proto.WindowsServiceControlPayload{Name: "bad\\name", Action: "stop"}, control, restart); err == nil {
		t.Fatal("invalid service name accepted")
	}
	if calls != 2 {
		t.Fatalf("unexpected calls: %d", calls)
	}
}
