package scan

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// ParseCronSchedule parses a five-field cron expression in an IANA timezone.
// Six-field expressions (with seconds) are rejected by cron.ParseStandard.
func ParseCronSchedule(expr, timezone string) (cron.Schedule, *time.Location, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, nil, errors.New("cron_expr is required")
	}
	if len(strings.Fields(expr)) != 5 {
		return nil, nil, errors.New("cron_expr must use five fields: minute hour day month weekday")
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid timezone %q", tz)
	}
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid cron_expr: %w", err)
	}
	return sched, loc, nil
}

// NextCronRun returns the first run strictly after.
func NextCronRun(expr, timezone string, after time.Time) (time.Time, error) {
	sched, loc, err := ParseCronSchedule(expr, timezone)
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(after.In(loc)).UTC(), nil
}

// NextCronRunAfterSlot advances from a persisted slot. It returns the first
// slot strictly after now, so a restart never replays a long backlog.
func NextCronRunAfterSlot(expr, timezone string, slot, now time.Time) (time.Time, error) {
	sched, loc, err := ParseCronSchedule(expr, timezone)
	if err != nil {
		return time.Time{}, err
	}
	next := sched.Next(slot.In(loc)).UTC()
	for i := 0; i < 10000 && !next.After(now); i++ {
		next = sched.Next(next.In(loc)).UTC()
	}
	if !next.After(now) {
		return time.Time{}, errors.New("cron expression produced no future run")
	}
	return next, nil
}
