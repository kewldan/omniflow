package accountcheckout

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/omniflow/omniflow/internal/commercepg"
	"github.com/omniflow/omniflow/internal/payments"
)

// Telegram Stars settles only inside Telegram. In the Mini App the invoice
// opens over the page (StarsInvoice below). From a browser it cannot: the bot
// sends an invoice and the customer pays it in the chat. That means two
// things, both handled here. The method is offered only to a customer the bot
// can actually reach — one with a Telegram identity — and a Stars payment's
// handoff is a deep link that opens the bot with `/start pay_<orderID>`, which
// is the bot's cue to send the invoice for that order.

// StarsInvoiceLink is the deep link that makes the bot send the invoice for
// one order.
func StarsInvoiceLink(botUsername, orderID string) string {
	botUsername = strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if botUsername == "" || orderID == "" {
		return ""
	}
	return "https://t.me/" + url.PathEscape(botUsername) + "?start=pay_" + url.QueryEscape(orderID)
}

// SetBotUsername attaches the resolver for the bot's own @name, which the
// Stars handoff is built from. It is the same resolver the sign-in screen
// uses, so the two never name different bots.
func (service *Service) SetBotUsername(resolve func(context.Context) string) {
	service.botUsername = resolve
}

// Handoff decides how a payment is presented to the customer: the kind, and
// the link to follow.
//
// A hosted page and a manual transfer are what the adapter said they were. A
// Stars intent carries no URL of its own, so it is presented as a Telegram
// invoice reachable through the bot link when the bot's name resolves — and
// as `none` when it does not, which the page treats as "finish this in the
// bot" rather than "nothing left to pay" whenever the order still owes money.
func (service *Service) Handoff(ctx context.Context, provider, checkoutURL, orderID string) (kind, link string) {
	if provider == ProviderTelegramStars && checkoutURL == "" && service.botUsername != nil {
		if invoice := StarsInvoiceLink(service.botUsername(ctx), orderID); invoice != "" {
			return HandoffTelegram, invoice
		}
	}
	return HandoffFor(provider, checkoutURL), checkoutURL
}

// StarsInvoice creates the invoice for the Stars payment already started on one
// of the customer's own orders, and returns the link a Mini App opens it by.
//
// It starts no payment: settlement needs the order's Stars intent, and without
// one the charge would arrive with nothing to settle. The Star count is the
// order's fixed quote, the number the bot's pre-checkout probe compares the
// charge with, and that probe also refuses a payer who does not own the order.
func (service *Service) StarsInvoice(ctx context.Context, customerID, orderID, locale string) (string, error) {
	order, err := service.store.Order(ctx, customerID, orderID, locale)
	if err != nil {
		return "", err
	}
	if err = OrderPayable(order, service.clock()); err != nil {
		return "", err
	}
	if order.PaymentIntentID == "" || order.Provider != ProviderTelegramStars || order.PaymentStatus == "succeeded" {
		return "", ErrOrderNotPayable
	}
	link, err := service.payments.StarsInvoiceLink(
		ctx, order.ID, order.Currency, order.ExternalMinor, starsInvoiceCopy(order.PlanName, locale),
	)
	if errors.Is(err, payments.ErrUnsupported) || errors.Is(err, payments.ErrProviderResponse) {
		service.logger.Warn("Telegram Stars invoice link could not be created", "order_id", order.ID, "error", err)
		return "", ErrProviderUnavailable
	}
	return link, err
}

// starsInvoiceCopy is what Telegram shows on the invoice. Telegram bounds the
// title and label at 32 characters and the description at 255, and refuses an
// empty one.
func starsInvoiceCopy(name, locale string) payments.StarsInvoice {
	title := "Order payment"
	if normalizeLocale(locale) == "ru" {
		title = "Оплата заказа"
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = title
	}
	return payments.StarsInvoice{Title: title, Description: clipRunes(name, 255), Label: clipRunes(name, 32)}
}

func clipRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// AttributeCampaign credits the advertising campaign whose link brought this
// customer, with the rules the bot applies to the same link: a customer
// created within the hour, once, and nobody who has paid. An unknown code
// changes nothing.
func (service *Service) AttributeCampaign(ctx context.Context, customerID, code string) error {
	_, err := service.orders.AttributeCampaign(ctx, customerID, code)
	if errors.Is(err, commercepg.ErrCampaignUnknown) {
		return nil
	}
	return err
}

// WithoutStars drops the Telegram Stars method from a list of choices.
func WithoutStars(choices []PaymentChoice) []PaymentChoice {
	kept := make([]PaymentChoice, 0, len(choices))
	for _, choice := range choices {
		if choice.Provider == ProviderTelegramStars {
			continue
		}
		kept = append(kept, choice)
	}
	return kept
}

// forCustomer narrows a list of payment choices to what this customer can
// actually use: Stars only when the bot can reach them.
func (service *Service) forCustomer(ctx context.Context, customerID string, choices []PaymentChoice) ([]PaymentChoice, error) {
	linked, err := service.store.HasTelegramIdentity(ctx, customerID)
	if err != nil {
		return nil, err
	}
	if !linked {
		choices = WithoutStars(choices)
	}
	if choices, err = service.VisibleChoices(ctx, customerID, choices); err != nil {
		return nil, err
	}
	for index := range choices {
		choices[index].CanSaveMethod = service.payments.RecurringAllowed(ctx, choices[index].Provider)
	}
	return LoyaltyChoices(ctx, service.orders, customerID, choices)
}

// HasTelegramIdentity reports whether the customer holds an active Telegram
// identity — the condition for anything that has to reach them in a chat.
func (store *Store) HasTelegramIdentity(ctx context.Context, customerID string) (bool, error) {
	var linked bool
	err := store.pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM identities
			WHERE user_id = $1::uuid AND provider = 'telegram' AND status = 'active'
		)`, customerID).Scan(&linked)
	return linked, err
}
