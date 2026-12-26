package store

import "time"

// Tbilisi is the business time zone: watch dates, expiry and dashboard days.
var Tbilisi = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		return loc
	}
	return time.FixedZone("GET", 4*60*60) // no tzdata: Georgia has no DST
}()

// BusinessDay is t's Tbilisi calendar date as midnight UTC (how pgx sends a
// Go time to a date column without shifting the day).
func BusinessDay(t time.Time) time.Time {
	y, m, d := t.In(Tbilisi).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// DayStart is the instant Tbilisi day `day` (from BusinessDay) begins.
func DayStart(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, Tbilisi)
}
