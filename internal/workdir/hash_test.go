package workdir

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestContainerPath(t *testing.T) {
	cases := []struct {
		host, want string
	}{
		// sha256("/home/user/proj")[:12] = 7d73bf4fdeae
		{"/home/user/proj", "/workspace/7d73bf4fdeae/proj"},
		// folder name is sanitized, hash covers the whole path
		{"/home/user/My Project!", "/workspace/148160982455/My_Project_"},
	}
	for _, c := range cases {
		if got := ContainerPath(c.host); got != c.want {
			t.Errorf("ContainerPath(%q) = %q, want %q", c.host, got, c.want)
		}
	}
	// Distinct projects must never share a container path.
	a, b := ContainerPath("/home/user/proj"), ContainerPath("/home/user/other")
	if a == b {
		t.Errorf("distinct paths hashed equal: %q", a)
	}
}

func TestGitRoots(t *testing.T) {
	// Git reports the symlink-resolved root (macOS: /var → /private/var),
	// so compare against the resolved path.
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if root, _, _ := GitRoots(sub); root != repo {
		t.Errorf("GitRoots(%q) root = %q, want %q", sub, root, repo)
	}
	if root, _, _ := GitRoots(repo); root != repo {
		t.Errorf("GitRoots(%q) root = %q, want %q", repo, root, repo)
	}
	if root, _, _ := GitRoots(filepath.Dir(repo)); root != "" {
		t.Errorf("GitRoots(outside repo) root = %q, want \"\"", root)
	}
}

func TestCommonAncestor(t *testing.T) {
	// Sibling worktree: the common parent.
	// FromSlash keeps the readable unix literals valid on Windows too,
	// where filepath.Dir normalizes to backslashes.
	if got, _ := commonAncestor(filepath.FromSlash("/a/main"), filepath.FromSlash("/a/wt")); got != filepath.FromSlash("/a") {
		t.Errorf("commonAncestor(sibling) = %q, want /a", got)
	}
	// Worktree nested inside the main checkout: the main checkout itself.
	if got, _ := commonAncestor(filepath.FromSlash("/a/main"), filepath.FromSlash("/a/main/.worktrees/nested")); got != filepath.FromSlash("/a/main") {
		t.Errorf("commonAncestor(nested) = %q, want /a/main", got)
	}
	if runtime.GOOS != "windows" {
		// Far apart: only the filesystem root contains both — the launcher
		// must refuse to mount it.
		if got, _ := commonAncestor("/root/far/deep/nested/repo", "/tmp/wt"); got != "/" {
			t.Errorf("commonAncestor(far apart) = %q, want /", got)
		}
	}
}

func TestAtRoot(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	if !atRoot(root) {
		t.Errorf("atRoot(%q) = false, want true", root)
	}
	if atRoot(filepath.Join(root, "a")) {
		t.Errorf("atRoot(%q) = true, want false", filepath.Join(root, "a"))
	}
}

func TestWorktreeRoot(t *testing.T) {
	// Fixture like TestGitRoot: a main repo plus linked worktrees.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "main")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", main, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if out, err := exec.Command("git", "-C", main, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
	wt := filepath.Join(base, "wt")
	if out, err := exec.Command("git", "-C", main, "-c", "worktree.useRelativePaths=true", "worktree", "add", "-q", wt).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add (relative): %v: %s", err, out)
	}
	nested := filepath.Join(main, ".worktrees", "nested")
	if out, err := exec.Command("git", "-C", main, "-c", "worktree.useRelativePaths=true", "worktree", "add", "-q", nested).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add (nested): %v: %s", err, out)
	}

	// Plain checkout: the repo root is the mount.
	if got, err := WorktreeRoot(main); err != nil || got != main {
		t.Errorf("WorktreeRoot(main checkout) = %q, %v, want %q, nil", got, err, main)
	}
	// Outside a repo: no mount.
	if got, err := WorktreeRoot(base); err != nil || got != "" {
		t.Errorf("WorktreeRoot(outside repo) = %q, %v, want \"\", nil", got, err)
	}
	// Sibling worktree: the common parent is the mount.
	if got, err := WorktreeRoot(wt); err != nil || got != base {
		t.Errorf("WorktreeRoot(wt) = %q, %v, want %q, nil", got, err, base)
	}
	// Worktree nested inside the main checkout: the main checkout is the mount.
	if got, err := WorktreeRoot(nested); err != nil || got != main {
		t.Errorf("WorktreeRoot(nested) = %q, %v, want %q, nil", got, err, main)
	}
	// Default worktree creation writes an absolute pointer: refuse.
	absWt := filepath.Join(base, "wt-abs")
	if out, err := exec.Command("git", "-C", main, "worktree", "add", "-q", absWt).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add (absolute): %v: %s", err, out)
	}
	if got, err := WorktreeRoot(absWt); err == nil || !strings.Contains(err.Error(), "useRelativePaths") {
		t.Errorf("WorktreeRoot(abs worktree) = %q, %v, want useRelativePaths hint", got, err)
	}
}
