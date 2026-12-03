package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/flowercomputers/flop/api"
)

// built is a build's outcome: the image it pushed
type built struct {
	ID      string `json:"id,omitempty"`
	Package string `json:"package"`
	Version string `json:"version"` // the commit, -dirty for uncommitted changes
	Image   string `json:"image"`
	// Port is the port the image listens on, which a deployment of it takes:
	// the Dockerfile's EXPOSE, or the default where it has none
	Port int `json:"port"`
}

func (b built) human(w io.Writer) {
	fmt.Fprintf(w, "Built %s (%s): %s\n", b.Package, b.Version, b.Image)
}

// buildImage packages the current git repo, builds it remotely, and returns
// what it built. The build's output goes to stderr, as it comes. port is the
// one the bog listens on (projectPort), kept with the build: a deployment of
// its image takes it.
func buildImage(ctx context.Context, o *ui, client *Client, packageFlag string, port int, exposed bool) (built, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return built{}, err
	}
	root, err := gitRoot(cwd)
	if err != nil {
		return built{}, usage(err.Error(), "run flop inside the project's git repository")
	}

	pkg, err := localPackage(packageFlag)
	if err != nil {
		return built{}, err
	}

	sha, dirty := gitMeta(root)
	version := sha
	if dirty {
		version += "-dirty"
	}
	if version == "" {
		version = "no-commits"
	}
	o.say("Packaging %s (%s)", pkg, version)
	if exposed {
		o.say("port %d (EXPOSE)", port)
	} else {
		o.say("port %d ($PORT)", port)
	}

	src, err := sourceTarball(root)
	if err != nil {
		return built{}, err
	}
	tarball := src.tarball
	if len(tarball) > api.MaxTarballBytes {
		return built{}, tooLarge(src)
	}
	rule := "there is no .dockerignore, so git chose them"
	if src.dockerignore {
		rule = "all but what .dockerignore leaves out"
	}
	o.say("Uploading %.1f MB: %d files, %s", mb(len(tarball)), src.files, rule)

	stream, err := client.StartBuild(ctx, StartBuildRequest{
		Package: pkg,
		GitSHA:  sha,
		Dirty:   dirty,
		Port:    port,
		Tarball: tarball,
	})
	if err != nil {
		return built{}, fmt.Errorf("build: %w", err)
	}
	defer stream.Close()
	if stream.BuildID != "" {
		o.say("Build started: %s", stream.BuildID)
	}

	done, err := stream.Wait(func(ev api.BuildEvent) {
		io.WriteString(o.err, ev.Out+ev.Err)
	})
	if err != nil {
		return built{}, fmt.Errorf("build: %w", err)
	}
	if done.ExitCode != 0 {
		return built{}, &cliError{Code: "build_failed", Message: fmt.Sprintf("the build of %s failed (exit code %d)", pkg, done.ExitCode),
			Hint: "its output is above, on stderr; fix it and deploy again"}
	}
	o.say("Build succeeded: %s", done.Image)
	return built{ID: stream.BuildID, Package: pkg, Version: version, Image: done.Image, Port: port}, nil
}

// tooLarge refuses an upload over the limit, naming what weighs most in it
// and where to leave it out
func tooLarge(src source) error {
	hint := "leave out what the build does not need with a .dockerignore at the project's root (`flop dockerfile` writes one for a Rust project)"
	if src.dockerignore {
		hint = "leave out what the build does not need: add it to .dockerignore"
	}
	return usage(fmt.Sprintf("the upload is %.1f MB, over the %d MB limit. It is mostly, before compression: %s",
		mb(len(src.tarball)), api.MaxTarballBytes/(1<<20), src.largest(3)), hint)
}

func mb(n int) float64 {
	return float64(n) / (1 << 20)
}

// cargoPackageName extracts the [package] name from a Cargo.toml. Minimal
// parser for the conventional `name = "x"` form; --package is the escape
// hatch for anything fancier (and for cargo workspaces with no root package).
// localPackage is the package a build here makes: packageFlag, or the git
// root's Cargo.toml's
func localPackage(packageFlag string) (string, error) {
	if packageFlag != "" {
		return packageFlag, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err := gitRoot(cwd)
	if err != nil {
		return "", usage(err.Error(), "run flop inside the git repository of a Rust project")
	}
	pkg, err := cargoPackageName(filepath.Join(root, "Cargo.toml"))
	if err != nil {
		return "", usage(err.Error(), "pass --package <name>")
	}
	return pkg, nil
}

// projectBog is the bog of the project flop runs in, for a command given no
// --bog: the [package] name in the Cargo.toml at its git root, as a deploy
// there names its bog (bogSlug: my_app's bog is my-app)
func projectBog() (string, error) {
	cwd, err := os.Getwd()
	if err == nil {
		var root string
		if root, err = gitRoot(cwd); err == nil {
			var pkg string
			if pkg, err = cargoPackageName(filepath.Join(root, "Cargo.toml")); err == nil {
				return bogSlug(pkg), nil
			}
		}
	}
	return "", usage("no bog named, and no Cargo.toml here to take a name from", "name it with --bog <name>; `flop bog list` lists them")
}

func cargoPackageName(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("no Cargo.toml at the repository root; is this a Rust project? (%w)", err)
	}
	inPackage := false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inPackage = line == "[package]"
			continue
		}
		if !inPackage {
			continue
		}
		rest, ok := strings.CutPrefix(line, "name")
		if !ok {
			continue
		}
		rest, ok = strings.CutPrefix(strings.TrimSpace(rest), "=")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(strings.SplitN(rest, "#", 2)[0])
		if name := strings.Trim(rest, `"'`); name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("no [package] name in %s; pass --package", path)
}
