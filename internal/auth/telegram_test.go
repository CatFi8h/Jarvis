package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

const testToken = "12345:TEST_TOKEN"

func dataCheck(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	return strings.Join(lines, "\n")
}

// SignInitData builds a valid initData string the way Telegram does.
func SignInitData(token string, fields map[string]string) string {
	secret := hmacSHA256([]byte(token), []byte("WebAppData"))
	hash := hex.EncodeToString(hmacSHA256([]byte(dataCheck(fields)), secret))
	v := url.Values{}
	for k, val := range fields {
		v.Set(k, val)
	}
	v.Set("hash", hash)
	return v.Encode()
}

// SignWidget adds the Login Widget hash to fields.
func SignWidget(token string, fields map[string]string) map[string]string {
	secret := sha256.Sum256([]byte(token))
	out := map[string]string{}
	for k, v := range fields {
		out[k] = v
	}
	out["hash"] = hex.EncodeToString(hmacSHA256([]byte(dataCheck(fields)), secret[:]))
	return out
}

func TestVerifyInitData(t *testing.T) {
	now := time.Now()
	fields := map[string]string{
		"auth_date": fmt.Sprint(now.Unix()),
		"query_id":  "AAF3xJcJ",
		"user":      `{"id":178954149,"first_name":"Igor","username":"igor","language_code":"ru"}`,
	}
	u, err := VerifyInitData(SignInitData(testToken, fields), testToken, time.Hour, now)
	if err != nil {
		t.Fatalf("valid initData rejected: %v", err)
	}
	if u.ID != 178954149 || u.FirstName != "Igor" || u.Username != "igor" || u.LanguageCode != "ru" {
		t.Fatalf("user = %+v", u)
	}

	good := SignInitData(testToken, fields)
	cases := []struct {
		name, data, token string
		maxAge            time.Duration
	}{
		{"tampered user", strings.Replace(good, "178954149", "999999999", 1), testToken, time.Hour},
		{"wrong bot token", good, "other:TOKEN", time.Hour},
		{"missing hash", "auth_date=1&user=%7B%22id%22%3A1%7D", testToken, time.Hour},
	}
	for _, tc := range cases {
		if _, err := VerifyInitData(tc.data, tc.token, tc.maxAge, now); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
	fields["auth_date"] = fmt.Sprint(now.Add(-25 * time.Hour).Unix())
	if _, err := VerifyInitData(SignInitData(testToken, fields), testToken, 12*time.Hour, now); !errors.Is(err, ErrBadSignature) {
		t.Fatal("expired initData accepted")
	}
}

func TestVerifyLoginWidget(t *testing.T) {
	now := time.Now()
	fields := map[string]string{
		"id": "42", "first_name": "Ann", "username": "ann", "photo_url": "https://t.me/i/userpic/320/x.jpg",
		"auth_date": fmt.Sprint(now.Add(-time.Hour).Unix()),
	}
	signed := SignWidget(testToken, fields)
	u, err := VerifyLoginWidget(signed, testToken, LoginWidgetMaxAge, now)
	if err != nil || u.ID != 42 || u.FirstName != "Ann" {
		t.Fatalf("valid widget: %+v %v", u, err)
	}

	tampered := map[string]string{}
	for k, v := range signed {
		tampered[k] = v
	}
	tampered["id"] = "43"
	if _, err := VerifyLoginWidget(tampered, testToken, LoginWidgetMaxAge, now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered accepted: %v", err)
	}
	// The Mini App's secret derivation must not validate widget data.
	wrongScheme := map[string]string{}
	for k, v := range fields {
		wrongScheme[k] = v
	}
	wrongScheme["hash"] = hex.EncodeToString(hmacSHA256([]byte(dataCheck(fields)), hmacSHA256([]byte(testToken), []byte("WebAppData"))))
	if _, err := VerifyLoginWidget(wrongScheme, testToken, LoginWidgetMaxAge, now); err == nil {
		t.Fatal("initData-style hash accepted as widget hash")
	}
	old := map[string]string{}
	for k, v := range fields {
		old[k] = v
	}
	old["auth_date"] = fmt.Sprint(now.Add(-25 * time.Hour).Unix())
	if _, err := VerifyLoginWidget(SignWidget(testToken, old), testToken, LoginWidgetMaxAge, now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expired widget accepted: %v", err)
	}
}
