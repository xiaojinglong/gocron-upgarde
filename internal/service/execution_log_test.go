package service

import (
	"github.com/ouqiang/gocron/internal/models"
	"testing"
)

func TestExecutionLogPolicy(t *testing.T) {
	for _, tc := range []struct {
		off  bool
		want string
	}{{false, "private output"}, {true, ""}} {
		task := models.Task{DisableExecutionLog: tc.off}
		if got := executionLogText(task, "private output"); got != tc.want {
			t.Fatalf("off=%v: got %q, want %q", tc.off, got, tc.want)
		}
	}
}
