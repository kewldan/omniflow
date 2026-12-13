package payments

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func starsAgainst(t *testing.T, handler http.HandlerFunc) *TelegramStars {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := NewTelegramStars("000000:unit-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	provider.endpoint = server.URL
	return provider
}

func TestStarsInvoiceLinkCarriesTheOrderAndTheQuote(t *testing.T) {
	var got struct {
		Title    string `json:"title"`
		Payload  string `json:"payload"`
		Currency string `json:"currency"`
		Prices   []struct {
			Label  string `json:"label"`
			Amount int64  `json:"amount"`
		} `json:"prices"`
	}
	provider := starsAgainst(t, func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/createInvoiceLink") {
			t.Errorf("path = %q", request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_, _ = writer.Write([]byte(`{"ok":true,"result":"https://t.me/$abc"}`))
	})
	link, err := provider.InvoiceLink(context.Background(), StarsInvoice{
		Title: "Order payment", Description: "Plan", Label: "Plan", Payload: "order-1", Stars: 250,
	})
	if err != nil || link != "https://t.me/$abc" {
		t.Fatalf("link = %q, %v", link, err)
	}
	if got.Payload != "order-1" || got.Currency != "XTR" || len(got.Prices) != 1 || got.Prices[0].Amount != 250 {
		t.Fatalf("invoice = %+v", got)
	}
}

// The request URL holds the bot token, so neither a refusal nor a broken
// connection may carry it into an error somebody logs.
func TestStarsInvoiceLinkFailuresKeepTheTokenOut(t *testing.T) {
	invoice := StarsInvoice{Title: "t", Description: "d", Label: "l", Payload: "order-1", Stars: 1}
	refusing := starsAgainst(t, func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "bad request", http.StatusBadRequest)
	})
	unreachable := starsAgainst(t, func(http.ResponseWriter, *http.Request) {})
	unreachable.endpoint = "http://127.0.0.1:1"
	for name, provider := range map[string]*TelegramStars{"refused": refusing, "unreachable": unreachable} {
		_, err := provider.InvoiceLink(context.Background(), invoice)
		if !errors.Is(err, ErrProviderResponse) {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(err.Error(), "unit-token") {
			t.Fatalf("%s leaks the token: %v", name, err)
		}
	}
	if _, err := (&TelegramStars{}).InvoiceLink(context.Background(), invoice); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("without a token: %v", err)
	}
	if _, err := refusing.InvoiceLink(context.Background(), StarsInvoice{Payload: "order-1"}); err == nil {
		t.Fatal("an invoice for nothing was accepted")
	}
}
