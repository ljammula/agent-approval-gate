package sim

import (
	"context"
	"testing"
	"time"
)

type clk struct{ now time.Time }

func (c clk) Now() time.Time { return c.now }

func TestCourierStatusNeverSeenAndFutureLastSeen(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	s := New(clk{now})
	s.couriers["never"] = courier{id: "never", state: "online"}
	s.couriers["future"] = courier{id: "future", state: "online", lastSeen: now.Add(5 * time.Minute)}
	if got, _ := s.CourierStatus(context.Background(), "never"); got.State != "other" || got.LastSeenMinutes != 0 {
		t.Fatalf("never seen: %+v", got)
	}
	if got, _ := s.CourierStatus(context.Background(), "future"); got.State != "online" || got.LastSeenMinutes != 0 {
		t.Fatalf("future last seen: %+v", got)
	}
}
