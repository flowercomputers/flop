package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/flowercomputers/flop/api"
)

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	args = append([]string{"-C", root, "-c", "user.email=test@test", "-c", "user.name=test"}, args...)
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSourceTarball(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, filepath.Join(root, ".gitignore"), "ignored.txt\n")
	writeFile(t, filepath.Join(root, "tracked.txt"), "tracked")
	writeFile(t, filepath.Join(root, "ghost.txt"), "ghost")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "initial")
	writeFile(t, filepath.Join(root, "untracked.txt"), "untracked")
	writeFile(t, filepath.Join(root, "ignored.txt"), "ignored")
	// deleted from the worktree but still in the index: must be skipped
	if err := os.Remove(filepath.Join(root, "ghost.txt")); err != nil {
		t.Fatal(err)
	}

	src, err := sourceTarball(root)
	if err != nil || src.dockerignore || src.files != 3 {
		t.Fatalf("%v: %+v", err, src)
	}

	gz, err := gzip.NewReader(bytes.NewReader(src.tarball))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[hdr.Name] = true
	}

	want := []string{".gitignore", "tracked.txt", "untracked.txt"}
	if len(got) != len(want) {
		t.Errorf("got entries %v, want %v", got, want)
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("missing %s in tarball", name)
		}
	}
	if got["ignored.txt"] {
		t.Error("gitignored file made it into the tarball")
	}
	if got["ghost.txt"] {
		t.Error("worktree-deleted file made it into the tarball")
	}
}

// uploaded are the names of the files a deploy of root would send
func uploaded(t *testing.T, root string) (names []string, src source) {
	t.Helper()
	src, err := sourceTarball(root)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(src.tarball))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
	}
	return names, src
}

// With a .dockerignore, it alone decides what a build is sent, as it does
// for docker: what git ignores is sent unless it says not, and what git
// tracks is not sent if it says so.
func TestTheUploadFollowsDockerignore(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	for _, dir := range []string{"target/release", "src", "docs/deep", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		".gitignore":         "generated.rs\n.env\ntarget\n",
		"Dockerfile":         "FROM scratch\n",
		"src/main.rs":        "fn main() {}",
		"generated.rs":       "// git ignores this, and the build needs it",
		".env":               "SECRET=1",
		"target/release/big": "build output",
		"tracked-notes.md":   "git tracks this, and the build does not need it",
		"app.log":            "a log",
		"keep.log":           "a log the build wants",
		"logs/deep.log":      "a log further down",
		"docs/guide.md":      "left out with its directory",
		"docs/deep/also.md":  "left out with its directory",
		"docs/keep.md":       "brought back",
	} {
		writeFile(t, filepath.Join(root, name), content)
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "initial")
	// it leaves itself and the Dockerfile out, as some do: they are sent all the same
	writeFile(t, filepath.Join(root, ".dockerignore"), "# what the build does not need\ntarget\n.env*\n*.md\n**/*.log\n!keep.log\ndocs\n!docs/keep.md\nDockerfile\n.dockerignore\n")

	got, src := uploaded(t, root)
	want := []string{".dockerignore", ".gitignore", "Dockerfile", "docs/keep.md", "generated.rs", "keep.log", "src/main.rs"}
	if !slices.Equal(got, want) || !src.dockerignore || src.files != len(want) {
		t.Fatalf("uploaded %v (%+v)\nwant     %v", got, src.files, want)
	}
	// and a deploy does not refuse a Dockerfile git ignores, since git is not asked
	writeFile(t, filepath.Join(root, ".gitignore"), "Dockerfile\n")
	t.Chdir(root)
	if err := requireDockerfile(); err != nil {
		t.Fatalf("a Dockerfile git ignores, with a .dockerignore: %v", err)
	}

	// a pattern docker would refuse is said, not guessed at
	writeFile(t, filepath.Join(root, ".dockerignore"), "[\n")
	if _, err := sourceTarball(root); classify(err).Code != "usage" || !strings.Contains(err.Error(), ".dockerignore") {
		t.Fatalf("a bad pattern: %v", err)
	}

	// without one, git decides, as it always did
	if err := os.Remove(filepath.Join(root, ".dockerignore")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, ".gitignore"), "generated.rs\n.env\ntarget\n")
	got, src = uploaded(t, root)
	want = []string{".gitignore", "Dockerfile", "app.log", "docs/deep/also.md", "docs/guide.md", "docs/keep.md", "keep.log", "logs/deep.log", "src/main.rs", "tracked-notes.md"}
	if !slices.Equal(got, want) || src.dockerignore {
		t.Fatalf("with no .dockerignore, uploaded %v\nwant %v", got, want)
	}
}

// An upload over the limit names what weighs most in it, and where to leave
// it out.
func TestAnUploadTooLargeSaysWhatWeighsMost(t *testing.T) {
	src := source{tarball: make([]byte, api.MaxTarballBytes+1), files: 4,
		sizes: map[string]int64{"target": 310 << 20, "assets": 12 << 20, "Cargo.lock": 80 << 10, "src": 40 << 10}}
	e := classify(tooLarge(src))
	if e.Code != "usage" || !strings.Contains(e.Message, "over the 50 MB limit") || !strings.Contains(e.Message, "target 310.0 MB, assets 12.0 MB, Cargo.lock 0.1 MB") ||
		strings.Contains(e.Message, "src") || !strings.Contains(e.Hint, "with a .dockerignore at the project's root") {
		t.Fatalf("with no .dockerignore: %+v", e)
	}
	src.dockerignore = true
	if e := classify(tooLarge(src)); !strings.Contains(e.Hint, "add it to .dockerignore") {
		t.Fatalf("with one: %+v", e)
	}
}

func TestCargoPackageName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Cargo.toml")
	writeFile(t, path, "[workspace]\nmembers = []\n\n[package]\nedition = \"2021\"\nname = \"my-bog\" # comment\n\n[dependencies]\nname-alike = \"1\"\n")
	name, err := cargoPackageName(path)
	if err != nil {
		t.Fatal(err)
	}
	if name != "my-bog" {
		t.Errorf("got %q, want %q", name, "my-bog")
	}

	writeFile(t, path, "[workspace]\nmembers = [\"a\"]\n")
	if _, err := cargoPackageName(path); err == nil {
		t.Error("expected error for workspace-only Cargo.toml")
	}
}
