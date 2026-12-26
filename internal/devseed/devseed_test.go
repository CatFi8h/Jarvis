package devseed

import (
	"context"
	"strings"
	"testing"
)

// Open must refuse remote servers and any database name that could be the
// real one, before connecting anywhere.
func TestOpenRefusesUnsafeTargets(t *testing.T) {
	for _, c := range []struct{ url, name, want string }{
		{"postgres://u:p@db.example.com:5432/jarvis", "jarvis_dev", "local Postgres"},
		{"postgres://u:p@10.0.0.5:5432/jarvis", "jarvis_dev", "local Postgres"},
		{"postgres://u:p@localhost:5432/jarvis", "jarvis", "must end in _dev"},
		{"postgres://u:p@localhost:5432/jarvis_dev", "jarvis_dev", "differ"},
		{"postgres://u:p@localhost:5432/jarvis", "prod", "must end in _dev"},
	} {
		_, err := Open(context.Background(), c.url, c.name)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Open(%s, %s) = %v, want error containing %q", c.url, c.name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), ":p@") {
			t.Errorf("error leaks the password: %v", err)
		}
	}
}
