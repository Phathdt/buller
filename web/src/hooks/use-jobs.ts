import { useState, useEffect } from 'react';
import { apiClient, Job } from '../api/client';

interface UseJobsOptions {
  status?: string;
  limit?: number;
  refreshInterval?: number;
}

export function useJobs(options: UseJobsOptions = {}) {
  const [jobs, setJobs] = useState<Job[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [total, setTotal] = useState(0);

  const { status, limit = 50, refreshInterval = 2000 } = options;

  useEffect(() => {
    let isMounted = true;
    let timeoutId: number;

    const fetchJobs = async () => {
      try {
        const response = await apiClient.getJobs({ status, limit });
        if (isMounted) {
          setJobs(response.jobs);
          setTotal(response.total);
          setError(null);
          setLoading(false);
        }
      } catch (err) {
        if (isMounted) {
          setError(err instanceof Error ? err.message : 'Failed to fetch jobs');
          setLoading(false);
        }
      }
    };

    const scheduleNext = () => {
      timeoutId = window.setTimeout(() => {
        fetchJobs().then(scheduleNext);
      }, refreshInterval);
    };

    fetchJobs().then(scheduleNext);

    return () => {
      isMounted = false;
      clearTimeout(timeoutId);
    };
  }, [status, limit, refreshInterval]);

  return { jobs, loading, error, total };
}
