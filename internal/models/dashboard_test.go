package models

import (
	"testing"
	"time"
)

func TestDashboardYesterdayUsesCalendarMidnight(t *testing.T) {
	for _, tc := range []struct {
		zone, now, date string
		start, end      string
	}{
		{"Asia/Shanghai", "2026-12-14T01:00:00Z", "2026-12-13", "2026-12-12T16:00:00Z", "2026-12-13T16:00:00Z"},
		{"America/New_York", "2026-03-09T13:00:00Z", "2026-03-08", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		zone, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		start, end := dashboardYesterday(now, zone)
		if start.Format(time.DateOnly) != tc.date || start.UTC().Format(time.RFC3339) != tc.start || end.UTC().Format(time.RFC3339) != tc.end {
			t.Errorf("%s: got %s to %s", tc.zone, start, end)
		}
	}
}

func TestDashboardCountsLiveTasksAndYesterdayRuns(t *testing.T) {
	db := storageTestDB(t)
	if err := db.Sync2(&Task{}, &TaskLog{}, &LoginLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DropTables(&Task{}, &TaskLog{}, &LoginLog{}) })
	db.SetTZDatabase(time.UTC)
	zone, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, zone)
	start := time.Date(2026, 12, 13, 0, 0, 0, 0, zone)
	end := start.AddDate(0, 0, 1)
	deleted := &Task{Status: Enabled}
	for _, task := range []*Task{{Status: Enabled}, {Status: Disabled}, deleted} {
		if _, err := db.Insert(task); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ID(deleted.Id).Delete(&Task{}); err != nil {
		t.Fatal(err)
	}
	for _, run := range []*TaskLog{
		{TaskId: 5, StartTime: end.AddDate(0, 0, -6).Add(-time.Second), Status: Finish},
		{TaskId: 5, StartTime: end.AddDate(0, 0, -6), Status: Failure},
		{TaskId: 1, StartTime: start.Add(-time.Second), Status: Finish},
		{TaskId: 1, StartTime: start, Status: Finish},
		{TaskId: 1, StartTime: end.Add(-time.Second), Status: Failure},
		{TaskId: 2, StartTime: start.Add(time.Hour), Status: Running},
		{TaskId: 2, StartTime: end, Status: Finish},
		{TaskId: 3, StartTime: start, Status: Cancel},
		{TaskId: 3, StartTime: start, Status: Finish, DetailsOmitted: true},
		{TaskId: 4, StartTime: start, Status: Status(4)},
		{TaskId: 5, StartTime: end.AddDate(0, 0, 1), Status: Finish},
	} {
		// Use explicit SQL values because StartTime is a XORM-created column.
		if _, err := db.NoAutoTime().Insert(run); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"first", "recent"} {
		if _, err := db.Insert(&LoginLog{Username: name}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := LoadDashboard(db, now, zone)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Tasks.Total != 2 || summary.Tasks.Enabled != 1 || summary.Tasks.Disabled != 1 || summary.Yesterday.Runs != 6 || summary.Yesterday.DistinctTasks != 4 {
		t.Fatalf("unexpected dashboard counts: %+v", summary)
	}
	if b := summary.Yesterday.ByStatus; b.Success != 2 || b.Failure != 1 || b.Running != 1 || b.Canceled != 1 || b.Other != 1 {
		t.Fatalf("unexpected status breakdown: %+v", b)
	}
	if len(summary.RecentLogins) != 2 || summary.RecentLogins[0].Username != "recent" {
		t.Fatalf("unexpected login order: %+v", summary.RecentLogins)
	}
	want := [7]int64{1, 0, 0, 0, 1, 6, 1}
	if len(summary.Trend) != len(want) {
		t.Fatalf("expected seven trend days: %+v", summary.Trend)
	}
	for i, runs := range want {
		day := summary.Trend[i]
		if date := end.AddDate(0, 0, i-6).Format(time.DateOnly); day.Date != date || day.Runs != runs {
			t.Fatalf("trend day %d: got %+v, want %s (%d runs)", i, day, date, runs)
		}
	}
	if summary.Trend[0].ByStatus.Failure != 1 || summary.Trend[1].ByStatus != (DashboardRunStatus{}) || summary.Trend[5].ByStatus != summary.Yesterday.ByStatus {
		t.Fatalf("unexpected trend breakdown: %+v", summary.Trend)
	}
}

func TestDashboardStartTimeIndexMigration(t *testing.T) {
	db := storageTestDB(t)
	if err := db.Sync2(&TaskLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DropTables(&TaskLog{}) })
	for range 2 {
		if err := (&Migration{}).EnsureDashboardIndex(db); err != nil {
			t.Fatal(err)
		}
	}
	indexes, err := db.Dialect().GetIndexes(db.TableName(&TaskLog{}))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, idx := range indexes {
		if len(idx.Cols) > 0 && idx.Cols[0] == "start_time" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one start_time index, got %d", count)
	}
}

func TestDashboardTrendUsesDSTCutoffsAndStorageTimezone(t *testing.T) {
	db := storageTestDB(t)
	if err := db.Sync2(&TaskLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DropTables(&TaskLog{}) })
	db.SetTZDatabase(time.FixedZone("UTC+05:30", 5*3600+30*60))
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []string{
		"2026-03-08T04:59:59Z", // Saturday just before midnight EST
		"2026-03-08T05:00:00Z", // Sunday starts in EST
		"2026-03-09T03:59:59Z", // Sunday ends in EDT
		"2026-03-09T04:00:00Z", // Monday starts in EDT
	} {
		instant, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.NoAutoTime().Insert(&TaskLog{TaskId: 1, StartTime: instant, Status: Finish}); err != nil {
			t.Fatal(err)
		}
	}
	_, today := dashboardYesterday(time.Date(2026, 3, 9, 12, 0, 0, 0, zone), zone)
	trend, distinct, err := loadDashboardTrend(db, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(trend) != 7 || trend[4].Runs != 1 || trend[5].Date != "2026-03-08" || trend[5].Runs != 2 || trend[6].Runs != 1 || distinct != 1 {
		t.Fatalf("unexpected timezone aggregation: %+v, distinct=%d", trend, distinct)
	}
}
