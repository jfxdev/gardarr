import { describe, it, expect, vi, beforeEach } from 'vitest';
import { ApiTokenService, withoutSecret } from './apiTokens';
import { api } from '../lib/api';
import type { CreatedApiToken } from '../types/apiToken';

vi.mock('../lib/api', () => ({
  api: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}));

describe('ApiTokenService', () => {
  let service: ApiTokenService;

  beforeEach(() => {
    service = new ApiTokenService();
    vi.clearAllMocks();
  });

  it('lists the current user tokens', async () => {
    vi.mocked(api.get).mockResolvedValue({ data: [] });
    await service.listTokens();
    expect(api.get).toHaveBeenCalledWith('/api-tokens');
  });

  it('creates a token with name, scope and expiration date', async () => {
    vi.mocked(api.post).mockResolvedValue({ data: undefined });
    const request = { name: 'ci', scope: 'read' as const, expires_on: '2027-01-01' };
    await service.createToken(request);
    expect(api.post).toHaveBeenCalledWith('/api-tokens', request);
  });

  it('revokes one of the user tokens', async () => {
    vi.mocked(api.delete).mockResolvedValue({ data: null });
    await service.revokeToken('token-1');
    expect(api.delete).toHaveBeenCalledWith('/api-tokens/token-1');
  });

  it('uses the admin endpoints to list and revoke any token', async () => {
    vi.mocked(api.get).mockResolvedValue({ data: [] });
    vi.mocked(api.delete).mockResolvedValue({ data: null });
    await service.listAllTokens();
    await service.revokeAnyToken('token-2');
    expect(api.get).toHaveBeenCalledWith('/api-tokens/admin');
    expect(api.delete).toHaveBeenCalledWith('/api-tokens/admin/token-2');
  });
});

describe('withoutSecret', () => {
  it('drops the plaintext token', () => {
    const created: CreatedApiToken = {
      id: '1',
      name: 'ci',
      prefix: 'gdr_abcdefgh',
      scope: 'write',
      expires_at: '2027-01-02T00:00:00Z',
      expired: false,
      created_at: '2026-01-01T00:00:00Z',
      token: 'gdr_secret',
    };
    const metadata = withoutSecret(created);
    expect(metadata).not.toHaveProperty('token');
    expect(metadata.name).toBe('ci');
  });
});
