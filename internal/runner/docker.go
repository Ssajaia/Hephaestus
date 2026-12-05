package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Docker mode runs a command inside a container instead of on the host: the
// project directory is mounted at /work and the command runs there.
//
// Errors. Messages are safe to show users.
var (
	ErrDockerMissing = errors.New("docker is not installed or not on PATH")
	ErrDockerPath    = errors.New("project paths containing a comma cannot be mounted into Docker")
)

const (
	containerDir = "/work"
	// cacheVolume persists tool caches (Trivy database, Go build cache, pip
	// cache, ...) between runs. Images that run as root use /root/.cache.
	cacheVolume = "heph-cache"
	cacheDir    = "/root/.cache"
)

// dockerBin is the Docker CLI; replaced in tests.
var dockerBin = "docker"

var imageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)

// ValidImage reports whether s looks like a Docker image reference. It must
// start with a letter or digit so it can never be read as an option.
func ValidImage(s string) bool { return imageRe.MatchString(s) }

// dockerArgs wraps args in a `docker run` invocation. The image's entrypoint
// is cleared so the command runs exactly as written. readOnly mounts the
// project read-only (used for scans that never need to write).
func dockerArgs(name, dir, image string, readOnly bool, args []string) ([]string, error) {
	if strings.Contains(dir, ",") {
		return nil, ErrDockerPath
	}
	mount := "type=bind,source=" + dir + ",target=" + containerDir
	if readOnly {
		mount += ",readonly"
	}
	out := []string{
		dockerBin, "run", "--rm", "--init", "--name", name,
		"--mount", mount,
		"--mount", "type=volume,source=" + cacheVolume + ",target=" + cacheDir,
		"-w", containerDir, "--entrypoint", "", image,
	}
	return append(out, args...), nil
}

func containerName() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "heph-" + hex.EncodeToString(b[:])
}

// removeContainer force-removes a container left behind when the docker
// client was killed (killing the client does not stop the container).
func removeContainer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, dockerBin, "rm", "-f", name).Run()
}

// dockerHint returns a clearer message for common docker client failures,
// recognized by the client's own messages in stderr.
func dockerHint(res Result) string {
	out := strings.ToLower(res.Stderr)
	switch {
	case strings.Contains(out, "cannot connect to the docker daemon"),
		strings.Contains(out, "error during connect"),
		strings.Contains(out, "failed to connect to the docker api"),
		strings.Contains(out, "daemon running"), strings.Contains(out, "daemon is running"):
		return "Docker is not running. Start Docker and try again."
	case strings.Contains(out, "pull access denied"), strings.Contains(out, "manifest unknown"),
		strings.Contains(out, "repository does not exist"):
		return "Docker could not find that image. Check its name and tag."
	}
	return ""
}
