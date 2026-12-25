package gr

import (
	"context"
	"fmt"
	"sort"
)

type SeatClassInfo struct {
	Name     string  `json:"name"`
	Seats    int     `json:"seats"`
	Price    float64 `json:"price"`
	Currency string  `json:"currency"`
}

// TrainInfo is one train in a route+date listing.
type TrainInfo struct {
	Number     int             `json:"number"`
	DepTime    string          `json:"dep_time"` // HH:MM
	ArrTime    string          `json:"arr_time,omitempty"`
	TotalSeats int             `json:"total_seats"`
	SeatsKnown bool            `json:"seats_known"`      // false = no ticket-search data (sales not open?)
	Origin     string          `json:"origin,omitempty"` // set when DepTime is the train's origin, not the searched station
	Classes    []SeatClassInfo `json:"classes"`
	Watched    bool            `json:"watched"` // chat already has a search for it (set by the caller)
	WatchID    int64           `json:"watch_id,omitempty"`
}

// trainFromRide maps a ticket-search ride to a TrainInfo (seats known).
func trainFromRide(r *ride) TrainInfo {
	total, _ := seatInfo(r)
	t := TrainInfo{
		Number:     r.RideNumber,
		DepTime:    r.hhmm(),
		ArrTime:    r.arrHHMM(),
		TotalSeats: total,
		SeatsKnown: true,
		Classes:    make([]SeatClassInfo, 0, len(r.SeatClasses)),
	}
	for _, sc := range r.SeatClasses {
		nm := sc.SeatClass.Name
		if nm == "" {
			nm = sc.SeatClass.Code
		}
		t.Classes = append(t.Classes, SeatClassInfo{
			Name:     nm,
			Seats:    sc.AvailableNumberOfSeats,
			Price:    sc.PriceOfSeats.Amount,
			Currency: sc.PriceOfSeats.CurrencyCode,
		})
	}
	return t
}

// Trains builds the train list for a route+date: the schedules endpoint
// is the source of truth (it lists trains even before sales open), enriched
// with seats/prices from ticket-search where available. Either source may fail
// independently; only both failing is an error.
func (p *Provider) Trains(ctx context.Context, from, to, date string) ([]TrainInfo, error) {
	sched, schedErr := p.fetchSchedule(ctx, from, to, date)
	rides, ridesErr := p.fetchRides(ctx, from, to, date)
	if schedErr != nil && ridesErr != nil {
		return nil, fmt.Errorf("fetch failed: %w", ridesErr)
	}

	byNum := map[int]*ride{}
	if ridesErr == nil {
		for i := range rides {
			byNum[rides[i].RideNumber] = &rides[i]
		}
	}

	var trains []TrainInfo
	seen := map[int]bool{}
	for i := range sched {
		e := &sched[i]
		seen[e.RideNumber] = true
		if r, ok := byNum[e.RideNumber]; ok {
			trains = append(trains, trainFromRide(r))
			continue
		}
		t := TrainInfo{
			Number:  e.RideNumber,
			DepTime: localHHMM(e.StartDate),
			ArrTime: localHHMM(e.EndDate),
			Classes: []SeatClassInfo{},
		}
		if e.StartStation.Code != "" && e.StartStation.Code != from {
			t.Origin = e.StartStation.Name // e.g. international train departing Yerevan
		}
		trains = append(trains, t)
	}
	// Rides ticket-search knows but the schedule missed (or schedule fetch failed).
	for i := range rides {
		if !seen[rides[i].RideNumber] {
			trains = append(trains, trainFromRide(&rides[i]))
		}
	}

	sort.Slice(trains, func(i, j int) bool { return trains[i].DepTime < trains[j].DepTime })

	return trains, nil
}
