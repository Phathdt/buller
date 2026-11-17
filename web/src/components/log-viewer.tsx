import { useEffect, useRef, useState } from 'react';
import type { ModelsJobLog } from '../api/generated/models';

interface LogViewerProps {
  logs: ModelsJobLog[];
  autoScroll?: boolean;
}

interface StepGroup {
  name: string;
  logs: ModelsJobLog[];
  logCount: number;
}

export default function LogViewer({ logs, autoScroll = true }: LogViewerProps) {
  const bottomRef = useRef<HTMLDivElement>(null);
  const [collapsedSteps, setCollapsedSteps] = useState<Set<string>>(new Set());

  useEffect(() => {
    if (autoScroll && bottomRef.current) {
      bottomRef.current.scrollIntoView({ behavior: 'smooth' });
    }
  }, [logs, autoScroll]);

  // Group logs by step
  const stepGroups: StepGroup[] = Object.entries(
    logs.reduce((acc, log) => {
      const step = log.step || 'unknown';
      if (!acc[step]) {
        acc[step] = [];
      }
      acc[step].push(log);
      return acc;
    }, {} as Record<string, ModelsJobLog[]>)
  ).map(([name, logs]) => ({
    name,
    logs,
    logCount: logs.length,
  }));

  const toggleStep = (stepName: string) => {
    setCollapsedSteps((prev) => {
      const next = new Set(prev);
      if (next.has(stepName)) {
        next.delete(stepName);
      } else {
        next.add(stepName);
      }
      return next;
    });
  };

  if (logs.length === 0) {
    return (
      <div className="bg-gray-900 rounded-lg p-4 text-gray-400 text-sm font-mono">
        No logs available
      </div>
    );
  }

  return (
    <div className="bg-gray-900 rounded-lg overflow-hidden">
      <div className="max-h-[600px] overflow-y-auto">
        {stepGroups.map((step) => {
          const isCollapsed = collapsedSteps.has(step.name);

          return (
            <div key={step.name} className="border-b border-gray-800 last:border-b-0">
              {/* Step Header - Collapsible */}
              <button
                onClick={() => toggleStep(step.name)}
                className="w-full px-4 py-3 flex items-center gap-3 hover:bg-gray-800 transition-colors text-left"
              >
                {/* Chevron Icon */}
                <svg
                  className={`w-4 h-4 text-gray-400 transition-transform ${
                    isCollapsed ? '' : 'rotate-90'
                  }`}
                  fill="none"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeWidth="2"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path d="M9 5l7 7-7 7" />
                </svg>

                {/* Step Name */}
                <span className="text-blue-400 font-semibold text-sm flex-1">
                  {step.name}
                </span>

                {/* Log Count Badge */}
                <span className="text-gray-500 text-xs bg-gray-800 px-2 py-1 rounded">
                  {step.logCount} {step.logCount === 1 ? 'line' : 'lines'}
                </span>
              </button>

              {/* Step Logs - Collapsible Content */}
              {!isCollapsed && (
                <div className="px-4 py-2 bg-gray-950 space-y-1">
                  {step.logs.map((log) => {
                    const timestamp = log.timestamp ? new Date(log.timestamp) : null;
                    const timeStr =
                      timestamp && !isNaN(timestamp.getTime())
                        ? timestamp.toLocaleTimeString()
                        : '';

                    return (
                      <div
                        key={`${log.step}-${log.seq}`}
                        className={`text-sm font-mono pl-7 ${
                          log.stream === 'stderr' ? 'text-red-400' : 'text-gray-300'
                        }`}
                      >
                        {timeStr && (
                          <span className="text-gray-600 mr-2">{timeStr}</span>
                        )}
                        <span>{log.line}</span>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })}
        <div ref={bottomRef} />
      </div>
    </div>
  );
}
