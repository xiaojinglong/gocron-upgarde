package utils

import (
	"context"
	"errors"
	"testing"
)

func TestExecShellHonorsPreCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ExecShell(ctx, "echo harmless"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation without spawning a process, got %v", err)
	}
}
