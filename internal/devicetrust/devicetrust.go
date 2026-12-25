// Package devicetrust scores how likely a device shared by several customers
// is one person with several accounts.
//
// Two accounts on one phone are usually a couple, a parent, or a customer who
// lost their login, and there are too many of them for an operator to read.
// So every device gets a trust factor from 0 to 100 out of everything Omniflow
// already knows about the accounts on it, and only a low one asks for a
// person. The score decides what is shown first and what is counted; it never
// refuses, holds, or suspends anything.
package devicetrust

import (
	"slices"
	"time"
)

// AttentionBelow is the trust factor under which a device is put in front of
// an operator.
const AttentionBelow = 50

// What a signal says. The panel translates these.
const (
	CodeAccounts        = "accounts"
	CodeTrials          = "trials"
	CodeInvites         = "invites"
	CodeNobodyPaid      = "nobody_paid"
	CodeRelay           = "relay"
	CodeSameDevices     = "same_devices"
	CodeSuspended       = "suspended"
	CodeBannedBefore    = "banned_before"
	CodeBannedElsewhere = "banned_elsewhere"
	CodeBlocklisted     = "blocklisted"
	CodeChargebacks     = "chargebacks"
	CodeRejectedInvites = "rejected_invites"
	CodePayers          = "payers"
	CodeEverybodyPays   = "everybody_pays"
	CodeUsedTogether    = "used_together"
	CodeLegitimate      = "legitimate"
)

// Account is one customer on the device.
type Account struct {
	ID           string
	RegisteredAt time.Time
	FirstSeenAt  time.Time
	LastSeenAt   time.Time
	TookTrial    bool
	// Paid is a customer with money of their own in: a paid order that was not
	// given back.
	Paid bool
	// InvitedBy is whoever invited this customer, on this device or not.
	InvitedBy      string
	InviteRejected bool
	Suspended      bool
	Blocklisted    bool
	ChargedBack    bool
}

// Device is a shared device and what is known about it elsewhere.
type Device struct {
	Accounts []Account
	// SameDevices counts other devices that two or more of these accounts
	// also share.
	SameDevices int
	// BannedElsewhere counts accounts here that are also on another device an
	// operator banned.
	BannedElsewhere int
	// BannedBefore is an operator's earlier ban on this device.
	BannedBefore bool
	// ClearedElsewhere is every account here being on another device an
	// operator marked legitimate. An earlier "legitimate" on this device is
	// not credit: it was given before the account that reopened it joined.
	ClearedElsewhere bool
}

// Signal is one reason the trust factor moved.
type Signal struct {
	Code   string `json:"code"`
	Count  int    `json:"count"`
	Points int    `json:"points"`
}

// overlap is how long two accounts must have been in use at the same time
// before it reads as two people rather than one switching accounts.
const overlap = 24 * time.Hour

// Score returns the trust factor and what it is made of, heaviest first.
//
// A repeated trial, an invite, or a missing payment is weak on its own: two
// accounts need several of them together to fall below AttentionBelow. A third
// account is enough by itself unless every account pays, because three trials
// that cost the operator are common and three paying customers cost nothing.
func Score(device Device) (int, []Signal) {
	accounts := len(device.Accounts)
	var trials, payers, suspended, blocklisted, chargebacks, rejected, invites int
	present := map[string]bool{}
	for _, account := range device.Accounts {
		present[account.ID] = true
	}
	for _, account := range device.Accounts {
		trials += one(account.TookTrial)
		payers += one(account.Paid)
		suspended += one(account.Suspended)
		blocklisted += one(account.Blocklisted)
		chargebacks += one(account.ChargedBack)
		rejected += one(account.InviteRejected)
		invites += one(account.InvitedBy != "" && present[account.InvitedBy])
	}
	repeated := trials >= 2
	relays := relayed(device.Accounts)
	everybodyPays := payers == accounts

	signals := []Signal{}
	add := func(when bool, code string, count, points int) {
		if when {
			signals = append(signals, Signal{Code: code, Count: count, Points: points})
		}
	}
	add(accounts >= 3, CodeAccounts, accounts, -min(55+5*(accounts-3), 70))
	add(repeated, CodeTrials, trials, -min(20+5*(trials-2), 35))
	add(invites > 0, CodeInvites, invites, -min(15+10*(invites-1), 35))
	add(repeated && payers == 0, CodeNobodyPaid, accounts, -10)
	add(relays > 0, CodeRelay, relays, -10)
	add(repeated && device.SameDevices > 0, CodeSameDevices, device.SameDevices, -10)
	add(suspended > 0 && suspended < accounts, CodeSuspended, suspended, -40)
	add(device.BannedBefore, CodeBannedBefore, 1, -30)
	add(device.BannedElsewhere > 0, CodeBannedElsewhere, device.BannedElsewhere, -30)
	add(blocklisted > 0, CodeBlocklisted, blocklisted, -15)
	add(chargebacks > 0, CodeChargebacks, chargebacks, -20)
	add(rejected > 0, CodeRejectedInvites, rejected, -10)

	add(everybodyPays, CodeEverybodyPays, payers, 35)
	add(accounts == 2 && payers == 1, CodePayers, payers, 10)
	add((accounts == 2 || everybodyPays) && relays == 0 && usedTogether(device.Accounts),
		CodeUsedTogether, accounts, 5)
	add(device.ClearedElsewhere, CodeLegitimate, 1, 30)

	score := 100
	for _, signal := range signals {
		score += signal.Points
	}
	slices.SortStableFunc(signals, func(left, right Signal) int {
		return abs(right.Points) - abs(left.Points)
	})
	return min(max(score, 0), 100), signals
}

// relayed counts accounts that took a trial and were registered only after
// another account had last been used on the device: one ran out, the next
// began.
func relayed(accounts []Account) int {
	count := 0
	for _, next := range accounts {
		if next.TookTrial && slices.ContainsFunc(accounts, func(earlier Account) bool {
			return earlier.ID != next.ID && earlier.LastSeenAt.Before(next.RegisteredAt)
		}) {
			count++
		}
	}
	return count
}

// usedTogether reports whether every account was in use on the device over
// the same day or longer.
func usedTogether(accounts []Account) bool {
	var from, until time.Time
	for index, account := range accounts {
		if index == 0 || account.FirstSeenAt.After(from) {
			from = account.FirstSeenAt
		}
		if index == 0 || account.LastSeenAt.Before(until) {
			until = account.LastSeenAt
		}
	}
	return until.Sub(from) >= overlap
}

func one(condition bool) int {
	if condition {
		return 1
	}
	return 0
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
