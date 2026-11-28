// Package engine autodetects the container engine for the current OS.
package engine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// Engine is a container engine CLI (Apple `container`, Podman, `wslc`) and
// the quirks the launcher and build must honor for it.
type Engine struct {
	Name       string   // command name
	RunFlags   []string // extra flags right after `run --rm -it`
	Env        []string // terminal/git -e entries passed before the tool's keys
	BuildFlags []string // extra flags for `build`
	PruneFlags []string // extra flags for `image prune`
	ColonMount bool     // -v accepts a ':' in the host path
	SSHAgent   bool     // can bind-mount the host SSH agent unix socket
	// PrepareBuild runs before `build`; nil when nothing is needed.
	PrepareBuild func(e *Engine) error
}

var (
	// AppleContainer runs each container in its own VM; quiet its progress
	// output.
	AppleContainer = &Engine{
		Name:         "container",
		RunFlags:     []string{"--progress", "none"},
		Env:          []string{"TERM", "COLORTERM"},
		SSHAgent:     true,
		PrepareBuild: prepareApple,
	}
	// Podman (Linux) gets hardening: keep just the capabilities needed for
	// file handling and apt-get. Prune needs -f to skip its prompt.
	Podman = &Engine{
		Name: "podman",
		RunFlags: []string{
			"--security-opt", "no-new-privileges",
			"--cap-drop=ALL",
			"--cap-add=CHOWN,DAC_OVERRIDE,FOWNER,FSETID,SETUID,SETGID",
		},
		Env:        []string{"TERM", "COLORTERM"},
		PruneFlags: []string{"-f"},
		SSHAgent:   true,
	}
	// WSLC is a native Windows process: no unix sockets, -v handles the
	// drive-letter colon, and prune prompts without -f. TERM/COLORTERM are
	// usually unset in the shell, so pin the values the TUIs need. The
	// GIT_CONFIG_* settings paper over CRLF-checked-out repos (see README).
	WSLC = &Engine{
		Name: "wslc",
		Env: []string{
			"TERM=xterm-256color", "COLORTERM=truecolor",
			"GIT_CONFIG_COUNT=2",
			"GIT_CONFIG_KEY_0=core.autocrlf", "GIT_CONFIG_VALUE_0=true",
			"GIT_CONFIG_KEY_1=core.filemode", "GIT_CONFIG_VALUE_1=false",
		},
		PruneFlags: []string{"-f"},
		ColonMount: true,
	}
)

// Detect finds the engine for the current OS: Apple `container` on macOS,
// Podman on Linux, `wslc` on Windows.
func Detect() (*Engine, error) {
	return detect(runtime.GOOS, exec.LookPath)
}

func detect(goos string, lookPath func(string) (string, error)) (*Engine, error) {
	switch goos {
	case "darwin":
		if _, err := lookPath("container"); err == nil {
			return AppleContainer, nil
		}
	case "windows":
		if _, err := lookPath("wslc"); err == nil { // LookPath resolves .exe on Windows
			return WSLC, nil
		}
	case "linux":
		if _, err := lookPath("podman"); err == nil {
			return Podman, nil
		}
	default:
		return nil, fmt.Errorf("Unsupported OS: %s", goos)
	}
	return nil, fmt.Errorf("No supported container engine found. Supported: Apple container (macOS), Podman (Linux), WSL Containers (Windows). Docker is not supported.")
}

// Run executes the engine with args, inheriting stdio, and returns the exit
// code (0 when it succeeded).
func (e *Engine) Run(args ...string) (int, error) {
	cmd := exec.Command(e.Name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		code := exitErr.ProcessState.ExitCode()
		if code < 0 { // killed by a signal
			code = 1
		}
		return code, nil
	}
	return 1, err
}

// prepareApple nudges a stopped daemon, like the legacy script, then ensures
// Rosetta is installed.
func prepareApple(e *Engine) error {
	e.Run("system", "start")
	return ensureRosetta()
}

// ensureRosetta ports the legacy check: `container build` runs its BuildKit
// builder under Rosetta regardless of target architecture, and fails with
// "Rosetta is not installed" if it's missing.
func ensureRosetta() error {
	if err := exec.Command("pkgutil", "--pkg-info", "com.apple.pkg.RosettaUpdateAuto").Run(); err == nil {
		return nil
	}
	fmt.Fprintln(os.Stderr, "Installing Rosetta 2 (required by container's build tool)...")
	cmd := exec.Command("softwareupdate", "--install-rosetta", "--agree-to-license")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
