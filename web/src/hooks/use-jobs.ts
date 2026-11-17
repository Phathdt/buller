import { useListJobs } from '../api/generated/jobs/jobs';

interface UseJobsOptions {
  status?: string;
  limit?: number;
  refreshInterval?: number;
}

export function useJobs(options: UseJobsOptions = {}) {
  const { refreshInterval = 2000 } = options;

  const { data, isLoading, error } = useListJobs({
    query: {
      refetchInterval: refreshInterval,
    },
  });

  return {
    jobs: (data?.jobs || []).filter((job): job is NonNullable<typeof job> => job !== null),
    loading: isLoading,
    error: error ? String(error) : null,
    total: data?.total || 0,
  };
}
