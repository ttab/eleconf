package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"github.com/urfave/cli/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// The elephant-environment scopes the environment commands ask for, one per
// command: env_read reads, env_validate only validates, env_admin writes
// revisions, and env_trust writes the publisher allow-list and nothing else.
const (
	scopeEnvRead     = "env_read"
	scopeEnvValidate = "env_validate"
	scopeEnvTrust    = "env_trust"
)

const argUsageEnvironment = "<environment id>"

// environmentClients are elephant-environment's environment APIs.
type environmentClients struct {
	Environments environmentv1connect.EnvironmentsServiceClient
	Admin        environmentv1connect.EnvironmentAdminServiceClient
}

// environmentDialer builds the clients a command calls, with a token that
// asks for scope only.
type environmentDialer func(
	ctx context.Context, cmd *cli.Command, scope string,
) (*environmentClients, error)

func dialEnvironment(
	ctx context.Context, cmd *cli.Command, scope string,
) (*environmentClients, error) {
	client, endpoint, err := getHTTPClient(
		ctx, cmd, environmentEndpointName, []string{scope})
	if err != nil {
		return nil, err
	}

	return &environmentClients{
		Environments: environmentv1connect.NewEnvironmentsServiceClient(
			client, endpoint),
		Admin: environmentv1connect.NewEnvironmentAdminServiceClient(
			client, endpoint),
	}, nil
}

// environmentCommand is "eleconf environment": reading an environment in
// elephant-environment, writing its revisions directly and keeping its
// publisher allow-list. Every command answers in protojson.
func environmentCommand(
	envFlag cli.Flag, dial environmentDialer, stdin io.Reader, out io.Writer,
) *cli.Command {
	fileFlag := &cli.StringFlag{
		Name:      "file",
		Aliases:   []string{"f"},
		Usage:     "The environment's whole content as protojson, - for standard input",
		Required:  true,
		TakesFile: true,
	}

	envAction := func(
		fn func(context.Context, *cli.Command, string) (proto.Message, error),
	) cli.ActionFunc {
		return func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 1 {
				return fmt.Errorf("expected one argument, %s", argUsageEnvironment)
			}

			m, err := fn(ctx, cmd, cmd.Args().First())
			if m != nil {
				werr := writeMessage(out, m)
				if werr != nil {
					return werr
				}
			}

			return err
		}
	}

	e := environmentCommands{dial: dial, stdin: stdin}

	return &cli.Command{
		Name:  "environment",
		Usage: "Read and administer environments in elephant-environment",
		Description: "Read an environment, write its revisions and keep its " +
			"publisher allow-list through elephant-environment's API. Each " +
			"command asks for only the scope it needs.",
		Commands: []*cli.Command{
			{
				Name:      "get",
				Usage:     "Show the current and pending revision, publishers and alerts",
				ArgsUsage: argUsageEnvironment,
				Flags: append([]cli.Flag{
					&cli.BoolFlag{
						Name:  "content",
						Usage: "Print only the current revision's content, as update takes it",
					},
				}, authFlags(envFlag)...),
				Action: envAction(e.get),
			},
			{
				Name:      "update",
				Usage:     "Write a new revision, creating the environment if it has none",
				ArgsUsage: argUsageEnvironment,
				Flags: append([]cli.Flag{
					fileFlag,
					&cli.Int64Flag{
						Name: "if-revision",
						Usage: "The current revision the write is made over, 0 to " +
							"create; read from the service when not given",
					},
					&cli.BoolFlag{
						Name:  "lower",
						Usage: "Allow a revision that lowers a part or the core",
					},
				}, authFlags(envFlag)...),
				Action: envAction(e.update),
			},
			{
				Name:      "validate",
				Usage:     "Validate content without writing it",
				ArgsUsage: argUsageEnvironment,
				Flags:     append([]cli.Flag{fileFlag}, authFlags(envFlag)...),
				Action:    envAction(e.validate),
			},
			{
				Name:  "publishers",
				Usage: "The allow-list of keys whose signed plugins an environment accepts",
				Commands: []*cli.Command{
					{
						Name:      "list",
						Usage:     "List the publishers and the allow-list's log",
						ArgsUsage: argUsageEnvironment,
						Flags:     authFlags(envFlag),
						Action:    envAction(e.publishersList),
					},
					{
						Name:      "add",
						Usage:     "Add a publishing key",
						ArgsUsage: argUsageEnvironment,
						Flags: append([]cli.Flag{
							&cli.StringFlag{
								Name: "key",
								Usage: "The raw public key in base64, Ed25519 or " +
									"ML-DSA-65-Ed25519, as hub-cli serve and " +
									"hub-cli publishing-key print it",
								Required: true,
							},
							&cli.StringFlag{
								Name:     "label",
								Usage:    "Who or what the key belongs to",
								Required: true,
							},
							&cli.StringFlag{
								Name:  "fingerprint",
								Usage: "The key's fingerprint, checked against the key when given",
							},
						}, authFlags(envFlag)...),
						Action: envAction(e.publishersAdd),
					},
					{
						Name:      "remove",
						Usage:     "Remove a publishing key, at once",
						ArgsUsage: argUsageEnvironment,
						Flags: append([]cli.Flag{
							&cli.StringFlag{
								Name:     "fingerprint",
								Usage:    "The fingerprint of the key to remove",
								Required: true,
							},
						}, authFlags(envFlag)...),
						Action: envAction(e.publishersRemove),
					},
				},
			},
			{
				Name:      "abandon",
				Usage:     "Give up on the pending revision",
				ArgsUsage: argUsageEnvironment,
				Flags: append([]cli.Flag{
					&cli.Int64Flag{
						Name: "revision",
						Usage: "The pending revision's number; read from the " +
							"service when not given",
					},
					&cli.StringFlag{
						Name:     "reason",
						Usage:    "Why, kept with the revision",
						Required: true,
					},
				}, authFlags(envFlag)...),
				Action: envAction(e.abandon),
			},
		},
	}
}

type environmentCommands struct {
	dial  environmentDialer
	stdin io.Reader
}

func (e environmentCommands) get(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	cl, err := e.dial(ctx, cmd, scopeEnvRead)
	if err != nil {
		return nil, err
	}

	res, err := cl.Environments.GetEnvironment(ctx, connect.NewRequest(
		&environmentv1.GetEnvironmentRequest{Id: id}))
	if err != nil {
		return nil, serviceError("get the environment", err)
	}

	if !cmd.Bool("content") {
		return res.Msg, nil
	}

	current := res.Msg.GetCurrent()
	if current == nil {
		return nil, fmt.Errorf("%s has no current revision", id)
	}

	return current.GetContent(), nil
}

func (e environmentCommands) update(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	content, err := readContent(cmd.String("file"), e.stdin)
	if err != nil {
		return nil, err
	}

	cl, err := e.dial(ctx, cmd, eleconf.ScopeEnvAdmin)
	if err != nil {
		return nil, err
	}

	ifRevision := cmd.Int64("if-revision")

	if !cmd.IsSet("if-revision") {
		ifRevision, err = currentRevision(ctx, cl, id)
		if err != nil {
			return nil, err
		}
	}

	res, err := cl.Admin.UpdateEnvironment(ctx, connect.NewRequest(
		&environmentv1.UpdateEnvironmentRequest{
			Id:         id,
			IfRevision: ifRevision,
			Content:    content,
			Lower:      cmd.Bool("lower"),
		}))
	if err != nil {
		return nil, serviceError("update the environment", err)
	}

	return res.Msg, nil
}

// currentRevision answers the number of the current revision, or 0 for an
// environment that does not exist yet, so that the write creates it.
func currentRevision(
	ctx context.Context, cl *environmentClients, id string,
) (int64, error) {
	res, err := cl.Environments.GetEnvironment(ctx, connect.NewRequest(
		&environmentv1.GetEnvironmentRequest{Id: id}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return 0, nil
	}

	if err != nil {
		return 0, serviceError("read the current revision", err)
	}

	return res.Msg.GetCurrent().GetNumber(), nil
}

func (e environmentCommands) validate(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	content, err := readContent(cmd.String("file"), e.stdin)
	if err != nil {
		return nil, err
	}

	cl, err := e.dial(ctx, cmd, scopeEnvValidate)
	if err != nil {
		return nil, err
	}

	res, err := cl.Admin.ValidateEnvironment(ctx, connect.NewRequest(
		&environmentv1.ValidateEnvironmentRequest{
			Id:      id,
			Content: content,
		}))
	if err != nil {
		return nil, serviceError("validate the environment", err)
	}

	if !res.Msg.GetValid() {
		return res.Msg, errors.New("the content is not valid")
	}

	return res.Msg, nil
}

func (e environmentCommands) publishersList(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	cl, err := e.dial(ctx, cmd, scopeEnvTrust)
	if err != nil {
		return nil, err
	}

	res, err := cl.Admin.ListPublishers(ctx, connect.NewRequest(
		&environmentv1.ListPublishersRequest{Id: id}))
	if err != nil {
		return nil, serviceError("list the publishers", err)
	}

	return res.Msg, nil
}

func (e environmentCommands) publishersAdd(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	key, err := decodePublicKey(cmd.String("key"))
	if err != nil {
		return nil, err
	}

	cl, err := e.dial(ctx, cmd, scopeEnvTrust)
	if err != nil {
		return nil, err
	}

	res, err := cl.Admin.AddPublisher(ctx, connect.NewRequest(
		&environmentv1.AddPublisherRequest{
			Id:          id,
			PublicKey:   key,
			Label:       cmd.String("label"),
			Fingerprint: cmd.String("fingerprint"),
		}))
	if err != nil {
		return nil, serviceError("add the publisher", err)
	}

	return res.Msg, nil
}

func (e environmentCommands) publishersRemove(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	cl, err := e.dial(ctx, cmd, scopeEnvTrust)
	if err != nil {
		return nil, err
	}

	res, err := cl.Admin.RemovePublisher(ctx, connect.NewRequest(
		&environmentv1.RemovePublisherRequest{
			Id:          id,
			Fingerprint: cmd.String("fingerprint"),
		}))
	if err != nil {
		return nil, serviceError("remove the publisher", err)
	}

	return res.Msg, nil
}

func (e environmentCommands) abandon(
	ctx context.Context, cmd *cli.Command, id string,
) (proto.Message, error) {
	cl, err := e.dial(ctx, cmd, eleconf.ScopeEnvAdmin)
	if err != nil {
		return nil, err
	}

	revision := cmd.Int64("revision")

	if !cmd.IsSet("revision") {
		res, err := cl.Environments.GetEnvironment(ctx, connect.NewRequest(
			&environmentv1.GetEnvironmentRequest{Id: id}))
		if err != nil {
			return nil, serviceError("read the pending revision", err)
		}

		if res.Msg.GetPending() == nil {
			return nil, fmt.Errorf("%s has no pending revision", id)
		}

		revision = res.Msg.GetPending().GetNumber()
	}

	res, err := cl.Admin.AbandonRevision(ctx, connect.NewRequest(
		&environmentv1.AbandonRevisionRequest{
			Id:       id,
			Revision: revision,
			Reason:   cmd.String("reason"),
		}))
	if err != nil {
		return nil, serviceError("abandon the revision", err)
	}

	return res.Msg, nil
}

// readContent reads an environment's whole content as protojson from a
// file, or from standard input for "-". Unknown fields are refused, so that
// a misspelt key is not silently dropped from a revision.
func readContent(name string, stdin io.Reader) (*environmentv1.EnvironmentContent, error) {
	var (
		data []byte
		err  error
	)

	if name == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(name)
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}

	return parseContent(data)
}

func parseContent(data []byte) (*environmentv1.EnvironmentContent, error) {
	var content environmentv1.EnvironmentContent

	err := protojson.Unmarshal(data, &content)
	if err != nil {
		return nil, fmt.Errorf("parse the content as protojson: %w", err)
	}

	return &content, nil
}

// formatMessage renders m as indented protojson ending in a newline.
func formatMessage(m proto.Message) ([]byte, error) {
	data, err := protojson.MarshalOptions{
		Multiline: true,
		Indent:    "  ",
	}.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("marshal the answer: %w", err)
	}

	return append(data, '\n'), nil
}

func writeMessage(out io.Writer, m proto.Message) error {
	data, err := formatMessage(m)
	if err != nil {
		return err
	}

	_, err = out.Write(data)
	if err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}

	return nil
}

// decodePublicKey reads a raw public key in base64, as `hub-cli serve` and
// `hub-cli publishing-key` print it; the URL-safe and unpadded alphabets are
// accepted too.
func decodePublicKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("no public key given")
	}

	encodings := []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	}

	for _, enc := range encodings {
		key, err := enc.DecodeString(s)
		if err == nil {
			return key, nil
		}
	}

	return nil, errors.New("the public key is not base64")
}
