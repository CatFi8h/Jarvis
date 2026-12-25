// Package i18n holds the bot's message catalogs (English, Russian, Georgian)
// and renders them. English is the source; ru/ka must have every key (a test
// enforces it).
//
// Templates use named placeholders, "{name}", filled from args. An arg may
// itself be a message (Msg, or its JSON form {"key":…,"args":…}) — rendered
// in the same language first — or a list of messages, joined with newlines.
// That lets stored data (notification payloads, watches.last_result_key/args)
// carry translatable text without knowing the reader's language.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

// Langs are the supported languages; Default is the fallback.
var Langs = []string{"en", "ru", "ka"}

// Default language.
const Default = "en"

//go:embed locales/*.json
var files embed.FS

var catalogs = func() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, l := range Langs {
		raw, err := files.ReadFile("locales/" + l + ".json")
		if err != nil {
			panic(fmt.Sprintf("i18n: missing catalog %s: %v", l, err))
		}
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic(fmt.Sprintf("i18n: bad catalog %s: %v", l, err))
		}
		out[l] = m
	}
	return out
}()

// Msg is a translatable message: a catalog key plus named args.
type Msg struct {
	Key  string         `json:"key"`
	Args map[string]any `json:"args,omitempty"`
}

// M builds a Msg from key/value pairs: M("gr.duplicate", "id", 5).
func M(key string, kv ...any) Msg { return Msg{Key: key, Args: pairs(kv)} }

func pairs(kv []any) map[string]any {
	if len(kv) == 0 {
		return nil
	}
	m := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return m
}

// Supported reports whether lang has a catalog.
func Supported(lang string) bool { _, ok := catalogs[lang]; return ok }

// Lang maps a stored/Telegram language to a supported one ("ru-RU" → "ru").
func Lang(code string) string {
	if len(code) >= 2 && Supported(strings.ToLower(code[:2])) {
		return strings.ToLower(code[:2])
	}
	return Default
}

// T renders key in lang with key/value args: T("ru", "gr.duplicate", "id", 5).
func T(lang, key string, kv ...any) string { return render(lang, Msg{key, pairs(kv)}, false) }

// Render renders a message as plain text.
func Render(lang string, m Msg) string { return render(lang, m, false) }

// RenderHTML renders for Telegram's HTML parse mode: template markup (e.g.
// <b>) is kept, arg values are escaped.
func RenderHTML(lang string, m Msg) string { return render(lang, m, true) }

var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

func template(lang, key string) string {
	if s, ok := catalogs[Lang(lang)][key]; ok {
		return s
	}
	if s, ok := catalogs[Default][key]; ok {
		return s
	}
	return key // unknown key: visible, not fatal
}

func render(lang string, m Msg, escape bool) string {
	return placeholder.ReplaceAllStringFunc(template(lang, m.Key), func(ph string) string {
		name := ph[1 : len(ph)-1]
		v, ok := m.Args[name]
		if !ok {
			return ph
		}
		return value(lang, v, escape)
	})
}

func value(lang string, v any, escape bool) string {
	switch x := v.(type) {
	case Msg:
		return render(lang, x, escape)
	case *Msg:
		return render(lang, *x, escape)
	case []Msg:
		parts := make([]string, len(x))
		for i, m := range x {
			parts[i] = render(lang, m, escape)
		}
		return strings.Join(parts, "\n")
	case map[string]any: // a Msg after a JSON round trip
		if k, ok := x["key"].(string); ok {
			args, _ := x["args"].(map[string]any)
			return render(lang, Msg{Key: k, Args: args}, escape)
		}
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = value(lang, e, escape)
		}
		return strings.Join(parts, "\n")
	case float64: // JSON numbers
		if x == float64(int64(x)) {
			return fmt.Sprint(int64(x))
		}
	}
	s := fmt.Sprint(v)
	if escape {
		s = html.EscapeString(s)
	}
	return s
}

// Keys lists a catalog's keys, sorted (for tests).
func Keys(lang string) []string {
	out := make([]string, 0, len(catalogs[lang]))
	for k := range catalogs[lang] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Placeholders lists the placeholder names used by key in lang (for tests).
func Placeholders(lang, key string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(catalogs[lang][key], -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// Escape escapes text for Telegram's HTML parse mode.
func Escape(s string) string { return html.EscapeString(s) }
