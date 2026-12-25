package remnawavesync

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/devicetrust"
)

// bannedDevice starts the reason a ban records on a device, as opposed to the
// free text of a "legitimate" verdict.
const bannedDevice = "shared_device:"

// scoreDevices recomputes the trust factor of every shared device.
func scoreDevices(ctx context.Context, queries *dbgen.Queries) error {
	facts, err := queries.ListSharedDeviceFacts(ctx)
	if err != nil {
		return err
	}
	handles, devices := devicesFrom(facts)
	for start := 0; start < len(handles); start += devicePage {
		chunk := handles[start:min(start+devicePage, len(handles))]
		params := dbgen.SetSharedDeviceTrustParams{Handles: chunk}
		for _, handle := range chunk {
			score, signals := devicetrust.Score(devices[handle])
			encoded, encodeErr := json.Marshal(signals)
			if encodeErr != nil {
				return encodeErr
			}
			params.Scores = append(params.Scores, int32(score)) //nolint:gosec // 0..100
			params.Signals = append(params.Signals, string(encoded))
		}
		if _, err = queries.SetSharedDeviceTrust(ctx, params); err != nil {
			return err
		}
	}
	return nil
}

// devicesFrom groups the facts by device and adds what the other devices of
// the same accounts say.
func devicesFrom(facts []dbgen.ListSharedDeviceFactsRow) ([]string, map[string]devicetrust.Device) {
	onDevice := map[string][]dbgen.ListSharedDeviceFactsRow{}
	devicesOf := map[pgtype.UUID][]string{}
	handles := []string{}
	for _, fact := range facts {
		if len(onDevice[fact.DeviceHandle]) == 0 {
			handles = append(handles, fact.DeviceHandle)
		}
		onDevice[fact.DeviceHandle] = append(onDevice[fact.DeviceHandle], fact)
		devicesOf[fact.UserID] = append(devicesOf[fact.UserID], fact.DeviceHandle)
	}
	devices := make(map[string]devicetrust.Device, len(handles))
	for _, handle := range handles {
		rows := onDevice[handle]
		device := devicetrust.Device{}
		if reason := rows[0].ReviewReason; reason.Valid {
			device.BannedBefore = strings.HasPrefix(reason.String, bannedDevice)
		}
		common := map[string]int{}
		for _, row := range rows {
			device.Accounts = append(device.Accounts, accountFrom(row))
			banned := false
			for _, other := range devicesOf[row.UserID] {
				if other == handle {
					continue
				}
				common[other]++
				banned = banned || onDevice[other][0].Status == "confirmed"
			}
			if banned {
				device.BannedElsewhere++
			}
		}
		for other, accounts := range common {
			if accounts < 2 {
				continue
			}
			device.SameDevices++
			if accounts == len(rows) && onDevice[other][0].Status == "legitimate" {
				device.ClearedElsewhere = true
			}
		}
		devices[handle] = device
	}
	slices.Sort(handles)
	return handles, devices
}

func accountFrom(row dbgen.ListSharedDeviceFactsRow) devicetrust.Account {
	account := devicetrust.Account{
		ID:             row.UserID.String(),
		RegisteredAt:   row.RegisteredAt.Time,
		FirstSeenAt:    row.FirstSeenAt.Time,
		LastSeenAt:     row.LastSeenAt.Time,
		TookTrial:      row.TrialClaimed,
		Paid:           row.Paid,
		InviteRejected: row.InviteRejected,
		Suspended:      row.UserStatus == "suspended",
		Blocklisted:    row.Blocklisted,
		ChargedBack:    row.ChargedBack,
	}
	if row.InvitedBy.Valid {
		account.InvitedBy = row.InvitedBy.String()
	}
	return account
}
