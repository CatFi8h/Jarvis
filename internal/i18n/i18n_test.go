package i18n

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Every key exists in every language, with the same placeholders.
func TestCatalogsComplete(t *testing.T) {
	en := Keys("en")
	if len(en) == 0 {
		t.Fatal("empty English catalog")
	}
	for _, lang := range Langs[1:] {
		got := Keys(lang)
		if !reflect.DeepEqual(got, en) {
			missing, extra := diff(en, got), diff(got, en)
			t.Errorf("%s: missing %v, extra %v", lang, missing, extra)
			continue
		}
		for _, k := range en {
			if a, b := Placeholders("en", k), Placeholders(lang, k); !reflect.DeepEqual(a, b) {
				t.Errorf("%s %q placeholders %v, en has %v", lang, k, b, a)
			}
		}
	}
}

func diff(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}

func TestRender(t *testing.T) {
	cases := []struct {
		name, lang, want string
		msg              Msg
	}{
		{"args", "en", "You already watch this train — search #5.", M("gr.duplicate", "id", 5)},
		{"russian", "ru", "Вы уже следите за этим поездом — поиск #5.", M("gr.duplicate", "id", 5)},
		{"fallback lang", "de", "You already watch this train — search #5.", M("gr.duplicate", "id", 5)},
		{"nested msg", "ru", "{head} — ⚠️ N803 найден, отправление в 08:00.", M("gr.st.diag", "diag", M("gr.diag.found", "train", 803, "time", "08:00"))},
		{"unknown key", "en", "no.such.key", M("no.such.key")},
	}
	for _, tc := range cases {
		if got := Render(tc.lang, tc.msg); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestJSONRoundTrip(t *testing.T) {
	// Stored payloads (notifications, last_result_args) come back as maps.
	m := M("heartbeat", "n", 2, "lines", []Msg{
		M("heartbeat.line", "label", "#1 A", "result", M("gr.result.sold_out")),
		M("heartbeat.line", "label", "#2 B", "result", M("gr.result.available", "total", 3, "breakdown", "E: 3")),
	})
	raw, _ := json.Marshal(m)
	var back Msg
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	got := Render("ru", back)
	want := "⏱ Продолжаю следить за поисками (2):\n#1 A: мест нет (всё продано)\n#2 B: ЕСТЬ МЕСТА — 3 (E: 3)"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestRenderHTMLEscapesArgsOnly(t *testing.T) {
	got := RenderHTML("en", M("gr.alert", "id", 1, "train", 804, "from", "A<b>", "to", "B&C", "time", "17:10",
		"date", "2027-01-01", "classes", "Economy: 3", "total", 3))
	if !strings.HasPrefix(got, "✅ <b>Search #1") || !strings.Contains(got, "A&lt;b&gt;→B&amp;C") {
		t.Fatalf("html: %q", got)
	}
}

func TestLang(t *testing.T) {
	for in, want := range map[string]string{"ru-RU": "ru", "KA": "ka", "en": "en", "de": "en", "": "en"} {
		if got := Lang(in); got != want {
			t.Errorf("Lang(%q) = %q, want %q", in, got, want)
		}
	}
}
