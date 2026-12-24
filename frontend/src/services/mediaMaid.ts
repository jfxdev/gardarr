import { api, type ApiResponse } from '@/lib/api';
import type { MediaMaidSettings, MediaMaidSettingsInput } from '@/types/mediaMaid';

class MediaMaidService {
  get(): Promise<ApiResponse<MediaMaidSettings>> { return api.get('/integrations/media-maid'); }
  update(input: MediaMaidSettingsInput): Promise<ApiResponse<MediaMaidSettings>> { return api.put('/integrations/media-maid', input); }
  test(): Promise<ApiResponse<{ success: boolean }>> { return api.post('/integrations/media-maid/test'); }
}
export const mediaMaidService = new MediaMaidService();
