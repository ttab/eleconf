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

	dirFlag := &cli.StringFlag{
		Name:      "dir",
		Usage:     "Configuration directory",
		Value:     ".",
		TakesFile: true,
	}

	updateCmd := cli.Command{
		Name:  "update",
		Usage: "Refresh schema.lock.json from the hub",
		Description: "Refresh the schema and exemplar lockfile, reading " +
			"schemas from the hub configured for the environment",
		Action: updateAction,
		Flags:  []cli.Flag{dirFlag, envFlag},
	}

	planCmd := cli.Command{
		Name:  "plan",
		Usage: "Show the installation's plan of a branch",
		Description: "Show the installation's plan for the config source's " +
			"head, or for another pushed branch of its repository",
		Action: planAction,
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name: "branch",
				Usage: "Plan this branch of the source's repository now, " +
					"instead of showing the stored plan of the source's head",
			},
		}, authFlags(envFlag)...),
	}

	applyCmd := cli.Command{
		Name:  "apply",
		Usage: "Apply the plan of the config source's head",
		Description: "Ask the installation to apply the plan of the config " +
			"source's head, as you",
		Action: applyAction,
		Flags:  authFlags(envFlag),
	}

	generationPendingCmd := cli.Command{
		Name:  "pending",
		Usage: "Register a pending schema generation",
		Description: "Register a pending schema generation without " +
			"applying other configuration",
		Action: generationPendingAction,
		Flags:  append([]cli.Flag{dirFlag}, authFlags(envFlag)...),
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
		Usage:       "Compare HCL configuration directories",
		Description: "Compare HCL configuration files between two directories",
		ArgsUsage:   "[<dir-a>] <dir-b>",
		Action:      diffAction,
	}

	app := &cli.Command{
		Name:  "eleconf",
		Usage: "Elephant configuration tool",
		Commands: []*cli.Command{
			&versionCmd,
			&updateCmd,
			&planCmd,
			&applyCmd,
			sourceCommand(envFlag),
			&generationCmd,
			&diffCmd,
			hubCommand(envFlag),
			environmentCommand(envFlag, dialEnvironment, stdin, os.Stdout),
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

// generationPendingAction registers the tree's schema set as a pending
// generation, from the operator's machine and with the operator's own
// token. Schemas are read from the hub and checked against the lockfile, as
// the installation reads them when it plans.
func generationPendingAction(ctx context.Context, cmd *cli.Command) error {
	tree, err := eleconf.ReadTree(os.DirFS(cmd.String("dir")))
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}

	hub, err := getHubClient(ctx, cmd.String("env"))
	if err != nil {
		return fmt.Errorf("get hub client: %w", err)
	}

	schemas, err := tree.LoadSchemas(ctx, eleconf.NewHubSchemaSource(hub))
	if err != nil {
		return fmt.Errorf("load schemas: %w", err)
	}

	err = tree.Lockfile.CheckExemplars(tree.Exemplars)
	if err != nil {
		return err
	}

	clients, err := getRepositoryClients(ctx, cmd)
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

		var warnings []string

		w, ok := change.(eleconf.Warner)
		if ok {
			warnings = w.Warnings()
		}

		printChange(string(op), info, warnings)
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

// printChange prints one change with its operation colour-coded, "+"
// green, "~" yellow and "-" red, and its warnings.
func printChange(op string, info string, warnings []string) {
	col := color.New()

	switch op {
	case string(eleconf.OpAdd):
		col.Add(color.FgGreen)
	case string(eleconf.OpUpdate):
		col.Add(color.FgYellow)
	case string(eleconf.OpRemove):
		col.Add(color.FgRed)
	}

	_, _ = col.Printf("%s ", op)
	fmt.Println(info)

	printWarnings(warnings)
}

func printWarnings(warnings []string) {
	warnCol := color.New(color.FgWhite, color.BgRed)

	for _, msg := range warnings {
		_, _ = warnCol.Print(" Warning: ")
		fmt.Printf(" %s\n", msg)
	}
}

// stdin is shared by every question, so that answers piped in are not lost
// to a reader that buffered past its own line.
var stdin = bufio.NewReader(os.Stdin)

func askForConfirmation(s string) bool {
	for {
		fmt.Printf("%s [y/n]: ", s)

		response, err := stdin.ReadString('\n')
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
