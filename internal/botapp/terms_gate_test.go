package botapp

import (
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/omniflow/omniflow/internal/termsgate"
)

var gateDocuments = []termsgate.Document{
	{Kind: "terms", Slug: "terms", Title: "Правила сервиса"},
	{Kind: "offer", Slug: "offer", Title: "Публичная оферта"},
	{Kind: "privacy", Slug: "privacy", Title: "Политика конфиденциальности"},
}

// The gate links every document on the public site, says that accepting
// consents to the processing of personal data, and ends with the accept
// button.
func TestTermsGateLinksEveryDocument(t *testing.T) {
	view := termsGateView(LocaleRussian, gateDocuments, "https://lk.example.com/", "https://lk.example.com/pages/terms", "")
	rows := view.Keyboard.InlineKeyboard
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want three documents and the accept button", len(rows))
	}
	for index, document := range gateDocuments {
		button := rows[index][0]
		if button.URL != "https://lk.example.com/pages/"+document.Slug || !strings.Contains(button.Text, document.Title) {
			t.Fatalf("row %d = %q → %q", index, button.Text, button.URL)
		}
	}
	if rows[3][0].CallbackData != actionPrefix+termsAcceptAction {
		t.Fatalf("last row = %+v, want the accept button", rows[3][0])
	}
	if !strings.Contains(view.Text, "персональных данных") {
		t.Fatalf("text %q does not mention the privacy consent", view.Text)
	}
}

// Without a public address the documents open inside Telegram, and the
// gate lets those buttons through.
func TestTermsGateOpensDocumentsInTelegramWithoutAPublicAddress(t *testing.T) {
	view := termsGateView(LocaleEnglish, gateDocuments[:2], "", "", "")
	button := view.Keyboard.InlineKeyboard[0][0]
	if button.URL != "" || button.CallbackData != actionPrefix+"page:terms" {
		t.Fatalf("button = %+v, want an in-bot page", button)
	}
	if !termsPassThrough(button.CallbackData) || termsPassThrough(actionPrefix+"pages") {
		t.Fatal("only a document passes the gate")
	}
	if strings.Contains(view.Text, "personal data") {
		t.Fatalf("text %q mentions a privacy policy that is not published", view.Text)
	}
}

// With nothing published, the configured terms address stands in.
func TestTermsGateFallsBackToTheConfiguredAddress(t *testing.T) {
	view := termsGateView(LocaleEnglish, nil, "https://lk.example.com", "https://lk.example.com/pages/terms", "")
	rows := view.Keyboard.InlineKeyboard
	if len(rows) != 2 || rows[0][0].URL != "https://lk.example.com/pages/terms" {
		t.Fatalf("rows = %+v", rows)
	}
}

// The accept button carries the section the gate interrupted, and only one
// that is safe to open on its own.
func TestTermsGateAcceptLeadsWhereTheCustomerWasGoing(t *testing.T) {
	press := func(data string) *models.Update {
		return &models.Update{CallbackQuery: &models.CallbackQuery{Data: data}}
	}
	say := func(body string) *models.Update { return &models.Update{Message: &models.Message{Text: body}} }
	plan := actionPrefix + "plan:0b9d8f5e-6c1a-4f0e-9a55-0d8f4a8b7c11"
	for name, test := range map[string]struct {
		update *models.Update
		want   string
	}{
		"a section":                  {press(callbackPrefix + routePlans), callbackPrefix + routePlans},
		"an action with an argument": {press(plan), plan},
		"a command":                  {say("/plans"), callbackPrefix + routePlans},
		"a command to this bot":      {say("/wallet@omniflow_bot now"), callbackPrefix + routeWallet},
		"start":                      {say("/start"), ""},
		"an unknown section":         {press(callbackPrefix + "nowhere"), ""},
		"an unknown action":          {press(actionPrefix + "nowhere"), ""},
		"a payment":                  {press(actionPrefix + "confirm"), ""},
		"the documents list":         {press(actionPrefix + "pages"), ""},
		"the accept button":          {press(actionPrefix + termsAcceptAction), ""},
		"too long for a button":      {press(plan + ":" + strings.Repeat("9", 12)), ""},
	} {
		t.Run(name, func(t *testing.T) {
			resume := termsResume(test.update)
			if resume != test.want {
				t.Fatalf("resume = %q, want %q", resume, test.want)
			}
			rows := termsGateView(LocaleRussian, gateDocuments, "", "", resume).Keyboard.InlineKeyboard
			accept := rows[len(rows)-1][0].CallbackData
			if len(accept) > maxCallbackData {
				t.Fatalf("accept button data %q is %d bytes, over Telegram's limit", accept, len(accept))
			}
			if got, accepting := termsAccepting(&models.CallbackQuery{Data: accept}); !accepting || got != test.want {
				t.Fatalf("accepting %q leads to %q (%v), want %q", accept, got, accepting, test.want)
			}
		})
	}
	if got, accepting := termsAccepting(&models.CallbackQuery{Data: actionPrefix + termsAcceptAction + ":" + actionPrefix + "confirm"}); !accepting || got != "" {
		t.Fatalf("a forged payment leads to %q (%v), want the main menu", got, accepting)
	}
}
