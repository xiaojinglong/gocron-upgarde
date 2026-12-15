package main

import (
	"context"
	"errors"
	"github.com/ouqiang/gocron/internal/models"
	"net"
	"testing"
	"time"
)

func TestStartupRecoversAfterDatabaseDelay(t *testing.T) {
	attempts := 0
	expected := new(models.SchedulerLease)
	got, err := waitForLease(context.Background(), func(context.Context) (*models.SchedulerLease, error) {
		attempts++
		if attempts < 4 {
			return nil, &net.OpError{Op: "dial", Err: errors.New("database starting")}
		}
		return expected, nil
	}, time.Millisecond, time.Millisecond)
	if err != nil || attempts != 4 || got != expected {
		t.Fatalf("attempts=%d error=%v", attempts, err)
	}
}
func TestStartupNeverTakesOverAnExistingLease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := waitForLease(ctx, func(context.Context) (*models.SchedulerLease, error) { return nil, models.ErrSchedulerLeaseHeld }, time.Millisecond, time.Millisecond)
	if !errors.Is(err, models.ErrSchedulerLeaseHeld) {
		t.Fatal(err)
	}
}
