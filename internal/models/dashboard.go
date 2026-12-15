package models

import (
	"fmt"
	"strings"
	"time"

	"github.com/go-xorm/xorm"
)

const DashboardRecentLimit = 10
const dashboardTrendDays = 7

type DashboardSummary struct {
	Timezone string `json:"timezone"`
	Tasks    struct {
		Total    int64 `json:"total"`
		Enabled  int64 `json:"enabled"`
		Disabled int64 `json:"disabled"`
	} `json:"tasks"`
	Yesterday struct {
		Date          string             `json:"date"`
		DistinctTasks int64              `json:"distinct_tasks"`
		Runs          int64              `json:"runs"`
		ByStatus      DashboardRunStatus `json:"by_status"`
	} `json:"yesterday"`
	Trend        []DashboardTrendDay `json:"trend"`
	RecentLogins []LoginLog          `json:"recent_logins"`
}

type DashboardTrendDay struct {
	Date     string             `json:"date"`
	Runs     int64              `json:"runs"`
	ByStatus DashboardRunStatus `json:"by_status"`
}

type DashboardRunStatus struct {
	Success  int64 `json:"success"`
	Failure  int64 `json:"failure"`
	Running  int64 `json:"running"`
	Canceled int64 `json:"canceled"`
	Other    int64 `json:"other"`
}

func dashboardYesterday(now time.Time, zone *time.Location) (time.Time, time.Time) {
	y, m, d := now.In(zone).Date()
	end := time.Date(y, m, d, 0, 0, 0, 0, zone)
	return end.AddDate(0, 0, -1), end
}

func LoadDashboard(db *xorm.Engine, now time.Time, zone *time.Location) (DashboardSummary, error) {
	var summary DashboardSummary
	start, end := dashboardYesterday(now, zone)
	summary.Timezone = zone.String()
	summary.Yesterday.Date = start.Format(time.DateOnly)
	var statuses []struct {
		Status Status
		Total  int64
	}
	// Model scoping uses XORM's dialect-aware soft-delete predicate.
	if err := db.Table(&Task{}).Where(db.CondDeleted("deleted")).Select("status, COUNT(*) AS total").GroupBy("status").Find(&statuses); err != nil {
		return summary, err
	}
	for _, row := range statuses {
		summary.Tasks.Total += row.Total
		switch row.Status {
		case Enabled:
			summary.Tasks.Enabled += row.Total
		case Disabled:
			summary.Tasks.Disabled += row.Total
		}
	}
	trend, distinct, err := loadDashboardTrend(db, end)
	if err != nil {
		return summary, err
	}
	summary.Trend = trend
	summary.Yesterday.DistinctTasks = distinct
	yesterday := trend[dashboardTrendDays-2]
	summary.Yesterday.Runs, summary.Yesterday.ByStatus = yesterday.Runs, yesterday.ByStatus
	summary.RecentLogins = make([]LoginLog, 0, DashboardRecentLimit)
	err = db.Desc("id").Limit(DashboardRecentLimit).Find(&summary.RecentLogins)
	return summary, err
}

func loadDashboardTrend(db *xorm.Engine, today time.Time) ([]DashboardTrendDay, int64, error) {
	// Compute calendar cutoffs in the requested location, then express each
	// as wall time in XORM's timezone-naive TaskLog storage representation.
	first := today.AddDate(0, 0, 1-dashboardTrendDays)
	storage := db.GetTZDatabase()
	trend := make([]DashboardTrendDay, dashboardTrendDays)
	var bounds [dashboardTrendDays + 1]string
	for i := range bounds {
		day := first.AddDate(0, 0, i)
		bounds[i] = day.In(storage).Format(DefaultTimeFormat)
		if i < len(trend) {
			trend[i].Date = day.Format(time.DateOnly)
		}
	}
	var bucket strings.Builder
	bucket.WriteString("CASE")
	args := []interface{}{dashboardTrendDays - 2, Finish, Failure, Running, Cancel, Finish, Failure, Running, Cancel}
	for i := 1; i < dashboardTrendDays; i++ {
		fmt.Fprintf(&bucket, " WHEN start_time < ? THEN %d", i-1)
		args = append(args, bounds[i])
	}
	fmt.Fprintf(&bucket, " ELSE %d END", dashboardTrendDays-1)
	args = append(args, bounds[0], bounds[dashboardTrendDays])
	var counts []struct {
		Bucket             int
		Runs               int64
		DistinctTasks      int64
		DashboardRunStatus `xorm:"extends"`
	}
	table := db.Quote(db.TableName(&TaskLog{}))
	err := db.SQL(`SELECT bucket, COUNT(*) AS runs,
		COUNT(DISTINCT CASE WHEN bucket = ? THEN task_id END) AS distinct_tasks,
		COUNT(CASE WHEN status = ? THEN 1 END) AS success,
		COUNT(CASE WHEN status = ? THEN 1 END) AS failure,
		COUNT(CASE WHEN status = ? THEN 1 END) AS running,
		COUNT(CASE WHEN status = ? THEN 1 END) AS canceled,
		COUNT(CASE WHEN status NOT IN (?, ?, ?, ?) THEN 1 END) AS other
		FROM (SELECT task_id, status, `+bucket.String()+` AS bucket FROM `+table+`
		WHERE start_time >= ? AND start_time < ?) AS windowed_logs GROUP BY bucket`, args...).Find(&counts)
	if err != nil {
		return nil, 0, err
	}
	var distinct int64
	for _, count := range counts {
		trend[count.Bucket].Runs = count.Runs
		trend[count.Bucket].ByStatus = count.DashboardRunStatus
		if count.Bucket == dashboardTrendDays-2 {
			distinct = count.DistinctTasks
		}
	}
	return trend, distinct, nil
}
