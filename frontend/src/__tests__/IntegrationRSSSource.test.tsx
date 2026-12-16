import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import IntegrationRSSSourcePage from '@/IntegrationRSSSource'

const service = vi.hoisted(() => ({
  list: vi.fn(), create: vi.fn(), update: vi.fn(), remove: vi.fn(), test: vi.fn(), feeds: vi.fn(),
  rules: vi.fn(), createRule: vi.fn(), updateRule: vi.fn(), removeRule: vi.fn(), grabs: vi.fn(), grab: vi.fn(),
}))
const { navigate, toast, listWorkers, listCategories } = vi.hoisted(() => ({
  navigate: vi.fn(), toast: { error: vi.fn(), success: vi.fn(), message: vi.fn() }, listWorkers: vi.fn(), listCategories: vi.fn(),
}))

vi.mock('@/services/rssSources', () => ({ rssSourceService: service }))
vi.mock('@/services/workers', () => ({ workerService: { listWorkers } }))
vi.mock('@/services/categories', () => ({ categoryService: { listCategories } }))
vi.mock('react-router', () => ({ useNavigate: () => navigate }))
vi.mock('sonner', () => ({ toast }))

const source = {
  id: 'src-1', name: 'Home reader', kind: 'greader', base_url: 'https://reader.example/api/greader.php', username: 'alice',
  secret_configured: true, trigger: 'user/-/label/gardarr', poll_interval_seconds: 300, enabled: true,
  last_polled_at: null, last_error: '', created_at: '', updated_at: '',
}
const grab = {
  id: 'g1', source_id: 'src-1', item_id: 'item-1', feed_id: 'feed/1', title: 'Some release', magnet_uri: '', worker_id: null,
  status: 'no_rule', error: '', trigger: 'poll', created_at: '2026-01-01T00:00:00Z',
}

describe('IntegrationRSSSourcePage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    service.list.mockResolvedValue({ data: [] })
    service.create.mockResolvedValue({ data: source })
    service.update.mockResolvedValue({ data: source })
    service.remove.mockResolvedValue({ data: null })
    service.test.mockResolvedValue({ data: { success: true } })
    service.rules.mockResolvedValue({ data: [{ id: 'r1', source_id: 'src-1', feed_id: 'feed/1', feed_title: 'Releases', worker_id: 'w1', category: 'Games', tags: ['rss'], enabled: true }] })
    service.grabs.mockResolvedValue({ data: { items: [grab], total: 1 } })
    service.grab.mockResolvedValue({ data: { status: 'sent', grab: { ...grab, status: 'sent' } } })
    listWorkers.mockResolvedValue({ data: [{ uuid: 'w1', name: 'Seedbox' }] })
    listCategories.mockResolvedValue({ data: [] })
    vi.stubGlobal('confirm', vi.fn(() => true))
  })

  it('creates a source with the default label trigger', async () => {
    render(<IntegrationRSSSourcePage />)
    expect(await screen.findByText('No RSS sources configured yet.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Add source' }))
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Home reader' } })
    fireEvent.change(screen.getByLabelText('API URL'), { target: { value: 'https://reader.example/api/greader.php' } })
    fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'alice' } })
    fireEvent.change(screen.getByLabelText('API password'), { target: { value: 'secret' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => {
      expect(service.create).toHaveBeenCalledWith(expect.objectContaining({
        name: 'Home reader', kind: 'greader', secret: 'secret', trigger: 'user/-/label/gardarr', poll_interval_seconds: 300,
      }))
    })
    expect(toast.success).toHaveBeenCalledWith('RSS source saved.')
  })

  it('edits without resending the stored password, tests and removes', async () => {
    service.list.mockResolvedValue({ data: [source] })
    render(<IntegrationRSSSourcePage />)
    expect(await screen.findByText('Home reader')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Test' }))
    await waitFor(() => { expect(service.test).toHaveBeenCalledWith('src-1') })
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    expect(screen.getByPlaceholderText('Leave blank to keep')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => { expect(service.update).toHaveBeenCalled() })
    expect(service.update.mock.calls[0][1]).not.toHaveProperty('secret')
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => { expect(service.remove).toHaveBeenCalledWith('src-1') })
  })

  it('shows rules and history and retries an item without rule', async () => {
    service.list.mockResolvedValue({ data: [source] })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    expect(await screen.findByText('Releases')).toBeInTheDocument()
    expect(await screen.findByText('Seedbox · Games · rss')).toBeInTheDocument()
    expect(screen.getByText('Some release')).toBeInTheDocument()
    expect(screen.getByText('no_rule')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => { expect(service.grab).toHaveBeenCalledWith('src-1', 'item-1') })
    expect(toast.message).toHaveBeenCalledWith('sent')
  })
})
