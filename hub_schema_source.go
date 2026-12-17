package eleconf

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	hubv1 "github.com/ttab/elephant-public-api/elephant/hub/v1"
	"golang.org/x/crypto/ssh"
)

// HubSchemaRole is the role of a schema manifest's schema asset.
const HubSchemaRole = "schema"

// HubSchemaClient is the part of the hub's HubService that reading a
// schema needs: hubv1connect.HubServiceClient implements it.
type HubSchemaClient interface {
	GetArtifactVersion(
		ctx context.Context,
		req *connect.Request[hubv1.GetArtifactVersionRequest],
	) (*connect.Response[hubv1.GetArtifactVersionResponse], error)
	GetArtifactAsset(
		ctx context.Context,
		req *connect.Request[hubv1.GetArtifactAssetRequest],
	) (*connect.ServerStreamForClient[hubv1.GetArtifactAssetResponse], error)
	GetPublishingKey(
		ctx context.Context,
		req *connect.Request[hubv1.GetPublishingKeyRequest],
	) (*connect.Response[hubv1.GetPublishingKeyResponse], error)
}

// ErrSchemaNotOnHub is returned, wrapped with the schema's name and the
// set's version, for a schema the hub does not hold at the version its set
// names, or does not show the caller.
var ErrSchemaNotOnHub = errors.New("not on the hub")

// NewHubSchemaSource returns a SchemaSetSource that reads every schema of a
// set from the hub, at the set's version, through client and so with
// whatever credentials the client carries: on an operator's machine, the
// operator's own hub token.
//
// Each schema is read as the hub's verification contract asks: the version
// must not be revoked, the manifest's signature must verify with the
// publishing key the version names, that key must be active and hash to its
// fingerprint, the manifest must name the schema and the version asked for,
// and the schema's bytes must hash to the SHA-256 the manifest declares.
// The lock records that SHA-256.
//
// The key is the hub's own answer: it is not checked against an
// organisation's publisher allow-list, which is elephant-environment's
// check when it plans a commit.
func NewHubSchemaSource(client HubSchemaClient) SchemaSetSource {
	return SchemaSetSourceFunc(func(
		_ context.Context, set SchemaSet,
	) (SchemaSource, error) {
		if set.Version == "" {
			return nil, fmt.Errorf("schema set %q names no version", set.Name)
		}

		return &hubSchemaSource{
			client:  client,
			version: set.Version,
		}, nil
	})
}

type hubSchemaSource struct {
	client  HubSchemaClient
	version string
}

// hubManifest is the part of a hub manifest a schema is checked against.
type hubManifest struct {
	Kind    string             `json:"kind"`
	Name    string             `json:"name"`
	Version string             `json:"version"`
	Assets  []hubManifestAsset `json:"assets"`
}

type hubManifestAsset struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Role   string `json:"role"`
}

// LoadSchema implements SchemaSource.
func (s *hubSchemaSource) LoadSchema(
	ctx context.Context, name string,
) (LoadedSchema, error) {
	res, err := s.client.GetArtifactVersion(ctx, connect.NewRequest(
		&hubv1.GetArtifactVersionRequest{
			Kind:    hubv1.ArtifactKind_ARTIFACT_KIND_SCHEMA,
			Name:    name,
			Version: s.version,
		}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return LoadedSchema{}, fmt.Errorf("schema %q at %s: %w",
			name, s.version, ErrSchemaNotOnHub)
	} else if err != nil {
		return LoadedSchema{}, fmt.Errorf(
			"read schema %q at %s from the hub: %w", name, s.version, err)
	}

	v := res.Msg

	asset, err := s.verifyVersion(ctx, name, v)
	if err != nil {
		return LoadedSchema{}, fmt.Errorf("schema %q at %s: %w",
			name, s.version, err)
	}

	data, err := s.readAsset(ctx, name, v, asset)
	if err != nil {
		return LoadedSchema{}, fmt.Errorf("schema %q at %s: %w",
			name, s.version, err)
	}

	return LoadedSchema{
		Lock: SchemaLock{
			Name:    name,
			Version: s.version,
			Hash:    asset.SHA256,
		},
		Data: data,
	}, nil
}

// verifyVersion checks the version and its signed manifest, and returns
// the manifest's schema asset.
func (s *hubSchemaSource) verifyVersion(
	ctx context.Context, name string, v *hubv1.GetArtifactVersionResponse,
) (hubManifestAsset, error) {
	var z hubManifestAsset

	if v.Version == nil {
		return z, errors.New("the hub answered no version")
	}

	if v.Version.Revoked {
		return z, errors.New("the version is revoked")
	}

	if v.Version.SignatureType != hubv1.SignatureType_SIGNATURE_TYPE_PUBLISHING_KEY {
		return z, fmt.Errorf("the version is signed with %s, not a publishing key",
			v.Version.SignatureType)
	}

	if len(v.Signature) == 0 {
		return z, errors.New("the version carries no signature")
	}

	key, err := s.activeKey(ctx, v.Version.SigningIdentity, v.PublicKey)
	if err != nil {
		return z, err
	}

	// The signature covers the manifest bytes exactly as they arrived, so
	// they are verified before they are parsed and never re-serialised.
	if !ed25519.Verify(key, v.Manifest, v.Signature) {
		return z, errors.New("the manifest's signature does not verify")
	}

	var m hubManifest

	err = json.Unmarshal(v.Manifest, &m)
	if err != nil {
		return z, fmt.Errorf("parse the manifest: %w", err)
	}

	// Only the manifest is signed, so what identifies the schema comes from
	// it and never from the response around it.
	switch {
	case m.Kind != "schema":
		return z, fmt.Errorf("the manifest is of kind %q, not a schema", m.Kind)
	case m.Name != name:
		return z, fmt.Errorf("the manifest names %q", m.Name)
	case !sameHubVersion(m.Version, s.version):
		return z, fmt.Errorf("the manifest is version %s", m.Version)
	}

	var (
		schema hubManifestAsset
		found  int
	)

	for _, a := range m.Assets {
		if a.Role != HubSchemaRole {
			continue
		}

		schema = a
		found++
	}

	if found != 1 {
		return z, fmt.Errorf(
			"the manifest declares %d schema assets, not one", found)
	}

	sum, err := hex.DecodeString(schema.SHA256)
	if err != nil || len(sum) != sha256.Size ||
		schema.SHA256 != strings.ToLower(schema.SHA256) {
		return z, fmt.Errorf("the manifest declares an invalid SHA-256 %q",
			schema.SHA256)
	}

	return schema, nil
}

// activeKey resolves the publishing key that signed a version and checks
// that it is active, that it is the key served with the version, and that
// it hashes to the fingerprint the version names.
func (s *hubSchemaSource) activeKey(
	ctx context.Context, fingerprint string, served []byte,
) (ed25519.PublicKey, error) {
	res, err := s.client.GetPublishingKey(ctx, connect.NewRequest(
		&hubv1.GetPublishingKeyRequest{
			Fingerprint: fingerprint,
		}))
	if err != nil {
		return nil, fmt.Errorf("read publishing key %s: %w", fingerprint, err)
	}

	key := res.Msg

	if key.Status != hubv1.PublishingKeyStatus_PUBLISHING_KEY_STATUS_ACTIVE {
		return nil, fmt.Errorf("publishing key %s is %s, not active",
			fingerprint, key.Status)
	}

	if len(key.PublicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("publishing key %s is not an Ed25519 key",
			fingerprint)
	}

	if len(served) > 0 && !bytes.Equal(served, key.PublicKey) {
		return nil, fmt.Errorf(
			"the key served with the version is not the registered key %s",
			fingerprint)
	}

	sshKey, err := ssh.NewPublicKey(ed25519.PublicKey(key.PublicKey))
	if err != nil {
		return nil, fmt.Errorf("parse publishing key %s: %w", fingerprint, err)
	}

	if got := ssh.FingerprintSHA256(sshKey); got != fingerprint {
		return nil, fmt.Errorf(
			"publishing key hashes to %s, but the version names %s",
			got, fingerprint)
	}

	return ed25519.PublicKey(key.PublicKey), nil
}

// readAsset reads the schema's bytes and refuses them unless they hash to
// the SHA-256 the signed manifest declares.
func (s *hubSchemaSource) readAsset(
	ctx context.Context, name string,
	v *hubv1.GetArtifactVersionResponse, asset hubManifestAsset,
) ([]byte, error) {
	stream, err := s.client.GetArtifactAsset(ctx, connect.NewRequest(
		&hubv1.GetArtifactAssetRequest{
			Kind:     hubv1.ArtifactKind_ARTIFACT_KIND_SCHEMA,
			Name:     name,
			Version:  v.Version.Version,
			Filename: asset.File,
		}))
	if err != nil {
		return nil, fmt.Errorf("read the schema asset %s: %w", asset.File, err)
	}

	// The hub sends the asset in chunks. A stream that breaks off is
	// reported by Err, and the hash covers the assembled bytes.
	defer stream.Close() //nolint:errcheck

	var data []byte

	for stream.Receive() {
		data = append(data, stream.Msg().Data...)
	}

	err = stream.Err()
	if err != nil {
		return nil, fmt.Errorf("read the schema asset %s: %w", asset.File, err)
	}

	sum := sha256.Sum256(data)

	got := hex.EncodeToString(sum[:])
	if got != asset.SHA256 {
		return nil, fmt.Errorf(
			"the schema's bytes hash to %s, but the manifest declares %s",
			got, asset.SHA256)
	}

	return data, nil
}

// sameHubVersion compares versions ignoring a leading "v", since a manifest
// may be written as "1.7.0" for a version the hub serves as "v1.7.0".
func sameHubVersion(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}
