package store

// Read models for the REST API (user lists, charts) and the admin panel.
// Lists are keyset-paginated: newest first, pass the last id seen as before.

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jarvis-bot/internal/store/storedb"
)

// Generated row types re-exported for API handlers.
type (
	Notification  = storedb.Notification
	PollRunRow    = storedb.PollRun
	AdminUserRow  = storedb.AdminListUsersRow
	HistoryRow    = storedb.SeatHistoryRow
	LatestSeatRow = storedb.LatestSeatsForTargetsRow
	PollHourStats = storedb.PollStatsPerHourRow
	AlertsDay     = storedb.AlertsPerDayRow
	UserCounts    = storedb.UserCountsRow
	ProviderCount = storedb.CountActiveWatchesByProviderRow
	SettingRow    = storedb.AppSetting
)

// Reads serves API/admin read queries.
type Reads struct{ q *storedb.Queries }

// NewReads returns a Reads repository over db.
func NewReads(db DBTX) *Reads { return &Reads{q: storedb.New(db)} }

func watches(rows []storedb.ListUserWatchesRow) []Watch {
	out := make([]Watch, 0, len(rows))
	for _, r := range rows {
		out = append(out, Watch{r.Watch, r.TelegramID})
	}
	return out
}

// UserWatches lists a user's watches with one of statuses.
func (r *Reads) UserWatches(ctx context.Context, userID int64, statuses []string, before *int64, limit int) ([]Watch, error) {
	rows, err := r.q.ListUserWatches(ctx, storedb.ListUserWatchesParams{UserID: userID, Statuses: statuses, BeforeID: before, Lim: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list user watches: %w", err)
	}
	return watches(rows), nil
}

// SetWatchStatus pauses (paused) or resumes (active) one of the user's
// watches; false if it's not theirs or not active/paused.
func (r *Reads) SetWatchStatus(ctx context.Context, userID, id int64, status string) (bool, error) {
	n, err := r.q.SetWatchStatus(ctx, storedb.SetWatchStatusParams{UserID: userID, ID: id, Status: status})
	return n > 0, err
}

// UserNotifications lists a user's notifications.
func (r *Reads) UserNotifications(ctx context.Context, userID int64, before *int64, limit int) ([]Notification, error) {
	return r.q.ListUserNotifications(ctx, storedb.ListUserNotificationsParams{UserID: userID, BeforeID: before, Lim: int32(limit)})
}

// History returns a target's snapshots for one train (trainNo, else depTime).
func (r *Reads) History(ctx context.Context, provider, target string, trainNo, depTime *string, from, to time.Time) ([]HistoryRow, error) {
	return r.q.SeatHistory(ctx, storedb.SeatHistoryParams{Provider: provider, TargetKey: target, TrainNo: trainNo, DepTime: depTime, FromTs: from, ToTs: to})
}

// LatestSeats returns the latest snapshot per (target, train, class).
func (r *Reads) LatestSeats(ctx context.Context, provider string, targets []string) ([]LatestSeatRow, error) {
	return r.q.LatestSeatsForTargets(ctx, storedb.LatestSeatsForTargetsParams{Provider: provider, TargetKeys: targets})
}

// AdminWatches lists watches with optional filters.
func (r *Reads) AdminWatches(ctx context.Context, status, provider *string, userID, before *int64, limit int) ([]Watch, error) {
	rows, err := r.q.AdminListWatches(ctx, storedb.AdminListWatchesParams{Status: status, Provider: provider, UserID: userID, BeforeID: before, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Watch, 0, len(rows))
	for _, x := range rows {
		out = append(out, Watch{x.Watch, x.TelegramID})
	}
	return out, nil
}

// AdminPollRuns lists poll runs with optional filters.
func (r *Reads) AdminPollRuns(ctx context.Context, provider *string, ok *bool, before *int64, limit int) ([]PollRunRow, error) {
	var okp pgtype.Bool
	if ok != nil {
		okp = pgtype.Bool{Bool: *ok, Valid: true}
	}
	return r.q.AdminListPollRuns(ctx, storedb.AdminListPollRunsParams{Provider: provider, Ok: okp, BeforeID: before, Lim: int32(limit)})
}

// AdminUsers searches users.
func (r *Reads) AdminUsers(ctx context.Context, q string, before *int64, limit int) ([]AdminUserRow, error) {
	return r.q.AdminListUsers(ctx, storedb.AdminListUsersParams{Q: q, BeforeID: before, Lim: int32(limit)})
}

// SetPlan changes a user's plan.
func (r *Reads) SetPlan(ctx context.Context, id int64, plan string) error {
	return r.q.SetUserPlan(ctx, storedb.SetUserPlanParams{ID: id, Plan: plan})
}

// SetRole changes a user's role.
func (r *Reads) SetRole(ctx context.Context, id int64, role string) error {
	return r.q.SetUserRole(ctx, storedb.SetUserRoleParams{ID: id, Role: role})
}

// Stats bundles the admin dashboard aggregates.
type Stats struct {
	Users        UserCounts
	ActiveByProv []ProviderCount
	AlertsPerDay []AlertsDay
	PollsPerHour []PollHourStats
}

// AdminStats computes dashboard aggregates.
func (r *Reads) AdminStats(ctx context.Context, now time.Time) (Stats, error) {
	var s Stats
	var err error
	if s.Users, err = r.q.UserCounts(ctx); err != nil {
		return s, err
	}
	if s.ActiveByProv, err = r.q.CountActiveWatchesByProvider(ctx); err != nil {
		return s, err
	}
	if s.AlertsPerDay, err = r.q.AlertsPerDay(ctx, now.Add(-30*24*time.Hour)); err != nil {
		return s, err
	}
	s.PollsPerHour, err = r.q.PollStatsPerHour(ctx, now.Add(-48*time.Hour))
	return s, err
}

// Settings lists all app_settings.
func (r *Reads) Settings(ctx context.Context) ([]SettingRow, error) { return r.q.ListSettings(ctx) }

// AuditPage lists audit entries.
func (r *Reads) AuditPage(ctx context.Context, before *int64, limit int) ([]AuditEntry, error) {
	return r.q.ListAuditPage(ctx, storedb.ListAuditPageParams{BeforeID: before, Lim: int32(limit)})
}

// LastPolls returns the latest successful poll time per target.
func (r *Reads) LastPolls(ctx context.Context, provider string, targets []string) (map[string]time.Time, error) {
	rows, err := r.q.LastPolls(ctx, storedb.LastPollsParams{Provider: provider, TargetKeys: targets})
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, x := range rows {
		out[x.TargetKey] = x.LastPolledAt
	}
	return out, nil
}

// AlertTimes returns when alerts were queued for a watch.
func (r *Reads) AlertTimes(ctx context.Context, watchID int64, from, to time.Time) ([]time.Time, error) {
	return r.q.AlertTimes(ctx, storedb.AlertTimesParams{WatchID: &watchID, FromTs: from, ToTs: to})
}
