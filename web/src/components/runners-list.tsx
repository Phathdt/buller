import { useListRunners } from '../api/generated/runners/runners';
import { formatDistanceToNow } from 'date-fns';

export default function RunnersList() {
  const { data, isLoading } = useListRunners({
    query: {
      refetchInterval: 5000, // Refresh every 5 seconds
    },
  });

  if (isLoading) {
    return (
      <div className="bg-white shadow-sm rounded-lg border border-gray-200 p-6">
        <h2 className="text-lg font-semibold text-gray-900 mb-4">Active Runners</h2>
        <p className="text-gray-500">Loading...</p>
      </div>
    );
  }

  const runners = data?.runners || [];
  const onlineCount = runners.filter((r: any) => r.status === 'online').length;

  return (
    <div className="bg-white shadow-sm rounded-lg border border-gray-200 p-6">
      <div className="flex items-center justify-between mb-4">
        <h2 className="text-lg font-semibold text-gray-900">Active Runners</h2>
        <div className="flex items-center space-x-2">
          <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-100 text-green-800">
            <span className="w-2 h-2 mr-1.5 rounded-full bg-green-400"></span>
            {onlineCount} Online
          </span>
          <span className="text-sm text-gray-500">
            {runners.length} Total
          </span>
        </div>
      </div>

      {runners.length === 0 ? (
        <p className="text-gray-500 text-sm">No runners registered</p>
      ) : (
        <div className="space-y-3">
          {runners.map((runner: any) => (
            <div
              key={runner.id}
              className={`flex items-center justify-between p-3 rounded-lg border ${
                runner.status === 'online'
                  ? 'bg-green-50 border-green-200'
                  : 'bg-gray-50 border-gray-200'
              }`}
            >
              <div className="flex-1">
                <div className="flex items-center space-x-2">
                  <span
                    className={`w-2 h-2 rounded-full ${
                      runner.status === 'online' ? 'bg-green-500' : 'bg-gray-400'
                    }`}
                  ></span>
                  <span className="text-sm font-mono text-gray-900">
                    {runner.id}
                  </span>
                </div>
                <p className="text-xs text-gray-500 mt-1 ml-4">
                  Hostname: {runner.hostname}
                </p>
              </div>

              <div className="flex items-center space-x-4 text-xs text-gray-600">
                <div className="text-right">
                  <p className="font-medium">Jobs</p>
                  <p>
                    {runner.jobs_completed}{' '}
                    <span className="text-gray-400">/ {runner.jobs_failed} failed</span>
                  </p>
                </div>
                <div className="text-right">
                  <p className="font-medium">Last heartbeat</p>
                  <p>
                    {runner.last_heartbeat
                      ? formatDistanceToNow(new Date(runner.last_heartbeat), {
                          addSuffix: true,
                        })
                      : '-'}
                  </p>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
