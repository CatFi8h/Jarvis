package api

import (
	"testing"
	"time"
)

func TestShortDur(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute: "1m", 10 * time.Minute: "10m", 2 * time.Hour: "2h", 90 * time.Second: "1m30s",
		2*time.Hour + 30*time.Minute: "2h30m", 45 * time.Second: "45s", 0: "0s",
	} {
		if got := shortDur(d); got != want {
			t.Errorf("shortDur(%v) = %q, want %q", d, got, want)
		}
	}
}
