package payments

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/omniflow/omniflow/internal/commerce"
)

var (
	ErrInvalidSignature = errors.New("invalid webhook signature")
	ErrProviderResponse = errors.New("invalid provider response")
	ErrUnsupported      = errors.New("provider capability is not supported")
)

type Capabilities struct {
	Refunds       bool `json:"refunds"`
	PartialRefund bool `json:"partialRefund"`
	Recurring     bool `json:"recurring"`
	Webhooks      bool `json:"webhooks"`
	Polling       bool `json:"polling"`
}

type CreateRequest struct {
	OrderID        string
	IdempotencyKey string
	Amount         commerce.Money
	Description    string
	ReturnURL      string
	Metadata       map[string]string
	// SavePaymentMethod asks the provider to keep the instrument for later
	// charges without the customer present. It is set only when the customer
	// ticked the consent on this very checkout; an adapter that cannot bind
	// a method ignores it, and the checkout proceeds as an ordinary payment.
	SavePaymentMethod bool
	// Method is the provider method the customer chose, one of the adapter's
	// Methods(). Empty is the adapter's default; an adapter ignores a method
	// it does not know rather than guessing at one.
	Method string
}

// BoundMethod is the reusable token a provider issued for an instrument the
// customer asked to keep. Label is the masked description the provider gave
// (scheme and last digits) and never more.
type BoundMethod struct {
	Token string
	Label string
}

type Intent struct {
	ProviderReference string
	Status            string
	CheckoutURL       string
	Amount            commerce.Money
	ExpiresAt         *time.Time
	Metadata          map[string]string
	// BoundMethod is set when the provider confirms it kept the instrument
	// for recurring charges. Only an authenticated read (a poll or a
	// synchronous create) may carry it.
	BoundMethod *BoundMethod
	// RefundedMinor is the cumulative amount the provider reports returned
	// on a settled payment, from an authenticated read.
	RefundedMinor int64
	// Charged is what the provider was asked to collect when it is not the
	// requested amount in the requested currency — a ruble order taken in
	// euros. Only Create sets it; the payment service keeps it as the quote
	// that later maps the money received back onto the order.
	Charged *commerce.Money
}

type RefundRequest struct {
	PaymentReference string
	IdempotencyKey   string
	Amount           commerce.Money
	Reason           string
}

type Refund struct {
	ProviderReference string
	Status            string
	Amount            commerce.Money
}

// RefundPoller is implemented by adapters whose provider may accept a refund
// first and complete it later, and can be asked how it ended. The reference is
// the one Refund returned.
type RefundPoller interface {
	PollRefund(ctx context.Context, reference string) (Refund, error)
}

type WebhookEvent struct {
	ID                string
	Type              string
	ProviderReference string
	MerchantReference string
	Status            string
	Amount            commerce.Money
	OccurredAt        time.Time
	// Metadata is the notification's own metadata, untrusted like the rest of
	// an unsigned notification. It only decides whether a payment nobody here
	// opened is worth an authenticated look; the looked-up payment's metadata
	// is what anything acts on.
	Metadata map[string]string
	// PayerTelegramID is set by providers whose notification identifies the
	// payer instead of the order (Tribute donations). The payment service then
	// matches the payer's open intent for exactly this amount.
	PayerTelegramID string
	// RefundedMinor is the cumulative amount the provider reports returned
	// on this payment, when it says. Zero with a reversal status means the
	// whole payment went back.
	RefundedMinor int64
}

type Provider interface {
	Name() string
	Capabilities() Capabilities
	Create(context.Context, CreateRequest) (Intent, error)
	Poll(context.Context, string) (Intent, error)
	Refund(context.Context, RefundRequest) (Refund, error)
	VerifyWebhook(http.Header, []byte) (WebhookEvent, error)
}

// SavedChargeRequest asks a provider to charge a token it issued earlier.
//
// The token is opaque and provider-scoped. Omniflow never holds a card number,
// an expiry, or a verification value: the whole instrument stays with the
// acquirer, and this hands back the reference it gave us.
type SavedChargeRequest struct {
	OrderID        string
	IdempotencyKey string
	MethodToken    string
	Amount         commerce.Money
	Description    string
	// Metadata carries the same payer fields a checkout gets, for adapters
	// that put them on a fiscal receipt.
	Metadata map[string]string
}

// CustomerContactConsumer is implemented by adapters that need the payer's
// verified e-mail: an acquirer that refuses a checkout without one, or one
// that sends a fiscal receipt to it. The payment service opens the sealed
// contact only for these, so an address is never handed to a provider that
// has no use for it.
type CustomerContactConsumer interface {
	UsesCustomerContact() bool
}

// UsesCustomerContact reports whether an adapter should be given the payer's
// verified e-mail.
func UsesCustomerContact(provider Provider) bool {
	consumer, ok := provider.(CustomerContactConsumer)
	return ok && consumer.UsesCustomerContact()
}

// RecurringCharger is implemented by adapters that can charge a stored method
// without the customer present.
//
// It is separate from Create because the two are different acts: Create opens a
// checkout the customer completes, while this moves money on consent given
// earlier. Keeping them apart means no code path can accidentally charge a
// saved method while trying to start a checkout.
type RecurringCharger interface {
	ChargeSaved(context.Context, SavedChargeRequest) (Intent, error)
}

type Recoverer interface {
	Recover(context.Context, string) (Intent, bool, error)
}

// Canceller is implemented by adapters that can withdraw an open checkout at
// the provider, so a customer who cancelled an order cannot pay an invoice
// that is still sitting in another tab.
//
// It is best effort by nature: an adapter that has no such call — a Telegram
// Stars invoice link cannot be revoked, and a YooKassa payment created with
// immediate capture has nothing to cancel — simply does not implement it, and
// a payment that arrives anyway is settled as late and brought to an
// operator. CancelIntent returns nil once the provider holds no payable
// checkout for the reference, including when it had already been cancelled.
type Canceller interface {
	CancelIntent(ctx context.Context, providerReference string) error
}

// CurrencySupport is implemented by adapters that settle only some currencies.
// An adapter that does not implement it accepts whatever the order carries.
type CurrencySupport interface {
	SupportsCurrency(string) bool
}

// SupportsCurrency reports whether an adapter can settle a currency. Provider
// selection uses it so a customer is never offered an incompatible adapter.
func SupportsCurrency(provider Provider, currency string) bool {
	if support, ok := provider.(CurrencySupport); ok {
		return support.SupportsCurrency(currency)
	}
	return true
}

// Options describes the configured adapters for customer-facing selection.
func Options(providers map[string]Provider, order map[string]int) []commerce.PaymentOption {
	options := make([]commerce.PaymentOption, 0, len(providers))
	for name, provider := range providers {
		option := commerce.PaymentOption{Provider: name, Enabled: true, Recurring: provider.Capabilities().Recurring, Order: order[name]}
		if support, ok := provider.(CurrencySupport); ok {
			option.Currencies = supportedCurrencies(support)
		}
		options = append(options, option)
	}
	return options
}

// SettlementCurrencies is the closed set of currencies Omniflow prices plans in.
func SettlementCurrencies() []string { return append([]string(nil), settlementCurrencies...) }

// settlementCurrencies is the closed set of currencies Omniflow prices plans in.
// It exists so provider selection can enumerate compatibility without asking an
// adapter to publish a list it may not have.
var settlementCurrencies = []string{"XTR", "RUB", "USD", "EUR", "GBP", "AED", "AMD", "AUD", "AZN", "BYN", "CAD", "CHF", "CNY", "GEL", "INR", "KZT", "MDL", "NOK", "NZD", "PLN", "SEK", "TRY", "UAH", "UZS", "JPY", "KRW"}

func supportedCurrencies(support CurrencySupport) []string {
	supported := make([]string, 0, len(settlementCurrencies))
	for _, currency := range settlementCurrencies {
		if support.SupportsCurrency(currency) {
			supported = append(supported, currency)
		}
	}
	return supported
}

type Manual struct{}

func (Manual) Name() string { return "manual" }
func (Manual) Capabilities() Capabilities {
	return Capabilities{Refunds: true, PartialRefund: true}
}
func (Manual) Create(_ context.Context, request CreateRequest) (Intent, error) {
	return Intent{ProviderReference: request.OrderID, Status: "requires_action", Amount: request.Amount}, nil
}
func (Manual) Poll(context.Context, string) (Intent, error) { return Intent{}, ErrUnsupported }

// Refund records money the operator returned by hand. No provider will ever
// confirm it, so the operator's own word is the outcome; a refund left
// `pending` here would never complete.
func (Manual) Refund(_ context.Context, request RefundRequest) (Refund, error) {
	return Refund{ProviderReference: request.IdempotencyKey, Status: "succeeded", Amount: request.Amount}, nil
}
func (Manual) VerifyWebhook(http.Header, []byte) (WebhookEvent, error) {
	return WebhookEvent{}, ErrUnsupported
}

// CancelIntent succeeds trivially: a manual transfer has no checkout at any
// provider, so there is nothing to withdraw beyond the local intent. An
// operator approving the transfer afterwards still settles the order, as a
// payment after cancellation.
func (Manual) CancelIntent(context.Context, string) error { return nil }

// ConnectionProbe is implemented by adapters that can verify their credentials
// without moving money.
//
// The probe is a read the provider's own API already offers — listing recent
// payments, describing the authenticated application — chosen so that a failed
// probe means "these credentials do not work" and never "a customer was
// charged". An adapter that cannot answer that question without a side effect
// does not implement this, and the panel reports the credentials as untested
// rather than inventing a result.
type ConnectionProbe interface {
	Probe(context.Context) error
}

// Probe verifies an adapter's credentials where it can.
//
// ErrUnsupported separates "the credentials are wrong" from "this adapter has
// no way to tell", which the panel renders differently: the first is a
// misconfiguration an operator must fix, the second is a limitation.
func Probe(ctx context.Context, provider Provider) error {
	probe, ok := provider.(ConnectionProbe)
	if !ok {
		return ErrUnsupported
	}
	return probe.Probe(ctx)
}
