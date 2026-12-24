import { api } from "../lib/api";
import type { ApiResponse } from "../lib/api";
import type {
  ReinforceRequest,
  ResolveTrackerRequest,
  TrackerBatchResult,
  TrackerHealthReport,
  TrackerSettings,
  TrackerSettingsPatch,
} from "../types/tracker";

/**
 * Service for the API v1/trackers: tracker health across workers, public
 * tracker reinforcement and dead tracker resolution
 */
export class TrackerService {
  private readonly baseEndpoint = "/trackers";

  /** Reads the tracker health report; refresh scans every torrent again. */
  async getHealth(refresh = false): Promise<ApiResponse<TrackerHealthReport>> {
    const query = refresh ? "?refresh=true" : "";
    return api.get<TrackerHealthReport>(`${this.baseEndpoint}/health${query}`);
  }

  /** Adds the public list's trackers to public torrents (dry_run previews). */
  async reinforce(request: ReinforceRequest): Promise<ApiResponse<TrackerBatchResult>> {
    return api.post<TrackerBatchResult>(`${this.baseEndpoint}/reinforce`, request);
  }

  /** Removes or replaces a dead tracker host on public torrents. */
  async resolve(request: ResolveTrackerRequest): Promise<ApiResponse<TrackerBatchResult>> {
    return api.post<TrackerBatchResult>(`${this.baseEndpoint}/resolve`, request);
  }

  async getSettings(): Promise<ApiResponse<TrackerSettings>> {
    return api.get<TrackerSettings>(`${this.baseEndpoint}/settings`);
  }

  async updateSettings(patch: TrackerSettingsPatch): Promise<ApiResponse<TrackerSettings>> {
    return api.patch<TrackerSettings>(`${this.baseEndpoint}/settings`, patch);
  }
}

export const trackerService = new TrackerService();
