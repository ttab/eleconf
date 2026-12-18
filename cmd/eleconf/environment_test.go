package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"github.com/urfave/cli/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const testContent = `{
  "identity": {"name": "TT local", "language": "sv-se"},
  "plugins": [{"id": "se.ecms.planning"}, {"id": "se.ecms.article"}],
  "flags": {"hasDevelopmentBundles": true}
}`

// fakeEnvironments is an in-memory elephant-environment: one deployment,
// holding one environment's revision history and allow-list.
type fakeEnvironments struct {
	environmentv1connect.UnimplementedEnvironmentsServiceHandler
	environmentv1connect.UnimplementedEnvironmentAdminServiceHandler

	m   sync.Mutex
	env fakeEnvironment
}

type fakeEnvironment struct {
	current    *environmentv1.Revision
	pending    *environmentv1.Revision
	publishers []*environmentv1.Publisher
	log        []*environmentv1.PublisherLogEntry
}

func (f *fakeEnvironments) GetEnvironment(
	_ context.Context, _ *connect.Request[environmentv1.GetEnvironmentRequest],
) (*connect.Response[environmentv1.GetEnvironmentResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	// Before the first revision the environment answers at once, with
	// no current revision.
	return connect.NewResponse(&environmentv1.GetEnvironmentResponse{
		Changed:    true,
		Label:      "stage",
		Current:    f.env.current,
		Pending:    f.env.pending,
		Publishers: f.env.publishers,
	}), nil
}

func (f *fakeEnvironments) UpdateEnvironment(
	_ context.Context, req *connect.Request[environmentv1.UpdateEnvironmentRequest],
) (*connect.Response[environmentv1.UpdateEnvironmentResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	e := &f.env

	if req.Msg.GetIfRevision() != e.current.GetNumber() {
		return nil, testRefusal(connect.CodeFailedPrecondition, "stale_revision")
	}

	e.current = &environmentv1.Revision{
		Number:     e.current.GetNumber() + 1,
		State:      environmentv1.RevisionState_REVISION_STATE_CURRENT,
		Content:    req.Msg.GetContent(),
		Generation: 1,
	}

	return connect.NewResponse(&environmentv1.UpdateEnvironmentResponse{
		Revision: e.current,
	}), nil
}

func (f *fakeEnvironments) ValidateEnvironment(
	_ context.Context, req *connect.Request[environmentv1.ValidateEnvironmentRequest],
) (*connect.Response[environmentv1.ValidateEnvironmentResponse], error) {
	if req.Msg.GetContent().GetIdentity().GetName() != "" {
		return connect.NewResponse(&environmentv1.ValidateEnvironmentResponse{
			Valid: true,
		}), nil
	}

	return connect.NewResponse(&environmentv1.ValidateEnvironmentResponse{
		Problems: []*environmentv1.Problem{{
			Severity: environmentv1.Severity_SEVERITY_ERROR,
			Rule:     "identity_name_required",
			Path:     "identity.name",
		}},
	}), nil
}

func (f *fakeEnvironments) ListPublishers(
	_ context.Context, _ *connect.Request[environmentv1.ListPublishersRequest],
) (*connect.Response[environmentv1.ListPublishersResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	e := &f.env

	return connect.NewResponse(&environmentv1.ListPublishersResponse{
		Publishers: e.publishers,
		Log:        e.log,
	}), nil
}

func (f *fakeEnvironments) AddPublisher(
	_ context.Context, req *connect.Request[environmentv1.AddPublisherRequest],
) (*connect.Response[environmentv1.AddPublisherResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	e := &f.env

	p := &environmentv1.Publisher{
		Fingerprint: req.Msg.GetFingerprint(),
		PublicKey:   req.Msg.GetPublicKey(),
		Label:       req.Msg.GetLabel(),
	}

	e.publishers = append(e.publishers, p)
	e.log = append(e.log, &environmentv1.PublisherLogEntry{
		Id:          int64(len(e.log) + 1),
		Action:      environmentv1.PublisherAction_PUBLISHER_ACTION_ADDED,
		Fingerprint: p.Fingerprint,
		Label:       p.Label,
	})

	return connect.NewResponse(&environmentv1.AddPublisherResponse{
		Publisher: p,
	}), nil
}

func (f *fakeEnvironments) RemovePublisher(
	_ context.Context, req *connect.Request[environmentv1.RemovePublisherRequest],
) (*connect.Response[environmentv1.RemovePublisherResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	e := &f.env

	e.publishers = slices.DeleteFunc(e.publishers, func(p *environmentv1.Publisher) bool {
		return p.GetFingerprint() == req.Msg.GetFingerprint()
	})

	return connect.NewResponse(&environmentv1.RemovePublisherResponse{}), nil
}

func (f *fakeEnvironments) AbandonRevision(
	_ context.Context, req *connect.Request[environmentv1.AbandonRevisionRequest],
) (*connect.Response[environmentv1.AbandonRevisionResponse], error) {
	f.m.Lock()
	defer f.m.Unlock()

	e := &f.env

	if e.pending.GetNumber() != req.Msg.GetRevision() {
		return nil, testRefusal(connect.CodeFailedPrecondition, "not_pending")
	}

	abandoned := e.pending
	abandoned.State = environmentv1.RevisionState_REVISION_STATE_ABANDONED
	e.pending = nil

	return connect.NewResponse(&environmentv1.AbandonRevisionResponse{
		Revision: abandoned,
	}), nil
}

type environmentService struct {
	t      *testing.T
	fake   *fakeEnvironments
	dial   environmentDialer
	scopes []string
}

func startEnvironmentService(t *testing.T) *environmentService {
	t.Helper()

	fake := &fakeEnvironments{}

	mux := http.NewServeMux()
	mux.Handle(environmentv1connect.NewEnvironmentsServiceHandler(fake))
	mux.Handle(environmentv1connect.NewEnvironmentAdminServiceHandler(fake))

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	s := environmentService{t: t, fake: fake}

	s.dial = func(
		_ context.Context, _ *cli.Command, scope string,
	) (*environmentClients, error) {
		s.scopes = append(s.scopes, scope)

		return &environmentClients{
			Environments: environmentv1connect.NewEnvironmentsServiceClient(
				server.Client(), server.URL),
			Admin: environmentv1connect.NewEnvironmentAdminServiceClient(
				server.Client(), server.URL),
		}, nil
	}

	return &s
}

func runEnvironment(
	ctx context.Context, dial environmentDialer, stdin string, args ...string,
) ([]byte, error) {
	var out bytes.Buffer

	app := &cli.Command{
		Name:   appName,
		Writer: &out,
		Commands: []*cli.Command{
			environmentCommand(&cli.StringFlag{Name: "env"}, dial,
				strings.NewReader(stdin), &out),
		},
	}

	err := app.Run(ctx, append([]string{appName, "environment"}, args...))

	return out.Bytes(), err
}

func (s *environmentService) run(stdin string, args ...string) ([]byte, error) {
	return runEnvironment(s.t.Context(), s.dial, stdin, args...)
}

func (s *environmentService) mustRun(m proto.Message, stdin string, args ...string) {
	s.t.Helper()

	out, err := s.run(stdin, args...)
	if err != nil {
		s.t.Fatalf("eleconf environment %s: %v", strings.Join(args, " "), err)
	}

	err = protojson.Unmarshal(out, m)
	if err != nil {
		s.t.Fatalf("parse the output of eleconf environment %s: %v\n%s",
			strings.Join(args, " "), err, out)
	}
}

func (s *environmentService) lastScope() string {
	if len(s.scopes) == 0 {
		return ""
	}

	return s.scopes[len(s.scopes)-1]
}

func TestEnvironment_CreateAddAPublisherAndReadBackWithTheNarrowestScopes(t *testing.T) {
	s := startEnvironmentService(t)

	var created environmentv1.UpdateEnvironmentResponse

	s.mustRun(&created, testContent, "update", "--file", "-")

	if created.GetRevision().GetNumber() != 1 {
		t.Fatalf("created revision %d, want 1", created.GetRevision().GetNumber())
	}

	if s.lastScope() != eleconf.ScopeEnvAdmin {
		t.Errorf("update asked for %q", s.lastScope())
	}

	pub := bytes.Repeat([]byte{7}, 32)
	fp := "SHA256:abc"

	var added environmentv1.AddPublisherResponse

	s.mustRun(&added, "", "publishers", "add",
		"--key", base64.StdEncoding.EncodeToString(pub),
		"--label", "hub-cli serve", "--fingerprint", fp)

	if added.GetPublisher().GetFingerprint() != fp ||
		!bytes.Equal(added.GetPublisher().GetPublicKey(), pub) {
		t.Errorf("added %v", added.GetPublisher())
	}

	if s.lastScope() != scopeEnvTrust {
		t.Errorf("publishers add asked for %q", s.lastScope())
	}

	var got environmentv1.GetEnvironmentResponse

	s.mustRun(&got, "", "get")

	if s.lastScope() != scopeEnvRead {
		t.Errorf("get asked for %q", s.lastScope())
	}

	if got.GetCurrent().GetNumber() != 1 || len(got.GetPublishers()) != 1 {
		t.Errorf("got %v", &got)
	}

	want, err := parseContent([]byte(testContent))
	if err != nil {
		t.Fatalf("parse the test content: %v", err)
	}

	var content environmentv1.EnvironmentContent

	s.mustRun(&content, "", "get", "--content")

	if !proto.Equal(&content, want) {
		t.Errorf("the stored content differs from what was written:\n%v", &content)
	}

	var listed environmentv1.ListPublishersResponse

	s.mustRun(&listed, "", "publishers", "list")

	if len(listed.GetPublishers()) != 1 || len(listed.GetLog()) != 1 {
		t.Errorf("listed %v", &listed)
	}

	if s.lastScope() != scopeEnvTrust {
		t.Errorf("publishers list asked for %q", s.lastScope())
	}

	var removed environmentv1.RemovePublisherResponse

	s.mustRun(&removed, "", "publishers", "remove", "--fingerprint", fp)
	s.mustRun(&listed, "", "publishers", "list")

	if len(listed.GetPublishers()) != 0 {
		t.Errorf("still listed after removal: %v", listed.GetPublishers())
	}
}

func TestEnvironment_UpdateWritesOverTheCurrentRevisionUnlessToldWhich(t *testing.T) {
	s := startEnvironmentService(t)

	var res environmentv1.UpdateEnvironmentResponse

	s.mustRun(&res, testContent, "update", "--file", "-")
	s.mustRun(&res, testContent, "update", "--file", "-")

	if res.GetRevision().GetNumber() != 2 {
		t.Fatalf("revision %d, want 2", res.GetRevision().GetNumber())
	}

	_, err := s.run(testContent,
		"update", "--file", "-", "--if-revision", "1")
	if err == nil || !strings.Contains(err.Error(), "(stale_revision)") {
		t.Fatalf("a stale --if-revision gave %v, want a refusal with its reason", err)
	}
}

func TestEnvironment_AnEmptyDeploymentHasNoCurrentRevision(t *testing.T) {
	s := startEnvironmentService(t)

	var got environmentv1.GetEnvironmentResponse

	s.mustRun(&got, "", "get")

	if got.GetCurrent() != nil || got.GetLabel() != "stage" {
		t.Errorf("got %v", &got)
	}

	_, err := s.run("", "get", "--content")
	if err == nil || !strings.Contains(err.Error(), "no current revision") {
		t.Fatalf("get --content of an empty deployment gave %v", err)
	}
}

func TestEnvironment_ValidateFailsOnInvalidContentAndPrintsTheProblems(t *testing.T) {
	s := startEnvironmentService(t)

	out, err := s.run(`{"identity": {"language": "sv"}}`,
		"validate", "--file", "-")
	if err == nil {
		t.Fatal("invalid content passed")
	}

	if !bytes.Contains(out, []byte("identity_name_required")) {
		t.Errorf("the problem is not printed:\n%s", out)
	}

	if s.lastScope() != scopeEnvValidate {
		t.Errorf("validate asked for %q", s.lastScope())
	}

	_, err = s.run(testContent, "validate", "--file", "-")
	if err != nil {
		t.Errorf("valid content failed: %v", err)
	}
}

func TestEnvironment_AbandonTakesThePendingRevisionAndNeedsOne(t *testing.T) {
	s := startEnvironmentService(t)

	var res environmentv1.UpdateEnvironmentResponse

	s.mustRun(&res, testContent, "update", "--file", "-")

	_, err := s.run("", "abandon", "--reason", "testing")
	if err == nil || !strings.Contains(err.Error(), "no pending revision") {
		t.Fatalf("abandon without a pending revision gave %v", err)
	}

	s.fake.env.pending = &environmentv1.Revision{
		Number: 2,
		State:  environmentv1.RevisionState_REVISION_STATE_PENDING,
	}

	var abandoned environmentv1.AbandonRevisionResponse

	s.mustRun(&abandoned, "", "abandon", "--reason", "testing")

	if abandoned.GetRevision().GetNumber() != 2 {
		t.Errorf("abandoned %v, want revision 2", abandoned.GetRevision())
	}

	if s.lastScope() != eleconf.ScopeEnvAdmin {
		t.Errorf("abandon asked for %q", s.lastScope())
	}
}

func TestEnvironment_CommandsTakeNoEnvironmentID(t *testing.T) {
	s := startEnvironmentService(t)

	for _, args := range [][]string{
		{"get", "tt-stage"},
		{"update", "tt-stage", "--file", "-"},
		{"validate", "tt-stage", "--file", "-"},
		{"abandon", "tt-stage", "--reason", "x"},
		{"publishers", "list", "tt-stage"},
		{"publishers", "remove", "tt-stage", "--fingerprint", "x"},
	} {
		_, err := s.run(testContent, args...)
		if err == nil || !strings.Contains(err.Error(), "expected no arguments") {
			t.Errorf("%s with an id gave %v", strings.Join(args, " "), err)
		}
	}

	if len(s.scopes) != 0 {
		t.Errorf("dialled before checking the arguments: %v", s.scopes)
	}
}

func TestEnvironment_HelpListsTheCommands(t *testing.T) {
	out, err := runEnvironment(t.Context(), dialEnvironment, "", "--help")
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	for _, name := range []string{
		"get", "update", "validate", "publishers", "abandon",
	} {
		if !strings.Contains(string(out), name) {
			t.Errorf("help does not list %s:\n%s", name, out)
		}
	}
}

func TestReadContent_RefusesAnUnknownField(t *testing.T) {
	_, err := readContent("-", strings.NewReader(`{"plugin": [{"id": "se.ecms.planning"}]}`))
	if err == nil {
		t.Fatal("a misspelt field was accepted")
	}
}

func TestReadContent_RefusesPerInstallationValues(t *testing.T) {
	for _, in := range []string{
		`{"identity": {"name": "x", "label": "stage"}}`,
		`{"services": {"repository": "https://repository.example"}}`,
		`{"host": {"observability_collector": "https://faro.example"}}`,
	} {
		_, err := readContent("-", strings.NewReader(in))
		if err == nil {
			t.Errorf("%s was accepted", in)
		}
	}
}

func TestReadContent_ReadsStandardInputForADash(t *testing.T) {
	content, err := readContent("-", strings.NewReader(
		`{"identity": {"name": "x", "language": "sv"},
		  "plugins": [{"id": "se.ecms.planning"}],
		  "flags": {"hasDevelopmentBundles": true}}`))
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	want := &environmentv1.EnvironmentContent{
		Identity: &environmentv1.Identity{
			Name: "x", Language: "sv",
		},
		Plugins: []*environmentv1.PluginEntry{{Id: "se.ecms.planning"}},
		Flags:   map[string]bool{"hasDevelopmentBundles": true},
	}

	if !proto.Equal(content, want) {
		t.Fatalf("got %v, want %v", content, want)
	}
}

func TestFormatMessage_ContentRoundTripsStably(t *testing.T) {
	content, err := parseContent([]byte(testContent))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	first, err := formatMessage(content)
	if err != nil {
		t.Fatalf("format: %v", err)
	}

	again, err := parseContent(first)
	if err != nil {
		t.Fatalf("parse the formatted content: %v", err)
	}

	if !proto.Equal(content, again) {
		t.Fatalf("the content changed in a round trip:\n%s", first)
	}

	second, err := formatMessage(again)
	if err != nil {
		t.Fatalf("format again: %v", err)
	}

	if !bytes.Equal(first, second) {
		t.Fatalf("formatting is not stable:\n%s\n%s", first, second)
	}
}

func TestFormatMessage_AnAnswerWithPinsAndKeysRoundTrips(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)

	answer := &environmentv1.GetEnvironmentResponse{
		Changed: true,
		Org:     "core://org/tt",
		Current: &environmentv1.Revision{
			Number: 3,
			State:  environmentv1.RevisionState_REVISION_STATE_CURRENT,
			Content: &environmentv1.EnvironmentContent{
				Plugins: []*environmentv1.PluginEntry{{
					Id:      "com.example.newsroom-tools",
					Version: "v1.0.0",
					Pin: &environmentv1.Pin{
						SigningIdentity: "SHA256:abc",
						CapturedAt:      "2026-12-07T10:00:00Z",
					},
				}},
			},
		},
		Publishers: []*environmentv1.Publisher{{
			Fingerprint: "SHA256:abc",
			PublicKey:   key,
			Label:       "hub-cli serve",
		}},
		Alerts: []*environmentv1.Alert{{Kind: "revoked", Name: "x"}},
	}

	data, err := formatMessage(answer)
	if err != nil {
		t.Fatalf("format: %v", err)
	}

	var back environmentv1.GetEnvironmentResponse

	err = protojson.Unmarshal(data, &back)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if !proto.Equal(answer, &back) {
		t.Fatalf("the answer changed in a round trip:\n%s", data)
	}

	if !bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(key))) {
		t.Fatalf("the key is not printed in standard base64:\n%s", data)
	}
}

func TestDecodePublicKey_TakesEveryBase64Alphabet(t *testing.T) {
	key := []byte{0xfb, 0xff, 0xfe, 1, 2, 3, 4}

	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		got, err := decodePublicKey(" " + enc.EncodeToString(key) + "\n")
		if err != nil {
			t.Fatalf("decode: %v", err)
		}

		if !bytes.Equal(got, key) {
			t.Fatalf("got %x, want %x", got, key)
		}
	}
}

func TestDecodePublicKey_RefusesEmptyAndInvalidInput(t *testing.T) {
	for _, in := range []string{"", "  ", "not base64!"} {
		_, err := decodePublicKey(in)
		if err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}
