package task

import (
	"strings"
	"testing"
)

func TestStoreRejectsOversizedCommandBeforeDatabaseAccess(t *testing.T) {
	for _, id := range []int{0, 2} {
		response := Store(nil, TaskForm{Id: id, Command: strings.Repeat("中🚀", 1000) + "x"})
		if !strings.Contains(response, "命令长度不能超过 2000 个字符") {
			t.Fatalf("task %d: unexpected response: %s", id, response)
		}
	}
}
