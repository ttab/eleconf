package main

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/fatih/color"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/urfave/cli/v3"
)

// sourceCommand is "eleconf source": the installation's config source, the
// repository, branch and folder it plans and applies, and its deploy key.
func sourceCommand(envFlag cli.Flag) *cli.Command {
	return &cli.Command{
		Name:  "source",
		Usage: "Show, register and re-key the config source",
		Description: "Show the installation's config source and the " +
			"public deploy key to add to its repository",
		Action: sourceShowAction,
		Flags:  authFlags(envFlag),
		Commands: []*cli.Command{
			{
				Name:  "register",
				Usage: "Register the config source",
				Description: "Register the installation's config source " +
					"and generate its deploy key",
				Action: sourceRegisterAction,
				Flags: append([]cli.Flag{
					&cli.StringFlag{
						Name: "repository",
						Usage: "The repository as an SSH URL, such as " +
							"git@github.com:org/repo.git",
						Required: true,
					},
					&cli.StringFlag{
						Name:     "branch",
						Usage:    "The branch, without refs/heads/",
						Required: true,
					},
					&cli.StringFlag{
						Name:  "path",
						Usage: "The folder within the repository; empty for its root",
					},
				}, authFlags(envFlag)...),
			},
			{
				Name:  "rekey",
				Usage: "Generate a new deploy key",
				Description: "Generate a new deploy key for the config " +
					"source; the old key stops working at once",
				Action: sourceRekeyAction,
				Flags:  authFlags(envFlag),
			},
		},
	}
}

func sourceShowAction(ctx context.Context, cmd *cli.Command) error {
	client, err := getConfigSourceClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API client: %w", err)
	}

	res, err := client.GetConfigSource(ctx, connect.NewRequest(
		&environmentv1.GetConfigSourceRequest{}))
	if err != nil {
		return serviceError("read the config source", err)
	}

	src := res.Msg.GetSource()
	if src == nil {
		println("The installation has no config source: register one with eleconf source register.")

		return nil
	}

	printSource(src)

	if c := src.GetLastCheck(); c != nil {
		fmt.Printf("Last check:  %s\n", outcome(c.GetOk(), c.GetCommit(),
			c.GetReason(), c.GetMessage(), c.GetCheckedAt()))
	}

	if p := src.GetLastPoll(); p != nil {
		fmt.Printf("Last poll:   %s\n", outcome(p.GetOk(), p.GetCommit(),
			p.GetReason(), p.GetMessage(), p.GetPolledAt()))
	}

	println()
	printDeployKey(src.GetKey())

	return nil
}

func sourceRegisterAction(ctx context.Context, cmd *cli.Command) error {
	client, err := getConfigSourceClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API client: %w", err)
	}

	res, err := client.RegisterConfigSource(ctx, connect.NewRequest(
		&environmentv1.RegisterConfigSourceRequest{
			RepositoryUrl: cmd.String("repository"),
			Branch:        cmd.String("branch"),
			Path:          cmd.String("path"),
		}))
	if err != nil {
		return serviceError("register the config source", err)
	}

	printSource(res.Msg.GetSource())
	println()
	printDeployKey(res.Msg.GetSource().GetKey())

	return nil
}

func sourceRekeyAction(ctx context.Context, cmd *cli.Command) error {
	client, err := getConfigSourceClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API client: %w", err)
	}

	cur, err := client.GetConfigSource(ctx, connect.NewRequest(
		&environmentv1.GetConfigSourceRequest{}))
	if err != nil {
		return serviceError("read the config source", err)
	}

	if cur.Msg.GetSource() == nil {
		return errors.New("the installation has no config source to re-key")
	}

	res, err := client.RekeyConfigSource(ctx, connect.NewRequest(
		&environmentv1.RekeyConfigSourceRequest{
			Id: cur.Msg.GetSource().GetId(),
		}))
	if err != nil {
		return serviceError("re-key the config source", err)
	}

	fmt.Printf("The old deploy key %s no longer works: replace it in the repository with the new one.\n\n",
		cur.Msg.GetSource().GetKey().GetFingerprint())
	printDeployKey(res.Msg.GetSource().GetKey())

	return nil
}

func printSource(src *environmentv1.ConfigSource) {
	path := src.GetPath()
	if path == "" {
		path = "(the repository's root)"
	}

	fmt.Printf("Source:      %s\n", src.GetId())
	fmt.Printf("Repository:  %s\n", src.GetRepositoryUrl())
	fmt.Printf("Branch:      %s\n", src.GetBranch())
	fmt.Printf("Path:        %s\n", path)
}

// printDeployKey prints the public key in the form a deploy key is added
// in, alone on its line so that it can be copied.
func printDeployKey(key *environmentv1.DeployKey) {
	_, _ = color.New(color.Bold).Println(
		"Add this public key to the repository as a read-only deploy key:")
	println()
	fmt.Println(key.GetPublicKey())
	println()
	fmt.Printf("Fingerprint %s, generated %s\n",
		key.GetFingerprint(), key.GetCreatedAt())
}

func outcome(ok bool, commit, reason, message, at string) string {
	if ok {
		return fmt.Sprintf("ok at %s, head %s", at, commit)
	}

	return fmt.Sprintf("failed at %s: %s (%s)", at, message, reason)
}
