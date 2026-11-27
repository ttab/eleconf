package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/ttab/clitools"
	"github.com/ttab/eleconf"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"github.com/ttab/elephant-api/repository"
	"github.com/urfave/cli/v3"
	"golang.org/x/oauth2"
)

// environmentEndpointName is the clitools endpoint of elephant-environment,
// which plans and applies the installation's config source. Without an
// explicit entry it is derived from the environment's base URL, as
// "environment.api.<host>".
const environmentEndpointName = "environment"

// repositoryScopes is what eleconf generation pending asks for: it reads the
// repository's schemas and registers a generation as the person running it.
var repositoryScopes = []string{
	eleconf.ScopeWorkflowAdmin, eleconf.ScopeSchemaAdmin, "doc_read",
	eleconf.ScopeMetricsAdmin,
}

// serviceScopes is what eleconf asks for to talk to elephant-environment:
// env_admin, which every config source method takes, and the repository's
// admin scopes beside it. elephant-environment forwards the person's token
// to the repository to execute the repository's changes of an apply, so
// the token has to carry the scopes those changes need.
var serviceScopes = []string{
	eleconf.ScopeEnvAdmin, eleconf.ScopeSchemaAdmin,
	eleconf.ScopeWorkflowAdmin, eleconf.ScopeMetricsAdmin,
}

// authFlags are the clitools authentication flags; the endpoints come from
// the environment's configuration.
func authFlags(envFlag cli.Flag) []cli.Flag {
	return []cli.Flag{
		envFlag,
		&cli.StringFlag{
			Name:    "client-id",
			Usage:   "Client ID",
			Sources: cli.EnvVars("CLIENT_ID"),
		},
		&cli.StringFlag{
			Name:    "client-secret",
			Usage:   "Client secret",
			Sources: cli.EnvVars("CLIENT_SECRET"),
		},
	}
}

// getHTTPClient answers an HTTP client that sends the token of the person
// running eleconf, and the endpoint the environment names.
func getHTTPClient(
	ctx context.Context,
	cmd *cli.Command,
	endpointName string,
	scopes []string,
) (*http.Client, string, error) {
	clientID := cmd.String("client-id")
	clientSecret := cmd.String("client-secret")
	env := cmd.String("env")

	if env == "" {
		return nil, "", errors.New("no environment given: pass --env or set ENV")
	}

	if clientID == "" {
		clientID = clitools.DefaultApplicationID
	}

	conf, err := clitools.NewConfigurationHandler(
		appName, clientID, env,
	)
	if err != nil {
		return nil, "", fmt.Errorf("load configuration: %w", err)
	}

	endpoint, ok := conf.GetEndpoint(endpointName)
	if !ok {
		return nil, "", fmt.Errorf(
			"no %s endpoint configured for environment %s",
			endpointName, conf.Environment())
	}

	var token oauth2.TokenSource

	if clientSecret != "" {
		t, err := conf.GetClientAccessToken(
			ctx, clientID, clientSecret, scopes)
		if err != nil {
			return nil, "", fmt.Errorf(
				"get client access token: %w", err)
		}

		token = t
	} else {
		ts := newSignedInTokenSource(ctx, conf, scopes, "configuration")

		// Sign in now rather than at the first request, so that the
		// browser flow, when one is needed, comes before anything is
		// shown or asked.
		_, err := ts.Token()
		if err != nil {
			return nil, "", err
		}

		token = ts
	}

	return oauth2.NewClient(ctx, token), endpoint, nil
}

// signedInTokens is the part of clitools' configuration handler that
// signedInTokenSource uses.
type signedInTokens interface {
	GetAccessToken(
		ctx context.Context, scopes []string,
	) (clitools.AccessToken, error)
	Save() error
}

// signedInTokenSource answers the token of the person running eleconf, and
// asks clitools for it again on every request instead of holding the one it
// got first. clitools answers its cached token while it has more than five
// minutes left and signs in again otherwise, so a request made after the
// person spent a while reading a plan and answering questions, such as the
// ApplyPlan that elephant-environment executes with the forwarded token,
// starts with at least five minutes left on the token.
type signedInTokenSource struct {
	// ctx is the context the browser flow runs in when clitools has to
	// sign in again: the command's, which outlives any one request.
	ctx    context.Context
	tokens signedInTokens
	scopes []string
	// what names the configuration in the warning when saving it fails.
	what string

	m    sync.Mutex
	last string
}

func newSignedInTokenSource(
	ctx context.Context, tokens signedInTokens, scopes []string, what string,
) *signedInTokenSource {
	return &signedInTokenSource{
		ctx:    ctx,
		tokens: tokens,
		scopes: scopes,
		what:   what,
	}
}

// Token implements oauth2.TokenSource.
func (s *signedInTokenSource) Token() (*oauth2.Token, error) {
	s.m.Lock()
	defer s.m.Unlock()

	t, err := s.tokens.GetAccessToken(s.ctx, s.scopes)
	if err != nil {
		return nil, fmt.Errorf("get access token: %w", err)
	}

	// Save a token clitools got anew, so that the next command reuses it.
	if t.Token != s.last {
		err := s.tokens.Save()
		if err != nil {
			slog.Warn("failed to save the "+s.what, "err", err)
		}

		s.last = t.Token
	}

	return &oauth2.Token{
		AccessToken: t.Token,
		TokenType:   "Bearer",
		Expiry:      t.Expires,
	}, nil
}

// getRepositoryClients answers repository clients that act as the person
// running eleconf.
func getRepositoryClients(
	ctx context.Context,
	cmd *cli.Command,
) (*eleconf.StaticClients, error) {
	client, endpoint, err := getHTTPClient(
		ctx, cmd, "repository", repositoryScopes)
	if err != nil {
		return nil, err
	}

	return &eleconf.StaticClients{
		Workflows: repository.NewWorkflowsProtobufClient(endpoint, client),
		Schemas:   repository.NewSchemasProtobufClient(endpoint, client),
		Metrics:   repository.NewMetricsProtobufClient(endpoint, client),
	}, nil
}

// getConfigSourceClient answers a client of elephant-environment's config
// source API that sends the token of the person running eleconf: the
// service checks the person, and forwards the same token to the repository
// when it applies.
func getConfigSourceClient(
	ctx context.Context,
	cmd *cli.Command,
) (environmentv1connect.ConfigSourceServiceClient, error) {
	client, endpoint, err := getHTTPClient(
		ctx, cmd, environmentEndpointName, serviceScopes)
	if err != nil {
		return nil, err
	}

	return environmentv1connect.NewConfigSourceServiceClient(
		client, endpoint), nil
}
