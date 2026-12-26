package customerauthpg

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math/bits"
	"time"

	"github.com/omniflow/omniflow/internal/customerauth"
)

// The e-mail sign-in form sends a message to whatever address is typed into
// it, so a script could use the installation to mail strangers and spend the
// sender's reputation. Before asking, a browser therefore solves a small
// puzzle: find a number that gives SHA-256(challenge ":" number) a set count of
// leading zero bits. A person never sees it, no third party is involved, and
// each message costs the sender some computation.
const (
	// EmailProofBits is the work asked for: about 131,000 hashes on average,
	// a fraction of a second in a phone's browser.
	EmailProofBits = 17
	// EmailProofLifetime is how long a challenge can be answered. The form
	// asks for one when the field is focused, so it covers slow typing.
	EmailProofLifetime = 10 * time.Minute

	emailProofPurpose     = "customer-email-sign-in-proof"
	emailProofMaxSolution = 11
)

// ErrEmailProofRejected reports a missing, expired, foreign, or wrong answer.
var ErrEmailProofRejected = errors.New("the sign-in proof was not accepted")

// EmailProof is a browser's answer to a challenge.
type EmailProof struct {
	Challenge string `json:"challenge"`
	Solution  string `json:"solution"`
}

// EmailSignInChallenge issues a puzzle. Nothing is stored: the deadline is
// sealed into the challenge, and its random nonce makes each one unique.
func (service *Service) EmailSignInChallenge() (string, time.Time, error) {
	if service.emailSignIn == nil {
		return "", time.Time{}, customerauth.ErrMagicLinkUnavailable
	}
	expires := service.clock().Add(EmailProofLifetime).UTC().Truncate(time.Second)
	// Four bytes keep challenge, separator, and answer inside one SHA-256
	// block, which is what the browser's solver relies on.
	deadline := binary.BigEndian.AppendUint32(nil, uint32(expires.Unix()))
	sealed, err := service.sealSecret(string(deadline), emailProofPurpose)
	if err != nil {
		return "", time.Time{}, err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), expires, nil
}

// CheckEmailProof verifies an answer. It does not spend the challenge: the
// caller holds the store that remembers which ones were used.
func (service *Service) CheckEmailProof(proof EmailProof) error {
	if service.emailSignIn == nil {
		return customerauth.ErrMagicLinkUnavailable
	}
	if len(proof.Solution) == 0 || len(proof.Solution) > emailProofMaxSolution {
		return ErrEmailProofRejected
	}
	sealed, err := base64.RawURLEncoding.DecodeString(proof.Challenge)
	// The decoder skips line breaks and stray trailing bits. Only the exact
	// text that was issued counts, or one challenge would have many spellings
	// and each would be spent separately.
	if err != nil || base64.RawURLEncoding.EncodeToString(sealed) != proof.Challenge {
		return ErrEmailProofRejected
	}
	deadline, err := service.openSecret(sealed, emailProofPurpose)
	if err != nil || len(deadline) != 4 {
		return ErrEmailProofRejected
	}
	if service.clock().Unix() >= int64(binary.BigEndian.Uint32([]byte(deadline))) {
		return ErrEmailProofRejected
	}
	digest := sha256.Sum256([]byte(proof.Challenge + ":" + proof.Solution))
	if bits.LeadingZeros64(binary.BigEndian.Uint64(digest[:8])) < EmailProofBits {
		return ErrEmailProofRejected
	}
	return nil
}
