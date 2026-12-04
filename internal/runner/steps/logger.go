package steps

import (
	"bufio"
	"context"
	"io"
	"sync"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/masking"
	"github.com/rs/zerolog"
)

// LogStreamer handles streaming and batching of logs from command output
type LogStreamer struct {
	db       *database.DB
	logger   zerolog.Logger
	logBatch []sqlc.CreateLogParams
	logMutex sync.Mutex
	logSeq   map[string]int
	config   *StepConfig
	stopCh   chan struct{}
	wg       sync.WaitGroup
	redactor *masking.Redactor
}

// NewLogStreamer creates a new log streamer with optional secret masking
func NewLogStreamer(db *database.DB, logger zerolog.Logger, config *StepConfig, redactor *masking.Redactor) *LogStreamer {
	if config == nil {
		config = DefaultStepConfig()
	}

	return &LogStreamer{
		db:       db,
		logger:   logger.With().Str("component", "log_streamer").Logger(),
		logBatch: make([]sqlc.CreateLogParams, 0, config.MaxLogBatchSize),
		logSeq:   make(map[string]int),
		config:   config,
		stopCh:   make(chan struct{}),
		redactor: redactor,
	}
}

// StreamLine reads lines from a reader and batches them for database insertion
// FIX Bug #1: Uses bufio.Reader.ReadString('\n') instead of Scanner to avoid 64KB limit
func (ls *LogStreamer) StreamLine(ctx context.Context, jobID int64, stepName string, reader io.Reader, stream string) {
	bufReader := bufio.NewReader(reader)

	for {
		// Use ReadString instead of Scanner to avoid 64KB token limit
		line, err := bufReader.ReadString('\n')

		// Remove trailing newline if present
		if len(line) > 0 && line[len(line)-1] == '\n' {
			line = line[:len(line)-1]
		}

		// Process line if we have content
		if line != "" {
			// Mask secrets before logging
			maskedLine := line
			if ls.redactor != nil && ls.redactor.HasSecrets() {
				maskedLine = ls.redactor.Mask(line)
			}

			ls.logMutex.Lock()
			seq := ls.logSeq[stepName]
			ls.logSeq[stepName]++

			ls.logBatch = append(ls.logBatch, sqlc.CreateLogParams{
				JobID:  jobID,
				Step:   stepName,
				Seq:    int32(seq),
				Line:   maskedLine,
				Stream: stream,
			})

			// Flush if batch is full
			if len(ls.logBatch) >= ls.config.MaxLogBatchSize {
				ls.flushLogsLocked(ctx)
			}
			ls.logMutex.Unlock()
		}

		// Check for errors
		if err != nil {
			if err == io.EOF {
				break
			}
			ls.logger.Error().Err(err).Str("step", stepName).Str("stream", stream).Msg("error reading log line")
			break
		}
	}
}

// StartFlusher starts a background goroutine that periodically flushes logs
// FIX Bug #2: Runs in separate goroutine with independent ticker
func (ls *LogStreamer) StartFlusher(ctx context.Context) {
	ls.wg.Add(1)
	go func() {
		defer ls.wg.Done()

		ticker := time.NewTicker(time.Duration(ls.config.FlushInterval) * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ls.stopCh:
				return
			case <-ticker.C:
				ls.Flush(ctx)
			}
		}
	}()
}

// Flush writes all batched logs to the database
func (ls *LogStreamer) Flush(ctx context.Context) {
	ls.logMutex.Lock()
	defer ls.logMutex.Unlock()
	ls.flushLogsLocked(ctx)
}

// flushLogsLocked flushes logs (caller must hold logMutex)
func (ls *LogStreamer) flushLogsLocked(ctx context.Context) {
	if len(ls.logBatch) == 0 {
		return
	}

	// Insert logs using sqlc
	for _, logParam := range ls.logBatch {
		if err := ls.db.Queries.CreateLog(ctx, logParam); err != nil {
			ls.logger.Error().Err(err).Msg("failed to insert log")
		}
	}

	// Clear batch
	ls.logBatch = ls.logBatch[:0]
}

// Stop stops the flusher and waits for completion
func (ls *LogStreamer) Stop() {
	close(ls.stopCh)
	ls.wg.Wait()
}

// DB returns the underlying database handle for callers that need direct query access.
func (ls *LogStreamer) DB() *database.DB {
	return ls.db
}

// Redactor returns the secret redactor for masking log output
func (ls *LogStreamer) Redactor() *masking.Redactor {
	return ls.redactor
}
