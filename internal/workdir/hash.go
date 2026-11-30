// Package workdir maps the host project directory to its unique
// in-container path, so per-project tool state (sessions, trust, memory)
// never mixes projects.
package workdir

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// HostPath returns the canonical absolute path of the current directory
// (pwd -P equivalent, symlinks resolved).
func HostPath() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir, nil
}

// GitRoots returns the work-tree root, git dir and common git dir containing
// dir, all symlink-resolved, or zeros when dir is not inside a repo (or git
// is unavailable/misbehaves). In a linked worktree the git dir lives inside
// the common dir of the main checkout; in a plain checkout both are
// <root>/.git.
func GitRoots(dir string) (root, gitDir, commonDir string) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel", "--git-dir", "--git-common-dir").Output()
	if err != nil {
		return "", "", ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 {
		return "", "", ""
	}
	// git prints git-dir (and sometimes common-dir) relative to dir and uses
	// forward slashes even on Windows; --show-toplevel resolves symlinks, the
	// other paths do not, so resolve them too to keep the three comparable.
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return filepath.FromSlash(p)
	}
	return abs(lines[0]), abs(lines[1]), abs(lines[2])
}

// commonAncestor returns the shallowest directory containing both a and b.
func commonAncestor(a, b string) (string, error) {
	rel, err := filepath.Rel(a, b)
	if err != nil {
		return "", err
	}
	steps := 0
	for head, tail, _ := strings.Cut(rel, string(filepath.Separator)); head == ".."; head, tail, _ = strings.Cut(tail, string(filepath.Separator)) {
		steps++
	}
	for i := 0; i < steps; i++ {
		a = filepath.Dir(a)
	}
	return a, nil
}

// atRoot reports whether p is a filesystem root ("/", or "C:\" on Windows):
// filepath.Dir is its own fixed point there.
func atRoot(p string) bool {
	return filepath.Dir(p) == p
}

// WorktreeRoot returns the host directory to mount when launching from dir:
// the repo root for a plain checkout, otherwise the common parent of the
// worktree and the main checkout, so the worktree's relative .git pointer and
// the common dir's back-pointer both resolve inside the container. Returns
// "" when dir is not inside a repo.
//
// Worktrees with absolute .git pointers (git < 2.45, or created without
// worktree.useRelativePaths=true) are refused: git cannot follow them through
// the container's hash-based layout. Never run `git worktree prune` inside a
// container of a repo that has linked worktrees: registrations whose
// back-pointers point outside the mount are deleted. Prune on the host.
func WorktreeRoot(dir string) (string, error) {
	root, gitDir, commonDir := GitRoots(dir)
	if root == "" {
		return "", nil
	}
	if gitDir == commonDir {
		// Plain checkout (or submodule checkout): git works through the .git
		// dir inside the mounted root.
		return root, nil
	}
	// Linked worktree: root/.git is a file pointing at the common dir.
	pointer, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return "", fmt.Errorf("reading %s/.git: %w", root, err)
	}
	value, ok := strings.CutPrefix(strings.TrimSpace(string(pointer)), "gitdir: ")
	if !ok {
		return "", fmt.Errorf("%s/.git: not a gitdir pointer", root)
	}
	if filepath.IsAbs(value) {
		return "", fmt.Errorf("linked worktree %s uses an absolute git pointer; recreate it with git 2.45+: git worktree remove %s && git -c worktree.useRelativePaths=true worktree add %s", root, root, root)
	}
	// The pointer is relative, so git resolves it inside the container as long
	// as the mount keeps the relative structure between the worktree and the
	// common dir intact: mount the shallowest directory containing both.
	mainRoot := filepath.Dir(commonDir)
	ancestor, err := commonAncestor(mainRoot, root)
	if err != nil {
		return "", fmt.Errorf("resolving worktree %s against main checkout %s: %w", root, mainRoot, err)
	}
	if atRoot(ancestor) {
		// e.g. worktree in /tmp, repo in ~/deep/nested/repo: mounting /
		// would expose the whole disk to the container.
		return "", fmt.Errorf("linked worktree %s and its main checkout share only the filesystem root %s; keep the worktree next to the main checkout", root, ancestor)
	}
	return ancestor, nil
}

// ContainerPath returns the in-container mount point for hostDir:
// /workspace/<sha256(hostDir), first 12 hex>/<sanitized folder name>.
// Unified across OSes (Windows launchers used to lowercase the path first)
// — existing per-project state resets once.
func ContainerPath(hostDir string) string {
	sum := sha256.Sum256([]byte(hostDir))
	name := sanitize(filepath.Base(hostDir))
	return "/workspace/" + hex.EncodeToString(sum[:])[:12] + "/" + name
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, name)
}
