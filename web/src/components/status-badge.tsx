interface StatusBadgeProps {
  status: 'queued' | 'running' | 'success' | 'failure';
}

export default function StatusBadge({ status }: StatusBadgeProps) {
  const styles = {
    queued: 'bg-yellow-100 text-yellow-800 border-yellow-300',
    running: 'bg-blue-100 text-blue-800 border-blue-300 animate-pulse-slow',
    success: 'bg-green-100 text-green-800 border-green-300',
    failure: 'bg-red-100 text-red-800 border-red-300',
  };

  return (
    <span
      className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium border ${styles[status]}`}
    >
      {status}
    </span>
  );
}
