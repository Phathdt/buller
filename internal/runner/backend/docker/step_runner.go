package docker

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/phathdt/buller/internal/runner/steps"
	"github.com/rs/zerolog"
)

// DockerStepRunner executes workflow steps via docker exec
type DockerStepRunner struct {
	client      *client.Client
	containerID string
	logger      zerolog.Logger
	logStreamer *steps.LogStreamer
}

// NewDockerStepRunner creates a new Docker step runner
func NewDockerStepRunner(cli *client.Client, containerID string, logStreamer *steps.LogStreamer, logger zerolog.Logger) *DockerStepRunner {
	return &DockerStepRunner{
		client:      cli,
		containerID: containerID,
		logStreamer: logStreamer,
		logger:      logger.With().Str("component", "docker_step_runner").Logger(),
	}
}

// RunStep executes a single step via docker exec and streams output
func (r *DockerStepRunner) RunStep(ctx context.Context, stepCtx *steps.StepContext) (*steps.StepResult, error) {
	// Mask command string in zerolog output before logging
	logCommand := stepCtx.Step.Run
	if r.logStreamer != nil && r.logStreamer.Redactor() != nil && r.logStreamer.Redactor().HasSecrets() {
		logCommand = r.logStreamer.Redactor().MaskField(stepCtx.Step.Run)
	}

	r.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Str("command", logCommand).
		Msg("executing step via docker exec")

	// Build environment variables array
	envVars := make([]string, 0, len(stepCtx.EnvVars))
	for k, v := range stepCtx.EnvVars {
		envVars = append(envVars, fmt.Sprintf("%s=%s", k, v))
	}

	// Create exec configuration
	execConfig := types.ExecConfig{
		Cmd:          []string{"/bin/sh", "-c", stepCtx.Step.Run},
		WorkingDir:   "/workspace",
		Env:          envVars,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          false,
	}

	// Create exec instance
	execResp, err := r.client.ContainerExecCreate(ctx, r.containerID, execConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create exec: %w", err)
	}

	// Attach to exec to get output streams
	attachResp, err := r.client.ContainerExecAttach(ctx, execResp.ID, types.ExecStartCheck{})
	if err != nil {
		return nil, fmt.Errorf("failed to attach to exec: %w", err)
	}
	defer attachResp.Close()

	// The hijacked connection is not bound to ctx, so a timed-out job would
	// otherwise block here until the step finishes on its own. Closing the
	// connection on cancellation unblocks the reader so the backend can clean
	// up the container (Bug #3).
	execDone := make(chan struct{})
	defer close(execDone)
	go func() {
		select {
		case <-ctx.Done():
			r.logger.Warn().
				Int64("job_id", stepCtx.JobID).
				Str("step", stepCtx.StepName).
				Msg("job context cancelled, interrupting step output")
			attachResp.Close()
		case <-execDone:
		}
	}()

	// Create pipes for demultiplexing Docker streams
	stdoutReader, stdoutWriter := io.Pipe()
	stderrReader, stderrWriter := io.Pipe()

	// Start goroutines to stream logs
	var streamWg sync.WaitGroup
	streamWg.Add(2)
	go func() {
		defer streamWg.Done()
		r.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stdoutReader, "stdout")
	}()
	go func() {
		defer streamWg.Done()
		r.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stderrReader, "stderr")
	}()

	// Use stdcopy to demultiplex Docker's multiplexed stream
	// Docker exec uses a custom multiplexing format that stdcopy handles
	demuxDone := make(chan error, 1)
	go func() {
		_, err := stdcopy.StdCopy(stdoutWriter, stderrWriter, attachResp.Reader)
		stdoutWriter.Close()
		stderrWriter.Close()
		demuxDone <- err
	}()

	// Wait for demux to complete, or bail out when the job context ends
	var demuxErr error
	select {
	case demuxErr = <-demuxDone:
		streamWg.Wait()
	case <-ctx.Done():
		// Unblock the pipe writers, then wait briefly for log goroutines
		attachResp.Close()
		stdoutWriter.CloseWithError(ctx.Err())
		stderrWriter.CloseWithError(ctx.Err())
		streamWg.Wait()
		return nil, fmt.Errorf("step %s interrupted: %w", stepCtx.StepName, ctx.Err())
	}

	if demuxErr != nil {
		r.logger.Warn().Err(demuxErr).Msg("error during stream demultiplexing")
	}

	// Get exit code from exec inspection
	inspectResp, err := r.client.ContainerExecInspect(ctx, execResp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect exec: %w", err)
	}

	r.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Int("exit_code", inspectResp.ExitCode).
		Msg("step execution complete")

	return &steps.StepResult{
		ExitCode: inspectResp.ExitCode,
		Error:    nil,
	}, nil
}

// Cleanup releases resources for the step runner
// For docker exec, there's no per-step cleanup needed (container-level cleanup happens in backend)
func (r *DockerStepRunner) Cleanup(ctx context.Context, stepCtx *steps.StepContext) error {
	// No per-step cleanup needed for docker exec
	return nil
}
