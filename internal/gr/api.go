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
	if !ok {
		return "", nil, fmt.Errorf("bad direction %q", dir)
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
		BookURL:    a.prov.BookURL(s.FromCode, s.ToCode, s.Date),
	}
}

// errStorage is the user-facing error for persistence failures (details are
// logged, not shown).
var errStorage = errors.New("storage problem — please try again in a moment")

// SearchList returns the chat's active searches.
func (a *App) SearchList(chatID string) ([]SearchView, error) {
	ctx, cancel := opCtx()
	defer cancel()
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "list searches", "err", err)
		return nil, errStorage
	}
	out := make([]SearchView, 0, len(list))
	for i := range list {
		out = append(out, a.searchView(&list[i]))
	}
	return out, nil
}

// CreateSearch validates and registers a new watch for the chat, runs an
// immediate check, and returns the search with its current state. The error
// text is user-facing.
func (a *App) CreateSearch(chatID, dir, date, trainNum, depTime string) (SearchView, error) {
	from, to, ok := grprov.ParseDirection(dir)
	if !ok {
		return SearchView{}, fmt.Errorf("bad direction %q", dir)
	}
	d, err := parseDate(date)
	if err != nil {
		return SearchView{}, err
	}
	if trainNum == "" && depTime == "" {
		return SearchView{}, fmt.Errorf("pick a train (number or departure time)")
	}
	if depTime != "" {
		depTime = grprov.NormHHMM(depTime)
	}

	s, dup, err := a.addSearch(chatID, from, to, d, depTime, trainNum)
	switch {
	case errors.Is(err, errLimit):
		return SearchView{}, fmt.Errorf("limit of %d active searches reached — cancel one first", maxSearchesPerChat)
	case err != nil:
		logger().Error("storage error", "op", "add search", "err", err)
		return SearchView{}, errStorage
	case dup:
		return SearchView{}, fmt.Errorf("you already watch this train (search #%d)", s.ID)
	}

	if fresh, _, err := a.checkSearches([]Search{s}); err == nil {
		s = fresh[0]
	} else {
		logger().Warn("first check failed", "search_id", s.ID, "err", err)
	}
	return a.searchView(&s), nil
}

// ErrSearchNotFound means the id is not one of the chat's active searches.
var ErrSearchNotFound = errors.New("search not found")

// DeleteSearch cancels one of the chat's searches.
func (a *App) DeleteSearch(chatID string, id int64) error {
	ctx, cancel := opCtx()
	defer cancel()
	_, ok, err := a.store.CancelSearch(ctx, chatID, id)
	if err != nil {
		logger().Error("storage error", "op", "cancel", "err", err)
		return errStorage
	}
	if !ok {
		return fmt.Errorf("search #%d: %w", id, ErrSearchNotFound)
	}
	return nil
}

// CheckSearch polls one search right now and returns its fresh state.
func (a *App) CheckSearch(chatID string, id int64) (SearchView, error) {
	ctx, cancel := opCtx()
	defer cancel()
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "list searches", "err", err)
		return SearchView{}, errStorage
	}
	for _, s := range list {
		if s.ID == id {
			fresh, _, err := a.checkSearches([]Search{s})
			if err != nil {
				return SearchView{}, err
			}
			return a.searchView(&fresh[0]), nil
		}
	}
	return SearchView{}, fmt.Errorf("search #%d: %w", id, ErrSearchNotFound)
}

// MinDate/MaxDate bound the Mini App date picker: today .. today+40d (GR opens
// sales ~30-40 days ahead).
func (a *App) DateRange() (min, max string) {
	now := time.Now()
	return now.Format("2006-01-02"), now.AddDate(0, 0, 40).Format("2006-01-02")
}
