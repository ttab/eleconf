package eleconf_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ttab/hybridsig/hubsig"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/ttab/eleconf"
	hubv1 "github.com/ttab/elephant-public-api/elephant/hub/v1"
	"github.com/ttab/hybridsig"
)

// fakeHub answers HubService's reads from signed schema versions.
type fakeHub struct {
	pub         []byte
	sign        func(data []byte) []byte
	fingerprint string
	kind        string
	keyStatus   hubv1.PublishingKeyStatus

	// versions by "name@version".
	versions map[string]*hubv1.GetArtifactVersionResponse
	// assets by "name@version/file".
	assets map[string][]byte
}

const (
	keyEd25519 = "ed25519"
	keyHybrid  = "hybrid"
)

func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()

	return newFakeHubKind(t, keyEd25519)
}

// newKey makes a publishing key of the kind: its public key, a signing
// function and its fingerprint.
func newKey(t *testing.T, kind string) ([]byte, func([]byte) []byte, string) {
	t.Helper()

	if kind == keyHybrid {
		key, err := hybridsig.GenerateKey(hubsig.Suite())
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}

		sign := func(data []byte) []byte {
			sig, err := key.Sign(data, hubsig.Context)
			if err != nil {
				t.Fatalf("sign: %v", err)
			}

			return sig
		}

		return key.PublicKey().Bytes(), sign,
			hubsig.HybridFingerprintPrefix + key.PublicKey().Thumbprint()
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	fingerprint, err := hubsig.Fingerprint(pub)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}

	sign := func(data []byte) []byte {
		return ed25519.Sign(priv, data)
	}

	return pub, sign, fingerprint
}

func newFakeHubKind(t *testing.T, kind string) *fakeHub {
	t.Helper()

	pub, sign, fingerprint := newKey(t, kind)

	return &fakeHub{
		pub:         pub,
		sign:        sign,
		fingerprint: fingerprint,
		kind:        kind,
		keyStatus:   hubv1.PublishingKeyStatus_PUBLISHING_KEY_STATUS_ACTIVE,
		versions:    make(map[string]*hubv1.GetArtifactVersionResponse),
		assets:      make(map[string][]byte),
	}
}

type publishOpts struct {
	manifestName string
	declaredHash string
	served       []byte
}

// publish signs a schema manifest for name at version over data.
func (h *fakeHub) publish(
	t *testing.T, name, version string, data []byte, opts publishOpts,
) {
	t.Helper()

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	if opts.declaredHash != "" {
		hash = opts.declaredHash
	}

	manifestName := name
	if opts.manifestName != "" {
		manifestName = opts.manifestName
	}

	file := name + ".json"

	manifest, err := json.Marshal(map[string]any{
		"kind":    "schema",
		"name":    manifestName,
		"version": strings.TrimPrefix(version, "v"),
		"assets": []map[string]string{
			{"file": file, "sha256": hash, "role": "schema"},
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}

	h.versions[name+"@"+version] = &hubv1.GetArtifactVersionResponse{
		Artifact: &hubv1.ArtifactInfo{
			Kind: hubv1.ArtifactKind_ARTIFACT_KIND_SCHEMA,
			Name: name,
		},
		Version: &hubv1.VersionInfo{
			Version:         version,
			SignatureType:   hubv1.SignatureType_SIGNATURE_TYPE_PUBLISHING_KEY,
			SigningIdentity: h.fingerprint,
		},
		Manifest:  manifest,
		Signature: h.sign(manifest),
		PublicKey: h.pub,
	}

	served := data
	if opts.served != nil {
		served = opts.served
	}

	h.assets[name+"@"+version+"/"+file] = served
}

func (h *fakeHub) GetArtifactVersion(
	_ context.Context, req *connect.Request[hubv1.GetArtifactVersionRequest],
) (*connect.Response[hubv1.GetArtifactVersionResponse], error) {
	if req.Msg.Kind != hubv1.ArtifactKind_ARTIFACT_KIND_SCHEMA {
		return nil, connect.NewError(connect.CodeInvalidArgument,
			errors.New("not a schema"))
	}

	v, ok := h.versions[req.Msg.Name+"@"+req.Msg.Version]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound,
			errors.New("no such version"))
	}

	return connect.NewResponse(v), nil
}

func (h *fakeHub) GetArtifactAsset(
	_ context.Context, req *connect.Request[hubv1.GetArtifactAssetRequest],
) (*connect.Response[hubv1.GetArtifactAssetResponse], error) {
	data, ok := h.assets[req.Msg.Name+"@"+req.Msg.Version+"/"+req.Msg.Filename]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound,
			errors.New("no such asset"))
	}

	sum := sha256.Sum256(data)

	return connect.NewResponse(&hubv1.GetArtifactAssetResponse{
		Filename: req.Msg.Filename,
		Sha256:   hex.EncodeToString(sum[:]),
		Data:     data,
	}), nil
}

func (h *fakeHub) GetPublishingKey(
	_ context.Context, req *connect.Request[hubv1.GetPublishingKeyRequest],
) (*connect.Response[hubv1.GetPublishingKeyResponse], error) {
	if req.Msg.Fingerprint != h.fingerprint {
		return nil, connect.NewError(connect.CodeNotFound,
			errors.New("no such key"))
	}

	return connect.NewResponse(&hubv1.GetPublishingKeyResponse{
		Fingerprint: h.fingerprint,
		PublicKey:   h.pub,
		Status:      h.keyStatus,
	}), nil
}

func schemaBytes(name string) []byte {
	return fmt.Appendf(nil, `{"name":%q}`, name)
}

func TestHubSchemaSourceLocksTheManifestHash(t *testing.T) {
	for _, kind := range []string{keyEd25519, keyHybrid} {
		t.Run(kind, func(t *testing.T) {
			testHubSchemaSourceLocksTheManifestHash(t, kind)
		})
	}
}

func testHubSchemaSourceLocksTheManifestHash(t *testing.T, kind string) {
	t.Helper()

	ctx := t.Context()
	hub := newFakeHubKind(t, kind)

	hub.publish(t, "se.ecms", "v1.7.0", schemaBytes("se.ecms"), publishOpts{})
	hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"), publishOpts{})

	sets := []eleconf.SchemaSet{{
		Name:    "stable",
		Version: "v1.7.0",
		Schemas: []string{"se.ecms", "se.tt"},
	}}

	schemas, err := eleconf.LoadSchemas(ctx,
		eleconf.NewHubSchemaSource(hub), sets, nil, true)
	if err != nil {
		t.Fatalf("load schemas: %v", err)
	}

	lock := eleconf.NewSchemaLockFile(schemas, nil)

	for _, name := range []string{"se.ecms", "se.tt"} {
		sum := sha256.Sum256(schemaBytes(name))

		got := lock.Schemas[name]
		if got.Hash != hex.EncodeToString(sum[:]) || got.Version != "v1.7.0" {
			t.Errorf("lock for %s = %+v", name, got)
		}
	}

	// Loading again checks against the lock.
	_, err = eleconf.LoadSchemas(ctx,
		eleconf.NewHubSchemaSource(hub), sets, lock, false)
	if err != nil {
		t.Fatalf("load schemas against the lock: %v", err)
	}
}

func TestHubSchemaSourceNamesAMissingSchema(t *testing.T) {
	hub := newFakeHub(t)

	hub.publish(t, "se.ecms", "v1.7.0", schemaBytes("se.ecms"), publishOpts{})
	hub.publish(t, "se.tt", "v1.6.3", schemaBytes("se.tt"), publishOpts{})

	_, err := eleconf.LoadSchemas(t.Context(),
		eleconf.NewHubSchemaSource(hub), []eleconf.SchemaSet{{
			Name:    "stable",
			Version: "v1.7.0",
			Schemas: []string{"se.ecms", "se.tt"},
		}}, nil, true)
	if !errors.Is(err, eleconf.ErrSchemaNotOnHub) {
		t.Fatalf("want ErrSchemaNotOnHub, got %v", err)
	}

	if !strings.Contains(err.Error(), `"se.tt"`) ||
		!strings.Contains(err.Error(), "v1.7.0") {
		t.Errorf("error does not name the schema and version: %v", err)
	}
}

func TestHubSchemaSourceRefuses(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, hub *fakeHub)
		want  string
	}{
		"bytes not matching the manifest": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{served: schemaBytes("tampered")})
			},
			want: "but the manifest declares",
		},
		"a manifest naming another schema": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{manifestName: "se.other"})
			},
			want: `the manifest names "se.other"`,
		},
		"a bad signature": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})
				hub.versions["se.tt@v1.7.0"].Signature[0] ^= 0xff
			},
			want: "signature does not verify",
		},
		"a signature broken at the end": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})

				sig := hub.versions["se.tt@v1.7.0"].Signature
				sig[len(sig)-1] ^= 0xff
			},
			want: "signature does not verify",
		},
		"a key that does not hash to its fingerprint": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})

				other, sign, _ := newKey(t, hub.kind)
				hub.pub = other
				hub.versions["se.tt@v1.7.0"].PublicKey = other
				hub.versions["se.tt@v1.7.0"].Signature = sign(
					hub.versions["se.tt@v1.7.0"].Manifest)
			},
			want: "publishing key hashes to",
		},
		"a key of the other kind under the fingerprint": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})

				otherKind := keyHybrid
				if hub.kind == keyHybrid {
					otherKind = keyEd25519
				}

				other, sign, _ := newKey(t, otherKind)
				hub.pub = other
				hub.versions["se.tt@v1.7.0"].PublicKey = other
				hub.versions["se.tt@v1.7.0"].Signature = sign(
					hub.versions["se.tt@v1.7.0"].Manifest)
			},
			want: "byte key",
		},
		"a revoked version": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})
				hub.versions["se.tt@v1.7.0"].Version.Revoked = true
			},
			want: "revoked",
		},
		"an inactive key": {
			setup: func(t *testing.T, hub *fakeHub) {
				t.Helper()
				hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"),
					publishOpts{})
				hub.keyStatus = hubv1.PublishingKeyStatus_PUBLISHING_KEY_STATUS_REVOKED
			},
			want: "not active",
		},
	}

	for _, kind := range []string{keyEd25519, keyHybrid} {
		for name, tc := range cases {
			t.Run(kind+"/"+name, func(t *testing.T) {
				hub := newFakeHubKind(t, kind)

				tc.setup(t, hub)

				refuse(t, hub, tc.want)
			})
		}
	}
}

func refuse(t *testing.T, hub *fakeHub, want string) {
	t.Helper()

	_, err := eleconf.LoadSchemas(t.Context(),
		eleconf.NewHubSchemaSource(hub), []eleconf.SchemaSet{{
			Name:    "stable",
			Version: "v1.7.0",
			Schemas: []string{"se.tt"},
		}}, nil, true)
	if err == nil {
		t.Fatal("want an error")
	}

	if !strings.Contains(err.Error(), want) {
		t.Errorf("want an error containing %q, got %v", want, err)
	}
}
