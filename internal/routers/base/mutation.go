package base

import "sync"

// ScheduleMutation serializes task and node changes with their scheduler updates.
var ScheduleMutation sync.Mutex
