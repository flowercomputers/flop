package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// gitRoot returns the toplevel of the git repository containing dir.
func gitRoot(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", errors.New("not inside a git repository; git determines which files are uploaded")
	}
	return strings.TrimSpace(string(out)), nil
}

// gitMeta returns the short HEAD sha ("" if there are no commits) and whether
// the worktree has uncommitted changes.
func gitMeta(root string) (sha string, dirty bool) {
	if out, err := exec.Command("git", "-C", root, "rev-parse", "--short", "HEAD").Output(); err == nil {
		sha = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "-C", root, "status", "--porcelain").Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
		dirty = true
	}
	return sha, dirty
}

// source is what a build is sent: the project's files, gzipped, and how they
// were chosen
type source struct {
	tarball []byte
	files   int
	// dockerignore: the project's .dockerignore chose them. False: git did,
	// since it has none.
	dockerignore bool
	// bytes before compression under each of the root's entries ("target",
	// "Cargo.lock"): what to name when the upload is too large
	sizes map[string]int64
}

// sourceFiles are the files a build is sent, relative to root, by one of two
// rules. With a .dockerignore at the root, it alone decides, as it does for
// docker: every regular file it does not exclude, whatever git thinks of it,
// and always the Dockerfile and the .dockerignore themselves. The root's .git
// is never sent. Without one, git decides: tracked files, and untracked ones
// it does not ignore.
func sourceFiles(root string) (files []string, dockerignore bool, err error) {
	ignore, err := os.Open(filepath.Join(root, dockerignoreName))
	if errors.Is(err, fs.ErrNotExist) {
		out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
		if err != nil {
			return nil, false, fmt.Errorf("git ls-files: %w", err)
		}
		for _, rel := range strings.Split(string(out), "\x00") {
			if rel != "" {
				files = append(files, rel)
			}
		}
		return files, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer ignore.Close()
	patterns, err := ignorefile.ReadAll(ignore)
	if err != nil {
		return nil, false, usage("the .dockerignore could not be read: "+err.Error(), "")
	}
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		return nil, false, usage("the .dockerignore has a pattern docker would refuse: "+err.Error(), "")
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		always := rel == dockerfileName || rel == dockerignoreName
		excluded := false
		if !always {
			if excluded, err = pm.MatchesOrParentMatches(rel); err != nil {
				return err
			}
		}
		switch {
		case d.IsDir():
			// nothing under an excluded directory is sent, unless a later
			// pattern (!keep/this) may bring some of it back
			if excluded && !pm.Exclusions() {
				return filepath.SkipDir
			}
		case d.Type().IsRegular() && !excluded:
			files = append(files, rel)
		}
		return nil
	})
	return files, true, err
}

// sourceTarball archives the project's files (sourceFiles) into an in-memory
// gzipped tar, paths relative to root. They ship as they are on disk,
// committed or not.
func sourceTarball(root string) (source, error) {
	files, dockerignore, err := sourceFiles(root)
	if err != nil {
		return source{}, err
	}
	src := source{dockerignore: dockerignore, sizes: map[string]int64{}}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, rel := range files {
		full := filepath.Join(root, rel)
		// git also lists files deleted from the worktree but not yet
		// committed as deletions; skip those and anything not a regular file
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		hdr := &tar.Header{
			Name:    filepath.ToSlash(rel),
			Mode:    int64(info.Mode().Perm()),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return source{}, err
		}
		f, err := os.Open(full)
		if err != nil {
			return source{}, err
		}
		_, err = io.Copy(tw, f)
		f.Close()
		if err != nil {
			return source{}, fmt.Errorf("archive %s: %w", rel, err)
		}
		src.files++
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		src.sizes[top] += info.Size()
	}
	if err := tw.Close(); err != nil {
		return source{}, err
	}
	if err := gz.Close(); err != nil {
		return source{}, err
	}
	src.tarball = buf.Bytes()
	return src, nil
}

// largest names the root's entries that weigh most in an upload, largest
// first, as "target/ 310.2 MB, assets/ 12.0 MB": sizes before compression
func (s source) largest(n int) string {
	names := make([]string, 0, len(s.sizes))
	for name := range s.sizes {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if s.sizes[names[i]] != s.sizes[names[j]] {
			return s.sizes[names[i]] > s.sizes[names[j]]
		}
		return names[i] < names[j]
	})
	var out []string
	for _, name := range names[:min(n, len(names))] {
		out = append(out, fmt.Sprintf("%s %.1f MB", name, float64(s.sizes[name])/(1<<20)))
	}
	return strings.Join(out, ", ")
}
