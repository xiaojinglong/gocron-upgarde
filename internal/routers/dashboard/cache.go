package dashboard

import (
	"sync"
	"time"

	"github.com/ouqiang/gocron/internal/models"
)

const summaryTTL = 15 * time.Second

// Only shared, administrator-visible totals are cached. Audit pages remain live.
// Synchronize misses so concurrent refreshes do not repeat the aggregation.
type summaryCache struct {
	mu      sync.Mutex
	day     string
	expires time.Time
	value   models.DashboardSummary
}

func (c *summaryCache) load(now time.Time, zone *time.Location, fetch func() (models.DashboardSummary, error)) (models.DashboardSummary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	day := now.In(zone).Format(time.DateOnly)
	if c.day == day && now.Before(c.expires) {
		return c.value, nil
	}
	value, err := fetch()
	if err == nil {
		c.value, c.day, c.expires = value, day, now.Add(summaryTTL)
	}
	return value, err
}
