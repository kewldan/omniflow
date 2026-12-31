package commercepg

import (
	"context"
	"fmt"
	"strconv"

	"github.com/omniflow/omniflow/internal/database/dbgen"
)

// NextOrderKey turns a key derived from a button into the key its next order
// should use.
//
// Such a key exists so a duplicate tap reaches the order the first tap opened.
// Once that order is cancelled or expired it can never be paid, and a tap on
// the same button is a new decision: replaying the closed order would refuse
// the customer's payment. Each closed order therefore moves the key on by one.
// The result depends only on what is stored, so two quick taps after a
// cancellation still agree on one key and open one order.
func (store *Store) NextOrderKey(ctx context.Context, customerID, key string) (string, error) {
	userID, err := parseUUID(customerID)
	if err != nil {
		return "", fmt.Errorf("customer ID: %w", err)
	}
	closed, err := dbgen.New(store.pool).CountClosedOrdersForKey(ctx, dbgen.CountClosedOrdersForKeyParams{UserID: userID, Key: key})
	if err != nil {
		return "", err
	}
	if closed == 0 {
		return key, nil
	}
	return key + ":again:" + strconv.Itoa(int(closed)), nil
}
