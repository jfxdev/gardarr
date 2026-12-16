import { api, type ApiResponse } from '@/lib/api';
import type {
  RSSCandidate, RSSSource, RSSSourceFeed, RSSSourceGrab, RSSSourceGrabResult, RSSSourceInput, RSSSourceRule, RSSSourceRuleInput,
} from '@/types/rssSource';

const base = '/rss-sources';

class RSSSourceService {
  list(): Promise<ApiResponse<RSSSource[]>> { return api.get(base); }
  create(input: RSSSourceInput): Promise<ApiResponse<RSSSource>> { return api.post(base, input); }
  update(id: string, input: RSSSourceInput): Promise<ApiResponse<RSSSource>> { return api.patch(`${base}/${id}`, input); }
  remove(id: string): Promise<ApiResponse<null>> { return api.delete(`${base}/${id}`); }
  test(id: string): Promise<ApiResponse<{ success: boolean; error?: string }>> { return api.post(`${base}/${id}/test`); }
  feeds(id: string): Promise<ApiResponse<RSSSourceFeed[]>> { return api.get(`${base}/${id}/feeds`); }
  rules(id: string): Promise<ApiResponse<RSSSourceRule[]>> { return api.get(`${base}/${id}/rules`); }
  createRule(id: string, input: RSSSourceRuleInput): Promise<ApiResponse<RSSSourceRule>> { return api.post(`${base}/${id}/rules`, input); }
  updateRule(id: string, ruleId: string, input: RSSSourceRuleInput): Promise<ApiResponse<RSSSourceRule>> { return api.patch(`${base}/${id}/rules/${ruleId}`, input); }
  removeRule(id: string, ruleId: string): Promise<ApiResponse<null>> { return api.delete(`${base}/${id}/rules/${ruleId}`); }
  grabs(id: string, limit = 50, offset = 0): Promise<ApiResponse<{ items: RSSSourceGrab[]; total: number }>> { return api.get(`${base}/${id}/grabs?limit=${limit}&offset=${offset}`); }
  grab(id: string, itemId: string, infoHash?: string): Promise<ApiResponse<RSSSourceGrabResult>> {
    return api.post(`${base}/${id}/grab`, infoHash ? { item_id: itemId, info_hash: infoHash } : { item_id: itemId });
  }
  candidates(id: string, itemId: string): Promise<ApiResponse<RSSCandidate[]>> { return api.get(`${base}/${id}/items/${encodeURIComponent(itemId)}/candidates`); }
}
export const rssSourceService = new RSSSourceService();
