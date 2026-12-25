package panelpg

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/devicetrust"
)

// Shared-device verdicts.
const (
	SharedDeviceOpen       = "open"
	SharedDeviceLegitimate = "legitimate"
	SharedDeviceConfirmed  = "confirmed"
)

// SharedDevice is one device seen on two or more customers.
//
// The device is named only by its handle, the digest the customer's own device
// list uses; the hardware ID is never stored. What an operator weighs is on
// the row: how many accounts, how many of them took a trial, whether one
// invited another, and the trust factor the scan made of all it knows.
type SharedDevice struct {
	Handle        string `json:"handle"`
	Platform      string `json:"platform,omitempty"`
	Accounts      int32  `json:"accounts"`
	TrialAccounts int32  `json:"trialAccounts"`
	ReferralPairs int32  `json:"referralPairs"`
	// Trust is the trust factor, 0 to 100; Signals is what it is made of,
	// heaviest first.
	Trust          int32                 `json:"trust"`
	Signals        []devicetrust.Signal  `json:"signals"`
	NeedsAttention bool                  `json:"needsAttention"`
	Status         string                `json:"status"`
	DetectedAt     time.Time             `json:"detectedAt"`
	LastSeenAt     time.Time             `json:"lastSeenAt"`
	Customers      []SharedDeviceAccount `json:"customers"`
	// The latest verdict. On a reopened device it is the earlier one, kept so
	// the operator sees what was decided for fewer accounts.
	ReviewedAccounts int32      `json:"reviewedAccounts,omitempty"`
	ReviewReason     string     `json:"reviewReason,omitempty"`
	ReviewedBy       string     `json:"reviewedBy,omitempty"`
	ReviewedAt       *time.Time `json:"reviewedAt,omitempty"`
}

// SharedDeviceAccount is one customer on a shared device.
type SharedDeviceAccount struct {
	CustomerID   string    `json:"customerId"`
	FirstSeenAt  time.Time `json:"firstSeenAt"`
	LastSeenAt   time.Time `json:"lastSeenAt"`
	TrialClaimed bool      `json:"trialClaimed"`
	// InvitedBy is the customer who invited this one, when the inviter is on
	// the same device.
	InvitedBy string `json:"invitedBy,omitempty"`
}

// SharedDeviceFilter narrows the queue.
type SharedDeviceFilter struct {
	Status     string
	CustomerID string
	// MinAccounts keeps only devices with at least this many customers.
	MinAccounts int32
	// Doubtful keeps only devices whose trust factor asks for a person.
	Doubtful bool
	Cursor   string
	PageSize int32
}

// SharedDevicePage is one page of the queue.
type SharedDevicePage struct {
	Items      []SharedDevice `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

// SearchSharedDevices reads the shared-device queue, least trusted first.
func (service *Service) SearchSharedDevices(
	ctx context.Context, filter SharedDeviceFilter,
) (SharedDevicePage, error) {
	switch filter.Status {
	case "", SharedDeviceOpen, SharedDeviceLegitimate, SharedDeviceConfirmed:
	default:
		return SharedDevicePage{}, ErrValidaton
	}
	customer := pgtype.UUID{}
	if filter.CustomerID != "" {
		id, err := parseUUID(filter.CustomerID)
		if err != nil {
			return SharedDevicePage{}, err
		}
		customer = id
	}
	size := pageSize(filter.PageSize)
	params := dbgen.SearchSharedDevicesParams{
		Status: optionalText(filter.Status), UserID: customer, PageSize: size + 1,
	}
	if filter.MinAccounts > 2 {
		params.MinAccounts = pgtype.Int4{Int32: filter.MinAccounts, Valid: true}
	}
	if filter.Doubtful {
		params.TrustBelow = pgtype.Int4{Int32: devicetrust.AttentionBelow, Valid: true}
	}
	if trust, at, handle, ok := decodeDeviceCursor(filter.Cursor); ok {
		params.CursorTrust = pgtype.Int4{Int32: trust, Valid: true}
		params.CursorLastSeenAt = timestamp(at)
		params.CursorHandle = pgtype.Text{String: handle, Valid: true}
	}
	queries := service.queries()
	rows, err := queries.SearchSharedDevices(ctx, params)
	if err != nil {
		return SharedDevicePage{}, err
	}
	page := SharedDevicePage{Items: make([]SharedDevice, 0, min(len(rows), int(size)))}
	if len(rows) > int(size) {
		last := rows[size-1]
		page.NextCursor = strconv.Itoa(int(last.TrustScore)) + "|" + timeValue(last.LastSeenAt).UTC().Format(time.RFC3339Nano) + "|" + last.DeviceHandle
		rows = rows[:size]
	}
	handles := make([]string, 0, len(rows))
	for _, row := range rows {
		handles = append(handles, row.DeviceHandle)
		page.Items = append(page.Items, sharedDeviceFrom(row))
	}
	if len(handles) == 0 {
		return page, nil
	}
	accounts, err := queries.ListSharedDeviceAccounts(ctx, handles)
	if err != nil {
		return SharedDevicePage{}, err
	}
	byHandle := map[string][]SharedDeviceAccount{}
	for _, account := range accounts {
		byHandle[account.DeviceHandle] = append(byHandle[account.DeviceHandle], SharedDeviceAccount{
			CustomerID:   uuidString(account.UserID),
			FirstSeenAt:  timeValue(account.FirstSeenAt),
			LastSeenAt:   timeValue(account.LastSeenAt),
			TrialClaimed: account.TrialClaimed,
			InvitedBy:    uuidString(account.InvitedBy),
		})
	}
	for index := range page.Items {
		page.Items[index].Customers = byHandle[page.Items[index].Handle]
		if page.Items[index].Customers == nil {
			page.Items[index].Customers = []SharedDeviceAccount{}
		}
	}
	return page, nil
}

// sharedDeviceLegitimateReason is recorded when an operator marks a device
// legitimate without writing why: lifting a hold is not an adverse decision.
const sharedDeviceLegitimateReason = "legitimate"

// ReviewSharedDevice marks an open device `legitimate` (a family, a shared
// work phone). It stops the device refusing trials and holding referrals,
// covers the customers on the device now, and another customer joining
// reopens it. A reason is optional. The other verdict, a ban, is
// BanSharedDevice.
func (service *Service) ReviewSharedDevice(
	ctx context.Context, handle, status string, actor Actor,
) (SharedDevice, error) {
	if status != SharedDeviceLegitimate {
		return SharedDevice{}, ErrValidaton
	}
	reason := strings.TrimSpace(actor.Reason)
	if reason == "" {
		reason = sharedDeviceLegitimateReason
	}
	if actor.AdminID == "" || !validHandle(handle) {
		return SharedDevice{}, ErrValidaton
	}
	admin, err := parseUUID(actor.AdminID)
	if err != nil {
		return SharedDevice{}, err
	}
	var device SharedDevice
	err = service.inTx(ctx, func(queries *dbgen.Queries) error {
		if _, txErr := queries.GetSharedDevice(ctx, handle); txErr != nil {
			if errors.Is(txErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return txErr
		}
		row, txErr := queries.ReviewSharedDevice(ctx, dbgen.ReviewSharedDeviceParams{
			DeviceHandle: handle, Status: status,
			ReviewReason: optionalText(clipText(reason, 400)), ReviewedBy: admin,
		})
		if txErr != nil {
			return rejected(txErr)
		}
		device = sharedDeviceFrom(row)
		return appendAudit(ctx, queries, actor.audit(
			"panel.shared_device.reviewed", "risk", "shared_device", handle,
			map[string]any{"status": status, "accounts": row.Accounts},
		))
	})
	return device, err
}

// SharedDeviceBan is a ban of customers found on one device.
type SharedDeviceBan struct {
	// CustomerIDs are the customers to ban; each must be on the device.
	CustomerIDs []string `json:"customerIds"`
	// Reason is one of BanTemplates. It is recorded on every customer.
	Reason string `json:"reason"`
	// Notify sends the reason's template to each banned customer.
	Notify bool `json:"notify"`
	// Days is how long the ban lasts; zero is no end.
	Days int `json:"days"`
	// AnnulSubscriptions disables the customers' subscriptions in Remnawave.
	// The caller queues that through fulfillment; this records the request.
	AnnulSubscriptions bool `json:"annulSubscriptions"`
}

// SharedDeviceBanResult is what one ban did, per customer.
type SharedDeviceBanResult struct {
	Device    SharedDevice         `json:"device"`
	Customers []SharedDeviceBanned `json:"customers"`
}

// SharedDeviceBanned is one customer's outcome.
type SharedDeviceBanned struct {
	CustomerID string     `json:"customerId"`
	Outcome    string     `json:"outcome"`
	EndsAt     *time.Time `json:"endsAt,omitempty"`
	// Annulled counts the subscriptions queued to be disabled.
	Annulled int `json:"annulled"`
}

// maxBanDays bounds a timed ban; longer is "no end".
const maxBanDays = 3650

// CustomerBan is how one customer is banned: a reason from BanTemplates,
// whether they are told, and how long it lasts (zero is no end).
type CustomerBan struct {
	Reason             string `json:"reason"`
	Notify             bool   `json:"notify"`
	Days               int    `json:"days"`
	AnnulSubscriptions bool   `json:"annulSubscriptions"`
}

// Valid reports whether the ban names a known reason and a sane length.
func (ban CustomerBan) Valid() bool {
	_, known := BanTemplates[ban.Reason]
	return known && ban.Days >= 0 && ban.Days <= maxBanDays
}

// BanCustomer suspends one customer through SetCustomerStatus — the same
// suspension, lifecycle event, and audit entry as the customer page — with
// `recorded` as the reason, sets when the ban ends, and sends the reason's
// message when asked. Disabling subscriptions is the caller's, which owns
// fulfillment.
func (service *Service) BanCustomer(
	ctx context.Context, customerID string, ban CustomerBan, recorded string, actor Actor, now time.Time,
) (SharedDeviceBanned, error) {
	if !ban.Valid() || strings.TrimSpace(recorded) == "" {
		return SharedDeviceBanned{}, ErrValidaton
	}
	id, err := parseUUID(customerID)
	if err != nil {
		return SharedDeviceBanned{}, err
	}
	banActor := actor
	banActor.Reason = recorded
	outcome := SharedDeviceBanned{CustomerID: customerID, Outcome: "suspended"}
	if _, err = service.SetCustomerStatus(ctx, customerID, "suspended", banActor); err != nil {
		return SharedDeviceBanned{}, err
	}
	if ban.Days > 0 {
		end := now.UTC().Add(time.Duration(ban.Days) * 24 * time.Hour)
		outcome.EndsAt = &end
		if err = service.queries().SetSuspensionEnd(ctx, dbgen.SetSuspensionEndParams{
			UserID: id, EndsAt: timestamp(end),
		}); err != nil {
			return SharedDeviceBanned{}, err
		}
	}
	if ban.Notify {
		if _, err = service.MessageCustomer(ctx, customerID, BanTemplates[ban.Reason], banActor); err != nil {
			outcome.Outcome = "suspended_not_notified"
		}
	}
	return outcome, nil
}

// BanSharedDevice suspends the chosen customers on a device, each with the
// reason and, when asked, the reason's message, ending the ban after Days,
// and records the device as a confirmed second account.
//
// Each customer goes through SetCustomerStatus, so a ban here is the same
// suspension, lifecycle event, and audit entry as one from the customer page.
// Disabling subscriptions is queued by the caller, which owns fulfillment.
func (service *Service) BanSharedDevice(
	ctx context.Context, handle string, input SharedDeviceBan, actor Actor, now time.Time,
) (SharedDeviceBanResult, error) {
	if !(CustomerBan{Reason: input.Reason, Days: input.Days}).Valid() || actor.AdminID == "" ||
		!validHandle(handle) || len(input.CustomerIDs) == 0 {
		return SharedDeviceBanResult{}, ErrValidaton
	}
	queries := service.queries()
	device, err := queries.GetSharedDevice(ctx, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedDeviceBanResult{}, ErrNotFound
	}
	if err != nil {
		return SharedDeviceBanResult{}, err
	}
	if device.Status != SharedDeviceOpen {
		return SharedDeviceBanResult{}, ErrRejected
	}
	onDevice, err := queries.ListSharedDeviceCustomers(ctx, handle)
	if err != nil {
		return SharedDeviceBanResult{}, err
	}
	present := map[string]bool{}
	for _, id := range onDevice {
		present[uuidString(id)] = true
	}
	chosen := map[string]bool{}
	for _, id := range input.CustomerIDs {
		if !present[id] || chosen[id] {
			return SharedDeviceBanResult{}, ErrValidaton
		}
		chosen[id] = true
	}

	reason := "shared_device:" + input.Reason
	ban := CustomerBan{Reason: input.Reason, Notify: input.Notify, Days: input.Days}
	result := SharedDeviceBanResult{Customers: make([]SharedDeviceBanned, 0, len(input.CustomerIDs))}
	for _, customerID := range input.CustomerIDs {
		outcome, banErr := service.BanCustomer(ctx, customerID, ban, reason, actor, now)
		if banErr != nil {
			return SharedDeviceBanResult{}, banErr
		}
		result.Customers = append(result.Customers, outcome)
	}

	err = service.inTx(ctx, func(queries *dbgen.Queries) error {
		row, txErr := queries.ReviewSharedDevice(ctx, dbgen.ReviewSharedDeviceParams{
			DeviceHandle: handle, Status: SharedDeviceConfirmed,
			ReviewReason: optionalText(reason), ReviewedBy: optionalUUID(actor.AdminID),
		})
		if txErr != nil {
			return rejected(txErr)
		}
		result.Device = sharedDeviceFrom(row)
		return appendAudit(ctx, queries, actor.audit(
			"panel.shared_device.banned", "risk", "shared_device", handle,
			map[string]any{
				"reason": input.Reason, "customers": len(input.CustomerIDs), "days": input.Days,
				"notify": input.Notify, "annulSubscriptions": input.AnnulSubscriptions,
			},
		))
	})
	return result, err
}

// LiveEntitlements lists the entitlements of a customer's open subscriptions
// that are still running, for a ban that annuls them.
func (service *Service) LiveEntitlements(ctx context.Context, customerID string) ([]SubscriptionTarget, error) {
	customer, err := parseUUID(customerID)
	if err != nil {
		return nil, err
	}
	rows, err := service.queries().ListCustomerSubscriptionsDetailed(ctx, customer)
	if err != nil {
		return nil, err
	}
	targets := []SubscriptionTarget{}
	for _, row := range rows {
		if row.Subscription.Status != "active" || !row.EntitlementID.Valid {
			continue
		}
		targets = append(targets, SubscriptionTarget{
			SubscriptionID:  uuidString(row.Subscription.ID),
			EntitlementID:   uuidString(row.EntitlementID),
			RemnawaveUserID: row.Subscription.RemnawaveUserID.Int64,
			Label:           row.Subscription.Label,
			Status:          row.Subscription.Status,
		})
	}
	return targets, nil
}

// LiftExpiredBans restores customers whose timed ban has run out. It is the
// worker's, so the lifecycle event and audit entry name the system.
func (service *Service) LiftExpiredBans(ctx context.Context, now time.Time) (int, error) {
	expired, err := service.queries().ListExpiredSuspensions(ctx, dbgen.ListExpiredSuspensionsParams{
		Now: timestamp(now), PageSize: 500,
	})
	if err != nil {
		return 0, err
	}
	lifted := 0
	for _, id := range expired {
		err = service.inTx(ctx, func(queries *dbgen.Queries) error {
			if _, txErr := queries.ApplyCustomerLifecycle(ctx, dbgen.ApplyCustomerLifecycleParams{
				UserID: id, Status: "active",
			}); txErr != nil {
				return notFound(txErr)
			}
			if _, txErr := queries.InsertCustomerLifecycleEvent(ctx, dbgen.InsertCustomerLifecycleEventParams{
				UserID: id, Action: "restored", Reason: "ban_expired", ActorType: "system",
			}); txErr != nil {
				return txErr
			}
			if txErr := queries.SetSuspensionEnd(ctx, dbgen.SetSuspensionEndParams{UserID: id}); txErr != nil {
				return txErr
			}
			return appendAudit(ctx, queries, Actor{Type: "system", Reason: "ban_expired"}.audit(
				"customer.ban_expired", "customer", "customer", uuidString(id), map[string]any{},
			))
		})
		if err != nil {
			return lifted, err
		}
		lifted++
	}
	return lifted, nil
}

func sharedDeviceFrom(row dbgen.SharedDevice) SharedDevice {
	signals := []devicetrust.Signal{}
	// The scan wrote this; one that does not read back shows no reasons.
	_ = json.Unmarshal(row.TrustSignals, &signals)
	return SharedDevice{
		Handle:           row.DeviceHandle,
		Platform:         textValue(row.Platform),
		Accounts:         row.Accounts,
		TrialAccounts:    row.TrialAccounts,
		ReferralPairs:    row.ReferralPairs,
		Trust:            row.TrustScore,
		Signals:          signals,
		NeedsAttention:   row.Status == SharedDeviceOpen && row.TrustScore < devicetrust.AttentionBelow,
		Status:           row.Status,
		DetectedAt:       timeValue(row.DetectedAt),
		LastSeenAt:       timeValue(row.LastSeenAt),
		ReviewedAccounts: row.ReviewedAccounts.Int32,
		ReviewReason:     textValue(row.ReviewReason),
		ReviewedBy:       uuidString(row.ReviewedBy),
		ReviewedAt:       timePointer(row.ReviewedAt),
	}
}

// decodeDeviceCursor reads "<trust>|<last seen>|<handle>". An unreadable
// cursor is the first page, as everywhere else in the panel.
func decodeDeviceCursor(value string) (int32, time.Time, string, bool) {
	parts := strings.Split(strings.TrimSpace(value), "|")
	if len(parts) != 3 || !validHandle(parts[2]) {
		return 0, time.Time{}, "", false
	}
	trust, err := strconv.ParseInt(parts[0], 10, 32)
	if err != nil {
		return 0, time.Time{}, "", false
	}
	at, err := time.Parse(time.RFC3339Nano, parts[1])
	if err != nil {
		return 0, time.Time{}, "", false
	}
	return int32(trust), at, parts[2], true
}

// validHandle accepts what commerce.DeviceHandle produces: unpadded
// URL-safe base64.
func validHandle(handle string) bool {
	if len(handle) < 8 || len(handle) > 64 {
		return false
	}
	for _, character := range handle {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9', character == '-', character == '_':
		default:
			return false
		}
	}
	return true
}

func clipText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}
