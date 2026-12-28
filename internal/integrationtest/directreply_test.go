//go:build integration

package integrationtest

import (
	"context"
	"strings"
	"testing"
)

// An operator writes to a customer from the card, and the customer simply types
// an answer. There is no request yet, so the answer has to open one: without
// that it was answered with the menu and nobody ever read it.
func TestAnswerToOperatorMessageOpensRequest(t *testing.T) {
	ctx := context.Background()
	harness := newHarness(t)
	flow := newBotFlow(ctx, t, harness)

	const answered, unasked, late, undelivered = int64(990101), int64(990102), int64(990103), int64(990104)
	const question = "What went wrong with the VPN?\nI read every answer myself."
	write := func(telegramID int64, status, sentAgo string) string {
		customer := flow.customerOf(ctx, t, telegramID)
		if _, err := harness.pool.Exec(ctx, `INSERT INTO customer_direct_messages (user_id, body, status, sent_at)
			VALUES ($1::uuid, $2, $3, CASE WHEN $3 = 'sent' THEN now() - $4::interval END)`, customer, question, status, sentAgo); err != nil {
			t.Fatalf("queue the operator message: %v", err)
		}
		return customer
	}
	tickets := func(customer string) (count, messages int, subject string) {
		if err := harness.pool.QueryRow(ctx, `SELECT count(DISTINCT t.id), count(m.id), coalesce(max(t.subject), '')
			FROM support_tickets t JOIN support_messages m ON m.ticket_id = t.id AND m.sender = 'customer'
			WHERE t.user_id = $1::uuid`, customer).Scan(&count, &messages, &subject); err != nil {
			t.Fatalf("read the requests: %v", err)
		}
		return count, messages, subject
	}

	customer := write(answered, "sent", "5 days")
	flow.say(ctx, answered, "It was slow in the evening")
	if screen := flow.telegram.lastScreen(t).Fields["text"]; !strings.Contains(screen, "What went wrong with the VPN?") {
		t.Fatalf("confirmation does not name the operator's question: %q", screen)
	}
	flow.say(ctx, answered, "And on mobile it did not connect")
	if count, messages, subject := tickets(customer); count != 1 || messages != 2 || subject != "What went wrong with the VPN?" {
		t.Fatalf("got %d requests, %d messages, subject %q; want one request holding both answers", count, messages, subject)
	}

	for name, id := range map[string]string{
		"nobody wrote":           flow.customerOf(ctx, t, unasked),
		"written too long ago":   write(late, "sent", "8 days"),
		"the message never left": write(undelivered, "failed", "0 days"),
	} {
		telegramID := map[string]int64{"nobody wrote": unasked, "written too long ago": late, "the message never left": undelivered}[name]
		flow.say(ctx, telegramID, "hello")
		if count, _, _ := tickets(id); count != 0 {
			t.Errorf("%s: a bare message opened %d requests, want the menu", name, count)
		}
	}
}
