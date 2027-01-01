package botapp

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	telegram "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/omniflow/omniflow/internal/installsettings"
)

func testEmojiDocument() map[string]any {
	return map[string]any{
		"text":    map[string]any{"⚠️": "11", "🎁": "12", "👤": "13", "bad": "14", "🔥": "not-a-number"},
		"buttons": map[string]any{"♻️": "21"},
		"headings": []any{
			map[string]any{"prefix": "🎉 <b>Готово</b>", "emoji": "✅", "ids": []any{"31", "32"}, "rest": "\n🎁"},
			map[string]any{"prefix": "x", "emoji": "✅", "ids": []any{"oops"}},
		},
		"bar": map[string]any{
			"leftOn": "41", "leftTip": "42", "leftOff": "43", "middleOn": "44", "middleTip": "45", "middleOff": "46", "rightOn": "47", "rightOff": "48",
		},
	}
}

func TestEmojiPackDressesText(t *testing.T) {
	pack := parseEmojiPack(testEmojiDocument())
	if pack == nil || len(pack.Text) != 3 || len(pack.Headings) != 1 {
		t.Fatalf("pack = %+v", pack)
	}
	warning := `<tg-emoji emoji-id="11">⚠️</tg-emoji>`
	cases := map[string]string{
		"⚠️ <b>Внимание</b>":      warning + " <b>Внимание</b>",
		"без эмодзи & <b>всё</b>": "без эмодзи & <b>всё</b>",
		// Code and an emoji that is already custom stay as they are.
		"<code>⚠️</code> ⚠️":                  "<code>⚠️</code> " + warning,
		`<tg-emoji emoji-id="9">🎁</tg-emoji>`: `<tg-emoji emoji-id="9">🎁</tg-emoji>`,
		`<a href="https://e.x/🎁">a</a>`:       `<a href="https://e.x/🎁">a</a>`,
		// A longer emoji that merely begins or ends with a known one is another emoji.
		"👤\u200d🎁": "👤\u200d🎁",
		"👤🏽":       "👤🏽",
		"🎉 <b>Готово</b>\n\nтекст": `<tg-emoji emoji-id="31">✅</tg-emoji><tg-emoji emoji-id="32">✅</tg-emoji>` + "\n" +
			`<tg-emoji emoji-id="12">🎁</tg-emoji>` + "\n\nтекст",
		"a < b": "a < b",
	}
	for source, want := range cases {
		if got := pack.dressText(source); got != want {
			t.Errorf("dressText(%q)\n got %q\nwant %q", source, got, want)
		}
	}
	if got := strings.Count(pack.dressText(strings.Repeat("🎁", 150)), "<tg-emoji"); got != maxCustomEmoji {
		t.Errorf("custom emoji = %d, want %d", got, maxCustomEmoji)
	}
}

func TestEmojiPackDrawsTheBar(t *testing.T) {
	pack := parseEmojiPack(testEmojiDocument())
	day := 24 * time.Hour
	cases := []struct {
		left time.Duration
		bar  string
		ids  string
	}{
		{0, "□□□□□□□□□□", "43 46 46 46 46 46 46 46 46 48"},
		{time.Hour, "■□□□□□□□□□", "42 46 46 46 46 46 46 46 46 48"},
		{9 * day, "■■■□□□□□□□", "41 44 45 46 46 46 46 46 46 48"},
		{90 * day, "■■■■■■■■■■", "41 44 44 44 44 44 44 44 44 47"},
	}
	for _, test := range cases {
		bar := progressBar(test.left, 30*day)
		if bar != test.bar {
			t.Errorf("progressBar(%s) = %q, want %q", test.left, bar, test.bar)
		}
		var ids []string
		for _, piece := range strings.Split(pack.dressText(bar+" 10%"), `emoji-id="`)[1:] {
			ids = append(ids, piece[:strings.IndexByte(piece, '"')])
		}
		if got := strings.Join(ids, " "); got != test.ids {
			t.Errorf("bar for %s = %s, want %s", test.left, got, test.ids)
		}
	}
	// Telegram answers ENTITY_TEXT_INVALID to a custom emoji over a plain character.
	if got := pack.dressText(progressBar(9*day, 30*day)); strings.ContainsAny(got, "■□") {
		t.Errorf("a bar piece stands on a character that is not an emoji: %q", got)
	}
	if got := pack.dressText("■□■□"); got != "■□■□" {
		t.Errorf("a shorter run was redrawn: %q", got)
	}
}

func TestEmojiPackMovesAButtonEmojiIntoItsIcon(t *testing.T) {
	pack := parseEmojiPack(testEmojiDocument())
	source := `{"inline_keyboard":[[{"text":"♻️ Продлить","callback_data":"v1:renew"},{"text":"♻️"},{"text":"♻️ A","icon_custom_emoji_id":"5"}]]}`
	got := pack.dressMarkup(source)
	for _, want := range []string{`"text":"Продлить"`, `"icon_custom_emoji_id":"21"`, `"callback_data":"v1:renew"`, `{"text":"♻️"}`, `"icon_custom_emoji_id":"5"`, `"text":"♻️ A"`} {
		if !strings.Contains(got, want) {
			t.Errorf("markup %s lacks %s", got, want)
		}
	}
	if force := `{"force_reply":true}`; pack.dressMarkup(force) != force {
		t.Error("a markup without inline buttons changed")
	}
}

// emojiTelegram answers like the Bot API and records what it was sent.
type emojiTelegram struct {
	bodies []string
	refuse string
}

func (fake *emojiTelegram) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	fake.bodies = append(fake.bodies, string(body))
	status, answer := http.StatusOK, `{"ok":true,"result":{"message_id":7,"date":1,"chat":{"id":1,"type":"private"}}}`
	if fake.refuse != "" && (bytes.Contains(body, []byte("tg-emoji")) || bytes.Contains(body, []byte("icon_custom_emoji_id"))) {
		status, answer = http.StatusBadRequest, `{"ok":false,"error_code":400,"description":"`+fake.refuse+`"}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer)), Request: request}, nil
}

func emojiClient(t *testing.T, fake *emojiTelegram) *telegram.Bot {
	t.Helper()
	applyCustomization(installsettings.Document{"emojiPack": testEmojiDocument()})
	t.Cleanup(func() { applyCustomization(installsettings.Document{}) })
	client, err := telegram.New("1:test", telegram.WithSkipGetMe(), telegram.WithHTTPClient(time.Minute, &http.Client{
		Transport: EmojiPackTransport(fake, slog.New(slog.DiscardHandler)),
	}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestEmojiPackTransport(t *testing.T) {
	view := View{Text: "🎁 <b>Подарок</b>", Keyboard: &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: "♻️ Продлить", CallbackData: "v1:renew"}},
	}}}
	t.Run("dresses a customer's message", func(t *testing.T) {
		fake := &emojiTelegram{}
		if _, err := emojiClient(t, fake).SendMessage(context.Background(), sendParams(1, view)); err != nil {
			t.Fatal(err)
		}
		if len(fake.bodies) != 1 || !strings.Contains(fake.bodies[0], `emoji-id="12"`) || !strings.Contains(fake.bodies[0], `"icon_custom_emoji_id":"21"`) {
			t.Fatalf("sent %q", fake.bodies)
		}
	})
	t.Run("leaves groups alone", func(t *testing.T) {
		fake := &emojiTelegram{}
		if _, err := emojiClient(t, fake).SendMessage(context.Background(), sendParams(-100, view)); err != nil {
			t.Fatal(err)
		}
		if len(fake.bodies) != 1 || strings.Contains(fake.bodies[0], "tg-emoji") {
			t.Fatalf("sent %q", fake.bodies)
		}
	})
	t.Run("a refused message goes out as written, and the next one is not tried", func(t *testing.T) {
		fake := &emojiTelegram{refuse: "Bad Request: DOCUMENT_INVALID"}
		client := emojiClient(t, fake)
		for range 2 {
			if _, err := client.SendMessage(context.Background(), sendParams(1, view)); err != nil {
				t.Fatal(err)
			}
		}
		if len(fake.bodies) != 3 || strings.Contains(fake.bodies[1], "tg-emoji") || !strings.Contains(fake.bodies[1], "♻️ Продлить") || strings.Contains(fake.bodies[2], "tg-emoji") {
			t.Fatalf("sent %d: %q", len(fake.bodies), fake.bodies)
		}
	})
	t.Run("an unmodified screen is not edited into a plain one", func(t *testing.T) {
		fake := &emojiTelegram{refuse: "Bad Request: message is not modified"}
		_, err := emojiClient(t, fake).EditMessageText(context.Background(), editParams(1, 5, view))
		if !messageNotModified(err) || len(fake.bodies) != 1 {
			t.Fatalf("err %v after %d requests", err, len(fake.bodies))
		}
	})
}
