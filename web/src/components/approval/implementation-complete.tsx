interface Job {
  id: number;
  name: string;
  status: string;
  implementation_pr_url?: string;
}

interface ImplementationCompleteProps {
  job: Job;
}

export default function ImplementationComplete({ job }: ImplementationCompleteProps) {
  return (
    <div className="bg-green-50 border border-green-200 rounded-lg p-6">
      <h3 className="font-semibold text-green-900 mb-4 flex items-center gap-2">
        <svg className="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        Implementation Hoàn thành
      </h3>

      {job.implementation_pr_url && (
        <div className="mb-4">
          <p className="text-sm text-green-800 mb-2">Pull Request đã được tạo:</p>
          <a
            href={job.implementation_pr_url}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-2 text-blue-600 hover:underline"
          >
            <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14" />
            </svg>
            {job.implementation_pr_url}
          </a>
        </div>
      )}

      <div className="border-t border-green-200 pt-4 mt-4">
        <p className="text-sm text-green-800 mb-3">
          Claude đã hoàn thành implement code và tạo PR. Bạn có thể review và merge PR này.
        </p>

        <button
          onClick={() => window.location.reload()}
          className="px-4 py-2 bg-green-600 text-white rounded-lg hover:bg-green-700 transition-colors"
        >
          Bắt đầu Workflow mới
        </button>
      </div>
    </div>
  );
}
