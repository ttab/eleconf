package eleconf

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// TestHubSignatureVectors checks the hub vectors of the hybrid signature
// design (section 5.5), the ones elephant-hub's hubsign is held to.
func TestHubSignatureVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/hub-signature-vectors.json")
	if err != nil {
		t.Fatalf("read the vectors: %v", err)
	}

	var v struct {
		Context     string `json:"context"`
		Fingerprint string `json:"fingerprint"`
		Manifest    string `json:"manifest"`
		PublicKey   string `json:"public_key"`
		Signature   string `json:"signature"`
	}

	err = json.Unmarshal(data, &v)
	if err != nil {
		t.Fatalf("parse the vectors: %v", err)
	}

	pub, err := base64.RawURLEncoding.Strict().DecodeString(v.PublicKey)
	if err != nil {
		t.Fatalf("decode the key: %v", err)
	}

	sig, err := base64.RawURLEncoding.Strict().DecodeString(v.Signature)
	if err != nil {
		t.Fatalf("decode the signature: %v", err)
	}

	if v.Context != hubSignatureContext ||
		v.Fingerprint != "ML-DSA-65-Ed25519:zBMTFNnYmzQsClkVzL5MxScibR8FuYYhDyeAt18cexo" {
		t.Fatalf("unexpected vectors: %s %s", v.Context, v.Fingerprint)
	}

	err = checkHubFingerprint(v.Fingerprint, pub)
	if err != nil {
		t.Fatalf("check the fingerprint: %v", err)
	}

	err = verifyHubSignature(pub, []byte(v.Manifest), sig)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}

	// Either half broken: the ML-DSA-65 half is the first 3309 bytes.
	for _, i := range []int{0, 3308, 3309, len(sig) - 1} {
		broken := bytes.Clone(sig)
		broken[i] ^= 0x01

		err := verifyHubSignature(pub, []byte(v.Manifest), broken)
		if !errors.Is(err, errHubBadSignature) {
			t.Errorf("a signature broken at byte %d: %v", i, err)
		}
	}

	for _, n := range []int{0, 31, 33, 1983, 1985} {
		_, err := hubKeyFingerprint(make([]byte, n))
		if err == nil {
			t.Errorf("a %d byte key was fingerprinted", n)
		}
	}
}
