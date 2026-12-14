-- name: InsertLLMUsageRecord :exec
INSERT INTO llm_usage_records (
  job_id, org_id, provider, model,
  input_tokens, output_tokens, cache_write_tokens, cache_read_tokens,
  cost_usd, latency_ms, status_code
) VALUES (
  $1, $2, $3, $4,
  $5, $6, $7, $8,
  $9, $10, $11
);
