import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowLeft, CheckCircle2, FolderSync, Plus, Send, Trash2 } from 'lucide-react'
import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { mediaMaidService } from '@/services/mediaMaid'
import type { MediaMaidCategoryKind, MediaMaidKind, MediaMaidPathMapping, MediaMaidSettings } from '@/types/mediaMaid'

interface FormState {
  enabled: boolean
  url: string
  token: string
  category_kinds: MediaMaidCategoryKind[]
  path_mappings: MediaMaidPathMapping[]
}

const toForm = (settings: MediaMaidSettings): FormState => ({
  enabled: settings.enabled,
  url: settings.url,
  token: '',
  category_kinds: settings.category_kinds,
  path_mappings: settings.path_mappings,
})

const blank: FormState = { enabled: false, url: '', token: '', category_kinds: [], path_mappings: [] }

export default function IntegrationMediaMaidPage() {
  const { t } = useTranslation()
  // Messages read the latest `t`, but a language change must not reload the
  // settings and discard unsaved edits.
  const tRef = useRef(t)
  useEffect(() => { tRef.current = t }, [t])
  const [form, setForm] = useState<FormState>(blank)
  const [tokenConfigured, setTokenConfigured] = useState(false)
  const [savedUrl, setSavedUrl] = useState('')
  const [loading, setLoading] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const result = await mediaMaidService.get()
      if (result.data) {
        setForm(toForm(result.data))
        setSavedUrl(result.data.url)
        setTokenConfigured(result.data.token_configured)
        setLoaded(true)
      } else {
        toast.error(result.error || tRef.current('mediaMaid.loadFailed', 'Could not load Media Maid settings.'))
      }
    } catch {
      toast.error(tRef.current('mediaMaid.loadFailed', 'Could not load Media Maid settings.'))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { void load() }, [load])

  const save = async () => {
    setSaving(true)
    try {
      const result = await mediaMaidService.update({
        enabled: form.enabled,
        url: form.url,
        token: form.token,
        category_kinds: form.category_kinds,
        path_mappings: form.path_mappings,
      })
      if (result.data) {
        setForm(toForm(result.data))
        setSavedUrl(result.data.url)
        setTokenConfigured(result.data.token_configured)
        toast.success(t('mediaMaid.saved', 'Media Maid settings saved.'))
      } else {
        toast.error(result.error || t('mediaMaid.saveFailed', 'Could not save Media Maid settings.'))
      }
    } catch {
      toast.error(t('mediaMaid.saveFailed', 'Could not save Media Maid settings.'))
    } finally {
      setSaving(false)
    }
  }

  const test = async () => {
    setTesting(true)
    try {
      const result = await mediaMaidService.test()
      if (result.data?.success) toast.success(t('mediaMaid.testOk', 'Media Maid answered.'))
      else toast.error(result.error || t('mediaMaid.testFailed', 'Media Maid test failed.'))
    } catch {
      toast.error(t('mediaMaid.testFailed', 'Media Maid test failed.'))
    } finally {
      setTesting(false)
    }
  }

  // Nothing is editable until the stored settings loaded (a blank form saved
  // over an unseen configuration would erase it) or while a request is in
  // flight (its response would replace newer edits).
  const locked = loading || saving || !loaded
  // The test reads the stored settings, so edits to the connection fields
  // have to be saved first.
  const connectionDirty = form.token !== '' || form.url !== savedUrl

  const setCategory = (index: number, patch: Partial<MediaMaidCategoryKind>) => {
    setForm((value) => ({
      ...value,
      category_kinds: value.category_kinds.map((item, position) => (position === index ? { ...item, ...patch } : item)),
    }))
  }

  const setPath = (index: number, patch: Partial<MediaMaidPathMapping>) => {
    setForm((value) => ({
      ...value,
      path_mappings: value.path_mappings.map((item, position) => (position === index ? { ...item, ...patch } : item)),
    }))
  }

  return (
    <div className="space-y-6">
      <div className="flex items-center gap-3">
        <Button variant="ghost" size="icon" asChild>
          <Link to="/integrations" aria-label={t('common.back', 'Back')}><ArrowLeft className="h-5 w-5" /></Link>
        </Button>
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Media Maid</h1>
          <p className="text-sm text-muted-foreground">{t('mediaMaid.subtitle', 'Send completed movies and series to Media Maid so they are linked into your library.')}</p>
        </div>
      </div>

      <Card className="gap-0 py-0">
        <CardHeader className="px-4 pt-4 pb-0">
          <CardTitle className="flex items-center gap-2 text-base"><FolderSync className="h-4 w-4" />{t('mediaMaid.connection', 'Connection')}</CardTitle>
          <CardDescription>{t('mediaMaid.secretHelp', 'The API token is encrypted and is never shown again after saving.')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4 p-4">
          <div className="flex items-center justify-between rounded-lg border p-3">
            <Label htmlFor="media-maid-enabled">{t('mediaMaid.enabled', 'Send completed torrents to Media Maid')}</Label>
            <Switch id="media-maid-enabled" checked={form.enabled} disabled={locked} onCheckedChange={(enabled) => { setForm((value) => ({ ...value, enabled })) }} />
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="media-maid-url">{t('mediaMaid.url', 'Media Maid URL')}</Label>
              <Input id="media-maid-url" disabled={locked} placeholder="http://media-maid:8080" value={form.url} onChange={(event) => { setForm((value) => ({ ...value, url: event.target.value })) }} />
            </div>
            <div className="space-y-2">
              <Label htmlFor="media-maid-token">{t('mediaMaid.token', 'API token')}</Label>
              <Input
                id="media-maid-token"
                type="password"
                autoComplete="off"
                disabled={locked}
                placeholder={tokenConfigured ? t('mediaMaid.keepToken', 'Leave blank to keep the current token') : ''}
                value={form.token}
                onChange={(event) => { setForm((value) => ({ ...value, token: event.target.value })) }}
              />
            </div>
          </div>
        </CardContent>
      </Card>

      <Card className="gap-0 py-0">
        <CardHeader className="px-4 pt-4 pb-0">
          <CardTitle className="text-base">{t('mediaMaid.categories', 'Categories')}</CardTitle>
          <CardDescription>{t('mediaMaid.categoriesHelp', 'Only torrents in a mapped category are sent. Match is not case sensitive.')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3 p-4">
          {form.category_kinds.map((item, index) => (
            <div key={index} className="flex flex-col gap-2 sm:flex-row sm:items-center">
              <Input
                aria-label={t('mediaMaid.category', 'Category')}
                disabled={locked}
                placeholder="Movies"
                value={item.category}
                onChange={(event) => { setCategory(index, { category: event.target.value }) }}
              />
              <Select value={item.kind} disabled={locked} onValueChange={(kind) => { setCategory(index, { kind: kind as MediaMaidKind }) }}>
                <SelectTrigger className="sm:w-48" aria-label={t('mediaMaid.kind', 'Kind')}><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="movie">{t('mediaMaid.kindMovie', 'Movie')}</SelectItem>
                  <SelectItem value="episode">{t('mediaMaid.kindEpisode', 'Series')}</SelectItem>
                </SelectContent>
              </Select>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="text-destructive"
                aria-label={t('mediaMaid.removeCategory', 'Remove category mapping')}
                disabled={locked}
                onClick={() => { setForm((value) => ({ ...value, category_kinds: value.category_kinds.filter((_, position) => position !== index) })) }}
              ><Trash2 className="h-4 w-4" /></Button>
            </div>
          ))}
          <Button type="button" variant="outline" size="sm" disabled={locked} onClick={() => { setForm((value) => ({ ...value, category_kinds: [...value.category_kinds, { category: '', kind: 'movie' }] })) }}>
            <Plus className="mr-2 h-4 w-4" />{t('mediaMaid.addCategory', 'Add category')}
          </Button>
        </CardContent>
      </Card>

      <Card className="gap-0 py-0">
        <CardHeader className="px-4 pt-4 pb-0">
          <CardTitle className="text-base">{t('mediaMaid.paths', 'Path mapping')}</CardTitle>
          <CardDescription>{t('mediaMaid.pathsHelp', 'Only needed when Media Maid sees the downloads folder under a different path than the worker. The longest matching prefix wins.')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3 p-4">
          {form.path_mappings.map((item, index) => (
            <div key={index} className="flex flex-col gap-2 sm:flex-row sm:items-center">
              <Input
                aria-label={t('mediaMaid.workerPath', 'Worker path')}
                disabled={locked}
                placeholder="/downloads"
                value={item.from}
                onChange={(event) => { setPath(index, { from: event.target.value }) }}
              />
              <Input
                aria-label={t('mediaMaid.mediaMaidPath', 'Media Maid path')}
                disabled={locked}
                placeholder="/data/downloads"
                value={item.to}
                onChange={(event) => { setPath(index, { to: event.target.value }) }}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="text-destructive"
                aria-label={t('mediaMaid.removePath', 'Remove path mapping')}
                disabled={locked}
                onClick={() => { setForm((value) => ({ ...value, path_mappings: value.path_mappings.filter((_, position) => position !== index) })) }}
              ><Trash2 className="h-4 w-4" /></Button>
            </div>
          ))}
          <Button type="button" variant="outline" size="sm" disabled={locked} onClick={() => { setForm((value) => ({ ...value, path_mappings: [...value.path_mappings, { from: '', to: '' }] })) }}>
            <Plus className="mr-2 h-4 w-4" />{t('mediaMaid.addPath', 'Add path mapping')}
          </Button>
        </CardContent>
      </Card>

      <div className="flex flex-wrap items-center justify-end gap-2">
        {!loading && !loaded && (
          <>
            <p className="mr-auto text-sm text-destructive">{t('mediaMaid.loadFailed', 'Could not load Media Maid settings.')}</p>
            <Button variant="outline" onClick={() => { void load() }}>{t('mediaMaid.retry', 'Retry')}</Button>
          </>
        )}
        {connectionDirty && loaded && tokenConfigured && (
          <p className="mr-auto text-xs text-muted-foreground">{t('mediaMaid.testSavedHint', 'The test uses the saved URL and token. Save your changes first.')}</p>
        )}
        <Button variant="outline" onClick={() => { void test() }} disabled={testing || locked || !tokenConfigured || connectionDirty}>
          <Send className="mr-2 h-4 w-4" />{testing ? t('mediaMaid.testing', 'Testing…') : t('mediaMaid.test', 'Test connection')}
        </Button>
        <Button onClick={() => { void save() }} disabled={locked}>
          <CheckCircle2 className="mr-2 h-4 w-4" />{saving ? t('common.saving', 'Saving…') : t('common.save', 'Save')}
        </Button>
      </div>
    </div>
  )
}
