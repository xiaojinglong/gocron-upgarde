package dashboard

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/models"
)

func TestDashboardCacheCoalescesAndExpires(t *testing.T) {
	var cache summaryCache
	var calls atomic.Int32
	loading := make(chan struct{})
	release := make(chan struct{})
	now := time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC)
	loader := func() (models.DashboardSummary, error) {
		if calls.Add(1) == 1 {
			close(loading)
			<-release
		}
		return models.DashboardSummary{Timezone: "UTC"}, nil
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if value, err := cache.load(now, time.UTC, loader); err != nil || value.Timezone != "UTC" {
				t.Errorf("unexpected summary: %v, %v", value.Timezone, err)
			}
		})
	}
	<-loading
	close(release)
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("got %d queries for concurrent refreshes", got)
	}
	if _, err := cache.load(now.Add(summaryTTL), time.UTC, loader); err != nil || calls.Load() != 2 {
		t.Fatalf("expired result was not recomputed: %v", err)
	}
}

func TestDashboardCacheRollsOverAndDoesNotCacheErrors(t *testing.T) {
	var cache summaryCache
	now := time.Date(2026, 4, 8, 23, 59, 59, 0, time.UTC)
	var calls int
	loader := func() (models.DashboardSummary, error) {
		calls++
		if calls == 2 {
			return models.DashboardSummary{}, errors.New("unavailable")
		}
		return models.DashboardSummary{}, nil
	}
	if _, err := cache.load(now, time.UTC, loader); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.load(now.Add(time.Second), time.UTC, loader); err == nil {
		t.Fatal("new calendar day reused old summary")
	}
	if _, err := cache.load(now.Add(time.Second), time.UTC, loader); err != nil || calls != 3 {
		t.Fatalf("failed query was cached: calls=%d err=%v", calls, err)
	}
}
