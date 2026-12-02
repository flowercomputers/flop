package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// project is a git repository with a cargo package named notes, and the
// test's directory
func project(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, "Cargo.toml"), "[package]\nname = \"notes\"\n")
	t.Chdir(root)
	return root
}

func TestADeployRefusesAProjectWithoutADockerfile(t *testing.T) {
	root := project(t)
	// before anything else: no login is needed to be told
	t.Setenv("HOME", t.TempDir())
	o, _, _ := testUI("", false, false)
	_, err := DeployBog(t.Context(), o, deployOptions{})
	if c := classify(err); c.Code != "usage" || !strings.Contains(c.Message, "no Dockerfile") || !strings.Contains(c.Hint, "`flop dockerfile`") {
		t.Fatalf("without one: %v", err)
	}
	// one git ignores is not uploaded, so it is none
	writeFile(t, filepath.Join(root, "Dockerfile"), "FROM scratch\n")
	writeFile(t, filepath.Join(root, ".gitignore"), "Dockerfile\n")
	if c := classify(requireDockerfile()); c.Code != "usage" || !strings.Contains(c.Message, "git ignores it") {
		t.Fatalf("ignored: %+v", c)
	}
	// there, tracked or not, and from a directory below the root
	writeFile(t, filepath.Join(root, ".gitignore"), "")
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "src"))
	if err := requireDockerfile(); err != nil {
		t.Fatal(err)
	}
}

func TestDockerfileWritesTheDefaultOneForThePackage(t *testing.T) {
	root := project(t)
	wrote, err := WriteDockerfile("")
	if err != nil {
		t.Fatal(err)
	}
	if wrote.Package != "notes" || !slices.Equal(wrote.Files, []string{"Dockerfile", ".dockerignore"}) {
		t.Fatalf("wrote: %+v", wrote)
	}
	docker, _ := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if !strings.Contains(string(docker), "/src/target/release/notes /app/server") || strings.Contains(string(docker), starterName) {
		t.Fatalf("the Dockerfile:\n%s", docker)
	}
	// it is the starters' own, so what init writes and this are one file
	starter, _ := starters.ReadFile("starters/api/Dockerfile")
	if string(docker) != strings.ReplaceAll(string(starter), starterName, "notes") {
		t.Fatal("not the starter's Dockerfile")
	}
	if err := requireDockerfile(); err != nil {
		t.Fatalf("a deploy would refuse it: %v", err)
	}
	var out strings.Builder
	wrote.human(&out)
	if !strings.Contains(out.String(), "Wrote Dockerfile and .dockerignore") || !strings.Contains(out.String(), "flop bog deploy") {
		t.Fatalf("says:\n%s", out.String())
	}
	// never over one that is there
	writeFile(t, filepath.Join(root, "Dockerfile"), "FROM mine\n")
	if _, err := WriteDockerfile(""); classify(err).Code != "conflict" {
		t.Fatalf("over a Dockerfile: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Dockerfile")); string(b) != "FROM mine\n" {
		t.Fatal("the project's Dockerfile was replaced")
	}
}

func TestDockerfileKeepsTheProjectsOwnIgnoreFileAndTakesAName(t *testing.T) {
	root := project(t)
	writeFile(t, filepath.Join(root, ".dockerignore"), "mine\n")
	wrote, err := WriteDockerfile("server")
	if err != nil || wrote.Package != "server" || !slices.Equal(wrote.Files, []string{"Dockerfile"}) {
		t.Fatalf("wrote: %+v %v", wrote, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".dockerignore")); string(b) != "mine\n" {
		t.Fatal("the project's .dockerignore was replaced")
	}
	docker, _ := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if !strings.Contains(string(docker), "/src/target/release/server /app/server") {
		t.Fatalf("the Dockerfile:\n%s", docker)
	}
	// outside a repository, or with no package to name: refused, nothing written
	t.Chdir(t.TempDir())
	if _, err := WriteDockerfile(""); classify(err).Code != "usage" {
		t.Fatalf("outside a repository: %v", err)
	}
}

// a Dockerfile whose port flop cannot use is said before anything else: no
// login, nothing uploaded
func TestADeployRefusesADockerfileThatExposesMoreThanOnePort(t *testing.T) {
	root := project(t)
	t.Setenv("HOME", t.TempDir())
	writeFile(t, filepath.Join(root, "Dockerfile"), "FROM scratch\nEXPOSE 3000\nEXPOSE 8080\n")
	o, _, _ := testUI("", false, false)
	_, err := DeployBog(t.Context(), o, deployOptions{})
	if c := classify(err); c.Code != "usage" || !strings.Contains(c.Message, "exposes 2 ports (3000, 8080)") {
		t.Fatalf("two ports: %v", err)
	}
	// with one it gets as far as needing a login
	writeFile(t, filepath.Join(root, "Dockerfile"), "FROM scratch\nEXPOSE 3000\n")
	if port, exposed, err := projectPort(); err != nil || port != 3000 || !exposed {
		t.Fatalf("one port: %d %v %v", port, exposed, err)
	}
	if _, err := DeployBog(t.Context(), o, deployOptions{}); classify(err).Code != "not_logged_in" {
		t.Fatalf("one port, no login: %v", err)
	}
}
