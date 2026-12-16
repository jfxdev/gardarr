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

// A stable t (react-i18next's real hook is stable too) that returns the
// default text with its {{values}} filled in.
function translate(key: string, fallback?: string, values?: Record<string, unknown>) {
  const text = typeof fallback === 'string' ? fallback : key
  return text.replace(/\{\{(\w+)\}\}/g, (_match, name: string) => String(values?.[name] ?? ''))
}

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: translate }) }))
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
  selector: 'auto', info_hash: '', label: '', candidates: [],
}
const choiceGrab = {
  ...grab, id: 'g2', item_id: 'item-2', title: 'Movie 2024', status: 'needs_choice',
  candidates: [
    { info_hash: 'aaa', label: '720p WEB', resolution: '720p' },
    { info_hash: 'bbb', label: '', resolution: '2160p', codec: 'x265' },
  ],
}

describe('IntegrationRSSSourcePage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    service.list.mockResolvedValue({ data: [] })
    service.create.mockResolvedValue({ data: source })
    service.update.mockResolvedValue({ data: source })
    service.remove.mockResolvedValue({ data: null })
    service.test.mockResolvedValue({ data: { success: true } })
    service.rules.mockResolvedValue({ data: [{ id: 'r1', source_id: 'src-1', feed_id: 'feed/1', feed_title: 'Releases', worker_id: 'w1', category: 'Games', tags: ['rss'], quality_profiles: ['2160p', '1080p'], exclude_terms: ['cam'], choice_mode: 'ask', enabled: true }] })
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
    await waitFor(() => { expect(service.grab).toHaveBeenCalledWith('src-1', 'item-1', undefined) })
    expect(toast.message).toHaveBeenCalledWith('sent')
  })

  it('downloads the quality picked for an item waiting for a choice', async () => {
    service.list.mockResolvedValue({ data: [source] })
    service.grabs.mockResolvedValue({ data: { items: [choiceGrab], total: 1 } })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    expect(await screen.findByText('2160p → 1080p · asks for a quality')).toBeInTheDocument()
    expect(screen.getByText('720p WEB')).toBeInTheDocument()
    expect(screen.getByText('2160p x265')).toBeInTheDocument()
    fireEvent.click(screen.getAllByRole('button', { name: 'Download' })[1])
    await waitFor(() => { expect(service.grab).toHaveBeenCalledWith('src-1', 'item-2', 'bbb') })
  })

  it('saves quality profiles, exclusions and the ask mode of a rule', async () => {
    service.list.mockResolvedValue({ data: [source] })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    await screen.findByText('Releases')
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[1])
    const profiles = screen.getByLabelText('Preferred qualities, best first')
    expect(profiles).toHaveValue('2160p\n1080p')
    fireEvent.change(profiles, { target: { value: '2160p hevc\n\n1080p\n' } })
    fireEvent.change(screen.getByLabelText('Never download (comma-separated)'), { target: { value: 'cam, ts' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => {
      expect(service.updateRule).toHaveBeenCalledWith('src-1', 'r1', expect.objectContaining({
        quality_profiles: ['2160p hevc', '1080p'], exclude_terms: ['cam', 'ts'], choice_mode: 'ask',
      }))
    })
  })

  it('names the enabled switches for assistive technology', async () => {
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('No RSS sources configured yet.')
    fireEvent.click(screen.getByRole('button', { name: 'Add source' }))
    expect(screen.getByRole('switch', { name: 'Enabled' })).toBeChecked()
  })

  it('reports a failed load and keeps the history shown', async () => {
    service.list.mockResolvedValue({ data: [source] })
    service.rules.mockResolvedValue({ error: 'Rules unavailable' })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    expect(await screen.findByText('Some release')).toBeInTheDocument()
    await waitFor(() => { expect(toast.error).toHaveBeenCalledWith('Rules unavailable') })
  })

  it('loads older history items on demand', async () => {
    service.list.mockResolvedValue({ data: [source] })
    service.grabs
      .mockResolvedValueOnce({ data: { items: [grab], total: 2 } })
      .mockResolvedValueOnce({ data: { items: [{ ...grab, id: 'g3', item_id: 'item-3', title: 'Older release' }], total: 2 } })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Load more (1 of 2)' }))
    expect(await screen.findByText('Older release')).toBeInTheDocument()
    expect(service.grabs).toHaveBeenLastCalledWith('src-1', 50, 1)
    expect(screen.queryByRole('button', { name: /Load more/ })).not.toBeInTheDocument()
  })

  it('clears the category of a rule', async () => {
    service.list.mockResolvedValue({ data: [source] })
    render(<IntegrationRSSSourcePage />)
    await screen.findByText('Home reader')
    fireEvent.click(screen.getByRole('button', { name: 'Rules' }))
    await screen.findByText('Releases')
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[1])
    fireEvent.click(screen.getByRole('button', { name: 'No category' }))
    expect(screen.queryByRole('button', { name: 'No category' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => {
      expect(service.updateRule).toHaveBeenCalledWith('src-1', 'r1', expect.objectContaining({ category: '' }))
    })
  })
})
