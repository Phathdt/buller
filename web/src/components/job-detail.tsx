import { useState, useEffect } from 'react';
import { useParams, Link } from 'react-router-dom';
import { formatDistanceToNow, format } from 'date-fns';
import { apiClient, Job } from '../api/client';
import { useLogStream } from '../hooks/use-log-stream';
import StatusBadge from './status-badge';
import LogViewer from './log-viewer';

export default function JobDetail() {
  const { id } = useParams<{ id: string }>();
  const jobId = parseInt(id || '0', 10);
  const [job, setJob] = useState<Job | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const { logs, connected } = useLogStream(jobId);

  useEffect(() => {
    let isMounted = true;

    const fetchJob = async () => {
      try {
        const jobData = await apiClient.getJob(jobId);
        if (isMounted) {
          setJob(jobData);
          setLoading(false);
        }
      } catch (err) {
        if (isMounted) {
          setError(err instanceof Error ? err.message : 'Failed to fetch job');
          setLoading(false);
        }
      }
    };

    fetchJob();

    // Refresh job data every 2 seconds
    const interval = setInterval(fetchJob, 2000);

    return () => {
      isMounted = false;
      clearInterval(interval);
    };
  }, [jobId]);

  if (loading) {
    return (
      <div className="text-center py-12">
        <div className="inline-block animate-spin rounded-full h-8 w-8 border-b-2 border-gray-900"></div>
        <p className="mt-2 text-gray-500">Loading job...</p>
      </div>
    );
  }

  if (error || !job) {
    return (
      <div className="space-y-4">
        <Link to="/" className="text-blue-600 hover:text-blue-800">
          ← Back to jobs
        </Link>
        <div className="bg-red-50 border border-red-200 rounded-lg p-4">
          <p className="text-red-800">Error: {error || 'Job not found'}</p>
        </div>
      </div>
    );
  }

  const calculateDuration = () => {
    if (!job.started_at) return '-';
    const start = new Date(job.started_at);
    const end = job.completed_at ? new Date(job.completed_at) : new Date();
    const durationMs = end.getTime() - start.getTime();
    const seconds = Math.floor(durationMs / 1000);
    if (seconds < 60) return `${seconds}s`;
    const minutes = Math.floor(seconds / 60);
    const remainingSeconds = seconds % 60;
    return `${minutes}m ${remainingSeconds}s`;
  };

  // Extract unique steps from logs
  const steps = Array.from(new Set(logs.map((log) => log.step)));

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <Link to="/" className="text-blue-600 hover:text-blue-800">
          ← Back to jobs
        </Link>
        <div className="flex items-center space-x-2">
          {connected && (
            <span className="inline-flex items-center text-xs text-green-600">
              <span className="w-2 h-2 bg-green-600 rounded-full mr-1"></span>
              Live
            </span>
          )}
        </div>
      </div>

      <div className="bg-white shadow-sm rounded-lg border border-gray-200 p-6">
        <div className="flex items-start justify-between mb-4">
          <div>
            <h1 className="text-2xl font-bold text-gray-900">{job.name}</h1>
            <p className="text-sm text-gray-500 mt-1">Job #{job.id}</p>
          </div>
          <StatusBadge status={job.status} />
        </div>

        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 mt-6">
          <div>
            <h3 className="text-sm font-medium text-gray-500">Runner</h3>
            <p className="mt-1 text-sm text-gray-900">{job.runner_id || 'Not assigned'}</p>
          </div>
          <div>
            <h3 className="text-sm font-medium text-gray-500">Attempt</h3>
            <p className="mt-1 text-sm text-gray-900">{job.attempt}</p>
          </div>
          <div>
            <h3 className="text-sm font-medium text-gray-500">Created</h3>
            <p className="mt-1 text-sm text-gray-900">
              {format(new Date(job.created_at), 'PPpp')}
              <span className="text-gray-500 ml-2">
                ({formatDistanceToNow(new Date(job.created_at), { addSuffix: true })})
              </span>
            </p>
          </div>
          <div>
            <h3 className="text-sm font-medium text-gray-500">Started</h3>
            <p className="mt-1 text-sm text-gray-900">
              {job.started_at
                ? format(new Date(job.started_at), 'PPpp')
                : '-'}
            </p>
          </div>
          <div>
            <h3 className="text-sm font-medium text-gray-500">Completed</h3>
            <p className="mt-1 text-sm text-gray-900">
              {job.completed_at
                ? format(new Date(job.completed_at), 'PPpp')
                : '-'}
            </p>
          </div>
          <div>
            <h3 className="text-sm font-medium text-gray-500">Duration</h3>
            <p className="mt-1 text-sm text-gray-900">{calculateDuration()}</p>
          </div>
        </div>

        {job.last_error && (
          <div className="mt-4 p-4 bg-red-50 border border-red-200 rounded-md">
            <h3 className="text-sm font-medium text-red-800">Error</h3>
            <p className="mt-1 text-sm text-red-700">{job.last_error}</p>
          </div>
        )}
      </div>

      {steps.length > 0 && (
        <div className="bg-white shadow-sm rounded-lg border border-gray-200 p-6">
          <h2 className="text-lg font-semibold text-gray-900 mb-4">Steps</h2>
          <div className="space-y-2">
            {steps.map((step) => {
              const stepLogs = logs.filter((log) => log.step === step);
              const hasError = stepLogs.some((log) => log.stream === 'stderr');
              return (
                <div
                  key={step}
                  className={`flex items-center px-3 py-2 rounded-md ${
                    hasError ? 'bg-red-50' : 'bg-gray-50'
                  }`}
                >
                  <span className="text-sm font-medium text-gray-900">{step}</span>
                  <span className="ml-auto text-xs text-gray-500">
                    {stepLogs.length} lines
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      )}

      <div className="bg-white shadow-sm rounded-lg border border-gray-200 p-6">
        <h2 className="text-lg font-semibold text-gray-900 mb-4">Logs</h2>
        <LogViewer logs={logs} />
      </div>
    </div>
  );
}
