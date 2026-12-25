// Package auth is the one authentication layer for the Mini App and the web:
// Telegram signature checks (Mini App initData, Login Widget), server-side
// sessions in an HttpOnly cookie, CSRF protection for cookie requests, the
// request Principal, role checks, and plan quotas.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Signature max ages.
const (
	InitDataMaxAge    = 12 * time.Hour // Mini App initData
	LoginWidgetMaxAge = 24 * time.Hour // Telegram Login Widget
)

// TelegramUser is who a verified Telegram payload says the caller is.
type TelegramUser struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	LanguageCode string `json:"language_code"`
}

// ErrBadSignature covers every verification failure (callers show one generic
// message; details are for logs/tests).
var ErrBadSignature = errors.New("telegram signature invalid")

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadSignature, fmt.Sprintf(format, args...))
}

// VerifyInitData authenticates a Telegram Mini App initData string per
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app
// (secret = HMAC-SHA-256("WebAppData", bot token)) and returns its user.
func VerifyInitData(initData, botToken string, maxAge time.Duration, now time.Time) (TelegramUser, error) {
	vals, err := url.ParseQuery(initData)
	if err != nil {
		return TelegramUser{}, bad("unparsable initData")
	}
	fields := map[string]string{}
	for k := range vals {
		fields[k] = vals.Get(k)
	}
	secret := hmacSHA256([]byte(botToken), []byte("WebAppData"))
	if err := checkHash(fields, secret); err != nil {
		return TelegramUser{}, err
	}
	if err := checkAge(fields["auth_date"], maxAge, now); err != nil {
		return TelegramUser{}, err
	}
	var u TelegramUser
	if err := json.Unmarshal([]byte(fields["user"]), &u); err != nil || u.ID == 0 {
		return TelegramUser{}, bad("initData has no user")
	}
	return u, nil
}

// VerifyLoginWidget authenticates Telegram Login Widget fields per
// https://core.telegram.org/widgets/login#checking-authorization
// (secret = SHA-256(bot token); HMAC-SHA-256 of the sorted
// data-check-string; auth_date at most maxAge old).
func VerifyLoginWidget(fields map[string]string, botToken string, maxAge time.Duration, now time.Time) (TelegramUser, error) {
	secret := sha256.Sum256([]byte(botToken))
	if err := checkHash(fields, secret[:]); err != nil {
		return TelegramUser{}, err
	}
	if err := checkAge(fields["auth_date"], maxAge, now); err != nil {
		return TelegramUser{}, err
	}
	id, err := strconv.ParseInt(fields["id"], 10, 64)
	if err != nil || id == 0 {
		return TelegramUser{}, bad("widget data has no id")
	}
	return TelegramUser{ID: id, Username: fields["username"], FirstName: fields["first_name"], LastName: fields["last_name"]}, nil
}

// checkHash verifies fields["hash"] = hex(HMAC-SHA-256(data_check_string, secret)),
// data_check_string = every other field as key=value, sorted, joined by \n.
func checkHash(fields map[string]string, secret []byte) error {
	got := fields["hash"]
	if got == "" {
		return bad("no hash")
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	want := hex.EncodeToString(hmacSHA256([]byte(strings.Join(lines, "\n")), secret))
	if !hmac.Equal([]byte(want), []byte(got)) {
		return bad("hash mismatch")
	}
	return nil
}

func checkAge(authDate string, maxAge time.Duration, now time.Time) error {
	ts, err := strconv.ParseInt(authDate, 10, 64)
	if err != nil {
		return bad("no auth_date")
	}
	if age := now.Sub(time.Unix(ts, 0)); maxAge > 0 && age > maxAge {
		return bad("expired (%s old)", age.Round(time.Second))
	}
	return nil
}

func hmacSHA256(data, key []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}
