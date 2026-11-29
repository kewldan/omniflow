package accountpg

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/devicenames"
	"github.com/omniflow/omniflow/internal/remnawave"
)

// Device is one connected device as the customer sees it.
//
// There is deliberately no HWID and no IP address here. The handle is a digest
// the server can resolve back, the name is whatever the client reported about
// itself, and the timestamp is a date rather than a precise last-seen instant —
// enough for the customer to recognise their own laptop, not enough to build a
// movement log out of. The system version, the application, and the day the
// device first connected are there for the same reason: two phones of one
// model are told apart by what runs on them and when they were added.
type Device struct {
	Handle string
	Name   string
	// ModelName is the retail name behind a reported model code — "Galaxy S25
	// Ultra" for "SM-S938B"; empty when the report is already a name or the
	// code is not a known one.
	ModelName string
	Platform  string
	// OSVersion is the system version as the client reported it; may be empty.
	OSVersion string
	// App is the VPN client and its version, "Happ 4.12.0"; empty when the
	// client did not name itself.
	App string
	// FirstSeen is when the device was first registered; zero when unknown.
	FirstSeen time.Time
	LastSeen  time.Time
	// Alias is the customer's own name for the device, kept by Omniflow
	// beside the panel's list. Empty when they never named it.
	Alias string
}

// Devices lists the devices connected to one subscription.
func (service *Service) Devices(
	ctx context.Context, customerID, subscriptionID string,
) ([]Device, error) {
	row, err := service.subscriptionRecord(ctx, customerID, subscriptionID, "")
	if err != nil {
		return nil, err
	}
	if row.RemnawaveID <= 0 {
		return nil, ErrNotProvisioned
	}
	devices, err := service.remnawave.Devices(ctx, row.RemnawaveID)
	if err != nil {
		return nil, ErrRemnawaveUnavailable
	}
	projected := projectDevices(devices)
	userID, subscription, err := service.ownedSubscription(customerID, row.ID)
	if err != nil {
		return projected, nil
	}
	aliases, err := dbgen.New(service.pool).ListDeviceAliases(ctx, dbgen.ListDeviceAliasesParams{
		SubscriptionID: subscription, UserID: userID,
	})
	if err != nil {
		// A label is a convenience; the list itself is what the customer came for.
		service.logger.Warn("device aliases unavailable", "error", err)
		return projected, nil
	}
	byHandle := map[string]string{}
	for _, alias := range aliases {
		byHandle[alias.DeviceHandle] = alias.Alias
	}
	for index := range projected {
		projected[index].Alias = byHandle[projected[index].Handle]
	}
	return projected, nil
}

func (service *Service) ownedSubscription(customerID, subscriptionID string) (pgtype.UUID, pgtype.UUID, error) {
	userID, err := parseUUID(customerID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	subscription, err := parseUUID(subscriptionID)
	return userID, subscription, err
}

// RenameDevice stores the customer's own name for one device, or clears it
// when the name is empty. The handle must name a device the subscription has
// now, so a name cannot be parked against a device that is not there.
func (service *Service) RenameDevice(
	ctx context.Context, customerID, subscriptionID, handle, alias string,
) error {
	alias = strings.Join(strings.Fields(alias), " ")
	if utf8.RuneCountInString(alias) > 40 {
		return fmt.Errorf("%w: a device name is at most 40 characters", ErrInvalidInput)
	}
	row, err := service.subscriptionRecord(ctx, customerID, subscriptionID, "")
	if err != nil {
		return err
	}
	if row.RemnawaveID <= 0 {
		return ErrNotProvisioned
	}
	devices, err := service.remnawave.Devices(ctx, row.RemnawaveID)
	if err != nil {
		return ErrRemnawaveUnavailable
	}
	found := false
	for _, device := range devices.Devices {
		if commerce.DeviceHandle(device.HWID) == handle {
			found = true
			break
		}
	}
	if !found {
		return ErrNotFound
	}
	userID, subscription, err := service.ownedSubscription(customerID, row.ID)
	if err != nil {
		return err
	}
	queries := dbgen.New(service.pool)
	if alias == "" {
		return queries.DeleteDeviceAlias(ctx, dbgen.DeleteDeviceAliasParams{
			SubscriptionID: subscription, UserID: userID, DeviceHandle: handle,
		})
	}
	return queries.UpsertDeviceAlias(ctx, dbgen.UpsertDeviceAliasParams{
		SubscriptionID: subscription, UserID: userID, DeviceHandle: handle, Alias: alias,
	})
}

func projectDevices(devices remnawave.Devices) []Device {
	projected := make([]Device, 0, len(devices.Devices))
	for _, device := range devices.Devices {
		projected = append(projected, Device{
			Handle:    commerce.DeviceHandle(device.HWID),
			Name:      firstNonEmpty(device.DeviceModel, device.Platform),
			ModelName: devicenames.Name(derefString(device.DeviceModel)),
			Platform:  derefString(device.Platform),
			OSVersion: strings.TrimSpace(derefString(device.OSVersion)),
			App:       clientApp(derefString(device.UserAgent)),
			FirstSeen: device.CreatedAt.UTC(),
			LastSeen:  device.UpdatedAt.UTC(),
		})
	}
	return projected
}

// clientApp reads a VPN client's name and version out of its user agent.
//
// The clients in use agree on the first two fields and on nothing after them —
// "Happ/4.12.0/ios/2606121423535", "INCY/3.9.9/android Dalvik/2.1.0" — so only
// those are read. An agent that does not start with a name answers "", and one
// without a version answers the name alone: a line the customer reads has to
// be something the client said, not something guessed from the rest.
func clientApp(userAgent string) string {
	fields := strings.SplitN(strings.TrimSpace(userAgent), "/", 3)
	name := strings.TrimSpace(fields[0])
	// A browser that fetched the link calls itself Mozilla; that is not a client.
	if name == "" || name == "Mozilla" || utf8.RuneCountInString(name) > 32 ||
		strings.ContainsAny(name, " \t(;") {
		return ""
	}
	if len(fields) < 2 {
		return name
	}
	version, _, _ := strings.Cut(strings.TrimSpace(fields[1]), " ")
	if version == "" || utf8.RuneCountInString(version) > 16 || !strings.ContainsAny(version[:1], "0123456789") {
		return name
	}
	return name + " " + version
}

// RemoveDevice disconnects one device by its handle.
//
// The handle is resolved against the current device list rather than trusted:
// the server hashes each HWID it holds and matches, so the caller never supplies
// the identifier being acted on. A handle that matches nothing is reported as
// not found, which is also what a device removed from another tab a moment ago
// looks like.
func (service *Service) RemoveDevice(
	ctx context.Context, customerID, subscriptionID, handle string, request SecurityRequest,
) error {
	row, err := service.subscriptionRecord(ctx, customerID, subscriptionID, "")
	if err != nil {
		return err
	}
	if row.RemnawaveID <= 0 {
		return ErrNotProvisioned
	}

	devices, err := service.remnawave.Devices(ctx, row.RemnawaveID)
	if err != nil {
		return ErrRemnawaveUnavailable
	}
	target := ""
	name := ""
	for _, device := range devices.Devices {
		if commerce.DeviceHandle(device.HWID) == handle {
			target, name = device.HWID, firstNonEmpty(device.DeviceModel, device.Platform)
			break
		}
	}
	if target == "" {
		return ErrNotFound
	}

	if err = service.remnawave.DeleteDevice(ctx, row.RemnawaveID, target); err != nil {
		return ErrRemnawaveUnavailable
	}
	// The recorded metadata is the customer's own device label. The HWID stays
	// on the server, including out of the log the customer reads.
	service.recordSecurity(ctx, customerID, "device_removed", request, map[string]any{
		"subscription": row.Label, "device": name,
	})
	return nil
}

// RemoveAllDevices disconnects every device on one subscription.
//
// It is a separate operation rather than a loop over RemoveDevice because
// Remnawave offers it as one call: doing it device by device would leave a
// partially disconnected subscription behind if the third call failed.
func (service *Service) RemoveAllDevices(
	ctx context.Context, customerID, subscriptionID string, request SecurityRequest,
) (int, error) {
	row, err := service.subscriptionRecord(ctx, customerID, subscriptionID, "")
	if err != nil {
		return 0, err
	}
	if row.RemnawaveID <= 0 {
		return 0, ErrNotProvisioned
	}

	devices, err := service.remnawave.Devices(ctx, row.RemnawaveID)
	if err != nil {
		return 0, ErrRemnawaveUnavailable
	}
	if devices.Total == 0 {
		return 0, nil
	}
	if err = service.remnawave.DeleteAllDevices(ctx, row.RemnawaveID); err != nil {
		return 0, ErrRemnawaveUnavailable
	}
	service.recordSecurity(ctx, customerID, "devices_removed_all", request, map[string]any{
		"subscription": row.Label, "removed": devices.Total,
	})
	return devices.Total, nil
}

// RenameSubscription stores the customer's own label for a subscription.
func (service *Service) RenameSubscription(
	ctx context.Context, customerID, subscriptionID, label string,
) error {
	normalized, err := commerce.NormalizeSubscriptionLabel(label)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}
	userID, err := parseUUID(customerID)
	if err != nil {
		return err
	}
	target, err := parseUUID(subscriptionID)
	if err != nil {
		return ErrNotFound
	}
	if _, err = dbgen.New(service.pool).RenameAccountSubscription(ctx, dbgen.RenameAccountSubscriptionParams{
		SubscriptionID: target, UserID: userID, Label: normalized,
	}); err != nil {
		return ErrNotFound
	}
	return nil
}

func firstNonEmpty(values ...*string) string {
	for _, value := range values {
		if value != nil && *value != "" {
			return *value
		}
	}
	return ""
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
