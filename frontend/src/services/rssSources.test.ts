import { describe, expect, it, vi } from 'vitest'

const { api } = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() } }))
vi.mock('@/lib/api', () => ({ api }))

import { rssSourceService } from '@/services/rssSources'

describe('rssSourceService', () => {
  it('uses only the RSS source endpoints', () => {
    const input = { name: 'Reader', base_url: 'https://reader.example/api/greader.php' }
    const rule = { feed_id: 'feed/1', worker_id: 'w1' }
    void rssSourceService.list()
    void rssSourceService.create(input)
    void rssSourceService.update('one', input)
    void rssSourceService.remove('one')
    void rssSourceService.test('one')
    void rssSourceService.feeds('one')
    void rssSourceService.rules('one')
    void rssSourceService.createRule('one', rule)
    void rssSourceService.updateRule('one', 'r1', { enabled: false })
    void rssSourceService.removeRule('one', 'r1')
    void rssSourceService.grabs('one', 20, 40)
    void rssSourceService.grab('one', '123')

    expect(api.get).toHaveBeenNthCalledWith(1, '/rss-sources')
    expect(api.get).toHaveBeenNthCalledWith(2, '/rss-sources/one/feeds')
    expect(api.get).toHaveBeenNthCalledWith(3, '/rss-sources/one/rules')
    expect(api.get).toHaveBeenNthCalledWith(4, '/rss-sources/one/grabs?limit=20&offset=40')
    expect(api.post).toHaveBeenNthCalledWith(1, '/rss-sources', input)
    expect(api.post).toHaveBeenNthCalledWith(2, '/rss-sources/one/test')
    expect(api.post).toHaveBeenNthCalledWith(3, '/rss-sources/one/rules', rule)
    expect(api.post).toHaveBeenNthCalledWith(4, '/rss-sources/one/grab', { item_id: '123' })
    expect(api.patch).toHaveBeenNthCalledWith(1, '/rss-sources/one', input)
    expect(api.patch).toHaveBeenNthCalledWith(2, '/rss-sources/one/rules/r1', { enabled: false })
    expect(api.delete).toHaveBeenNthCalledWith(1, '/rss-sources/one')
    expect(api.delete).toHaveBeenNthCalledWith(2, '/rss-sources/one/rules/r1')
  })
})
