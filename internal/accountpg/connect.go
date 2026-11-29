package accountpg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/customer"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/remnawavesync"
)

// ConnectionClient is one documented client application with the link that
// imports this subscription into it.
type ConnectionClient struct {
	Name string
	// DeepLink is empty when the subscription has no link yet, so the screen
	// renders no button rather than a broken one.
	DeepLink string
	// DownloadURL is where to get the application, when the operator said.
	DownloadURL string
	// Instructions are the operator's own words for this client, in the
	// customer's language. Empty means the generic steps.
	Instructions string
	// Downloads are store links and installers this installation serves.
	Downloads []commerce.ClientDownload
}

// Connection is everything the "connect a device" screen needs.
//
// The subscription URL is included because the screen exists to hand it over —
// by QR code, by deep link, or by copy. What the panel must not do is let it
// leak sideways, which is a transport concern the API enforces with a no-store
// cache policy and a referrer policy on the response.
type Connection struct {
	// SubscriptionURL is empty when the operator hides the bare link; the
	// import buttons still carry it, encrypted where the client allows.
	SubscriptionURL string
	LinkHidden      bool
	// Mirrors are the link on the operator's alternative origins.
	Mirrors   []commerce.MirroredLink
	Platform  string
	Platforms []commerce.ConnectPlatform
	Clients   []ConnectionClient
}

// Connection builds the connection instructions for one platform.
//
// The catalogue is read through internal/connectpg, which is the same query the
// bot reads. That is deliberate: a customer who reads one recommendation in the
// chat and a different one in the browser has been handed two products.
//
// The platform label comes back resolved to the customer's language rather than
// as a key, because an operator who adds a platform has no way to add a message
// to a compiled catalogue.
func (service *Service) Connection(
	ctx context.Context, customerID, subscriptionID, platform, locale string,
) (Connection, error) {
	subscription, err := service.SubscriptionURL(ctx, customerID, subscriptionID)
	if err != nil {
		return Connection{}, err
	}

	chosen, platforms, clients, err := service.connect.Resolve(ctx, platform, locale)
	if err != nil {
		return Connection{}, err
	}

	connection := Connection{
		SubscriptionURL: subscription.SubscriptionURL,
		LinkHidden:      service.links.HideRawLink,
		Platform:        chosen,
		Platforms:       platforms,
		Clients:         make([]ConnectionClient, 0, len(clients)),
	}
	if connection.LinkHidden {
		connection.SubscriptionURL = ""
	} else {
		connection.Mirrors = service.links.MirrorLinks(subscription.SubscriptionURL)
	}
	for _, client := range clients {
		connection.Clients = append(connection.Clients, ConnectionClient{
			Name: client.Name, DeepLink: service.links.DeepLink(client, subscription.SubscriptionURL),
			DownloadURL: client.DownloadURL, Instructions: client.Instructions,
			Downloads: client.Downloads,
		})
	}
	return connection, nil
}

// RotateSubscriptionLink issues a new access link and invalidates the old one.
//
// This is the most destructive thing a customer can do to their own working
// setup: every device stops connecting until the new link is imported. It is
// also the only remedy when a link has been shared or leaked, which is why it
// exists. The API gates it behind confirmation and a recent authentication; this
// function performs it and records that it happened.
func (service *Service) RotateSubscriptionLink(
	ctx context.Context, customerID, subscriptionID string, request SecurityRequest,
) (string, error) {
	row, err := service.subscriptionRecord(ctx, customerID, subscriptionID, "")
	if err != nil {
		return "", err
	}
	if row.RemnawaveID <= 0 {
		return "", ErrNotProvisioned
	}
	if err = service.rotate(ctx, customerID, row); err != nil {
		return "", err
	}
	// The new link is read back rather than assumed: Remnawave mints it, and
	// showing the customer the old one after a rotation would be worse than
	// showing none.
	rotated, err := service.remnawave.Subscription(ctx, row.RemnawaveID)
	if err != nil {
		return "", ErrRemnawaveUnavailable
	}

	// The event names the subscription and nothing else. Putting the link in the
	// customer's own security log would defeat the rotation it is recording.
	service.recordSecurity(ctx, customerID, "subscription_key_rotated", request, map[string]any{
		"subscription": row.Label,
	})
	if service.links.HideRawLink {
		return "", nil
	}
	return rotated.SubscriptionURL, nil
}

// UpdateTimezone stores the customer's timezone and nothing else. The panel
// calls it to adopt the browser's zone for an account still on the UTC every
// account starts with; going through UpdateProfile would also pin the bot's
// language, which for a customer on "auto" follows Telegram's.
func (service *Service) UpdateTimezone(ctx context.Context, customerID, timezone string) (Customer, error) {
	// LoadLocation reads "" as UTC and "Local" as the server's own zone;
	// neither is something a customer chose.
	if timezone == "" || timezone == "Local" {
		return Customer{}, fmt.Errorf("%w: invalid timezone", ErrInvalidInput)
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return Customer{}, fmt.Errorf("%w: invalid timezone: %s", ErrInvalidInput, err.Error())
	}
	userID, err := parseUUID(customerID)
	if err != nil {
		return Customer{}, err
	}
	updated, err := dbgen.New(service.pool).UpdateAccountTimezone(ctx, dbgen.UpdateAccountTimezoneParams{
		UserID: userID, Timezone: timezone,
	})
	if err != nil {
		return Customer{}, ErrNotFound
	}
	return Customer{
		ID: customerID, Locale: updated.Locale, Timezone: updated.Timezone, Status: updated.Status,
	}, nil
}

// UpdateProfile stores the customer's locale and timezone.
//
// The locale is written to both places the two surfaces read it from. The bot
// resolves its language as bot_preferences.locale, then the Telegram client's
// language, then users.locale — so a profile screen that wrote only the last
// of those promised to change the bot's language and, for any customer whose
// preferences row said anything at all, did not. Both writes share one
// transaction: the two surfaces must never disagree about a single choice.
func (service *Service) UpdateProfile(
	ctx context.Context, customerID, locale, timezone string,
) (Customer, error) {
	if err := customer.ValidateLocaleTimezone(locale, timezone); err != nil {
		return Customer{}, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}
	userID, err := parseUUID(customerID)
	if err != nil {
		return Customer{}, err
	}
	tx, err := service.pool.Begin(ctx)
	if err != nil {
		return Customer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := dbgen.New(tx)
	updated, err := queries.UpdateAccountProfile(ctx, dbgen.UpdateAccountProfileParams{
		UserID: userID, Locale: locale, Timezone: timezone,
	})
	if err != nil {
		return Customer{}, ErrNotFound
	}
	if err = queries.SetBotPreferenceLocale(ctx, dbgen.SetBotPreferenceLocaleParams{
		UserID: userID, Locale: locale,
	}); err != nil {
		return Customer{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Customer{}, err
	}
	return Customer{
		ID: customerID, Locale: updated.Locale, Timezone: updated.Timezone, Status: updated.Status,
	}, nil
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

func parseUUID(value string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(strings.TrimSpace(value)); err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: malformed identifier", ErrNotFound)
	}
	return id, nil
}

func uuidString(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	value, err := id.Value()
	if err != nil {
		return ""
	}
	text, _ := value.(string)
	return text
}

// rotate re-issues one subscription's link under the operator's switch and
// cooldown, which the bot shares through the same claim.
func (service *Service) rotate(ctx context.Context, customerID string, row record) error {
	userID, err := parseUUID(customerID)
	if err != nil {
		return err
	}
	subscriptionID, err := parseUUID(row.ID)
	if err != nil {
		return err
	}
	err = remnawavesync.RotateLink(ctx, service.pool, service.remnawave, service.links, userID, subscriptionID, row.RemnawaveID)
	var cooldown *remnawavesync.RotationCooldownError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, remnawavesync.ErrRotationDisabled):
		return ErrRotationDisabled
	case errors.As(err, &cooldown):
		return err
	case errors.Is(err, remnawavesync.ErrRotationUnknown):
		return ErrNotFound
	}
	return ErrRemnawaveUnavailable
}

// RotationSummary reports what re-issuing every link did.
type RotationSummary struct {
	Rotated int
	// CoolingDown are subscriptions skipped because their link was re-issued
	// too recently; NotProvisioned have no link yet.
	CoolingDown    int
	NotProvisioned int
}

// RotateAllSubscriptionLinks re-issues the link of every subscription the
// customer holds, for a customer who suspects all of them leaked at once. A
// subscription inside its cooldown is skipped and counted rather than failing
// the rest; a Remnawave failure stops the run and reports it.
func (service *Service) RotateAllSubscriptionLinks(
	ctx context.Context, customerID, locale string, request SecurityRequest,
) (RotationSummary, error) {
	if !service.links.RevokeAllowed() {
		return RotationSummary{}, ErrRotationDisabled
	}
	overview, err := service.Overview(ctx, customerID, locale)
	if err != nil {
		return RotationSummary{}, err
	}
	var summary RotationSummary
	for _, subscription := range overview.Subscriptions {
		row, recordErr := service.subscriptionRecord(ctx, customerID, subscription.ID, "")
		if recordErr != nil {
			return summary, recordErr
		}
		if row.RemnawaveID <= 0 {
			summary.NotProvisioned++
			continue
		}
		rotateErr := service.rotate(ctx, customerID, row)
		var cooldown *remnawavesync.RotationCooldownError
		switch {
		case errors.As(rotateErr, &cooldown):
			summary.CoolingDown++
			continue
		case rotateErr != nil:
			return summary, rotateErr
		}
		summary.Rotated++
		service.recordSecurity(ctx, customerID, "subscription_key_rotated", request, map[string]any{
			"subscription": row.Label,
		})
	}
	return summary, nil
}
