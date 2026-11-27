package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/fatih/color"
	"github.com/ttab/clitools"
	"github.com/ttab/eleconf"
	"github.com/ttab/elephant-api/repository"
	"github.com/ttab/elephantine"
	"github.com/urfave/cli/v3"
)

const appName = "eleconf"

var version = "dev"

func main() {
	err := clitools.LoadEnv(appName)
	if err != nil {
		slog.Error("exiting: ",
			elephantine.LogKeyError, err)
		os.Exit(1)
	}

	versionCmd := cli.Command{
		Name: "version",
		Action: func(_ context.Context, _ *cli.Command) error {
			println(version)

			return nil
		},
	}

	envFlag := &cli.StringFlag{
		Name:    "env",
		Sources: cli.EnvVars("ENV"),
	}

	updateCmd := cli.Command{
		Name: "update",
		Description: "Refresh the schema and exemplar lockfile, reading " +
			"schemas from the hub configured for the environment",
		Action: updateAction,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:      "dir",
				Usage:     "Configuration directory",
				Value:     ".",
				TakesFile: true,
			},
			envFlag,
		},
	}

	authFlags := []cli.Flag{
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

	applyCmd := cli.Command{
		Name:        "apply",
		Description: "Applies elephant configuration",
		Action:      applyAction,
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name:      "dir",
				Usage:     "Configuration directory",
				Value:     ".",
				TakesFile: true,
			},
		}, authFlags...),
	}

	generationPendingCmd := cli.Command{
		Name:        "pending",
		Description: "Register a pending schema generation without applying other configuration",
		Action:      generationPendingAction,
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name:      "dir",
				Usage:     "Configuration directory",
				Value:     ".",
				TakesFile: true,
			},
		}, authFlags...),
	}

	generationCmd := cli.Command{
		Name:        "generation",
		Description: "Schema generation management",
		Commands: []*cli.Command{
			&generationPendingCmd,
		},
	}

	diffCmd := cli.Command{
		Name:        "diff",
		Description: "Compare HCL configuration files between two directories",
		ArgsUsage:   "[<dir-a>] <dir-b>",
		Action:      diffAction,
	}

	app := &cli.Command{
		Name:  "eleconf",
		Usage: "Elephant repository configuration tool",
		Commands: []*cli.Command{
			&versionCmd,
			&updateCmd,
			&applyCmd,
			&generationCmd,
			&diffCmd,
			hubCommand(envFlag),
			clitools.ConfigureCliCommands("eleconf", clitools.DefaultApplicationID),
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		println("error: ", err.Error())
		os.Exit(1)
	}
}

func updateAction(ctx context.Context, cmd *cli.Command) error {
	dir := cmd.String("dir")
	fsys := os.DirFS(dir)

	conf, err := eleconf.ReadConfig(fsys)
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}

	lock, err := eleconf.LoadLockFile(eleconf.LockFilePath(dir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load lock file: %w", err)
	}

	hub, err := getHubClient(ctx, cmd.String("env"))
	if err != nil {
		return fmt.Errorf("get hub client: %w", err)
	}

	schemas, err := eleconf.LoadSchemas(ctx, eleconf.NewHubSchemaSource(hub),
		conf.SchemaSets, lock, true)
	if err != nil {
		return fmt.Errorf("load schemas: %w", err)
	}

	// Load exemplars from the exemplars/ directory.
	exemplars, err := eleconf.LoadExemplarsFS(fsys)
	if err != nil {
		return fmt.Errorf("load exemplars: %w", err)
	}

	lock = eleconf.NewSchemaLockFile(schemas, eleconf.ExemplarLocks(exemplars))

	err = lock.Save(eleconf.LockFilePath(dir))
	if err != nil {
		return fmt.Errorf("save lock file: %w", err)
	}

	return nil
}

func applyAction(ctx context.Context, cmd *cli.Command) error {
	tree, err := eleconf.ReadTree(os.DirFS(cmd.String("dir")))
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}

	clients, err := getClients(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API clients: %w", err)
	}

	planner := eleconf.NewPlanner(clients, eleconf.AddressedSchemaSources)

	plan, err := planner.Plan(ctx, tree)
	if err != nil {
		return fmt.Errorf("get changes: %w", err)
	}

	if len(plan.Unplanned) > 0 {
		fmt.Fprintf(os.Stderr,
			"Note: environments are applied by elephant-environment, not eleconf apply; skipping %s\n\n",
			strings.Join(plan.Unplanned, ", "))
	}

	return displayAndApplyChanges(ctx, clients, plan.Changes())
}

func generationPendingAction(ctx context.Context, cmd *cli.Command) error {
	tree, err := eleconf.ReadTree(os.DirFS(cmd.String("dir")))
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}

	schemas, err := tree.LoadSchemas(ctx, eleconf.AddressedSchemaSources)
	if err != nil {
		return fmt.Errorf("load schemas: %w", err)
	}

	err = tree.Lockfile.CheckExemplars(tree.Exemplars)
	if err != nil {
		return err
	}

	clients, err := getClients(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API clients: %w", err)
	}

	changes, err := eleconf.GetGenerationChanges(ctx, clients, tree.Config,
		schemas, tree.Exemplars,
		repository.SchemaActivation_ACTIVATION_PENDING)
	if err != nil {
		return fmt.Errorf("get generation changes: %w", err)
	}

	return displayAndApplyChanges(ctx, clients, changes)
}

func displayAndApplyChanges(
	ctx context.Context,
	clients *eleconf.StaticClients,
	changes []eleconf.ConfigurationChange,
) error {
	for _, change := range changes {
		op, info := change.Describe()

		col := color.New()

		switch op {
		case eleconf.OpAdd:
			col.Add(color.FgGreen)
		case eleconf.OpUpdate:
			col.Add(color.FgYellow)
		case eleconf.OpRemove:
			col.Add(color.FgRed)
		default:
			panic(fmt.Sprintf("unexpected eleconf.ChangeOp: %#v", op))
		}

		_, _ = col.Printf("%s ", op)
		fmt.Println(info)

		warnCol := color.New(color.FgWhite, color.BgRed)

		w, ok := change.(eleconf.Warner)
		if ok {
			for _, msg := range w.Warnings() {
				_, _ = warnCol.Print(" Warning: ")
				fmt.Printf(" %s\n", msg)
			}
		}
	}

	println()

	if len(changes) == 0 {
		println("No changes needed")

		return nil
	}

	applyChanges := askForConfirmation(
		"Do you want to apply these changes?")
	if !applyChanges {
		return errors.New("aborted by user")
	}

	println()

	for _, change := range changes {
		op, info := change.Describe()

		info, _, _ = strings.Cut(info, "\n")
		info = strings.TrimRight(info, ":")

		fmt.Println(op, info)

		err := change.Execute(ctx, clients)
		if err != nil {
			return fmt.Errorf("apply change: %w", err)
		}
	}

	println()
	println("Configuration has been updated")

	return nil
}

func askForConfirmation(s string) bool {
	reader := bufio.NewReader(os.Stdin)

	for {
		fmt.Printf("%s [y/n]: ", s)

		response, err := reader.ReadString('\n')
		if err != nil {
			println(err.Error())

			return false
		}

		response = strings.ToLower(strings.TrimSpace(response))

		switch response {
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
}
