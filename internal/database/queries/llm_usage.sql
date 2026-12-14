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

-- name: GetLLMUsageByJob :many
SELECT
  provider,
  model,
  COUNT(*)::bigint                            AS request_count,
  COALESCE(SUM(input_tokens), 0)::bigint      AS input_tokens,
  COALESCE(SUM(output_tokens), 0)::bigint     AS output_tokens,
  COALESCE(SUM(cache_write_tokens), 0)::bigint AS cache_write_tokens,
  COALESCE(SUM(cache_read_tokens), 0)::bigint  AS cache_read_tokens,
  COALESCE(SUM(cost_usd), 0)::float8          AS cost_usd
FROM llm_usage_records
WHERE job_id = $1
GROUP BY provider, model
ORDER BY cost_usd DESC;

-- name: GetLLMUsageByOrg :many
SELECT
  provider,
  model,
  COUNT(*)::bigint                            AS request_count,
  COALESCE(SUM(input_tokens), 0)::bigint      AS input_tokens,
  COALESCE(SUM(output_tokens), 0)::bigint     AS output_tokens,
  COALESCE(SUM(cache_write_tokens), 0)::bigint AS cache_write_tokens,
  COALESCE(SUM(cache_read_tokens), 0)::bigint  AS cache_read_tokens,
  COALESCE(SUM(cost_usd), 0)::float8          AS cost_usd
FROM llm_usage_records
WHERE org_id = $1
GROUP BY provider, model
ORDER BY cost_usd DESC;
