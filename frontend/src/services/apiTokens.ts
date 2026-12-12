import { api } from '../lib/api';
import type { ApiResponse } from '../lib/api';
import type { ApiToken, ApiTokenExpirationBounds, CreateApiTokenRequest, CreatedApiToken } from '../types/apiToken';

/**
 * Service for communication with the API v1/api-tokens from the backend
 */
export class ApiTokenService {
  private readonly baseEndpoint = '/api-tokens';

  /**
   * Lists the current user's active API tokens
   */
  async listTokens(): Promise<ApiResponse<ApiToken[]>> {
    return api.get<ApiToken[]>(this.baseEndpoint);
  }

  /**
   * Returns the accepted expiration dates, computed in the application timezone
   */
  async getExpirationBounds(): Promise<ApiResponse<ApiTokenExpirationBounds>> {
    return api.get<ApiTokenExpirationBounds>(`${this.baseEndpoint}/expiration`);
  }

  /**
   * Creates a token; the plaintext value is only returned by this call
   */
  async createToken(data: CreateApiTokenRequest): Promise<ApiResponse<CreatedApiToken>> {
    return api.post<CreatedApiToken>(this.baseEndpoint, data);
  }

  /**
   * Revokes one of the current user's tokens
   */
  async revokeToken(tokenId: string): Promise<ApiResponse<null>> {
    return api.delete<null>(`${this.baseEndpoint}/${tokenId}`);
  }

  /**
   * Lists every active token of every user (admin only)
   */
  async listAllTokens(): Promise<ApiResponse<ApiToken[]>> {
    return api.get<ApiToken[]>(`${this.baseEndpoint}/admin`);
  }

  /**
   * Revokes any user's token (admin only)
   */
  async revokeAnyToken(tokenId: string): Promise<ApiResponse<null>> {
    return api.delete<null>(`${this.baseEndpoint}/admin/${tokenId}`);
  }
}

export const apiTokenService = new ApiTokenService();

/**
 * Drops the plaintext value so it is not kept around after it has been shown
 */
export function withoutSecret(created: CreatedApiToken): ApiToken {
  const metadata: ApiToken & { token?: string } = { ...created };
  delete metadata.token;
  return metadata;
}
