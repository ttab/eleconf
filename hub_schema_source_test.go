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
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/ttab/eleconf"
	hubv1 "github.com/ttab/elephant-public-api/elephant/hub/v1"
	"github.com/ttab/elephant-public-api/elephant/hub/v1/hubv1connect"
	"golang.org/x/crypto/ssh"
)

// fakeHub answers HubService's reads from signed schema versions.
type fakeHub struct {
	hubv1connect.UnimplementedHubServiceHandler

	pub         ed25519.PublicKey
	priv        ed25519.PrivateKey
	fingerprint string
	keyStatus   hubv1.PublishingKeyStatus

	// versions by "name@version".
	versions map[string]*hubv1.GetArtifactVersionResponse
	// assets by "name@version/file".
	assets map[string][]byte
}

func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	sshKey, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh key: %v", err)
	}

	return &fakeHub{
		pub:         pub,
		priv:        priv,
		fingerprint: ssh.FingerprintSHA256(sshKey),
		keyStatus:   hubv1.PublishingKeyStatus_PUBLISHING_KEY_STATUS_ACTIVE,
		versions:    make(map[string]*hubv1.GetArtifactVersionResponse),
		assets:      make(map[string][]byte),
	}
}

// client serves the hub over HTTP and returns a client for it.
func (h *fakeHub) client(t *testing.T) hubv1connect.HubServiceClient {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle(hubv1connect.NewHubServiceHandler(h))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return hubv1connect.NewHubServiceClient(srv.Client(), srv.URL)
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
		Signature: ed25519.Sign(h.priv, manifest),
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
	stream *connect.ServerStream[hubv1.GetArtifactAssetResponse],
) error {
	data, ok := h.assets[req.Msg.Name+"@"+req.Msg.Version+"/"+req.Msg.Filename]
	if !ok {
		return connect.NewError(connect.CodeNotFound,
			errors.New("no such asset"))
	}

	sum := sha256.Sum256(data)

	msg := &hubv1.GetArtifactAssetResponse{
		Filename: req.Msg.Filename,
		Sha256:   hex.EncodeToString(sum[:]),
		Size:     int64(len(data)),
	}

	// Small enough chunks that every asset takes several messages.
	for chunk := range slices.Chunk(data, 5) {
		msg.Data = chunk

		err := stream.Send(msg)
		if err != nil {
			return fmt.Errorf("send chunk: %w", err)
		}

		msg = &hubv1.GetArtifactAssetResponse{}
	}

	return nil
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
	ctx := t.Context()
	hub := newFakeHub(t)

	hub.publish(t, "se.ecms", "v1.7.0", schemaBytes("se.ecms"), publishOpts{})
	hub.publish(t, "se.tt", "v1.7.0", schemaBytes("se.tt"), publishOpts{})

	sets := []eleconf.SchemaSet{{
		Name:    "stable",
		Version: "v1.7.0",
		Schemas: []string{"se.ecms", "se.tt"},
	}}

	schemas, err := eleconf.LoadSchemas(ctx,
		eleconf.NewHubSchemaSource(hub.client(t)), sets, nil, true)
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
		eleconf.NewHubSchemaSource(hub.client(t)), sets, lock, false)
	if err != nil {
		t.Fatalf("load schemas against the lock: %v", err)
	}
}

func TestHubSchemaSourceNamesAMissingSchema(t *testing.T) {
	hub := newFakeHub(t)

	hub.publish(t, "se.ecms", "v1.7.0", schemaBytes("se.ecms"), publishOpts{})
	hub.publish(t, "se.tt", "v1.6.3", schemaBytes("se.tt"), publishOpts{})

	_, err := eleconf.LoadSchemas(t.Context(),
		eleconf.NewHubSchemaSource(hub.client(t)), []eleconf.SchemaSet{{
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

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			hub := newFakeHub(t)

			tc.setup(t, hub)

			_, err := eleconf.LoadSchemas(t.Context(),
				eleconf.NewHubSchemaSource(hub.client(t)), []eleconf.SchemaSet{{
					Name:    "stable",
					Version: "v1.7.0",
					Schemas: []string{"se.tt"},
				}}, nil, true)
			if err == nil {
				t.Fatal("want an error")
			}

			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}
