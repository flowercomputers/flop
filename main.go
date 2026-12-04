package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
)

func main() {
	app := newApp()
	prepare(app)
	watchInterrupts(jsonRequested(os.Args[1:]))
	check := startUpdateCheck() // while the command runs (updates.go)
	code := 0
	if err := app.Run(context.Background(), os.Args); err != nil {
		e := classify(err)
		printError(coloured(os.Stderr, jsonRequested(os.Args[1:])), jsonRequested(os.Args[1:]), e)
		code = e.exit()
	}
	check.notify(os.Stderr, jsonRequested(os.Args[1:]))
	os.Exit(code)
}

// of adapts a command's typed result to the result every command returns
func of[T result](v T, err error) (result, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// changes marks a command that changes something (flop commands --json says
// which do, for an agent deciding what is safe to run)
func changes(example string) map[string]any {
	return map[string]any{"changes": true, "example": example}
}

func reads(example string) map[string]any {
	return map[string]any{"changes": false, "example": example}
}

func newApp() *cli.Command {
	app := &cli.Command{
		Name:  "flop",
		Usage: "deploy and run bogs on Flower Computer's infrastructure",
		Description: "Every command can answer in JSON (--json): its result on stdout, errors as JSON on stderr,\n" +
			"and an exit status by kind of failure. `flop docs` is the guide for scripts and agents;\n" +
			"`flop commands --json` lists every command.",
		Flags: globalFlags(),
		// main prints errors (as JSON with --json) and picks the exit status
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Commands: []*cli.Command{
			{
				Name:      "init",
				Usage:     "start a project: a small working bog in ./<name>, ready to run and to deploy. At a terminal it asks for what it is not told",
				ArgsUsage: "[name]",
				Metadata:  changes("flop init notes --kind web --json"),
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "kind", Usage: "what it starts as: api (the default), or web: an API with a page in front of it, whose bog is public"},
					&cli.StringFlag{Name: "access", Usage: "who may call the bog once deployed: private (every request needs a key; the default) or public (anyone, any method)"},
				},
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return of(Init(ctx, o, initOptions{Name: cmd.Args().First(), Kind: cmd.String("kind"), Access: cmd.String("access")}))
				}),
			},
			{
				Name:     "dockerfile",
				Usage:    "write the default Dockerfile into the project here: what `flop bog deploy` builds. A project made by `flop init` has one",
				Metadata: changes("flop dockerfile --json"),
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "package", Aliases: []string{"p"}, Usage: "the binary it builds and runs (defaults to the [package] name in Cargo.toml)"},
				},
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return of(WriteDockerfile(cmd.String("package")))
				}),
			},
			{
				Name:  "bog",
				Usage: "build, deploy and run bogs",
				Commands: []*cli.Command{
					{
						Name:     "deploy",
						Usage:    "build the current project from its Dockerfile and run it (a rollout if the bog is already deployed)",
						Metadata: changes("flop bog deploy --json"),
						Flags: append(buildFlags(),
							&cli.StringFlag{Name: "bog", Aliases: []string{"b"}, Usage: "the bog's name (defaults to the package name)"},
							&cli.StringFlag{Name: "name", Hidden: true}, // --bog, as it was spelled
							&cli.StringFlag{Name: "box", Usage: "instance id to place a NEW deployment on (default: Flower launches a box)"},
							&cli.BoolFlag{Name: "build-only", Usage: "stop after the image is built and pushed"},
							&cli.BoolFlag{Name: "no-wait", Usage: "return once the deployment is updated, without waiting for the box (then: flop bog wait)"},
							&cli.DurationFlag{Name: "timeout", Value: 10 * time.Minute, Usage: "how long to wait for the box to run the new image (a new box takes a few minutes)"},
							&cli.StringFlag{Name: "size", Usage: "the bog's size by name: sleepy (sleeps when idle, billed awake only; the default), xsmall, small, medium, large, xlarge (`flop sizes` lists them); a deployed bog at another size moves to it after the rollout"},
							&cli.IntFlag{Name: "data", Usage: "its data in GB: a new bog's size, or more than it has to grow it (it only grows)"},
							&cli.StringFlag{Name: "access", Usage: "who may call a NEW bog: private (every request needs a key; the default) or public (anyone, any method). A bog that exists keeps its own (flop bog access changes it)"},
						),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return DeployBog(ctx, o, deployOptions{
								Access:    cmd.String("access"),
								Package:   cmd.String("package"),
								Name:      bogOrName(cmd),
								Box:       cmd.String("box"),
								BuildOnly: cmd.Bool("build-only"),
								NoWait:    cmd.Bool("no-wait"),
								Timeout:   cmd.Duration("timeout"),
								Size:      sizing{Size: cmd.String("size"), DataGB: int(cmd.Int("data"))},
							})
						}),
					},
					{
						Name:     "build",
						Usage:    "build and push an image without deploying it (same as deploy --build-only)",
						Metadata: changes("flop bog build --json"),
						Flags:    buildFlags(),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return DeployBog(ctx, o, deployOptions{Package: cmd.String("package"), BuildOnly: true})
						}),
					},
					{
						Name:     "list",
						Usage:    "list the organization's bogs: each one's status, size, data and address (one not deployed is listed while its data or keys are kept)",
						Metadata: reads("flop bog list --json"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(ListBogs(ctx))
						}),
					},
					{
						Name:     "status",
						Usage:    "show one bog: its deployment, health, address, data and access",
						Metadata: reads("flop bog status --bog search-server --json"),
						Flags:    []cli.Flag{bogFlag()},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(BogStatus(ctx, bog))
						}),
					},
					{
						Name:     "wait",
						Usage:    "wait until a bog runs its current generation, healthy (exit 6 on timeout, 7 if it fails)",
						Metadata: reads("flop bog wait --bog search-server --timeout 10m --json"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.DurationFlag{Name: "timeout", Value: 10 * time.Minute, Usage: "how long to wait"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(WaitForBog(ctx, o, bog, cmd.Duration("timeout")))
						}),
					},
					{
						Name:      "deploy-to",
						Usage:     "run a bog image on a specific box",
						ArgsUsage: "<instance-id>",
						Metadata:  changes("flop bog deploy-to i-0123456789abcdef0 --image <ref> --bog search-server"),
						Flags: []cli.Flag{
							&cli.StringFlag{Name: "image", Usage: "image ref to run", Required: true},
							bogFlag(),
							&cli.StringFlag{Name: "name", Hidden: true}, // --bog, as it was spelled
						},
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							bog := bogOrName(cmd)
							if bog == "" {
								var err error
								if bog, err = namedBog(cmd, o); err != nil {
									return nil, err
								}
							}
							return of(DeployTo(ctx, cmd.Args().First(), cmd.String("image"), bog))
						}),
					},
					{
						Name:     "deployments",
						Usage:    "list deployments: desired vs observed state",
						Metadata: reads("flop bog deployments --json"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(ListDeployments(ctx))
						}),
					},
					{
						Name:     "rollout",
						Usage:    "roll a bog to a new image (a new generation)",
						Metadata: changes("flop bog rollout --bog search-server --image <ref>"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "image", Usage: "new image ref", Required: true},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Rollout(ctx, bog, cmd.String("image")))
						}),
					},
					{
						Name:     "restart",
						Usage:    "stop a bog and start it again on the image it has, with its saved variables and secrets (no build; the bog is down until it has started)",
						Metadata: changes("flop bog restart --bog search-server"),
						Flags:    []cli.Flag{bogFlag()},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Restart(ctx, bog))
						}),
					},
					{
						Name:     "rebox",
						Usage:    "move a bog to a fresh box Flower launches, e.g. for a new image (the bog is down while it moves)",
						Metadata: changes("flop bog rebox --bog search-server"),
						Flags:    []cli.Flag{bogFlag()},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Rebox(ctx, bog))
						}),
					},
					{
						Name:      "resize",
						Usage:     "move a bog to another size, by name (the bog is down while it moves; `flop sizes` lists them)",
						ArgsUsage: "<size>",
						Metadata:  changes("flop bog resize large --bog search-server"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.BoolFlag{Name: "no-wait", Usage: "return once Flower has the request, without waiting for the move"},
							&cli.DurationFlag{Name: "timeout", Value: 15 * time.Minute, Usage: "how long to wait for the move"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Resize(ctx, o, bog, cmd.Args().First(), cmd.Bool("no-wait"), cmd.Duration("timeout")))
						}, "a size"),
					},
					{
						Name:     "grow",
						Usage:    "grow a bog's data, while it runs (it only grows; on a box of its own, at most once in 6 hours)",
						Metadata: changes("flop bog grow --bog search-server --data 30"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.IntFlag{Name: "data", Usage: "the new size in GB (larger than now; at most 1000, or 10 for a sleepy bog)", Required: true},
							&cli.BoolFlag{Name: "no-wait", Usage: "return once Flower has the request, without waiting for the filesystem"},
							&cli.DurationFlag{Name: "timeout", Value: 10 * time.Minute, Usage: "how long to wait for the filesystem to grow"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Grow(ctx, o, bog, int(cmd.Int("data")), cmd.Bool("no-wait"), cmd.Duration("timeout")))
						}),
					},
					{
						Name:     "undeploy",
						Usage:    "stop a bog (drained first; its data is kept)",
						Metadata: changes("flop bog undeploy --bog search-server"),
						Flags:    []cli.Flag{bogFlag()},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Undeploy(ctx, bog))
						}),
					},
					{
						Name:  "keys",
						Usage: "API keys for calling a bog",
						Commands: []*cli.Command{
							{
								Name:     "create",
								Usage:    "make an API key (its secret is shown once)",
								Metadata: changes("flop bog keys create --bog search-server --name ci --json"),
								Flags: []cli.Flag{
									bogFlag(),
									&cli.StringFlag{Name: "name", Usage: "what the key is for"},
									&cli.StringFlag{Name: "expires", Usage: "lifetime, like 720h (default: never)"},
								},
								Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
									return of(KeysCreate(ctx, bog, cmd.String("name"), cmd.String("expires")))
								}),
							},
							{
								Name:     "list",
								Usage:    "list a bog's API keys",
								Metadata: reads("flop bog keys list --bog search-server --json"),
								Flags:    []cli.Flag{bogFlag()},
								Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
									return of(KeysList(ctx, bog))
								}),
							},
							{
								Name:      "revoke",
								Usage:     "revoke an API key",
								ArgsUsage: "<key-id>",
								Metadata:  changes("flop bog keys revoke key_abc123 --bog search-server"),
								Flags:     []cli.Flag{bogFlag()},
								Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
									return of(KeysRevoke(ctx, bog, cmd.Args().First()))
								}, "a key's id"),
							},
						},
					},
					{
						Name:  "env",
						Usage: "a bog's variables (readable) and secrets (never shown again): its environment",
						Commands: []*cli.Command{
							{
								Name:     "list",
								Usage:    "list a bog's variables and secrets (secrets' values hidden)",
								Metadata: reads("flop bog env list --bog search-server --json"),
								Flags:    []cli.Flag{bogFlag()},
								Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
									return of(EnvList(ctx, bog))
								}),
							},
							{
								Name:      "set",
								Usage:     "set variables (KEY=value ...)",
								ArgsUsage: "KEY=value ...",
								Metadata:  changes("flop bog env set FEATURE_X=on --bog search-server"),
								Flags: []cli.Flag{
									bogFlag(),
									&cli.BoolFlag{Name: "secret", Hidden: true}, // `env secret`, as it was spelled
									&cli.BoolFlag{Name: "no-restart", Usage: "save for the bog's next deploy or restart instead of restarting it now"},
								},
								Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
									args := cmd.Args().Slice()
									if cmd.Bool("secret") {
										if len(args) == 2 && !cmd.IsSet("bog") {
											return nil, usage("a secret is set with `env secret`, and the bog is named with --bog", fmt.Sprintf("flop bog env secret %s --bog %s", args[1], args[0]))
										}
										if err := argsFit(cmd, "a secret's name"); err != nil {
											return nil, err
										}
									} else if len(args) > 1 && !strings.Contains(args[0], "=") && !cmd.IsSet("bog") {
										// the bog named the old way, before its variables
										return nil, usage("env set takes KEY=value ..., and the bog is named with --bog",
											strings.Join(append(append([]string{cmd.FullName()}, args[1:]...), "--bog", args[0]), " "))
									}
									bog, err := namedBog(cmd, o)
									if err != nil {
										return nil, err
									}
									return of(EnvSet(ctx, o, bog, args, cmd.Bool("secret"), cmd.Bool("no-restart")))
								}),
							},
							{
								Name:      "secret",
								Usage:     "set one secret: its value is read from stdin (or typed at a terminal), never shown again",
								ArgsUsage: "KEY",
								Metadata:  changes("printf %s \"$TOKEN\" | flop bog env secret API_TOKEN --bog search-server"),
								Flags: []cli.Flag{
									bogFlag(),
									&cli.BoolFlag{Name: "no-restart", Usage: "save for the bog's next deploy or restart instead of restarting it now"},
								},
								Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
									return of(EnvSet(ctx, o, bog, cmd.Args().Slice(), true, cmd.Bool("no-restart")))
								}, "a secret's name"),
							},
							{
								Name:      "unset",
								Usage:     "remove variables or secrets",
								ArgsUsage: "KEY ...",
								Metadata:  changes("flop bog env unset OLD_FLAG --bog search-server"),
								Flags: []cli.Flag{
									bogFlag(),
									&cli.BoolFlag{Name: "no-restart", Usage: "save for the bog's next deploy or restart instead of restarting it now"},
								},
								Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
									// every argument is a key: a bog named the old way, first, is
									// one the bog does not have, and unset stops there (exit 4)
									bog, err := namedBog(cmd, o)
									if err != nil {
										return nil, err
									}
									return of(EnvUnset(ctx, bog, cmd.Args().Slice(), cmd.Bool("no-restart")))
								}),
							},
						},
					},
					{
						Name:      "access",
						Usage:     "show who may call a bog, or set it: private (every request needs a key) or public (anyone, any method)",
						ArgsUsage: "[private|public]",
						Metadata:  changes("flop bog access public --bog search-server"),
						Flags:     []cli.Flag{bogFlag()},
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							if err := argsFit(cmd, "private or public"); err != nil {
								return nil, err
							}
							mode := cmd.Args().First()
							if mode != "" && mode != "private" && mode != "public" {
								return nil, usage("access takes private or public, and the bog is named with --bog", cmd.FullName()+" --bog "+mode)
							}
							bog, err := namedBog(cmd, o)
							if err != nil {
								return nil, err
							}
							return of(Access(ctx, bog, mode))
						}),
					},
					{
						Name:      "curl",
						Usage:     "call your own bog with a key made for this one request",
						ArgsUsage: "[/path]",
						Metadata:  changes("flop bog curl /search -d '{\"q\":\"bogs\"}' --bog search-server --json"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "request", Aliases: []string{"X"}, Usage: "method (default GET, or POST with --data)"},
							&cli.StringFlag{Name: "data", Aliases: []string{"d"}, Usage: "JSON body"},
						},
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							if err := argsFit(cmd, "a path"); err != nil {
								return nil, err
							}
							path := cmd.Args().First()
							if path != "" && !strings.HasPrefix(path, "/") {
								return nil, usage("curl takes a path, which starts with /, and the bog is named with --bog", cmd.FullName()+" --bog "+path)
							}
							bog, err := namedBog(cmd, o)
							if err != nil {
								return nil, err
							}
							return of(Curl(ctx, o, bog, path, cmd.String("request"), cmd.String("data")))
						}),
					},
					{
						Name:     "stats",
						Usage:    "show a bog's traffic, latency, CPU and memory",
						Metadata: reads("flop bog stats --bog search-server --window 6h --json"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "window", Value: "1h", Usage: "how far back, like 15m, 6h or 2d"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Stats(ctx, bog, cmd.String("window")))
						}),
					},
					{
						Name:     "logs",
						Usage:    "show a bog's recent log lines, and at a terminal keep showing new ones (--no-follow shows the recent ones and stops; with --json, one JSON line each)",
						Metadata: reads("flop bog logs --bog search-server --since 15m --json"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "since", Value: "1h", Usage: "from when: how long ago, like 15m, 6h or 2d, or a timestamp like 2026-12-04T10:15:00Z (lines are kept 7 days)"},
							&cli.StringFlag{Name: "until", Usage: "up to when, as --since takes it (default: now). With the first line's timestamp from --json, the lines before those already read"},
							&cli.IntFlag{Name: "limit", Value: 200, Usage: "at most this many lines, the last of the window (1000 at most; --until reads the ones before)"},
							&cli.BoolFlag{Name: "follow", Aliases: []string{"f"}, Usage: "keep printing new lines: what it does at a terminal anyway"},
							&cli.BoolFlag{Name: "no-follow", Usage: "print the recent lines and stop: what it does anyway in a script, into a pipe, or with --json"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							follow, err := followsLogs(o, cmd.Bool("follow"), cmd.Bool("no-follow"), cmd.String("until") != "")
							if err != nil {
								return nil, err
							}
							if follow && !cmd.Bool("follow") {
								// it used to stop here: say that it will not, and how to make it
								o.say("following %s's log: ctrl-c stops (--no-follow prints the recent lines and stops)", bog)
							}
							return Logs(ctx, o, bog, cmd.String("since"), cmd.String("until"), cmd.Int("limit"), follow)
						}),
					},
					{
						Name:     "volumes",
						Usage:    "list the organization's kept data volumes",
						Metadata: reads("flop bog volumes --json"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(Volumes(ctx))
						}),
					},
					{
						Name:     "copies",
						Usage:    "list a sleepy bog's copies of its data (one a day, the last 7 kept), which `flop bog restore` starts it from",
						Metadata: reads("flop bog copies --bog search-server --json"),
						Flags:    []cli.Flag{bogFlag()},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Copies(ctx, bog))
						}),
					},
					{
						Name:     "restore",
						Usage:    "start an undeployed bog from one of its snapshots at its next deploy (its current volume is kept)",
						Metadata: changes("flop bog restore --bog search-server --snapshot snap-0123456789abcdef0"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "snapshot", Usage: "snapshot id (snap-...); for a sleepy bog, the id of one of its copies (`flop bog copies`)", Required: true},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							return of(Restore(ctx, bog, cmd.String("snapshot")))
						}),
					},
					{
						Name:     "destroy",
						Usage:    "permanently delete a bog's kept data (the bog's name typed back, or --confirm <name>)",
						Metadata: changes("flop bog destroy --bog old-bog --confirm old-bog"),
						Flags: []cli.Flag{
							bogFlag(),
							&cli.StringFlag{Name: "confirm", Usage: "the bog's name again: required where flop cannot ask"},
						},
						Action: onBog(func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error) {
							client, err := loggedInClient()
							if err != nil {
								return nil, err
							}
							return of(destroyBogData(ctx, client, o, bog, cmd.String("confirm")))
						}),
					},
					{
						Name:     "builds",
						Usage:    "list builds",
						Metadata: reads("flop bog builds --package search-server --json"),
						Flags: []cli.Flag{
							&cli.StringFlag{Name: "package", Aliases: []string{"p"}, Usage: "only show builds of this package"},
						},
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(ListBuilds(ctx, cmd.String("package")))
						}),
					},
				},
			},
			{
				Name:     "sizes",
				Usage:    "the sizes a bog may have, by name, and its data's: their prices, and which this organization may choose",
				Metadata: reads("flop sizes --json"),
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return of(Sizes(ctx))
				}),
			},
			{
				Name:  "organization",
				Usage: "organization selection",
				Commands: []*cli.Command{
					{
						Name:     "list",
						Usage:    "list your organizations",
						Metadata: reads("flop organization list --json"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(ListOrganizations(ctx))
						}),
					},
					{
						Name:      "use",
						Usage:     "select the organization for subsequent commands",
						ArgsUsage: "<organization id or name>",
						Metadata:  changes("flop organization use acme"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(UseOrganization(ctx, cmd.Args().First()))
						}),
					},
				},
			},
			{
				Name:  "auth",
				Usage: "sign in and out (automation: FLOP_TOKEN and FLOP_ORGANIZATION_ID instead)",
				Commands: []*cli.Command{
					{
						Name:     "login",
						Usage:    "sign in: a person approves this device in the panel",
						Metadata: changes("flop auth login --no-browser --json"),
						Flags: []cli.Flag{
							&cli.BoolFlag{Name: "no-browser", Usage: "print the address and code instead of opening a browser"},
						},
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(Login(ctx, o, cmd.Bool("no-browser")))
						}),
					},
					{
						Name:     "logout",
						Usage:    "forget this device's login",
						Metadata: changes("flop auth logout"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(Logout())
						}),
					},
					{
						Name:     "whoami",
						Usage:    "show who flop acts as, in which organization, at which API",
						Metadata: reads("flop auth whoami --json"),
						Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
							return of(Whoami(ctx))
						}),
					},
				},
			},
			{
				Name:     "version",
				Usage:    "show flop's version and the API it talks to",
				Metadata: reads("flop version --json"),
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return Version(), nil
				}),
			},
			{
				Name:     "update",
				Usage:    "install the latest release of flop over this one",
				Metadata: changes("flop update --json"),
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return of(Update(ctx, o))
				}),
			},
			{
				Name:     "commands",
				Usage:    "list every command, its arguments and flags, and whether it changes anything",
				Metadata: reads("flop commands --json"),
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return Commands(cmd.Root()), nil
				}),
			},
			{
				Name:     "docs",
				Usage:    "print the guide for scripts and agents (AGENTS.md)",
				Metadata: reads("flop docs"),
				Action: command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
					return guide{Markdown: agentsGuide}, nil
				}),
			},
		},
	}
	underHeadings(app.Command("bog"))
	return app
}

// prepare readies every command: its usage errors are flop's (a usage
// error, with the command's help as the hint) rather than the library's (its
// help printed on stdout, where only results belong)
func prepare(cmd *cli.Command) {
	cmd.OnUsageError = func(_ context.Context, cmd *cli.Command, err error, _ bool) error {
		return usage(err.Error(), fmt.Sprintf("see `%s --help`", cmd.FullName()))
	}
	for _, c := range cmd.Commands {
		prepare(c)
	}
}

// buildFlags are shared by every command that builds
func buildFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:    "package",
			Aliases: []string{"p"},
			Usage:   "what the build is called, and the bog unless --bog says (defaults to the [package] name in Cargo.toml; a project without one needs it)",
		},
	}
}

// bogFlag names the bog a command acts on. Without it the bog is the
// project's flop runs in (namedBog)
func bogFlag() cli.Flag {
	return &cli.StringFlag{Name: "bog", Aliases: []string{"b"}, Usage: "the bog, by name (default: this project's, the [package] name in its Cargo.toml)"}
}

// bogOrName is --bog, or --name where a command spelled it so before
func bogOrName(cmd *cli.Command) string {
	if bog := cmd.String("bog"); bog != "" {
		return bog
	}
	return cmd.String("name")
}

// onBog is a command that acts on one bog (namedBog), and takes the
// arguments takes names and no more (argsFit)
func onBog(fn func(ctx context.Context, cmd *cli.Command, o *ui, bog string) (result, error), takes ...string) cli.ActionFunc {
	return command(func(ctx context.Context, cmd *cli.Command, o *ui) (result, error) {
		if err := argsFit(cmd, takes...); err != nil {
			return nil, err
		}
		bog, err := namedBog(cmd, o)
		if err != nil {
			return nil, err
		}
		return fn(ctx, cmd, o, bog)
	})
}

// argsFit refuses more arguments than a command takes ("a size"). One more
// is a bog named the way it was before --bog, as the first argument: the
// hint is the command as it is written now.
func argsFit(cmd *cli.Command, takes ...string) error {
	args := cmd.Args().Slice()
	if len(args) <= len(takes) {
		return nil
	}
	what := "no arguments"
	if len(takes) > 0 {
		what = strings.Join(takes, " and ")
	}
	name := strings.TrimPrefix(cmd.FullName(), "flop bog ")
	if len(args) == len(takes)+1 && !cmd.IsSet("bog") {
		return usage(fmt.Sprintf("%s takes %s, and the bog is named with --bog", name, what),
			strings.Join(append(append([]string{cmd.FullName()}, args[1:]...), "--bog", args[0]), " "))
	}
	return usage(fmt.Sprintf("%s takes %s", name, what), fmt.Sprintf("see `%s --help`", cmd.FullName()))
}

// namedBog is the bog a command acts on: --bog, or the project's flop runs
// in (projectBog), which it says to a person (with --json the result names
// the bog, and stderr stays an error's alone)
func namedBog(cmd *cli.Command, o *ui) (string, error) {
	if bog := cmd.String("bog"); bog != "" {
		return bog, nil
	}
	bog, err := projectBog()
	if err != nil {
		return "", err
	}
	if !o.json {
		o.say("%s", paintOf(o.err).dim(fmt.Sprintf("bog %s (this project's, from its Cargo.toml)", bog)))
	}
	return bog, nil
}
