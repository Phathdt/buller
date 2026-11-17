import { useEffect, useRef } from 'react';
import { JobLog } from '../api/client';

interface LogViewerProps {
  logs: JobLog[];
  autoScroll?: boolean;
}

export default function LogViewer({ logs, autoScroll = true }: LogViewerProps) {
  const bottomRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (autoScroll && bottomRef.current) {
      bottomRef.current.scrollIntoView({ behavior: 'smooth' });
    }
  }, [logs, autoScroll]);

  // Group logs by step
  const logsByStep = logs.reduce((acc, log) => {
    if (!acc[log.step]) {
      acc[log.step] = [];
    }
    acc[log.step].push(log);
    return acc;
  }, {} as Record<string, JobLog[]>);

  const steps = Object.keys(logsByStep).sort();

  if (logs.length === 0) {
    return (
      <div className="bg-gray-900 rounded-lg p-4 text-gray-400 text-sm font-mono">
        No logs available
      </div>
    );
  }

  return (
    <div className="bg-gray-900 rounded-lg overflow-hidden">
      <div className="max-h-[600px] overflow-y-auto p-4 space-y-4">
        {steps.map((step) => (
          <div key={step} className="space-y-1">
            <div className="text-blue-400 font-semibold text-sm mb-2 sticky top-0 bg-gray-900 py-1">
              {step}
            </div>
            {logsByStep[step].map((log) => {
              const timestamp = log.timestamp ? new Date(log.timestamp) : null;
              const timeStr = timestamp && !isNaN(timestamp.getTime())
                ? timestamp.toLocaleTimeString()
                : '';

              return (
                <div
                  key={`${log.step}-${log.seq}`}
                  className={`text-sm font-mono ${
                    log.stream === 'stderr' ? 'text-red-400' : 'text-gray-300'
                  }`}
                >
                  {timeStr && (
                    <span className="text-gray-500 mr-2">
                      {timeStr}
                    </span>
                  )}
                  <span>{log.line}</span>
                </div>
              );
            })}
          </div>
        ))}
        <div ref={bottomRef} />
      </div>
    </div>
  );
}
