import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import IntegrationMediaMaidPage from '@/IntegrationMediaMaid'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  update: vi.fn(),
  test: vi.fn(),
  toast: { error: vi.fn(), success: vi.fn() },
}))

vi.mock('@/services/mediaMaid', () => ({ mediaMaidService: { get: mocks.get, update: mocks.update, test: mocks.test } }))
vi.mock('react-router', () => ({
  Link: ({ to, children, ...rest }: { to: string; children: React.ReactNode }) => <a href={to} {...rest}>{children}</a>,
}))
vi.mock('sonner', () => ({ toast: mocks.toast }))
// A stable `t`: the page reloads whenever it changes.
const t = (_key: string, fallback?: string) => fallback ?? _key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t }) }))

const stored = {
  enabled: true,
  url: 'http://media-maid:8080',
  token_configured: true,
  category_kinds: [{ category: 'Movies', kind: 'movie' }],
  path_mappings: [{ from: '/downloads', to: '/data' }],
  updated_at: '',
}

const renderLoaded = async () => {
  render(<IntegrationMediaMaidPage />)
  await screen.findByDisplayValue('http://media-maid:8080')
  await waitFor(() => { expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled() })
}

describe('IntegrationMediaMaidPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.get.mockResolvedValue({ data: stored })
    mocks.update.mockResolvedValue({ data: stored })
    mocks.test.mockResolvedValue({ data: { success: true } })
  })

  it('loads the stored settings without showing the token', async () => {
    render(<IntegrationMediaMaidPage />)

    expect(await screen.findByDisplayValue('http://media-maid:8080')).toBeInTheDocument()
    expect(screen.getByDisplayValue('Movies')).toBeInTheDocument()
    expect(screen.getByDisplayValue('/downloads')).toBeInTheDocument()
    expect(screen.getByPlaceholderText('Leave blank to keep the current token')).toHaveValue('')
  })

  it('saves edits, including a new category and path mapping', async () => {
    await renderLoaded()

    fireEvent.change(screen.getByLabelText('API token'), { target: { value: 'new-token' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add category' }))
    const categories = screen.getAllByLabelText('Category')
    fireEvent.change(categories[1], { target: { value: 'Shows' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add path mapping' }))
    const workerPaths = screen.getAllByLabelText('Worker path')
    fireEvent.change(workerPaths[1], { target: { value: '/mnt' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => { expect(mocks.update).toHaveBeenCalled() })
    expect(mocks.update).toHaveBeenCalledWith({
      enabled: true,
      url: 'http://media-maid:8080',
      token: 'new-token',
      category_kinds: [{ category: 'Movies', kind: 'movie' }, { category: 'Shows', kind: 'movie' }],
      path_mappings: [{ from: '/downloads', to: '/data' }, { from: '/mnt', to: '' }],
    })
    expect(mocks.toast.success).toHaveBeenCalledWith('Media Maid settings saved.')
  })

  it('removes a category mapping', async () => {
    await renderLoaded()

    fireEvent.click(screen.getByRole('button', { name: 'Remove category mapping' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => { expect(mocks.update).toHaveBeenCalledWith(expect.objectContaining({ category_kinds: [] })) })
  })

  it('shows the server error when saving is rejected', async () => {
    mocks.update.mockResolvedValue({ error: 'category "x" has an unknown kind' })
    await renderLoaded()

    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => { expect(mocks.toast.error).toHaveBeenCalledWith('category "x" has an unknown kind') })
  })

  it('tests the saved connection and reports failures', async () => {
    await renderLoaded()

    fireEvent.click(screen.getByRole('button', { name: 'Test connection' }))
    await waitFor(() => { expect(mocks.toast.success).toHaveBeenCalledWith('Media Maid answered.') })

    mocks.test.mockResolvedValue({ error: 'Media Maid returned status 401: unauthorized' })
    fireEvent.click(screen.getByRole('button', { name: 'Test connection' }))
    await waitFor(() => { expect(mocks.toast.error).toHaveBeenCalledWith('Media Maid returned status 401: unauthorized') })
  })

  it('keeps the test button off until a token is stored', async () => {
    mocks.get.mockResolvedValue({ data: { ...stored, token_configured: false } })
    await renderLoaded()

    expect(screen.getByRole('button', { name: 'Test connection' })).toBeDisabled()
  })

  it('does not reload the settings when the translation function changes', async () => {
    const { rerender } = render(<IntegrationMediaMaidPage />)
    await screen.findByDisplayValue('http://media-maid:8080')
    await waitFor(() => { expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled() })

    rerender(<IntegrationMediaMaidPage />)

    expect(mocks.get).toHaveBeenCalledTimes(1)
  })

  it('links back to the integrations list', async () => {
    await renderLoaded()

    expect(screen.getByRole('link', { name: 'Back' })).toHaveAttribute('href', '/integrations')
  })

  it('keeps the form locked after a failed load and recovers on retry', async () => {
    mocks.get.mockRejectedValueOnce(new Error('network'))
    render(<IntegrationMediaMaidPage />)

    await waitFor(() => { expect(mocks.toast.error).toHaveBeenCalledWith('Could not load Media Maid settings.') })
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(screen.getByLabelText('Media Maid URL')).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByDisplayValue('http://media-maid:8080')).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
    expect(mocks.update).not.toHaveBeenCalled()
  })

  it('locks the form while a save is in flight', async () => {
    let finish: (value: { data: typeof stored }) => void = () => {}
    mocks.update.mockReturnValue(new Promise((resolve) => { finish = resolve }))
    await renderLoaded()

    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => { expect(screen.getByLabelText('Media Maid URL')).toBeDisabled() })
    finish({ data: stored })
    await waitFor(() => { expect(screen.getByLabelText('Media Maid URL')).toBeEnabled() })
  })

  it('asks to save connection edits before testing', async () => {
    await renderLoaded()
    const url = screen.getByDisplayValue('http://media-maid:8080')

    fireEvent.change(url, { target: { value: 'http://other:8080' } })

    expect(screen.getByRole('button', { name: 'Test connection' })).toBeDisabled()
    expect(screen.getByText('The test uses the saved URL and token. Save your changes first.')).toBeInTheDocument()
  })
})
