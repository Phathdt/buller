package steps

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	dockertypes "github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/phathdt/buller/internal/expr"
	"github.com/rs/zerolog"
)

// DockerActionStep executes steps that reference a Docker-based action:
//   - uses: docker://image:tag          (ActionRefDocker)
//   - action.yml with using: docker     (resolved local/remote action)
type DockerActionStep struct {
	dockerClient *client.Client
	logStreamer  *LogStreamer
	logger      zerolog.Logger
}

// NewDockerActionStep creates a DockerActionStep using the supplied Docker client.
func NewDockerActionStep(cli *client.Client, logStreamer *LogStreamer, logger zerolog.Logger) *DockerActionStep {
	return &DockerActionStep{
		dockerClient: cli,
		logStreamer:  logStreamer,
		logger:      logger.With().Str("handler", "docker_action").Logger(),
	}
}

// Execute resolves the Docker image, pulls or builds it, runs the container, and
// streams output through the log streamer.
func (d *DockerActionStep) Execute(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	evalCtx := stepCtx.EvalCtx
	if evalCtx == nil {
		evalCtx = &expr.EvalContext{}
	}

	image, builtLocally, err := d.resolveImage(ctx, stepCtx)
	if err != nil {
		return nil, fmt.Errorf("step %q: resolve docker image: %w", stepCtx.StepName, err)
	}

	// If we built a local image, remove it after the step to avoid leaking
	// image layers.
	if builtLocally {
		defer func() {
			_, _ = d.dockerClient.ImageRemove(context.Background(), image,
				dockertypes.ImageRemoveOptions{Force: true, PruneChildren: true})
		}()
	}

	// Build env: INPUT_* from with:, plus stepCtx.EnvVars.
	env := make([]string, 0, len(stepCtx.EnvVars)+len(stepCtx.Step.With))
	for k, v := range stepCtx.EnvVars {
		env = append(env, k+"="+v)
	}
	for k, v := range stepCtx.Step.With {
		expanded, err := expr.Evaluate(v, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("step %q: expand with %s: %w", stepCtx.StepName, k, err)
		}
		env = append(env, "INPUT_"+toEnvKey(k)+"="+expanded)
	}

	// Standard GitHub Actions file-command paths.
	fileCommandsDir := filepath.Join(os.TempDir(), fmt.Sprintf("buller-fc-%d", stepCtx.JobID))
	if err := os.MkdirAll(fileCommandsDir, 0755); err != nil {
		return nil, fmt.Errorf("step %q: create file commands dir: %w", stepCtx.StepName, err)
	}
	defer os.RemoveAll(fileCommandsDir)

	env = append(env,
		"GITHUB_WORKSPACE=/github/workspace",
		"GITHUB_OUTPUT=/github/file_commands/github_output",
		"GITHUB_ENV=/github/file_commands/github_env",
		"GITHUB_PATH=/github/file_commands/github_path",
	)

	// Container config.
	containerName := fmt.Sprintf("buller-action-%d-%s", stepCtx.JobID, sanitizeContainerName(stepCtx.StepName))
	cfg := &container.Config{
		Image: image,
		Env:   env,
		Tty:   false,
	}
	if stepCtx.Action != nil && stepCtx.Action.Runs.Entrypoint != "" {
		cfg.Entrypoint = []string{stepCtx.Action.Runs.Entrypoint}
	}
	if stepCtx.Action != nil && len(stepCtx.Action.Runs.Args) > 0 {
		cfg.Cmd = stepCtx.Action.Runs.Args
	}

	hostCfg := &container.HostConfig{
		Mounts: []mount.Mount{
			{
				Type:   mount.TypeBind,
				Source: stepCtx.WorkDir,
				Target: "/github/workspace",
			},
			{
				Type:   mount.TypeBind,
				Source: fileCommandsDir,
				Target: "/github/file_commands",
			},
		},
		AutoRemove: false,
	}

	// Pull image if not present (only for pre-built images, not locally built ones).
	if !builtLocally {
		if err := d.ensureImage(ctx, image); err != nil {
			return nil, fmt.Errorf("step %q: ensure image %s: %w", stepCtx.StepName, image, err)
		}
	}

	resp, err := d.dockerClient.ContainerCreate(ctx, cfg, hostCfg, nil, nil, containerName)
	if err != nil {
		return nil, fmt.Errorf("step %q: create container: %w", stepCtx.StepName, err)
	}
	containerID := resp.ID

	defer func() {
		_ = d.dockerClient.ContainerRemove(context.Background(), containerID,
			dockertypes.ContainerRemoveOptions{Force: true})
	}()

	if err := d.dockerClient.ContainerStart(ctx, containerID, dockertypes.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("step %q: start container: %w", stepCtx.StepName, err)
	}

	// Stream logs.
	logOpts := dockertypes.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
	}
	logReader, err := d.dockerClient.ContainerLogs(ctx, containerID, logOpts)
	if err != nil {
		return nil, fmt.Errorf("step %q: attach logs: %w", stepCtx.StepName, err)
	}
	defer logReader.Close()

	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	demuxDone := make(chan error, 1)
	go func() {
		_, err := stdcopy.StdCopy(stdoutW, stderrW, logReader)
		stdoutW.Close()
		stderrW.Close()
		demuxDone <- err
	}()

	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		done1 := make(chan struct{})
		done2 := make(chan struct{})
		go func() {
			defer close(done1)
			d.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stdoutR, "stdout")
		}()
		go func() {
			defer close(done2)
			d.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stderrR, "stderr")
		}()
		<-done1
		<-done2
	}()

	// Wait for container to finish.
	statusCh, errCh := d.dockerClient.ContainerWait(ctx, containerID, container.WaitConditionNotRunning)
	var exitCode int
	select {
	case status := <-statusCh:
		exitCode = int(status.StatusCode)
	case waitErr := <-errCh:
		return nil, fmt.Errorf("step %q: wait container: %w", stepCtx.StepName, waitErr)
	case <-ctx.Done():
		return nil, fmt.Errorf("step %q interrupted: %w", stepCtx.StepName, ctx.Err())
	}

	<-demuxDone
	<-logDone

	d.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Int("exit_code", exitCode).
		Msg("docker action step complete")

	return &StepResult{ExitCode: exitCode}, nil
}

// resolveImage determines which Docker image to use and whether we built it
// locally (in which case the caller must clean it up).
//
// Priority:
//  1. step.Uses == "docker://image"  → use the image directly
//  2. action.Runs.Image == "Dockerfile" → build from actionDir
//  3. action.Runs.Image == some image name → use that image
func (d *DockerActionStep) resolveImage(ctx context.Context, stepCtx *StepContext) (image string, builtLocally bool, err error) {
	// Case 1: direct docker:// reference.
	if strings.HasPrefix(stepCtx.Step.Uses, "docker://") {
		return strings.TrimPrefix(stepCtx.Step.Uses, "docker://"), false, nil
	}

	// Cases 2 & 3: action.yml with using: docker.
	if stepCtx.Action == nil {
		return "", false, fmt.Errorf("docker action step requires a resolved action.yml")
	}
	imgSpec := stepCtx.Action.Runs.Image
	if imgSpec == "" {
		return "", false, fmt.Errorf("action.yml has no image specified")
	}

	if imgSpec == "Dockerfile" || strings.HasSuffix(imgSpec, "/Dockerfile") {
		if stepCtx.ActionDir == "" {
			return "", false, fmt.Errorf("cannot build Dockerfile: ActionDir is empty")
		}
		tag, buildErr := d.buildImage(ctx, stepCtx.ActionDir, stepCtx.JobID, stepCtx.StepName)
		if buildErr != nil {
			return "", false, buildErr
		}
		return tag, true, nil
	}

	return imgSpec, false, nil
}

// buildImage runs `docker build` on actionDir and returns the generated image tag.
func (d *DockerActionStep) buildImage(ctx context.Context, actionDir string, jobID int64, stepName string) (string, error) {
	// Create a tar of the build context.
	buildCtx, err := createBuildContext(actionDir)
	if err != nil {
		return "", fmt.Errorf("create build context: %w", err)
	}
	defer buildCtx.Close()

	tag := fmt.Sprintf("prowfish-action-%d-%s", jobID, sanitizeContainerName(stepName))

	buildOpts := dockertypes.ImageBuildOptions{
		Tags:       []string{tag},
		Dockerfile: "Dockerfile",
		Remove:     true,
	}

	resp, err := d.dockerClient.ImageBuild(ctx, buildCtx, buildOpts)
	if err != nil {
		return "", fmt.Errorf("docker build: %w", err)
	}
	defer resp.Body.Close()

	// Drain output so the build completes.
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return "", fmt.Errorf("drain build output: %w", err)
	}

	d.logger.Info().Str("tag", tag).Str("action_dir", actionDir).Msg("built docker action image")
	return tag, nil
}

// ensureImage pulls image if it is not present locally.
func (d *DockerActionStep) ensureImage(ctx context.Context, image string) error {
	images, err := d.dockerClient.ImageList(ctx, dockertypes.ImageListOptions{})
	if err != nil {
		return fmt.Errorf("list images: %w", err)
	}
	for _, img := range images {
		for _, tag := range img.RepoTags {
			if tag == image {
				return nil
			}
		}
	}
	reader, err := d.dockerClient.ImagePull(ctx, image, dockertypes.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	defer reader.Close()
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return fmt.Errorf("drain pull output: %w", err)
	}
	return nil
}

// createBuildContext packs actionDir into an in-memory tar archive suitable as
// a docker build context.
func createBuildContext(actionDir string) (io.ReadCloser, error) {
	var buf bytes.Buffer
	if err := tarDir(actionDir, &buf); err != nil {
		return nil, err
	}
	return io.NopCloser(&buf), nil
}

// tarDir writes a tar of dir contents into w, rooted at ".".
func tarDir(dir string, w io.Writer) error {
	tw := tar.NewWriter(w)
	defer tw.Close()

	return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

// sanitizeContainerName replaces characters not allowed in Docker container names.
func sanitizeContainerName(name string) string {
	r := strings.NewReplacer(" ", "-", "/", "-", ":", "-", ".", "-")
	return strings.ToLower(r.Replace(name))
}
