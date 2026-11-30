// Package launcher assembles the engine command for a tool and runs it as a
// child process that inherits the terminal.
package launcher

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/beppler/aicontained/internal/engine"
	"github.com/beppler/aicontained/internal/opencode"
	"github.com/beppler/aicontained/internal/tools"
	"github.com/beppler/aicontained/internal/workdir"
)

// Run detects the engine, prepares the tool's host directories, and runs the
// image in a child process, propagating its exit code.
func Run(tool tools.Tool, args []string) (int, error) {
	return run(tool, "", args)
}

// Shell runs the image like Run, but with bash as the entrypoint, so
// args go to bash instead of the tool.
func Shell(tool tools.Tool, args []string) (int, error) {
	return run(tool, "bash", args)
}

// run is Run with an optional entrypoint override ("" runs the tool).
func run(tool tools.Tool, entrypoint string, args []string) (int, error) {
	eng, err := engine.Detect()
	if err != nil {
		return 1, err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return 1, err
	}
	host, err := workdir.HostPath()
	if err != nil {
		return 1, fmt.Errorf("cannot read current directory: %w", err)
	}
	mount, mountDst, cwd, err := paths(host)
	if err != nil {
		return 1, err
	}
	home, err := homeDir(filepath.Join(userHome, ".aicontained"), tool)
	if err != nil {
		return 1, err
	}
	// 0700: the home holds the tool's login tokens. Chmod also tightens
	// folders created by older versions with 0755.
	if err := os.MkdirAll(home, 0o700); err != nil {
		return 1, err
	}
	if err := os.Chmod(home, 0o700); err != nil {
		return 1, err
	}

	// wslc requires a unique container name; the others just benefit from an
	// identifiable one. The pid is unique among live processes; a recycled pid
	// can hit a stale crashed container — rerun to recover.
	kind := "cli"
	if entrypoint != "" {
		kind = "shell"
	}
	name := fmt.Sprintf("%s_%s_%d", tool.Name, kind, os.Getpid())
	stateDir := ""
	if tool.StateMount {
		run, err := opencode.Seed(home)
		if err != nil {
			return 1, err
		}
		defer func() {
			if err := run.Save(); err != nil {
				fmt.Fprintln(os.Stderr, "aicontained: warning: saving opencode state:", err)
			}
		}()
		stateDir = run.Dir()
	}
	cmdArgs, err := assemble(plan{
		tool: tool, eng: eng, host: mount, dst: mountDst, cwd: cwd,
		home: home, state: stateDir, agent: sshAgentSock(),
		name: name, entry: entrypoint, args: args,
	})
	if err != nil {
		return 1, err
	}
	return runChild(eng.Name, cmdArgs)
}

// paths maps the host cwd to its mount point and the in-container work dir.
// Inside a git repo the repo root is mounted (per-project state is shared
// across the repo); from a linked worktree the common parent of the worktree
// and the main checkout is mounted instead, so git's relative pointers work
// (WorktreeRoot refuses worktrees with absolute pointers). The tool opens in
// the caller's subdirectory. A cwd that does not sit under the mount root
// (a symlinked path into the repo) is refused: its true position inside the
// container layout is unknown.
func paths(host string) (mountHost, mountDst, cwd string, err error) {
	root, err := workdir.WorktreeRoot(host)
	if err != nil {
		return "", "", "", err
	}
	if root == "" {
		return host, workdir.ContainerPath(host), workdir.ContainerPath(host), nil
	}
	rootDir := workdir.ContainerPath(root)
	cwd = rootDir
	rel, err := filepath.Rel(root, host)
	if err != nil {
		return "", "", "", fmt.Errorf("resolving %s against repository root %s: %w", host, root, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", "", fmt.Errorf("%s resolves outside repository root %s", host, root)
	}
	if rel != "." {
		// Join re-introduces OS separators; container paths are always slash-separated.
		cwd = filepath.ToSlash(filepath.Join(rootDir, rel))
	}
	return root, rootDir, cwd, nil
}

var profileRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// homeDir returns the tool's host home under base, suffixed by its profile
// from base/aicontained.toml ([tool] profile = "name"), if any.
func homeDir(base string, tool tools.Tool) (string, error) {
	cfg := filepath.Join(base, "aicontained.toml")
	var conf map[string]struct{ Profile string }
	md, err := toml.DecodeFile(cfg, &conf)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("reading %s: %w", cfg, err)
	}
	profile := ""
	seen := map[string]bool{}
	for name, t := range conf {
		lower := strings.ToLower(name)
		// A typo like "profil" would silently fall back to the default folder.
		if !md.IsDefined(name, "profile") {
			return "", fmt.Errorf("%s: table [%s] has no profile", cfg, name)
		}
		// [Claude] and [claude] are distinct TOML keys; map order would pick one at random.
		if seen[lower] {
			return "", fmt.Errorf("%s: duplicate table for %s", cfg, lower)
		}
		seen[lower] = true
		if lower == tool.Name {
			profile = t.Profile
		}
	}
	p := strings.ToLower(profile) // folder names must not differ by case alone (Windows is case-insensitive)
	if p == "" {
		return filepath.Join(base, tool.HomeDir), nil
	}
	// The profile becomes a path component: reject anything that could escape
	// base, or that Windows would rename away (a trailing dot is stripped).
	if !profileRe.MatchString(p) || p == "." || p == ".." || strings.HasSuffix(p, ".") {
		return "", fmt.Errorf("%s: invalid profile %q for %s", cfg, profile, tool.Name)
	}
	return filepath.Join(base, tool.HomeDir+"-"+p), nil
}

// sshAgentSock returns the host SSH agent socket to mount, or "" when the
// passthrough is off (env var unset or file missing). The engine decides
// whether it can mount it at all (Engine.SSHAgent).
func sshAgentSock() string {
	v := os.Getenv("SSH_AUTH_SOCK")
	if v == "" {
		return ""
	}
	if _, err := os.Stat(v); err != nil {
		return ""
	}
	return v
}

// plan is everything assemble needs to build one container launch.
type plan struct {
	tool  tools.Tool
	eng   *engine.Engine
	host  string // host dir to mount
	dst   string // container path of host
	cwd   string // in-container work dir
	home  string // tool home on the host
	state string // opencode per-run state dir, "" if none
	agent string // ssh agent socket, "" if off
	name  string
	entry string // entrypoint override, "" runs the tool
	args  []string
}

// assemble builds the full engine argument list from p. Pure so the golden
// test can pin the exact flags per engine.
func assemble(p plan) ([]string, error) {
	agent := p.agent
	if !p.eng.SSHAgent {
		agent = ""
	}
	out := append([]string{"run", "--rm", "-it"}, p.eng.RunFlags...)

	mounts := [][2]string{{p.host, p.dst}, {p.home, "/root"}}
	if p.state != "" {
		// opencode's per-run state dir; the launcher saves it back on exit.
		mounts = append(mounts, [2]string{p.state, "/root/.local/state/opencode"})
	}
	if agent != "" {
		mounts = append(mounts, [2]string{agent, "/var/run/ssh-agent"})
	}
	for _, m := range mounts {
		mount, err := mountFlag(p.eng.ColonMount, m[0], m[1])
		if err != nil {
			return nil, err
		}
		out = append(out, mount...)
	}
	out = append(out, "-w", p.cwd)

	// The engine forwards the host's own value for a bare -e KEY and skips
	// unset ones, so secret values never appear in the command line.
	out = append(out, envArgs(p.eng, p.tool)...)
	if agent != "" {
		// Explicit value: a bare -e would forward the host socket path,
		// which does not exist in the container.
		out = append(out, "-e", "SSH_AUTH_SOCK=/var/run/ssh-agent")
	}

	// One image holds every tool, so the entrypoint is always explicit.
	var defaults []string
	entry := p.entry
	if entry == "" {
		entry, defaults = p.tool.Name, p.tool.Flags
	}
	out = append(out, "--entrypoint", entry)

	if p.name != "" {
		out = append(out, "--name", p.name)
	}

	out = append(out, tools.Image)
	out = append(out, defaults...)
	return append(out, p.args...), nil
}

// mountFlag builds the argument pair mounting src into dst. `-v src:dst` is
// the default everywhere, but a colon in the host path is parsed as the
// mount-options separator, so unless the engine copes (colonOK) fall back to --mount
// (where the colon is not a delimiter). Podman has no comma escaping in
// --mount either (containers/podman#11688), so both chars together is
// unsolvable — fail with a clear message instead.
func mountFlag(colonOK bool, src, dst string) ([]string, error) {
	if colonOK || !strings.ContainsRune(src, ':') {
		return []string{"-v", src + ":" + dst}, nil
	}
	if strings.ContainsRune(src, ',') {
		return nil, fmt.Errorf("cannot mount %q: contains both ':' and ',' — rename the directory", src)
	}
	return []string{"--mount", "type=bind,src=" + src + ",dst=" + dst}, nil
}

func envArgs(eng *engine.Engine, tool tools.Tool) []string {
	out := make([]string, 0, 2*len(eng.Env)+2*len(tool.EnvKeys))
	for _, k := range append(slices.Clone(eng.Env), tool.EnvKeys...) {
		out = append(out, "-e", k)
	}
	return out
}
