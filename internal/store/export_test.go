package store

import "time"

// SetClock lets tests move the settings cache's clock.
func SetClock(s *Settings, now func() time.Time) { s.now = now }
