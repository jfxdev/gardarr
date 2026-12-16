import { useCallback, useEffect, useMemo, useState } from 'react'
import { ArrowLeft, CheckCircle2, ListChecks, Plus, Rss, Send, Trash2 } from 'lucide-react'
import { useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SelectCategory } from '@/components/SelectCategory'
import { SelectTags } from '@/components/SelectTags'
import { SelectWorker } from '@/components/SelectWorker'
import { categoryService } from '@/services/categories'
import { rssSourceService } from '@/services/rssSources'
import { workerService } from '@/services/workers'
import type { Category } from '@/types/category'
import type { RSSCandidate, RSSGrabStatus, RSSSource, RSSSourceFeed, RSSSourceGrab, RSSSourceInput, RSSSourceRule } from '@/types/rssSource'

const LABEL_TRIGGER = 'user/-/label/gardarr'
const STARRED_TRIGGER = 'user/-/state/com.google/starred'
const GRAB_PAGE_SIZE = 50

type TriggerMode = 'label' | 'starred' | 'custom'

interface SourceForm {
  name: string
  base_url: string
  username: string
  secret: string
  triggerMode: TriggerMode
  customTrigger: string
  poll_interval_seconds: number
  enabled: boolean
}

interface RuleForm {
  feed_id: string
  worker_id: string
  categoryId: string
  category: string
  tags: string[]
  profilesText: string
  excludeText: string
  ask: boolean
  enabled: boolean
}

const blankSource = (): SourceForm => ({
  name: '', base_url: '', username: '', secret: '', triggerMode: 'label', customTrigger: '', poll_interval_seconds: 300, enabled: true,
})

const blankRule = (): RuleForm => ({
  feed_id: '', worker_id: '', categoryId: '', category: '', tags: [], profilesText: '', excludeText: '', ask: false, enabled: true,
})

const toLines = (value: string) => value.split('\n').map((item) => item.trim()).filter(Boolean)
const toTerms = (value: string) => value.split(',').map((item) => item.trim()).filter(Boolean)

const CHOOSABLE = new Set<RSSGrabStatus>(['no_match', 'needs_choice'])
const RETRYABLE = new Set<RSSGrabStatus>(['no_rule', 'no_magnet', 'failed'])

// candidateText describes a candidate even when the feed gave it no label.
const candidateText = (candidate: RSSCandidate) => {
  const quality = [candidate.resolution, candidate.source, candidate.codec, candidate.hdr].filter(Boolean).join(' ')
  return candidate.label || quality || candidate.info_hash.slice(0, 12)
}

const triggerModeOf = (trigger: string): TriggerMode => {
  if (trigger === STARRED_TRIGGER) return 'starred'
  if (trigger === LABEL_TRIGGER || trigger === '') return 'label'
  return 'custom'
}

const triggerOf = (form: SourceForm): string => {
  if (form.triggerMode === 'starred') return STARRED_TRIGGER
  if (form.triggerMode === 'custom') return form.customTrigger.trim()
  return LABEL_TRIGGER
}

const STATUS_VARIANTS = new Map<RSSGrabStatus, 'secondary' | 'outline' | 'destructive'>([
  ['sent', 'secondary'],
  ['duplicate', 'outline'],
  ['no_rule', 'outline'],
  ['no_magnet', 'outline'],
  ['no_match', 'outline'],
  ['needs_choice', 'secondary'],
  ['processing', 'outline'],
  ['failed', 'destructive'],
])

export default function IntegrationRSSSourcePage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const goToIntegrations = async () => { await navigate('/integrations') }
  const [sources, setSources] = useState<RSSSource[]>([])
  const [selected, setSelected] = useState<RSSSource | null>(null)
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState<RSSSource | null>(null)
  const [form, setForm] = useState<SourceForm>(blankSource())
  const [saving, setSaving] = useState(false)

  const load = useCallback(async () => {
    try {
      const result = await rssSourceService.list()
      if (result.data) {
        const data = result.data
        setSources(data)
        setSelected((current) => (current ? data.find((item) => item.id === current.id) ?? null : null))
      } else toast.error(result.error || t('rssSources.loadFailed', 'Could not load RSS sources.'))
    } catch {
      toast.error(t('rssSources.loadFailed', 'Could not load RSS sources.'))
    }
  }, [t])

  useEffect(() => { void load() }, [load])

  const openCreate = () => {
    setEditing(null)
    setForm(blankSource())
    setOpen(true)
  }

  const openEdit = (item: RSSSource) => {
    setEditing(item)
    setForm({
      name: item.name, base_url: item.base_url, username: item.username, secret: '',
      triggerMode: triggerModeOf(item.trigger), customTrigger: item.trigger,
      poll_interval_seconds: item.poll_interval_seconds, enabled: item.enabled,
    })
    setOpen(true)
  }

  const save = async () => {
    setSaving(true)
    try {
      const payload: RSSSourceInput = {
        name: form.name, base_url: form.base_url, username: form.username, trigger: triggerOf(form),
        poll_interval_seconds: form.poll_interval_seconds, enabled: form.enabled,
      }
      if (form.secret) payload.secret = form.secret
      if (!editing) payload.kind = 'greader'
      const result = editing ? await rssSourceService.update(editing.id, payload) : await rssSourceService.create(payload)
      if (result.data) {
        toast.success(t('rssSources.saved', 'RSS source saved.'))
        setOpen(false)
        void load()
      } else toast.error(result.error || t('rssSources.saveFailed', 'Could not save RSS source.'))
    } catch {
      toast.error(t('rssSources.saveFailed', 'Could not save RSS source.'))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (item: RSSSource) => {
    if (!window.confirm(t('rssSources.confirmDelete', 'Remove this RSS source, its rules and history?'))) return
    try {
      const result = await rssSourceService.remove(item.id)
      if (result.error) {
        toast.error(result.error)
        return
      }
      toast.success(t('rssSources.deleted', 'RSS source removed.'))
      if (selected?.id === item.id) setSelected(null)
      void load()
    } catch {
      toast.error(t('rssSources.deleteFailed', 'Could not remove RSS source.'))
    }
  }

  const test = async (item: RSSSource) => {
    try {
      const result = await rssSourceService.test(item.id)
      if (result.data?.success) toast.success(t('rssSources.testOk', 'Connected to the RSS reader.'))
      else toast.error(result.data?.error || result.error || t('rssSources.testFailed', 'Could not connect to the RSS reader.'))
    } catch {
      toast.error(t('rssSources.testFailed', 'Could not connect to the RSS reader.'))
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <Button variant="ghost" size="icon" onClick={() => { void goToIntegrations() }}><ArrowLeft className="h-5 w-5" /></Button>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">{t('rssSources.title', 'RSS sources')}</h1>
            <p className="text-sm text-muted-foreground">{t('rssSources.subtitle', 'Download the magnet of items you mark in your RSS reader.')}</p>
          </div>
        </div>
        <Button onClick={openCreate}><Plus className="mr-2 h-4 w-4" />{t('rssSources.add', 'Add source')}</Button>
      </div>

      {sources.length === 0 ? (
        <Card><CardContent className="py-12 text-center text-muted-foreground"><Rss className="mx-auto mb-3 h-10 w-10" />{t('rssSources.empty', 'No RSS sources configured yet.')}</CardContent></Card>
      ) : (
        <div className="grid gap-4">
          {sources.map((item) => (
            <Card key={item.id} className={`gap-0 py-0 transition-shadow hover:shadow-md ${selected?.id === item.id ? 'border-primary' : ''}`}>
              <CardContent className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:p-5">
                <div className="flex min-w-0 items-start gap-3">
                  <div className="rounded-lg bg-primary/10 p-2 text-primary"><Rss className="h-5 w-5" /></div>
                  <div className="min-w-0">
                    <CardTitle className="truncate">{item.name}</CardTitle>
                    <CardDescription className="truncate">{item.base_url}</CardDescription>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {item.poll_interval_seconds > 0
                        ? t('rssSources.pollEvery', 'Checks {{trigger}} every {{minutes}} min', { trigger: item.trigger, minutes: Math.round(item.poll_interval_seconds / 60) })
                        : t('rssSources.pushOnly', 'Push trigger only')}
                    </p>
                    {item.last_error ? <p className="mt-1 text-xs text-destructive">{item.last_error}</p> : null}
                  </div>
                </div>
                <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
                  <Badge className="w-fit self-end sm:self-auto" variant={item.enabled ? 'secondary' : 'outline'}>{item.enabled ? t('rssSources.enabled', 'Enabled') : t('rssSources.disabled', 'Disabled')}</Badge>
                  <div className="grid grid-cols-2 gap-2 sm:flex">
                    <Button size="sm" variant="outline" className="w-full sm:w-auto" onClick={() => { void test(item) }}><Send className="mr-2 h-4 w-4" />{t('rssSources.test', 'Test')}</Button>
                    <Button size="sm" variant="outline" className="w-full sm:w-auto" onClick={() => { setSelected(item) }}><ListChecks className="mr-2 h-4 w-4" />{t('rssSources.rulesAndHistory', 'Rules')}</Button>
                    <Button size="sm" variant="outline" className="w-full sm:w-auto" onClick={() => { openEdit(item) }}>{t('common.edit', 'Edit')}</Button>
                    <Button size="sm" variant="ghost" className="w-full text-destructive sm:w-auto" onClick={() => { void remove(item) }}><Trash2 className="mr-2 h-4 w-4" />{t('common.delete', 'Delete')}</Button>
                  </div>
                </div>
              </CardContent>
            </Card>
          ))}
        </div>
      )}

      {selected ? <SourceDetails key={selected.id} source={selected} /> : null}

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="scrollbar max-h-[90dvh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? t('rssSources.edit', 'Edit RSS source') : t('rssSources.create', 'Add RSS source')}</DialogTitle>
            <DialogDescription>{t('rssSources.protocolHelp', 'Works with any reader that offers the Google Reader API, such as FreshRSS or Miniflux. Use the API URL and the API password of your account.')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2"><Label htmlFor="rss-source-name">{t('rssSources.name', 'Name')}</Label><Input id="rss-source-name" value={form.name} onChange={(event) => { setForm((value) => ({ ...value, name: event.target.value })) }} /></div>
            <div className="space-y-2"><Label htmlFor="rss-source-url">{t('rssSources.baseUrl', 'API URL')}</Label><Input id="rss-source-url" placeholder="https://reader.example.com/api/greader.php" value={form.base_url} onChange={(event) => { setForm((value) => ({ ...value, base_url: event.target.value })) }} /></div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-2"><Label htmlFor="rss-source-user">{t('rssSources.username', 'Username')}</Label><Input id="rss-source-user" autoComplete="off" value={form.username} onChange={(event) => { setForm((value) => ({ ...value, username: event.target.value })) }} /></div>
              <div className="space-y-2"><Label htmlFor="rss-source-secret">{t('rssSources.secret', 'API password')}</Label><Input id="rss-source-secret" type="password" autoComplete="new-password" placeholder={editing?.secret_configured ? t('rssSources.keepSecret', 'Leave blank to keep') : ''} value={form.secret} onChange={(event) => { setForm((value) => ({ ...value, secret: event.target.value })) }} /></div>
            </div>
            <div className="space-y-2">
              <Label>{t('rssSources.trigger', 'Download items marked with')}</Label>
              <Select value={form.triggerMode} onValueChange={(triggerMode: TriggerMode) => { setForm((value) => ({ ...value, triggerMode })) }}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="label">{t('rssSources.triggerLabel', 'The "gardarr" label')}</SelectItem>
                  <SelectItem value="starred">{t('rssSources.triggerStarred', 'A star (favorites)')}</SelectItem>
                  <SelectItem value="custom">{t('rssSources.triggerCustom', 'Another stream')}</SelectItem>
                </SelectContent>
              </Select>
              {form.triggerMode === 'custom' ? (
                <Input placeholder="user/-/label/downloads" value={form.customTrigger} onChange={(event) => { setForm((value) => ({ ...value, customTrigger: event.target.value })) }} />
              ) : null}
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="rss-source-interval">{t('rssSources.interval', 'Check every (minutes, 0 = push only)')}</Label>
                <Input id="rss-source-interval" type="number" min={0} value={Math.round(form.poll_interval_seconds / 60)} onChange={(event) => { setForm((value) => ({ ...value, poll_interval_seconds: Math.max(0, Number(event.target.value) || 0) * 60 })) }} />
              </div>
              <div className="flex items-center justify-between rounded-lg border p-3"><Label htmlFor="rss-source-enabled">{t('rssSources.enabled', 'Enabled')}</Label><Switch id="rss-source-enabled" checked={form.enabled} onCheckedChange={(enabled) => { setForm((value) => ({ ...value, enabled })) }} /></div>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setOpen(false) }}>{t('common.cancel', 'Cancel')}</Button>
            <Button onClick={() => { void save() }} disabled={saving}><CheckCircle2 className="mr-2 h-4 w-4" />{saving ? t('common.saving', 'Saving…') : t('common.save', 'Save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function SourceDetails({ source }: { source: RSSSource }) {
  const { t } = useTranslation()
  const [rules, setRules] = useState<RSSSourceRule[]>([])
  const [grabs, setGrabs] = useState<RSSSourceGrab[]>([])
  const [grabsTotal, setGrabsTotal] = useState(0)
  const [loadingMore, setLoadingMore] = useState(false)
  const [feeds, setFeeds] = useState<RSSSourceFeed[]>([])
  const [workerNames, setWorkerNames] = useState<Map<string, string>>(new Map())
  const [categories, setCategories] = useState<Category[]>([])
  const [ruleOpen, setRuleOpen] = useState(false)
  const [editingRule, setEditingRule] = useState<RSSSourceRule | null>(null)
  const [ruleForm, setRuleForm] = useState<RuleForm>(blankRule())
  const [saving, setSaving] = useState(false)

  // Reloads the rules and the first page of the history. A failed request
  // keeps what was last loaded.
  const loadRules = useCallback(async () => {
    const [rulesResult, grabsResult] = await Promise.all([rssSourceService.rules(source.id), rssSourceService.grabs(source.id, GRAB_PAGE_SIZE)])
    if (rulesResult.data) setRules(rulesResult.data)
    if (grabsResult.data) {
      setGrabs(grabsResult.data.items)
      setGrabsTotal(grabsResult.data.total)
    }
    const failure = rulesResult.error || grabsResult.error
    if (failure) toast.error(failure)
  }, [source.id])

  const loadMoreGrabs = async () => {
    setLoadingMore(true)
    try {
      const result = await rssSourceService.grabs(source.id, GRAB_PAGE_SIZE, grabs.length)
      if (result.data) {
        const page = result.data
        setGrabs((current) => {
          const seen = new Set(current.map((grab) => grab.id))
          return [...current, ...page.items.filter((grab) => !seen.has(grab.id))]
        })
        setGrabsTotal(page.total)
      } else toast.error(result.error || t('rssSources.historyFailed', 'Could not load more items.'))
    } catch {
      toast.error(t('rssSources.historyFailed', 'Could not load more items.'))
    } finally {
      setLoadingMore(false)
    }
  }

  useEffect(() => {
    void (async () => {
      try {
        await loadRules()
        const [workersResult, categoriesResult] = await Promise.all([workerService.listWorkers(), categoryService.listCategories()])
        if (workersResult.data) setWorkerNames(new Map(workersResult.data.map((worker) => [worker.uuid, worker.name])))
        if (categoriesResult.data) setCategories(categoriesResult.data)
      } catch {
        toast.error(t('rssSources.loadFailed', 'Could not load RSS sources.'))
      }
    })()
  }, [loadRules, t])

  const feedTitles = useMemo(() => new Map(feeds.map((feed) => [feed.id, feed.title])), [feeds])

  const loadFeeds = async () => {
    try {
      const result = await rssSourceService.feeds(source.id)
      if (result.data) setFeeds(result.data)
      else toast.error(result.error || t('rssSources.feedsFailed', 'Could not list the feeds of the RSS reader.'))
    } catch {
      toast.error(t('rssSources.feedsFailed', 'Could not list the feeds of the RSS reader.'))
    }
  }

  const openCreateRule = () => {
    setEditingRule(null)
    setRuleForm(blankRule())
    setRuleOpen(true)
    void loadFeeds()
  }

  const openEditRule = (rule: RSSSourceRule) => {
    setEditingRule(rule)
    setRuleForm({
      feed_id: rule.feed_id, worker_id: rule.worker_id, category: rule.category,
      categoryId: categories.find((category) => category.name === rule.category)?.id ?? '',
      tags: rule.tags, profilesText: rule.quality_profiles.join('\n'), excludeText: rule.exclude_terms.join(', '),
      ask: rule.choice_mode === 'ask', enabled: rule.enabled,
    })
    setRuleOpen(true)
  }

  const saveRule = async () => {
    setSaving(true)
    try {
      const payload = {
        worker_id: ruleForm.worker_id, category: ruleForm.category, tags: ruleForm.tags, enabled: ruleForm.enabled,
        quality_profiles: toLines(ruleForm.profilesText), exclude_terms: toTerms(ruleForm.excludeText),
        choice_mode: ruleForm.ask ? 'ask' as const : 'auto' as const,
      }
      const result = editingRule
        ? await rssSourceService.updateRule(source.id, editingRule.id, payload)
        : await rssSourceService.createRule(source.id, { ...payload, feed_id: ruleForm.feed_id, feed_title: feedTitles.get(ruleForm.feed_id) ?? '' })
      if (result.data) {
        toast.success(t('rssSources.ruleSaved', 'Rule saved.'))
        setRuleOpen(false)
        void loadRules()
      } else toast.error(result.error || t('rssSources.ruleSaveFailed', 'Could not save rule.'))
    } catch {
      toast.error(t('rssSources.ruleSaveFailed', 'Could not save rule.'))
    } finally {
      setSaving(false)
    }
  }

  const toggleRule = async (rule: RSSSourceRule, enabled: boolean) => {
    try {
      const result = await rssSourceService.updateRule(source.id, rule.id, { enabled })
      if (result.data) void loadRules()
      else toast.error(result.error || t('rssSources.ruleSaveFailed', 'Could not save rule.'))
    } catch {
      toast.error(t('rssSources.ruleSaveFailed', 'Could not save rule.'))
    }
  }

  const removeRule = async (rule: RSSSourceRule) => {
    if (!window.confirm(t('rssSources.confirmDeleteRule', 'Remove this rule?'))) return
    try {
      const result = await rssSourceService.removeRule(source.id, rule.id)
      if (result.error) toast.error(result.error)
      else void loadRules()
    } catch {
      toast.error(t('rssSources.ruleDeleteFailed', 'Could not remove rule.'))
    }
  }

  const retry = async (grab: RSSSourceGrab, infoHash?: string) => {
    try {
      const result = await rssSourceService.grab(source.id, grab.item_id, infoHash)
      if (result.data) {
        toast.message(t(`rssSources.status.${result.data.status}`, result.data.status))
        void loadRules()
      } else toast.error(result.error || t('rssSources.grabFailed', 'Could not download the item.'))
    } catch {
      toast.error(t('rssSources.grabFailed', 'Could not download the item.'))
    }
  }

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader className="flex flex-row items-center justify-between gap-2">
          <div>
            <CardTitle>{t('rssSources.rules', 'Feed rules')}</CardTitle>
            <CardDescription>{t('rssSources.rulesHelp', 'Items of feeds without a rule are not downloaded.')}</CardDescription>
          </div>
          <Button size="sm" onClick={openCreateRule}><Plus className="mr-2 h-4 w-4" />{t('rssSources.addRule', 'Add rule')}</Button>
        </CardHeader>
        <CardContent className="space-y-2">
          {rules.length === 0 ? <p className="text-sm text-muted-foreground">{t('rssSources.noRules', 'No rules yet.')}</p> : null}
          {rules.map((rule) => (
            <div key={rule.id} className="flex flex-col gap-2 rounded-lg border p-3 sm:flex-row sm:items-center sm:justify-between">
              <div className="min-w-0">
                <p className="truncate font-medium">{rule.feed_title || rule.feed_id}</p>
                <p className="truncate text-xs text-muted-foreground">
                  {workerNames.get(rule.worker_id) ?? rule.worker_id}
                  {rule.category ? ` · ${rule.category}` : ''}
                  {rule.tags.length > 0 ? ` · ${rule.tags.join(', ')}` : ''}
                </p>
                {rule.quality_profiles.length > 0 || rule.choice_mode === 'ask' ? (
                  <p className="truncate text-xs text-muted-foreground">
                    {rule.quality_profiles.join(' → ')}
                    {rule.choice_mode === 'ask' ? `${rule.quality_profiles.length > 0 ? ' · ' : ''}${t('rssSources.askShort', 'asks for a quality')}` : ''}
                  </p>
                ) : null}
              </div>
              <div className="flex items-center gap-2">
                <Switch checked={rule.enabled} aria-label={t('rssSources.enabled', 'Enabled')} onCheckedChange={(enabled) => { void toggleRule(rule, enabled) }} />
                <Button size="sm" variant="outline" onClick={() => { openEditRule(rule) }}>{t('common.edit', 'Edit')}</Button>
                <Button size="icon" variant="ghost" className="text-destructive" aria-label={t('common.delete', 'Delete')} onClick={() => { void removeRule(rule) }}><Trash2 className="h-4 w-4" /></Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('rssSources.history', 'Processed items')}</CardTitle>
          <CardDescription>{t('rssSources.historyHelp', 'Each item is downloaded once. Items without a rule or magnet can be retried.')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2">
          {grabs.length === 0 ? <p className="text-sm text-muted-foreground">{t('rssSources.noHistory', 'Nothing processed yet.')}</p> : null}
          {grabs.map((grab) => (
            <div key={grab.id} className="space-y-2 rounded-lg border p-3">
              <div className="flex items-center justify-between gap-2">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">{grab.title || grab.item_id}</p>
                  <p className="truncate text-xs text-muted-foreground">
                    {new Date(grab.created_at).toLocaleString()} · {grab.trigger}
                    {grab.label ? ` · ${grab.label}` : ''}
                    {grab.error ? ` · ${grab.error}` : ''}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Badge variant={STATUS_VARIANTS.get(grab.status) ?? 'outline'}>{t(`rssSources.status.${grab.status}`, grab.status)}</Badge>
                  {RETRYABLE.has(grab.status) ? (
                    <Button size="sm" variant="outline" onClick={() => { void retry(grab) }}>{t('rssSources.retry', 'Retry')}</Button>
                  ) : null}
                </div>
              </div>
              {CHOOSABLE.has(grab.status) && grab.candidates.length > 0 ? (
                <div className="space-y-1">
                  <p className="text-xs text-muted-foreground">{t('rssSources.chooseQuality', 'Choose which one to download:')}</p>
                  {grab.candidates.map((candidate) => (
                    <div key={candidate.info_hash} className="flex items-center justify-between gap-2 rounded-md bg-muted/50 px-2 py-1">
                      <span className="truncate text-xs">{candidateText(candidate)}</span>
                      <Button size="sm" variant="outline" className="h-7 shrink-0" onClick={() => { void retry(grab, candidate.info_hash) }}>{t('rssSources.download', 'Download')}</Button>
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          ))}
          {grabs.length < grabsTotal ? (
            <Button variant="outline" size="sm" className="w-full" disabled={loadingMore} onClick={() => { void loadMoreGrabs() }}>
              {t('rssSources.loadMore', 'Load more ({{shown}} of {{total}})', { shown: grabs.length, total: grabsTotal })}
            </Button>
          ) : null}
        </CardContent>
      </Card>

      <Dialog open={ruleOpen} onOpenChange={setRuleOpen}>
        <DialogContent className="scrollbar max-h-[90dvh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editingRule ? t('rssSources.editRule', 'Edit rule') : t('rssSources.addRule', 'Add rule')}</DialogTitle>
            <DialogDescription>{t('rssSources.ruleHelp', 'Marked items of this feed are added to the chosen worker.')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            {editingRule ? (
              <p className="text-sm font-medium">{editingRule.feed_title || editingRule.feed_id}</p>
            ) : (
              <div className="space-y-2">
                <Label>{t('rssSources.feed', 'Feed')}</Label>
                <Select value={ruleForm.feed_id} onValueChange={(feed_id) => { setRuleForm((value) => ({ ...value, feed_id })) }}>
                  <SelectTrigger><SelectValue placeholder={t('rssSources.chooseFeed', 'Choose a feed')} /></SelectTrigger>
                  <SelectContent>
                    {feeds.map((feed) => <SelectItem key={feed.id} value={feed.id}>{feed.title || feed.url}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
            )}
            <SelectWorker selectedWorkerId={ruleForm.worker_id || null} onWorkerChange={(worker_id) => { setRuleForm((value) => ({ ...value, worker_id })) }} label={t('rssSources.worker', 'Worker')} required />
            <div className="space-y-1">
              <SelectCategory
                selectedCategoryId={ruleForm.categoryId}
                onCategoryChange={(categoryId, category) => { setRuleForm((value) => ({ ...value, categoryId, category: category?.name ?? '' })) }}
                label={t('rssSources.category', 'Category')}
                showAddButton={false}
              />
              {ruleForm.categoryId || ruleForm.category ? (
                <Button type="button" variant="link" size="sm" className="h-auto px-0" onClick={() => { setRuleForm((value) => ({ ...value, categoryId: '', category: '' })) }}>
                  {t('rssSources.noCategory', 'No category')}
                </Button>
              ) : null}
            </div>
            <SelectTags tags={ruleForm.tags} onTagsChange={(tags) => { setRuleForm((value) => ({ ...value, tags })) }} label={t('rssSources.tags', 'Tags')} placeholder={t('rssSources.tagsPlaceholder', 'Type a tag and press Enter')} />
            <div className="space-y-2">
              <Label htmlFor="rss-rule-profiles">{t('rssSources.profiles', 'Preferred qualities, best first')}</Label>
              <Textarea id="rss-rule-profiles" rows={3} placeholder={'2160p hevc\n1080p hevc\n1080p'} value={ruleForm.profilesText} onChange={(event) => { setRuleForm((value) => ({ ...value, profilesText: event.target.value })) }} />
              <p className="text-xs text-muted-foreground">{t('rssSources.profilesHelp', 'One profile per line; every term of a line must match. Empty: the first magnet of the item. Nothing matching: not downloaded.')}</p>
            </div>
            <div className="space-y-2">
              <Label htmlFor="rss-rule-excludes">{t('rssSources.excludes', 'Never download (comma-separated)')}</Label>
              <Input id="rss-rule-excludes" placeholder="cam, ts, hdts" value={ruleForm.excludeText} onChange={(event) => { setRuleForm((value) => ({ ...value, excludeText: event.target.value })) }} />
            </div>
            <div className="flex items-center justify-between gap-3 rounded-lg border p-3">
              <div>
                <Label htmlFor="rss-rule-ask">{t('rssSources.ask', 'Always ask when there are several qualities')}</Label>
                <p className="text-xs text-muted-foreground">{t('rssSources.askHelp', 'The item waits in the history until you choose.')}</p>
              </div>
              <Switch id="rss-rule-ask" checked={ruleForm.ask} onCheckedChange={(ask) => { setRuleForm((value) => ({ ...value, ask })) }} />
            </div>
            <p className="text-xs text-muted-foreground">{t('rssSources.labelProfileHelp', 'To choose while marking, label the item in the reader with gardarr, a colon and the quality, for example "gardarr:1080p" or "gardarr:2160p hevc".')}</p>
            <div className="flex items-center justify-between rounded-lg border p-3"><Label htmlFor="rss-rule-enabled">{t('rssSources.enabled', 'Enabled')}</Label><Switch id="rss-rule-enabled" checked={ruleForm.enabled} onCheckedChange={(enabled) => { setRuleForm((value) => ({ ...value, enabled })) }} /></div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setRuleOpen(false) }}>{t('common.cancel', 'Cancel')}</Button>
            <Button onClick={() => { void saveRule() }} disabled={saving || (!editingRule && !ruleForm.feed_id) || !ruleForm.worker_id}><CheckCircle2 className="mr-2 h-4 w-4" />{saving ? t('common.saving', 'Saving…') : t('common.save', 'Save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
