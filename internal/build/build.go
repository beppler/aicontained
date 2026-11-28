// Package build implements the `aicontained build` subcommand: build the
// container image from the embedded Dockerfile.
package build

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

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

	if eng.PrepareBuild != nil {
		if err := eng.PrepareBuild(eng); err != nil {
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

	buildArgs := append([]string{"build"}, eng.BuildFlags...)
	if noCache {
		buildArgs = append(buildArgs, "--no-cache")
	}
	buildArgs = append(buildArgs, "-t", tools.Image, root)
	if code, err := eng.Run(buildArgs...); err != nil || code != 0 {
		fmt.Fprintf(os.Stderr, "aicontained: building %s failed\n", tools.Image)
		return exitCode(code, err)
	}

	if pruneImages {
		pruneArgs := append([]string{"image", "prune"}, eng.PruneFlags...)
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
