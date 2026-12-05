import { useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';

interface Artifact {
  id: number;
  name: string;
  s3_key: string;
  size_bytes: number;
}

interface Job {
  id: number;
  name: string;
  status: string;
  phase?: string;
  planning_artifacts?: Artifact[];
}

interface ApprovalDialogProps {
  job: Job;
  onClose: () => void;
}

export default function ApprovalDialog({ job, onClose }: ApprovalDialogProps) {
  const [showRejectForm, setShowRejectForm] = useState(false);
  const [rejectReason, setRejectReason] = useState('');
  const queryClient = useQueryClient();

  const { data: artifacts } = useQuery({
    queryKey: ['job', job.id, 'artifacts'],
    queryFn: async () => {
      const response = await fetch(`/api/jobs/${job.id}/artifacts`);
      if (!response.ok) throw new Error('Failed to fetch artifacts');
      return response.json();
    },
  });

  const approveMutation = useMutation({
    mutationFn: async () => {
      const response = await fetch(`/api/jobs/${job.id}/approve`, {
        method: 'POST',
      });
      if (!response.ok) throw new Error('Failed to approve job');
      return response.json();
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['jobs'] });
      queryClient.invalidateQueries({ queryKey: ['workflow-runs'] });
      onClose();
    },
  });

  const rejectMutation = useMutation({
    mutationFn: async (reason: string) => {
      const response = await fetch(`/api/jobs/${job.id}/reject`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ reason }),
      });
      if (!response.ok) throw new Error('Failed to reject job');
      return response.json();
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['jobs'] });
      queryClient.invalidateQueries({ queryKey: ['workflow-runs'] });
      onClose();
    },
  });

  const handleApprove = () => {
    approveMutation.mutate();
  };

  const handleReject = () => {
    if (rejectReason.trim()) {
      rejectMutation.mutate(rejectReason);
    }
  };

  return (
    <div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center p-4 z-50">
      <div className="bg-white rounded-lg shadow-xl max-w-3xl w-full max-h-[90vh] overflow-y-auto">
        {/* Header */}
        <div className="border-b p-6">
          <h2 className="text-2xl font-semibold text-gray-900">
            🔔 Yêu cầu Phê duyệt
          </h2>
        </div>

        {/* Content */}
        <div className="p-6 space-y-6">
          <div>
            <h3 className="font-semibold text-lg mb-2">Job: {job.name}</h3>
            <div className="text-sm text-gray-600">
              <span className="inline-block mr-4">Phase: <span className="font-medium">{job.phase || 'N/A'}</span></span>
              <span className="inline-block">Status: <span className="font-medium">{job.status}</span></span>
            </div>
          </div>

          <div>
            <h4 className="font-medium mb-3 text-gray-900">Artifacts cần review:</h4>
            <div className="space-y-3">
              {artifacts?.artifacts?.map((artifact: Artifact) => (
                <ArtifactPreview key={artifact.id} artifact={artifact} />
              ))}
            </div>
          </div>

          {showRejectForm && (
            <div>
              <label className="block text-sm font-medium mb-2 text-gray-900">
                Lý do từ chối
              </label>
              <textarea
                value={rejectReason}
                onChange={(e) => setRejectReason(e.target.value)}
                className="w-full px-3 py-2 border border-gray-300 rounded-lg focus:outline-none focus:ring-2 focus:ring-red-500"
                rows={3}
                placeholder="Giải thích tại sao bạn từ chối..."
              />
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="border-t p-6 flex justify-end gap-3">
          <button
            onClick={onClose}
            className="px-4 py-2 text-gray-600 hover:text-gray-800 hover:bg-gray-100 rounded-lg transition-colors"
          >
            Hủy
          </button>

          {!showRejectForm ? (
            <>
              <button
                onClick={() => setShowRejectForm(true)}
                className="px-4 py-2 bg-red-600 text-white rounded-lg hover:bg-red-700 transition-colors"
              >
                Từ chối
              </button>
              <button
                onClick={handleApprove}
                disabled={approveMutation.isPending}
                className="px-6 py-2 bg-green-600 text-white rounded-lg hover:bg-green-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
              >
                {approveMutation.isPending ? 'Đang phê duyệt...' : '✓ Phê duyệt'}
              </button>
            </>
          ) : (
            <button
              onClick={handleReject}
              disabled={!rejectReason.trim() || rejectMutation.isPending}
              className="px-6 py-2 bg-red-600 text-white rounded-lg hover:bg-red-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
            >
              {rejectMutation.isPending ? 'Đang từ chối...' : 'Xác nhận Từ chối'}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

function ArtifactPreview({ artifact }: { artifact: Artifact }) {
  const [expanded, setExpanded] = useState(false);
  const [content, setContent] = useState<string | null>(null);

  const { data, isLoading } = useQuery({
    queryKey: ['artifact', artifact.id, 'content'],
    queryFn: async () => {
      const response = await fetch(`/api/artifacts/${artifact.id}/download`);
      if (!response.ok) throw new Error('Failed to download artifact');
      return response.text();
    },
    enabled: expanded && content === null,
  });

  if (data && content === null) {
    setContent(data);
  }

  const formatBytes = (bytes: number) => {
    if (bytes === 0) return '0 Bytes';
    const k = 1024;
    const sizes = ['Bytes', 'KB', 'MB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return Math.round(bytes / Math.pow(k, i) * 100) / 100 + ' ' + sizes[i];
  };

  return (
    <div className="border border-gray-200 rounded-lg overflow-hidden">
      <div
        className="flex items-center justify-between p-4 cursor-pointer hover:bg-gray-50 transition-colors"
        onClick={() => setExpanded(!expanded)}
      >
        <div className="flex items-center gap-3">
          <svg className="w-5 h-5 text-gray-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
          </svg>
          <div>
            <span className="font-medium text-gray-900">{artifact.name}</span>
            <span className="ml-3 text-sm text-gray-500">{formatBytes(artifact.size_bytes)}</span>
          </div>
        </div>

        <div className="flex items-center gap-3">
          <a
            href={`/api/artifacts/${artifact.id}/download`}
            download
            onClick={(e) => e.stopPropagation()}
            className="text-sm text-blue-600 hover:underline"
          >
            Tải xuống
          </a>
          <svg
            className={`w-5 h-5 text-gray-400 transition-transform ${expanded ? 'rotate-180' : ''}`}
            fill="none"
            stroke="currentColor"
            viewBox="0 0 24 24"
          >
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
          </svg>
        </div>
      </div>

      {expanded && (
        <div className="border-t border-gray-200 p-4 bg-gray-50">
          {isLoading ? (
            <div className="text-sm text-gray-500">Đang tải...</div>
          ) : content ? (
            <pre className="text-sm bg-white p-4 rounded border border-gray-200 overflow-x-auto max-h-96 overflow-y-auto">
              {content}
            </pre>
          ) : null}
        </div>
      )}
    </div>
  );
}
