package customerauthpg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/bits"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/customerauth"
	"github.com/omniflow/omniflow/internal/mailer"
)

type proofStub struct{}

func (proofStub) SealContact(string, string) ([]byte, []byte, error) { return nil, nil, nil }
func (proofStub) Send(context.Context, mailer.Message) error         { return nil }

func newProofService(t *testing.T, key byte, clock func() time.Time, enabled bool) *Service {
	t.Helper()
	// Never dialled: a proof is checked without the database.
	pool, err := pgxpool.New(context.Background(), "postgres://omniflow:omniflow@127.0.0.1:1/omniflow")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	options := Options{Clock: clock}
	if enabled {
		options.EmailSignIn = &EmailSignInOptions{Contacts: proofStub{}, Mailer: proofStub{}}
	}
	service, err := New(pool, bytes.Repeat([]byte{key}, 32), options)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// solveProof returns the first answer, and the first wrong one beside it.
func solveProof(challenge string) (solution, wrong string) {
	for number := 0; ; number++ {
		text := strconv.Itoa(number)
		digest := sha256.Sum256([]byte(challenge + ":" + text))
		if bits.LeadingZeros64(binary.BigEndian.Uint64(digest[:8])) >= EmailProofBits {
			return text, wrong
		}
		wrong = text
	}
}

func TestEmailProof(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	service := newProofService(t, 7, func() time.Time { return now }, true)
	challenge, expires, err := service.EmailSignInChallenge()
	if err != nil || !expires.Equal(now.Add(EmailProofLifetime)) {
		t.Fatalf("challenge: %v %v", expires, err)
	}
	if other, _, _ := service.EmailSignInChallenge(); other == challenge {
		t.Fatal("two challenges are the same")
	}
	// The browser's solver hashes one 64-byte block, 55 of them message.
	if len(challenge)+1+emailProofMaxSolution > 55 {
		t.Fatalf("a %d-character challenge does not fit one block", len(challenge))
	}
	solution, wrong := solveProof(challenge)
	if err := service.CheckEmailProof(EmailProof{challenge, solution}); err != nil {
		t.Fatalf("right answer: %v", err)
	}

	foreign, _, _ := newProofService(t, 8, func() time.Time { return now }, true).EmailSignInChallenge()
	foreignSolution, _ := solveProof(foreign)
	respelled := challenge + "\n"
	respelledSolution, _ := solveProof(respelled)
	for name, proof := range map[string]EmailProof{
		"nothing":           {},
		"no answer":         {Challenge: challenge},
		"wrong answer":      {challenge, wrong},
		"oversized answer":  {challenge, "000000000000" + solution},
		"made-up challenge": {"abc", solution},
		"another key":       {foreign, foreignSolution},
		"another spelling":  {respelled, respelledSolution},
	} {
		if err := service.CheckEmailProof(proof); !errors.Is(err, ErrEmailProofRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	now = expires
	if err := service.CheckEmailProof(EmailProof{challenge, solution}); !errors.Is(err, ErrEmailProofRejected) {
		t.Fatalf("expired: %v", err)
	}
}

func TestEmailProofIsAbsentWithoutEmailSignIn(t *testing.T) {
	service := newProofService(t, 7, nil, false)
	if _, _, err := service.EmailSignInChallenge(); !errors.Is(err, customerauth.ErrMagicLinkUnavailable) {
		t.Fatalf("challenge: %v", err)
	}
	if err := service.CheckEmailProof(EmailProof{}); !errors.Is(err, customerauth.ErrMagicLinkUnavailable) {
		t.Fatalf("check: %v", err)
	}
}
