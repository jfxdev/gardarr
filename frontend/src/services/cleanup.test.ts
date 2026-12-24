import { describe, it, expect, vi, beforeEach } from 'vitest';
import { CleanupService } from './cleanup';

// Standalone mock functions (not ApiClient methods) so assertions never
// reference unbound class methods.
const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
}));

vi.mock('../lib/api', () => ({ api: apiMock }));

describe('CleanupService', () => {
  let service: CleanupService;

  beforeEach(() => {
    service = new CleanupService();
    vi.clearAllMocks();
  });

  it('reads the configuration', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: undefined });
    await service.getConfig();
    expect(apiMock.get).toHaveBeenCalledWith('/cleanup');
  });

  it('simulates for every worker or for one', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: undefined });
    await service.simulate();
    expect(apiMock.get).toHaveBeenLastCalledWith('/cleanup/simulation');
    await service.simulate('w 1');
    expect(apiMock.get).toHaveBeenLastCalledWith('/cleanup/simulation?worker_id=w%201');
  });

  it('saves the protection tags', async () => {
    vi.mocked(apiMock.put).mockResolvedValue({ data: undefined });
    await service.saveSettings(['keep']);
    expect(apiMock.put).toHaveBeenCalledWith('/cleanup/settings', { protect_tags: ['keep'] });
  });

  it('sets and deletes the rule of a scope', async () => {
    vi.mocked(apiMock.put).mockResolvedValue({ data: undefined });
    vi.mocked(apiMock.delete).mockResolvedValue({ data: null });
    await service.setRule('default', { enabled: true });
    expect(apiMock.put).toHaveBeenCalledWith('/cleanup/rules/default', { enabled: true });
    await service.deleteRule('cat/1');
    expect(apiMock.delete).toHaveBeenCalledWith('/cleanup/rules/cat%2F1');
  });

  it('sets and deletes the disk guard of a worker', async () => {
    vi.mocked(apiMock.put).mockResolvedValue({ data: undefined });
    vi.mocked(apiMock.delete).mockResolvedValue({ data: null });
    await service.setDiskGuard('w1', { min_free_gb: 5, resume_free_gb: 10 });
    expect(apiMock.put).toHaveBeenCalledWith('/cleanup/disk-guards/w1', { min_free_gb: 5, resume_free_gb: 10 });
    await service.deleteDiskGuard('w1');
    expect(apiMock.delete).toHaveBeenCalledWith('/cleanup/disk-guards/w1');
  });
});

describe('CleanupService dead torrent detector', () => {
  let service: CleanupService;

  beforeEach(() => {
    service = new CleanupService();
    vi.clearAllMocks();
  });

  it('lists the issues of everyone, or of one worker and reason', async () => {
    vi.mocked(apiMock.get).mockResolvedValue({ data: undefined });
    await service.listIssues();
    expect(apiMock.get).toHaveBeenLastCalledWith('/cleanup/issues');
    await service.listIssues({ workerId: 'w 1', reason: 'stalled' });
    expect(apiMock.get).toHaveBeenLastCalledWith('/cleanup/issues?worker_id=w+1&reason=stalled');
  });

  it('sends only the settings that changed', async () => {
    vi.mocked(apiMock.put).mockResolvedValue({ data: undefined });
    await service.saveIssueSettings({ enabled: true, stalled_days: 5 });
    expect(apiMock.put).toHaveBeenCalledWith('/cleanup/issues/settings', { enabled: true, stalled_days: 5 });
  });
});
