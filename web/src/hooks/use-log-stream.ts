import { useState, useEffect, useRef } from 'react';
import { apiClient, JobLog } from '../api/client';

export function useLogStream(jobId: number) {
  const [logs, setLogs] = useState<JobLog[]>([]);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [completed, setCompleted] = useState(false);
  const eventSourceRef = useRef<EventSource | null>(null);
  const reconnectTimeoutRef = useRef<number | undefined>(undefined);

  useEffect(() => {
    let isMounted = true;

    const connect = () => {
      if (!isMounted || completed) return;

      try {
        const eventSource = apiClient.createLogStream(jobId);
        eventSourceRef.current = eventSource;

        eventSource.onopen = () => {
          if (isMounted) {
            setConnected(true);
            setError(null);
          }
        };

        eventSource.onmessage = (event) => {
          if (!isMounted) return;

          try {
            const data = JSON.parse(event.data);

            // Check for completion event
            if (data.type === 'complete') {
              setCompleted(true);
              setConnected(false);
              eventSource.close();
              return;
            }

            // Regular log message
            const log: JobLog = data;
            setLogs((prev) => {
              // Deduplicate logs by job_id + step + seq
              const key = `${log.job_id}-${log.step}-${log.seq}`;
              const exists = prev.some(l => `${l.job_id}-${l.step}-${l.seq}` === key);
              if (exists) return prev;
              return [...prev, log];
            });
          } catch (err) {
            console.error('Failed to parse log:', err);
          }
        };

        eventSource.onerror = () => {
          if (!isMounted || completed) return;

          setConnected(false);
          eventSource.close();

          // Reconnect after 2 seconds only if not completed
          reconnectTimeoutRef.current = window.setTimeout(() => {
            if (isMounted && !completed) {
              connect();
            }
          }, 2000);
        };
      } catch (err) {
        if (isMounted) {
          setError(err instanceof Error ? err.message : 'Failed to connect to log stream');
        }
      }
    };

    // Load initial logs
    apiClient
      .getJobLogs(jobId)
      .then((initialLogs) => {
        if (isMounted) {
          setLogs(initialLogs);
        }
      })
      .catch((err) => {
        if (isMounted) {
          setError(err instanceof Error ? err.message : 'Failed to load logs');
        }
      });

    // Connect to stream
    connect();

    return () => {
      isMounted = false;
      if (eventSourceRef.current) {
        eventSourceRef.current.close();
      }
      if (reconnectTimeoutRef.current) {
        clearTimeout(reconnectTimeoutRef.current);
      }
    };
  }, [jobId, completed]);

  return { logs, connected, error, completed };
}
