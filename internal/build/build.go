// Package build implements the `aicontained build` subcommand: build the
// container image from the embedded Dockerfile.
package build

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/beppler/aicontained/internal/engine"
	"github.com/beppler/aicontained/internal/tools"
)

//go:embed Dockerfile
var dockerfile []byte

func Build(args []string) int {
	const usage = "usage: aicontained build [--prune-images] [--no-cache]"
	pruneImages, noCache := false, false
	for _, a := range args {
		switch a {
		case "--prune-images":
			pruneImages = true
		case "--no-cache":
			noCache = true
		case "-h", "--help":
			fmt.Println(usage)
			return 0
		default:
			fmt.Fprintf(os.Stderr, "aicontained: unknown build argument %q\n%s\n", a, usage)
			return 1
		}
	}

	eng, err := engine.Detect()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	if runtime.GOOS == "darwin" {
		eng.Run("system", "start") // nudge a stopped daemon, like the legacy script
		if err := ensureRosetta(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	root, err := writeDockerfile()
	if err != nil {
		fmt.Fprintln(os.Stderr, "aicontained: extracting Dockerfile:", err)
		return 1
	}
	defer os.RemoveAll(root)

	buildArgs := []string{"build"}
	if noCache {
		buildArgs = append(buildArgs, "--no-cache")
	}
	buildArgs = append(buildArgs, "-t", tools.Image, root)
	if code, err := eng.Run(buildArgs...); err != nil || code != 0 {
		fmt.Fprintf(os.Stderr, "aicontained: building %s failed\n", tools.Image)
		return exitCode(code, err)
	}

	if pruneImages {
		pruneArgs := []string{"image", "prune"}
		if runtime.GOOS == "windows" { // wslc prompts without it
			pruneArgs = append(pruneArgs, "-f")
		}
		if code, err := eng.Run(pruneArgs...); err != nil || code != 0 {
			return exitCode(code, err)
		}
	}

	fmt.Printf("Built image %s (%s) for: %s\n", tools.Image, eng.Name, tools.Names(tools.All()))
	return 0
}

func exitCode(code int, err error) int {
	if err != nil {
		return 1
	}
	return code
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

// writeDockerfile writes the embedded Dockerfile to a temp dir, the build context.
func writeDockerfile() (string, error) {
	root, err := os.MkdirTemp("", "aicontained-build-")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(root, "Dockerfile"), dockerfile, 0o644); err != nil {
		os.RemoveAll(root)
		return "", err
	}
	return root, nil
}
