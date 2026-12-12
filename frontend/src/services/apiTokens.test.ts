import { describe, it, expect, vi, beforeEach } from 'vitest';
import { ApiTokenService, withoutSecret } from './apiTokens';
import type { CreatedApiToken } from '../types/apiToken';

// Standalone mock functions (not ApiClient methods) so assertions never
// reference unbound class methods.
const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
}));

vi.mock('../lib/api', () => ({ api: apiMock }));

describe('ApiTokenService', () => {
  let service: ApiTokenService;

  beforeEach(() => {
    service = new ApiTokenService();
    vi.clearAllMocks();
  });

  it('lists the current user tokens', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: [] });
    await service.listTokens();
    expect(apiMock.get).toHaveBeenCalledWith('/api-tokens');
  });

  it('reads the accepted expiration dates', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: undefined });
    await service.getExpirationBounds();
    expect(apiMock.get).toHaveBeenCalledWith('/api-tokens/expiration');
  });

  it('creates a token with name, scope and expiration date', async () => {
    vi.mocked(apiMock.post).mockResolvedValue({ data: undefined });
    const request = { name: 'ci', scope: 'read' as const, expires_on: '2027-01-01' };
    await service.createToken(request);
    expect(apiMock.post).toHaveBeenCalledWith('/api-tokens', request);
  });

  it('revokes one of the user tokens', async () => {
    vi.mocked(apiMock.delete).mockResolvedValue({ data: null });
    await service.revokeToken('token-1');
    expect(apiMock.delete).toHaveBeenCalledWith('/api-tokens/token-1');
  });

  it('uses the admin endpoints to list and revoke any token', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: [] });
    vi.mocked(apiMock.delete).mockResolvedValue({ data: null });
    await service.listAllTokens();
    await service.revokeAnyToken('token-2');
    expect(apiMock.get).toHaveBeenCalledWith('/api-tokens/admin');
    expect(apiMock.delete).toHaveBeenCalledWith('/api-tokens/admin/token-2');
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
