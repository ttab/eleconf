package eleconf

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"

	"github.com/ttab/hybridsig"
	"golang.org/x/crypto/ssh"
)

// A hub publishing key is one of two kinds, told apart by its length and
// named by a fingerprint whose prefix says which: a 32-byte Ed25519 key with
// an SSH "SHA256:" fingerprint, or a 1984-byte hybrid ML-DSA-65-Ed25519 key,
// fingerprinted "ML-DSA-65-Ed25519:" and its JWK thumbprint, whose composite
// signatures under the context "elephant-hub" verify only if both halves do.
const (
	hubSignatureContext         = "elephant-hub"
	hubEd25519KeySize           = ed25519.PublicKeySize
	hubHybridKeySize            = 1984
	hubEd25519FingerprintPrefix = "SHA256:"
	hubHybridFingerprintPrefix  = "ML-DSA-65-Ed25519:"
)

var errHubBadSignature = errors.New("bad signature")

func hubHybridSuite() hybridsig.Suite {
	return hybridsig.MLDSA65Ed25519()
}

// hubKeyFingerprint computes a publishing key's fingerprint from its bytes,
// refusing any length but the two kinds'.
func hubKeyFingerprint(publicKey []byte) (string, error) {
	switch len(publicKey) {
	case hubEd25519KeySize:
		key, err := ssh.NewPublicKey(ed25519.PublicKey(publicKey))
		if err != nil {
			return "", fmt.Errorf("parse the Ed25519 key: %w", err)
		}

		return ssh.FingerprintSHA256(key), nil
	case hubHybridKeySize:
		key, err := hybridsig.NewPublicKey(hubHybridSuite(), publicKey)
		if err != nil {
			return "", fmt.Errorf("parse the hybrid key: %w", err)
		}

		return hubHybridFingerprintPrefix + key.Thumbprint(), nil
	default:
		return "", fmt.Errorf("a %d byte key is neither an Ed25519 nor a %s key",
			len(publicKey), hubHybridSuite().Name())
	}
}

// checkHubFingerprint checks that fingerprint names publicKey: the prefix
// names the kind of key, and the fingerprint is recomputed from the bytes.
func checkHubFingerprint(fingerprint string, publicKey []byte) error {
	var want int

	switch {
	case strings.HasPrefix(fingerprint, hubEd25519FingerprintPrefix):
		want = hubEd25519KeySize
	case strings.HasPrefix(fingerprint, hubHybridFingerprintPrefix):
		want = hubHybridKeySize
	default:
		return errors.New("unknown fingerprint type")
	}

	if len(publicKey) != want {
		return fmt.Errorf("the fingerprint names a %d byte key, but the key is %d bytes",
			want, len(publicKey))
	}

	got, err := hubKeyFingerprint(publicKey)
	if err != nil {
		return err
	}

	if got != fingerprint {
		return fmt.Errorf("the key hashes to %s", got)
	}

	return nil
}

// verifyHubSignature checks a publishing key's signature, dispatching on the
// length of the key.
func verifyHubSignature(publicKey, data, signature []byte) error {
	switch len(publicKey) {
	case hubEd25519KeySize:
		if !ed25519.Verify(publicKey, data, signature) {
			return errHubBadSignature
		}

		return nil
	case hubHybridKeySize:
		key, err := hybridsig.NewPublicKey(hubHybridSuite(), publicKey)
		if err != nil {
			return fmt.Errorf("parse the hybrid key: %w", err)
		}

		err = hybridsig.Verify(key, data, hubSignatureContext, signature)
		if err != nil {
			return errHubBadSignature
		}

		return nil
	default:
		return fmt.Errorf("a %d byte key is not a publishing key", len(publicKey))
	}
}
