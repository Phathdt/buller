import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { AI_WORKFLOW_YAML } from '../lib/constants';
import ChatInterface from '../components/approval/chat-interface';
import ApprovalDialog from '../components/approval/approval-dialog';
import LiveLogs from '../components/approval/live-logs';
import ImplementationComplete from '../components/approval/implementation-complete';

interface Job {
  id: number;
  name: string;
  status: string;
  phase?: string;
  implementation_pr_url?: string;
}

interface WorkflowRun {
  id: number;
  status: string;
  jobs?: Job[];
}

export default function AIWorkflowPage() {
  const [workflowRunId, setWorkflowRunId] = useState<number | null>(null);
  const [showApprovalDialog, setShowApprovalDialog] = useState(false);

  const startWorkflow = useMutation({
    mutationFn: async () => {
      const response = await fetch('/api/runs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name: 'AI Feature Development',
          workflow_yaml: AI_WORKFLOW_YAML,
        }),
      });
      if (!response.ok) throw new Error('Failed to start workflow');
      return response.json();
    },
    onSuccess: (data) => {
      setWorkflowRunId(data.run_id);
    },
  });

  const { data: workflowRun } = useQuery<{ data: WorkflowRun }>({
    queryKey: ['workflow-run', workflowRunId],
    queryFn: async () => {
      const response = await fetch(`/api/runs/${workflowRunId}`);
      if (!response.ok) throw new Error('Failed to fetch workflow run');
      return response.json();
    },
    enabled: !!workflowRunId,
    refetchInterval: 2000, // Poll mỗi 2s
  });

  const planningJob = workflowRun?.data?.jobs?.find((j) => j.name === 'planning');
  const implementJob = workflowRun?.data?.jobs?.find((j) => j.name === 'implementation');

  // Chưa start workflow
  if (!workflowRunId) {
    return (
      <div className="container mx-auto p-6 max-w-4xl">
        <div className="text-center py-12">
          <h1 className="text-3xl font-bold text-gray-900 mb-4">
            AI Feature Development
          </h1>
          <p className="text-xl text-gray-600 mb-2">
            Workflow tự động với Claude AI
          </p>
          <p className="text-gray-500 mb-8">
            Claude sẽ giúp bạn lên kế hoạch, thiết kế và implement features
          </p>

          <div className="bg-blue-50 border border-blue-200 rounded-lg p-6 mb-8 text-left max-w-2xl mx-auto">
            <h3 className="font-semibold text-blue-900 mb-3">Quy trình:</h3>
            <ol className="space-y-2 text-sm text-blue-800">
              <li className="flex items-start gap-2">
                <span className="font-bold">1.</span>
                <span><strong>Planning Phase:</strong> Chat với Claude để tạo PRD, ADR, Implementation Plan</span>
              </li>
              <li className="flex items-start gap-2">
                <span className="font-bold">2.</span>
                <span><strong>Human Approval:</strong> Review và phê duyệt các documents</span>
              </li>
              <li className="flex items-start gap-2">
                <span className="font-bold">3.</span>
                <span><strong>Implementation:</strong> Claude tự động implement code và tạo PR</span>
              </li>
            </ol>
          </div>

          <button
            onClick={() => startWorkflow.mutate()}
            disabled={startWorkflow.isPending}
            className="px-8 py-4 bg-blue-600 text-white rounded-lg text-lg font-semibold hover:bg-blue-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors shadow-lg hover:shadow-xl"
          >
            {startWorkflow.isPending ? (
              <span className="flex items-center gap-2">
                <div className="animate-spin h-5 w-5 border-2 border-white border-t-transparent rounded-full"></div>
                Đang khởi động...
              </span>
            ) : (
              <span className="flex items-center gap-2">
                🤖 Bắt đầu AI Workflow
              </span>
            )}
          </button>

          {startWorkflow.isError && (
            <div className="mt-4 text-red-600 text-sm">
              Lỗi: Không thể khởi động workflow. Vui lòng thử lại.
            </div>
          )}
        </div>
      </div>
    );
  }

  // Workflow đang chạy
  return (
    <div className="container mx-auto p-6 max-w-5xl">
      <div className="mb-6">
        <h1 className="text-2xl font-bold text-gray-900 mb-2">
          AI Feature Development
        </h1>
        <p className="text-gray-600">
          Workflow Run #{workflowRunId} • Status: {workflowRun?.data?.status || 'loading'}
        </p>
      </div>

      <div className="space-y-6">
        {/* Planning Phase */}
        <PhaseCard
          title="Phase 1: Planning (Interactive)"
          status={planningJob?.status}
        >
          {planningJob?.status === 'running' && (
            <div>
              <div className="mb-4 p-4 bg-blue-50 border border-blue-200 rounded-lg">
                <p className="text-sm text-blue-800">
                  💬 Chat với Claude để lên kế hoạch feature. Claude sẽ hỏi về requirements và tạo các documents cần thiết.
                </p>
              </div>
              <ChatInterface jobId={planningJob.id} status={planningJob.status} />
            </div>
          )}

          {planningJob?.status === 'waiting_approval' && (
            <div className="bg-yellow-50 border border-yellow-200 rounded-lg p-6">
              <div className="flex items-start justify-between">
                <div>
                  <h3 className="font-semibold text-yellow-900 mb-2 flex items-center gap-2">
                    🔔 Yêu cầu Phê duyệt
                  </h3>
                  <p className="text-yellow-800 mb-4">
                    Planning phase hoàn thành. Vui lòng review artifacts trước khi implementation.
                  </p>
                  <p className="text-sm text-yellow-700">
                    Artifacts: PRD.md, ADR.md, IMPLEMENTATION_PLAN.md
                  </p>
                </div>

                <button
                  onClick={() => setShowApprovalDialog(true)}
                  className="px-6 py-3 bg-yellow-600 text-white rounded-lg hover:bg-yellow-700 transition-colors"
                >
                  Review & Phê duyệt
                </button>
              </div>
            </div>
          )}

          {planningJob?.status === 'success' && (
            <div className="text-green-600 flex items-center gap-2">
              <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M5 13l4 4L19 7" />
              </svg>
              Planning hoàn thành
            </div>
          )}

          {planningJob?.status === 'failed' && (
            <div className="text-red-600 flex items-center gap-2">
              <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
              </svg>
              Planning thất bại
            </div>
          )}
        </PhaseCard>

        {/* Implementation Phase */}
        {implementJob && (
          <PhaseCard
            title="Phase 2: Implementation (Autonomous)"
            status={implementJob.status}
          >
            {implementJob.status === 'running' && (
              <div>
                <div className="mb-4 p-4 bg-purple-50 border border-purple-200 rounded-lg">
                  <p className="text-sm text-purple-800">
                    ⚙️ Claude đang tự động implement code dựa trên planning documents...
                  </p>
                </div>
                <LiveLogs jobId={implementJob.id} />
              </div>
            )}

            {implementJob.status === 'success' && (
              <ImplementationComplete job={implementJob} />
            )}

            {implementJob.status === 'failed' && (
              <div className="text-red-600 flex items-center gap-2">
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                </svg>
                Implementation thất bại
              </div>
            )}
          </PhaseCard>
        )}
      </div>

      {/* Approval Dialog */}
      {showApprovalDialog && planningJob && (
        <ApprovalDialog
          job={planningJob}
          onClose={() => setShowApprovalDialog(false)}
        />
      )}
    </div>
  );
}

interface PhaseCardProps {
  title: string;
  status?: string;
  children: React.ReactNode;
}

function PhaseCard({ title, status, children }: PhaseCardProps) {
  const getStatusColor = (status?: string) => {
    switch (status) {
      case 'running':
        return 'border-blue-200 bg-blue-50';
      case 'waiting_approval':
        return 'border-yellow-200 bg-yellow-50';
      case 'success':
        return 'border-green-200 bg-green-50';
      case 'failed':
        return 'border-red-200 bg-red-50';
      default:
        return 'border-gray-200 bg-gray-50';
    }
  };

  const getStatusBadge = (status?: string) => {
    switch (status) {
      case 'running':
        return (
          <span className="inline-flex items-center gap-1 px-3 py-1 rounded-full text-xs font-medium bg-blue-100 text-blue-800">
            <span className="animate-spin h-3 w-3 border-2 border-blue-600 border-t-transparent rounded-full"></span>
            Đang chạy
          </span>
        );
      case 'waiting_approval':
        return (
          <span className="inline-flex items-center gap-1 px-3 py-1 rounded-full text-xs font-medium bg-yellow-100 text-yellow-800">
            ⏸️ Chờ phê duyệt
          </span>
        );
      case 'success':
        return (
          <span className="inline-flex items-center gap-1 px-3 py-1 rounded-full text-xs font-medium bg-green-100 text-green-800">
            ✓ Hoàn thành
          </span>
        );
      case 'failed':
        return (
          <span className="inline-flex items-center gap-1 px-3 py-1 rounded-full text-xs font-medium bg-red-100 text-red-800">
            ✗ Thất bại
          </span>
        );
      case 'pending':
        return (
          <span className="inline-flex items-center gap-1 px-3 py-1 rounded-full text-xs font-medium bg-gray-100 text-gray-800">
            ⏳ Chờ
          </span>
        );
      default:
        return null;
    }
  };

  return (
    <div className={`border-2 rounded-lg overflow-hidden ${getStatusColor(status)}`}>
      <div className="border-b bg-white px-6 py-4 flex items-center justify-between">
        <h2 className="text-lg font-semibold text-gray-900">{title}</h2>
        {getStatusBadge(status)}
      </div>
      <div className="p-6 bg-white">{children}</div>
    </div>
  );
}
