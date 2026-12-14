package usage

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/rs/zerolog"
)

// DBRecorder persists LLM usage records to a Postgres table.
// Record is fire-and-forget: it launches a goroutine per call and never blocks
// the response path. Insert failures are logged but do not propagate.
type DBRecorder struct {
	db     *database.DB
	logger zerolog.Logger
}

// NewDBRecorder returns a Recorder backed by the llm_usage_records Postgres table.
func NewDBRecorder(db *database.DB, logger zerolog.Logger) *DBRecorder {
	return &DBRecorder{db: db, logger: logger}
}

// Record persists rec asynchronously. It satisfies the Recorder interface.
func (r *DBRecorder) Record(rec UsageRecord) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// NUMERIC(12,8) column requires pgtype.Numeric; Scan from a formatted
		// string is the safe conversion path regardless of sqlc version.
		var costNum pgtype.Numeric
		_ = costNum.Scan(strconv.FormatFloat(rec.CostUSD, 'f', 8, 64))

		err := r.db.Queries.InsertLLMUsageRecord(ctx, sqlc.InsertLLMUsageRecordParams{
			JobID:            rec.JobID,
			OrgID:            rec.OrgID,
			Provider:         rec.Provider,
			Model:            rec.Model,
			InputTokens:      int32(rec.InputTokens),
			OutputTokens:     int32(rec.OutputTokens),
			CacheWriteTokens: int32(rec.CacheWriteTokens),
			CacheReadTokens:  int32(rec.CacheReadTokens),
			CostUsd:          costNum,
			LatencyMs:        rec.LatencyMs,
			StatusCode:       int32(rec.StatusCode),
		})
		if err != nil {
			r.logger.Error().Err(err).
				Str("job_id", rec.JobID).
				Msg("failed to persist llm usage record")
		}
	}()
}
