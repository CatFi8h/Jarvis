package gr

// Structured (non-text) API used by the Telegram Mini App backend. Command
// handlers in gr.go render text for the chat UI; these methods return data for
// JSON responses. Both share the same store, validation and checks.

import (
	"errors"
	"fmt"
	"time"

	"jarvis-bot/internal/i18n"
	grprov "jarvis-bot/internal/providers/gr"
)

// Direction is one selectable route for the Mini App.
type Direction struct {
	Token string `json:"token"` // "tb" | "bt"
	From  string `json:"from"`
	To    string `json:"to"`
}

// Directions lists the routes the parser supports.
func (a *App) Directions() []Direction {
	return []Direction{
		{Token: "tb", From: grprov.StationName(grprov.TbilisiCode), To: grprov.StationName(grprov.BatumiCode)},
		{Token: "bt", From: grprov.StationName(grprov.BatumiCode), To: grprov.StationName(grprov.TbilisiCode)},
	}
}

// TrainInfo is one train in a route+date listing (from the provider).
type TrainInfo = grprov.TrainInfo

// TrainsFor fetches the live train list for a direction token and date.
// chatID marks trains the chat already watches.
func (a *App) TrainsFor(chatID, dir, date string) (route string, trains []TrainInfo, err error) {
	from, to, ok := grprov.ParseDirection(dir)
	if !ok || (dir != "tb" && dir != "bt") {
		return "", nil, userErr("gr.bad_direction")
	}
	d, err := parseDate(date)
	if err != nil {
		return "", nil, err
	}
	trains, err = a.trains(chatID, from, to, d)
	if err != nil {
		return "", nil, err
	}
	return grprov.RouteLabel(from, to), trains, nil
}

// SearchView is one active search rendered for the Mini App.
type SearchView struct {
	ID         int64  `json:"id"`
	Route      string `json:"route"`
	Dir        string `json:"dir"` // "tb" | "bt"
	Date       string `json:"date"`
	Target     string `json:"target"` // "N804 @ 17:10"
	TrainNum   string `json:"train_number,omitempty"`
	DepTime    string `json:"dep_time,omitempty"`
	LastResult string `json:"last_result"`
	Available  bool   `json:"available"`
	BookURL    string `json:"book_url"`
}

func (a *App) searchView(s *Search) SearchView {
	res := s.resultText(i18n.Default) // the Mini App is English until T09
	return SearchView{
		ID:         s.ID,
		Route:      grprov.RouteLabel(s.FromCode, s.ToCode),
		Dir:        grprov.DirToken(s.FromCode),
		Date:       s.Date,
		Target:     s.targetShort(),
		TrainNum:   s.TrainNum,
		DepTime:    s.DepTime,
		LastResult: res,
		Available:  s.Available,
		BookURL:    a.prov.BookURL(i18n.Default, s.FromCode, s.ToCode, s.Date),
	}
}

// errStorage is the user-facing error for persistence failures (details are
// logged, not shown).
var errStorage = errors.New("storage problem — please try again in a moment")

// CreateSearch validates and registers a new watch for the chat, runs an
// immediate check, and returns the search with its current state. The error
// text is user-facing.
//
// Errors: an input problem (IsInvalid), *DuplicateError, *auth.QuotaError, or
// errStorage.
func (a *App) CreateSearch(chatID, dir, date, trainNum, depTime string) (SearchView, error) {
	from, to, ok := grprov.ParseDirection(dir)
	if !ok {
		return SearchView{}, userErr("gr.bad_direction")
	}
	d, err := parseDate(date)
	if err != nil {
		return SearchView{}, err
	}
	if trainNum == "" && depTime == "" {
		return SearchView{}, userErr("gr.target_missing")
	}
	if depTime != "" && !timeTokRe.MatchString(depTime) {
		return SearchView{}, userErr("gr.target_bad", "token", depTime)
	}
	if trainNum != "" && !numTokRe.MatchString(trainNum) {
		return SearchView{}, userErr("gr.target_bad", "token", trainNum)
	}
	if depTime != "" {
		depTime = grprov.NormHHMM(depTime)
	}

	s, dup, err := a.addSearch(chatID, from, to, d, depTime, trainNum)
	switch {
	case isQuota(err):
		return SearchView{}, err
	case err != nil:
		logger().Error("storage error", "op", "add search", "err", err)
		return SearchView{}, errStorage
	case dup:
		return SearchView{}, &DuplicateError{ID: s.ID}
	}

	if fresh, _, err := a.checkSearches([]Search{s}); err == nil {
		s = fresh[0]
	} else {
		logger().Warn("first check failed", "search_id", s.ID, "err", err)
	}
	return a.searchView(&s), nil
}

// DuplicateError: the chat already has an identical active search.
type DuplicateError struct{ ID int64 }

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("you already watch this train (search #%d)", e.ID)
}

// IsInvalid reports an input problem (bad direction, date, train); Message
// renders it in a language.
func IsInvalid(err error) bool {
	var ue *userError
	return errors.As(err, &ue)
}

// Message renders an error for a user in lang (translated input problems).
func Message(lang string, err error) string { return errText(lang, err) }

// BookURL is the gr.com.ge booking page for a route+date in lang.
func (a *App) BookURL(lang, from, to, date string) string {
	return a.prov.BookURL(lang, from, to, date)
}

// DateRange bounds the Mini App date picker and new searches: the dates on
// sale on gr.com.ge, today .. today+19 (Tbilisi; grprov.SalesWindowDays).
func (a *App) DateRange() (min, max string) {
	now := time.Now()
	return grprov.Today(now), grprov.LastSaleDate(now)
}
