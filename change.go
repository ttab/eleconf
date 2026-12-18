package eleconf

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
)

type ChangeOp string

const (
	OpAdd    ChangeOp = "+"
	OpUpdate ChangeOp = "~"
	OpRemove ChangeOp = "-"
)

// Scopes a token executing a change must hold. A change answers the ones it
// needs from Scopes.
const (
	ScopeSchemaAdmin   = "schema_admin"
	ScopeWorkflowAdmin = "workflow_admin"
	ScopeMetricsAdmin  = "metrics_admin"
	ScopeEnvAdmin      = "env_admin"
)

// ConfigurationChange is one write that brings an installation in line with
// a configuration tree.
type ConfigurationChange interface {
	// Describe answers the kind of change and a description for a person,
	// which may span several lines. It is not stable and not part of the
	// digest.
	Describe() (ChangeOp, string)
	// Scopes answers the scopes the token that executes the change must
	// hold.
	Scopes() []string
	// MarshalChange answers the change's stable serialised form: JSON with
	// a "kind" member, the same bytes for the same change every time. It
	// covers what the tree says the change writes, never state carried
	// over from the installation (user targets) or preconditions
	// (if_revision).
	MarshalChange() ([]byte, error)
	// Execute makes the change through the executor's clients, which act
	// as whoever executes the plan.
	Execute(ctx context.Context, c Executor) error
}

// Warner is implemented by changes that have something to warn about, such
// as an environment change that starts a new generation.
type Warner interface {
	Warnings() []string
}

// Executor is what changes are executed through. Its repository clients
// and environment writer act as the person applying the plan: their token,
// never a service's own credential.
type Executor interface {
	Clients
	// GetEnvironmentWriter answers the writer for environment changes,
	// or nil when the executor cannot write environments.
	GetEnvironmentWriter() EnvironmentWriter
}

// Digest answers the hash over the changes' serialised forms, in order, as
// "sha256:<hex>". Each form is prefixed with its length, so that no two
// lists of changes share a digest by concatenation.
func Digest(changes []ConfigurationChange) (string, error) {
	h := sha256.New()

	var size [8]byte

	for i, c := range changes {
		data, err := c.MarshalChange()
		if err != nil {
			return "", fmt.Errorf("serialise change %d: %w", i, err)
		}

		binary.BigEndian.PutUint64(size[:], uint64(len(data)))

		_, _ = h.Write(size[:])
		_, _ = h.Write(data)
	}

	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// RequiredScopes answers the union of the scopes the changes need, sorted.
func RequiredScopes(changes []ConfigurationChange) []string {
	var scopes []string

	for _, c := range changes {
		for _, s := range c.Scopes() {
			if !slices.Contains(scopes, s) {
				scopes = append(scopes, s)
			}
		}
	}

	slices.Sort(scopes)

	return scopes
}

// marshalChange encodes a change's serialised form as {"kind": kind, ...v}.
// v must be a struct whose JSON members are stable: encoding/json writes
// struct members in declaration order and map keys sorted.
func marshalChange(kind string, v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal %s change: %w", kind, err)
	}

	k, err := json.Marshal(kind)
	if err != nil {
		return nil, fmt.Errorf("marshal change kind: %w", err)
	}

	if len(body) < 2 || body[0] != '{' {
		return nil, fmt.Errorf("%s change is not a JSON object", kind)
	}

	out := make([]byte, 0, len(body)+len(k)+10)
	out = append(out, `{"kind":`...)
	out = append(out, k...)

	if len(body) > 2 {
		out = append(out, ',')
	}

	out = append(out, body[1:]...)

	return out, nil
}
