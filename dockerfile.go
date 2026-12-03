package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A bog is built from the Dockerfile at its project's root. The default one
// is the starters': `flop init` writes it with the rest of a starter, and
// `flop dockerfile` into a project that has none.
const (
	dockerfileName   = "Dockerfile"
	dockerignoreName = ".dockerignore"
)

// dockerfiled is what `flop dockerfile` wrote
type dockerfiled struct {
	Package string   `json:"package"`
	Dir     string   `json:"dir"`
	Files   []string `json:"files"`
}

func (d dockerfiled) human(w io.Writer) {
	fmt.Fprintf(w, "Wrote %s in %s: it builds %s with cargo, and runs it.\n", strings.Join(d.Files, " and "), d.Dir, d.Package)
	fmt.Fprintln(w, "Read it over, then `flop bog deploy` builds it.")
}

// WriteDockerfile writes the default Dockerfile at the root of the current
// git repository, for the cargo package there (or packageFlag), and a
// .dockerignore unless there is one. A Dockerfile already there is left alone.
func WriteDockerfile(packageFlag string) (dockerfiled, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return dockerfiled{}, err
	}
	root, err := gitRoot(cwd)
	if err != nil {
		return dockerfiled{}, usage(err.Error(), "run flop inside the project's git repository")
	}
	if _, err := os.Lstat(filepath.Join(root, dockerfileName)); err == nil {
		return dockerfiled{}, fail("conflict", "there is a Dockerfile already: "+filepath.Join(root, dockerfileName), "`flop bog deploy` builds it as it is")
	}
	pkg, err := localPackage(packageFlag)
	if err != nil {
		return dockerfiled{}, err
	}
	out := dockerfiled{Package: pkg, Dir: root}
	for _, name := range []string{dockerfileName, dockerignoreName} {
		to := filepath.Join(root, name)
		if _, err := os.Lstat(to); err == nil {
			continue // a .dockerignore of the project's own
		}
		b, err := starters.ReadFile("starters/" + kindAPI + "/" + name)
		if err != nil {
			return dockerfiled{}, err
		}
		if name == dockerfileName {
			b = bytes.ReplaceAll(b, []byte(starterName), []byte(pkg))
		}
		if err := os.WriteFile(to, b, 0o644); err != nil {
			return dockerfiled{}, err
		}
		out.Files = append(out.Files, name)
	}
	return out, nil
}

// requireDockerfile refuses a project a build would upload without a
// Dockerfile at its root: one that is not there, or, where git chooses what
// is uploaded (a project with no .dockerignore), one that git ignores. Before
// anything is asked of spade.
func requireDockerfile() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := gitRoot(cwd)
	if err != nil {
		return usage(err.Error(), "run flop inside the project's git repository")
	}
	info, statErr := os.Lstat(filepath.Join(root, dockerfileName))
	if _, err := os.Lstat(filepath.Join(root, dockerignoreName)); err == nil && statErr == nil && info.Mode().IsRegular() {
		return nil // .dockerignore chooses, and a Dockerfile is always sent
	}
	out, err := exec.Command("git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "--", dockerfileName).Output()
	if err == nil && len(bytes.TrimSpace(out)) > 0 && statErr == nil && info.Mode().IsRegular() {
		return nil
	}
	if statErr == nil {
		return usage("the Dockerfile at this project's root would not be uploaded: git ignores it, or it is not a file", "a bog is built from it: take it out of .gitignore, then deploy again")
	}
	return usage("this project has no Dockerfile at its root ("+root+"): a bog is built from one", "`flop dockerfile` writes the default one for a Rust project; then deploy again")
}
