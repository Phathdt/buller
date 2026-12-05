import { useQuery } from '@tanstack/react-query';

interface LogViewerProps {
  jobId: number;
}

interface JobLog {
  id: number;
  job_id: number;
  line: string;
  created_at: string;
}

export default function LiveLogs({ jobId }: LogViewerProps) {
  const { data: logs } = useQuery({
    queryKey: ['job', jobId, 'logs'],
    queryFn: async () => {
      const response = await fetch(`/api/jobs/${jobId}/logs`);
      if (!response.ok) throw new Error('Failed to fetch logs');
      return response.json();
    },
    refetchInterval: 2000, // Poll mỗi 2s
  });

  return (
    <div className="bg-gray-900 text-gray-100 rounded-lg p-4 font-mono text-sm h-96 overflow-y-auto">
      {logs?.logs?.map((log: JobLog, idx: number) => (
        <div key={idx} className="whitespace-pre-wrap break-words">
          {log.line}
        </div>
      ))}

      {/* Cursor nhấp nháy */}
      <div className="inline-block animate-pulse mt-1">▊</div>
    </div>
  );
}
