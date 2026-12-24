import { api } from '../lib/api';
import type { ApiResponse } from '../lib/api';
import type {
  CleanupConfig,
  CleanupDiskGuard,
  CleanupDiskGuardPatch,
  CleanupPlan,
  CleanupRule,
  CleanupRulePatch,
  CleanupSettings,
  IssueSettings,
  IssueSettingsPatch,
  TorrentIssueList,
} from '../types/cleanup';

/**
 * Service for communication with the API v1/cleanup from the backend
 */
export class CleanupService {
  private readonly baseEndpoint = '/cleanup';

  /** Settings, share goals and disk guards */
  async getConfig(): Promise<ApiResponse<CleanupConfig>> {
    return api.get<CleanupConfig>(this.baseEndpoint);
  }

  /** What the next round would do, without doing it */
  async simulate(workerId?: string): Promise<ApiResponse<CleanupPlan>> {
    const query = workerId ? `?worker_id=${encodeURIComponent(workerId)}` : '';
    return api.get<CleanupPlan>(`${this.baseEndpoint}/simulation${query}`);
  }

  /** Confirmed dead torrents, optionally of one worker or one reason */
  async listIssues(filter: { workerId?: string; reason?: string } = {}): Promise<ApiResponse<TorrentIssueList>> {
    const params = new URLSearchParams();
    if (filter.workerId) params.set('worker_id', filter.workerId);
    if (filter.reason) params.set('reason', filter.reason);
    const query = params.toString();
    return api.get<TorrentIssueList>(`${this.baseEndpoint}/issues${query ? `?${query}` : ''}`);
  }

  /** Changes the dead torrent detector; only the fields of the patch change */
  async saveIssueSettings(patch: IssueSettingsPatch): Promise<ApiResponse<IssueSettings>> {
    return api.put<IssueSettings>(`${this.baseEndpoint}/issues/settings`, patch);
  }

  async saveSettings(protectTags: string[]): Promise<ApiResponse<CleanupSettings>> {
    return api.put<CleanupSettings>(`${this.baseEndpoint}/settings`, { protect_tags: protectTags });
  }

  /** Creates or changes the rule of a scope ("default" or a category ID) */
  async setRule(scope: string, patch: CleanupRulePatch): Promise<ApiResponse<CleanupRule>> {
    return api.put<CleanupRule>(`${this.baseEndpoint}/rules/${encodeURIComponent(scope)}`, patch);
  }

  async deleteRule(scope: string): Promise<ApiResponse<null>> {
    return api.delete<null>(`${this.baseEndpoint}/rules/${encodeURIComponent(scope)}`);
  }

  async setDiskGuard(workerId: string, patch: CleanupDiskGuardPatch): Promise<ApiResponse<CleanupDiskGuard>> {
    return api.put<CleanupDiskGuard>(`${this.baseEndpoint}/disk-guards/${encodeURIComponent(workerId)}`, patch);
  }

  async deleteDiskGuard(workerId: string): Promise<ApiResponse<null>> {
    return api.delete<null>(`${this.baseEndpoint}/disk-guards/${encodeURIComponent(workerId)}`);
  }
}

// Default service instance
export const cleanupService = new CleanupService();
