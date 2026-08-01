import { api } from './client'
import type { JobStatus, VersionInfo } from '@/types/ops'

export const opsApi = {
  jobs: () => api.get<JobStatus[]>('/jobs'),
  runJob: (name: string) => api.post<{ job: string; status: string }>(`/jobs/${name}/run`),
  version: () => api.get<VersionInfo>('/version'),
}
