package devicetrust

import (
	"strconv"
	"testing"
	"time"
)

var day = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// people builds accounts used on the device at the same time, the first
// `trials` of them with a trial and the first `payers` of them paying.
func people(count, trials, payers int) []Account {
	accounts := make([]Account, count)
	for index := range accounts {
		accounts[index] = Account{
			ID: strconv.Itoa(index), RegisteredAt: day.AddDate(0, -1, 0),
			FirstSeenAt: day, LastSeenAt: day.AddDate(0, 0, 10),
			TookTrial: index < trials, Paid: index < payers,
		}
	}
	return accounts
}

func TestScoreAsksForAPersonOnlyWhenEvidenceAddsUp(t *testing.T) {
	relay := func(accounts []Account) []Account {
		accounts[1].RegisteredAt = accounts[0].LastSeenAt.Add(time.Hour)
		accounts[1].FirstSeenAt = accounts[1].RegisteredAt
		accounts[1].LastSeenAt = accounts[1].FirstSeenAt.AddDate(0, 0, 3)
		return accounts
	}
	with := func(accounts []Account, change func([]Account)) []Account {
		change(accounts)
		return accounts
	}
	cases := []struct {
		name      string
		device    Device
		attention bool
	}{
		{"two accounts, nothing else", Device{Accounts: people(2, 0, 0)}, false},
		{"two accounts, two trials, nobody paid", Device{Accounts: people(2, 2, 0)}, false},
		{"one after another", Device{Accounts: relay(people(2, 2, 0))}, false},
		{"one after another, by its own invite", Device{Accounts: with(relay(people(2, 2, 0)), func(a []Account) {
			a[1].InvitedBy = "0"
		})}, true},
		{"the same, but the second one pays", Device{Accounts: with(relay(people(2, 2, 0)), func(a []Account) {
			a[1].InvitedBy, a[1].Paid = "0", true
		})}, false},
		{"back after a ban", Device{Accounts: with(people(2, 2, 0), func(a []Account) { a[0].Suspended = true })}, true},
		{"with an account from a banned device", Device{Accounts: people(2, 2, 0), BannedElsewhere: 1}, true},
		{"three accounts, one trial", Device{Accounts: people(3, 1, 0)}, true},
		{"three accounts, two pay", Device{Accounts: people(3, 1, 2)}, true},
		{"three accounts, everybody pays", Device{Accounts: people(3, 3, 3)}, false},
		{"three trials", Device{Accounts: people(3, 3, 0)}, true},
		{"a family an operator already cleared", Device{Accounts: people(3, 1, 0), ClearedElsewhere: true}, false},
		{"four trials, cleared elsewhere", Device{Accounts: people(4, 4, 0), ClearedElsewhere: true}, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			score, signals := Score(test.device)
			if score < 0 || score > 100 {
				t.Fatalf("score = %d, outside 0..100", score)
			}
			if (score < AttentionBelow) != test.attention {
				t.Fatalf("score = %d (%+v), want attention %v", score, signals, test.attention)
			}
		})
	}
}

func TestScoreFallsWithEveryFurtherTrial(t *testing.T) {
	previous := 101
	for count := 2; count <= 4; count++ {
		score, _ := Score(Device{Accounts: people(count, count, 0)})
		if score >= previous {
			t.Fatalf("%d trials score %d, not below %d", count, score, previous)
		}
		previous = score
	}
}

func TestAnInviterOffTheDeviceIsNotASignal(t *testing.T) {
	accounts := people(2, 0, 0)
	accounts[1].InvitedBy = "somebody else"
	if score, _ := Score(Device{Accounts: accounts}); score != 100 {
		t.Fatalf("score = %d, want 100", score)
	}
}
