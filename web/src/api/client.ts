const API_BASE_URL = import.meta.env.VITE_API_URL || 'http://localhost:8080';

export interface Job {
  id: number;
  name: string;
  status: 'queued' | 'running' | 'success' | 'failure';
  runner_id?: string;
  created_at: string;
  started_at?: string;
  completed_at?: string;
  attempt: number;
  last_error?: string;
}

export interface JobLog {
  job_id: number;
  step: string;
  seq: number;
  timestamp: string;
  line: string;
  stream: 'stdout' | 'stderr';
}

export interface JobsResponse {
  jobs: Job[];
  total: number;
}

export class ApiClient {
  private baseURL: string;

  constructor(baseURL: string = API_BASE_URL) {
    this.baseURL = baseURL;
  }

  async getJobs(params?: {
    status?: string;
    limit?: number;
    offset?: number;
  }): Promise<JobsResponse> {
    const query = new URLSearchParams();
    if (params?.status) query.append('status', params.status);
    if (params?.limit) query.append('limit', params.limit.toString());
    if (params?.offset) query.append('offset', params.offset.toString());

    const response = await fetch(`${this.baseURL}/api/jobs?${query.toString()}`);
    if (!response.ok) {
      throw new Error(`Failed to fetch jobs: ${response.statusText}`);
    }
    return response.json();
  }

  async getJob(id: number): Promise<Job> {
    const response = await fetch(`${this.baseURL}/api/jobs/${id}`);
    if (!response.ok) {
      throw new Error(`Failed to fetch job: ${response.statusText}`);
    }
    return response.json();
  }

  async getJobLogs(id: number): Promise<JobLog[]> {
    const response = await fetch(`${this.baseURL}/api/jobs/${id}/logs`);
    if (!response.ok) {
      throw new Error(`Failed to fetch job logs: ${response.statusText}`);
    }
    const data = await response.json();
    return data.logs || [];
  }

  createLogStream(id: number): EventSource {
    return new EventSource(`${this.baseURL}/api/jobs/${id}/logs/stream`);
  }
}

export const apiClient = new ApiClient();
