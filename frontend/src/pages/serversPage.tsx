import { useEffect, useMemo, useState } from 'react'
import {
    IconActivityHeartbeat,
    IconCheck,
    IconChevronRight,
    IconLink,
    IconPencil,
    IconPin,
    IconPinFilled,
    IconPlus,
    IconRefresh,
    IconSearch,
    IconLock,
    IconWorldWww,
} from '@tabler/icons-react'
import {
    CircleButton,
    Group,
    IconTile,
    PageTitle,
    Row,
    Segmented,
    Switch,
} from '@/components/ios'
import { Sheet } from '@/components/sheet'
import { AddSiteSheet, SiteSheet, siteSummary } from '@/components/siteSheets'
import {
    usePool,
    useServers,
    useSites,
    useSubscription,
} from '@/hooks/usePanelData'
import { useServerActions } from '@/hooks/useServerActions'
import { useStreamLatency } from '@/hooks/useStreamLatency'
import {
    countryName,
    latencyTone,
    serverCountry,
    timeAgo,
    toneText,
} from '@/lib/format'
import { cn } from '@/lib/utils'
import type { PoolNode, Server, SubscriptionItem } from '@/types'

const OTHER = '—'

// One list on a phone, separate cards side by side on a desktop
const TILE = 'lg:rounded-card lg:bg-card lg:px-4'

type CountryGroup = { code: string; list: Server[] }

type Tab = 'pool' | 'all'

const TAB_KEY = 'servers_tab'

function savedTab(): Tab {
    try {
        return localStorage.getItem(TAB_KEY) === 'all' ? 'all' : 'pool'
    } catch {
        return 'pool'
    }
}

export function ServersPage() {
    const servers = useServers().data ?? []
    const pool = usePool().data
    const sites = useSites().data
    const subscription = useSubscription().data
    const {
        select,
        pin,
        auto,
        setMember,
        refreshSubscription,
        addSubscription,
        updateSubscription,
        removeSubscription,
        setCountry,
    } = useServerActions()
    const { check, checking } = useStreamLatency()
    const [query, setQuery] = useState('')
    const [country, setCountryFilter] = useState('all')
    const [sheetOpen, setSheetOpen] = useState(false)
    const [tab, setTabState] = useState<Tab>(savedTab)
    const [addingSite, setAddingSite] = useState(false)
    const [siteId, setSiteId] = useState<number | null>(null)

    const isPool = pool?.mode === 'pool' && (pool.nodes?.length ?? 0) > 0
    const view: Tab = isPool ? tab : 'all'
    const setTab = (next: Tab) => {
        setTabState(next)
        try {
            localStorage.setItem(TAB_KEY, next)
        } catch {}
    }

    const countries = useMemo(() => {
        const counts = new Map<string, number>()
        servers.forEach(s => {
            const c = serverCountry(s) || OTHER
            counts.set(c, (counts.get(c) ?? 0) + 1)
        })
        return [...counts.entries()].sort((a, b) => b[1] - a[1]).map(([c]) => c)
    }, [servers])

    const subs = subscription?.subscriptions ?? []
    const hasSubs = subs.length > 0 || !!subscription?.url
    const multiSubs = subs.length > 1

    const groups = useMemo(() => {
        const byCountry = new Map<string, Server[]>()
        servers.forEach(s => {
            const c = serverCountry(s) || OTHER
            if (country !== 'all' && c !== country) return
            if (!matches(query, s.name, c, s.subscription_name)) return
            byCountry.set(c, [...(byCountry.get(c) ?? []), s])
        })
        const hasActive = (g: CountryGroup) =>
            g.list.some(s => s.active) ? 0 : 1
        return [...byCountry.entries()]
            .map(([code, list]) => ({ code, list: list.sort(byName) }))
            .sort(
                (a, b) =>
                    hasActive(a) - hasActive(b) ||
                    (countryName(a.code) || 'я').localeCompare(
                        countryName(b.code) || 'я',
                        'ru',
                    ),
            )
    }, [servers, query, country])

    const poolRows = useMemo(() => {
        const byId = new Map(servers.map(s => [s.id, s]))
        return (pool?.nodes ?? [])
            .map(n => {
                const server = byId.get(n.server_id)
                return {
                    node: n,
                    member: server?.pool_member ?? !!n.member,
                    country: server ? serverCountry(server) : n.country,
                    latency: server?.latency_ms ?? n.latency_ms,
                    current: n.tag === pool?.current_tag,
                    excluded: !!n.excluded_until || !!n.avoided_exit,
                }
            })
            .filter(r => matches(query, r.node.name, r.country))
            .sort(
                (a, b) =>
                    Number(b.current) - Number(a.current) ||
                    Number(a.excluded) - Number(b.excluded) ||
                    compareNames(a.node.name, b.node.name),
            )
    }, [pool, servers, query])

    const updated = timeAgo(subscription?.last_updated)
    const rowProps = (s: Server) => ({
        server: s,
        showSub: multiSubs,
        busy: select.isPending,
        onSelect: () => select.mutate(s.id),
        onSetCountry: (c: string) =>
            setCountry.mutate({ id: s.id, country: c }),
        onToggleMember:
            isPool && s.protocol === 'vless'
                ? () => setMember.mutate({ id: s.id, keep: !s.pool_member })
                : undefined,
        memberBusy: setMember.isPending,
    })

    const isAuto = isPool && !pool?.pin_manual
    const pickNode = (tag: string, serverId: number) =>
        serverId >= 0 ? select.mutate(serverId) : pin.mutate(tag)

    const tiles = (
        <div className='divide-y divide-white/10 rounded-card bg-card px-4 lg:grid lg:grid-cols-2 lg:gap-4 lg:divide-y-0 lg:bg-transparent lg:px-0'>
            <div className={TILE}>
                <Row
                    icon={
                        <IconTile color='#6366f1'>
                            <IconLink className='size-[17px]' stroke={2.2} />
                        </IconTile>
                    }
                    label={
                        multiSubs
                            ? `Подписки · ${subs.length}`
                            : hasSubs
                              ? 'Подписка'
                              : 'Добавить подписку'
                    }
                    tone={hasSubs ? undefined : 'tint'}
                    hint={
                        multiSubs
                            ? `${subs.map(s => s.name).join(', ')}${updated ? ` · ${updated} назад` : ''}`
                            : subscription?.url
                              ? `${subs[0]?.name || hostOf(subscription.url)}${updated ? ` · обновлена ${updated} назад` : ''}`
                              : 'Ссылки от VPN-провайдеров'
                    }
                    onClick={() => setSheetOpen(true)}
                    trailing={
                        <IconChevronRight
                            className='size-4 shrink-0 text-label-tertiary'
                            stroke={2.6}
                        />
                    }
                />
            </div>
            {hasSubs && (
                <div className={TILE}>
                    <Row
                        icon={
                            <IconTile color='#30d158'>
                                <IconActivityHeartbeat
                                    className='size-[17px]'
                                    stroke={2.2}
                                />
                            </IconTile>
                        }
                        label={checking ? 'Проверяю пинг…' : 'Проверить пинг'}
                        hint='До самих серверов, без VPN. Панель обновляет его сама раз в полчаса'
                        onClick={check}
                        disabled={checking}
                    />
                </div>
            )}
        </div>
    )

    return (
        <>
            <PageTitle
                title='Серверы'
                subtitle={
                    hasSubs
                        ? `${subscription?.server_count ?? servers.length} серверов${isPool ? ` · ${pool?.nodes?.length} в пуле` : ''}${updated ? ` · обновлено ${updated} назад` : ''}`
                        : 'Добавьте ссылку на подписку'
                }
                action={
                    <div className='flex items-center gap-2'>
                        <SearchField
                            value={query}
                            onChange={setQuery}
                            className='hidden w-64 lg:flex'
                        />
                        {hasSubs && (
                            <CircleButton
                                label='Обновить подписку'
                                onClick={() => refreshSubscription.mutate()}
                                disabled={refreshSubscription.isPending}
                            >
                                <IconRefresh
                                    className={cn(
                                        'size-5',
                                        refreshSubscription.isPending &&
                                            'animate-spin',
                                    )}
                                />
                            </CircleButton>
                        )}
                    </div>
                }
            />

            {isPool && (
                <div className='lg:max-w-sm'>
                    <Segmented
                        label='Список серверов'
                        value={view}
                        onChange={setTab}
                        options={[
                            {
                                value: 'pool',
                                label: `Пул · ${pool?.nodes?.length ?? 0}`,
                            },
                            { value: 'all', label: `Все · ${servers.length}` },
                        ]}
                    />
                </div>
            )}

            {view === 'pool' && (
                <div className='flex flex-col gap-4 lg:grid lg:grid-cols-2 lg:items-start'>
                    <Group
                        title='Пул'
                        footer={[
                            isAuto
                                ? 'Панель держит трафик на самом быстром сервере пула и сама переключается, если он перестал работать.'
                                : 'Трафик закреплён за выбранным сервером. Включите автовыбор, чтобы панель снова выбирала сама.',
                            'Булавка держит сервер в пуле, даже если он не из самых быстрых. Добавить любой сервер можно на вкладке «Все».',
                            pool?.members_missing
                                ? `Пропали из подписки: ${pool.members_missing} из добавленных вручную.`
                                : '',
                        ]
                            .filter(Boolean)
                            .join(' ')}
                    >
                        <div className='flex min-h-[52px] items-center gap-3 py-2'>
                            <span className='min-w-0 flex-1'>
                                <span className='block text-[17px] tracking-[-0.43px]'>
                                    Выбирать сервер сам
                                </span>
                                {pool?.pin_note && (
                                    <span className='mt-0.5 block text-[13px] text-muted-foreground'>
                                        {pool.pin_note}
                                    </span>
                                )}
                            </span>
                            <Switch
                                checked={isAuto}
                                onChange={next =>
                                    next
                                        ? auto.mutate()
                                        : pool?.current_tag &&
                                          pin.mutate(pool.current_tag)
                                }
                                label='Выбирать сервер сам'
                                disabled={
                                    auto.isPending ||
                                    pin.isPending ||
                                    !pool?.api_available
                                }
                            />
                        </div>
                        {poolRows.map(r => (
                            <PoolRow
                                key={r.node.tag}
                                name={r.node.name}
                                country={r.country}
                                latency={r.latency}
                                current={r.current}
                                excludedUntil={r.node.excluded_until}
                                avoidedExit={r.node.avoided_exit}
                                member={r.member}
                                busy={select.isPending || pin.isPending}
                                onSelect={() =>
                                    pickNode(r.node.tag, r.node.server_id)
                                }
                                onToggleMember={
                                    r.node.server_id >= 0
                                        ? () =>
                                              setMember.mutate({
                                                  id: r.node.server_id,
                                                  keep: !r.member,
                                              })
                                        : undefined
                                }
                                memberBusy={setMember.isPending}
                            />
                        ))}
                        {poolRows.length === 0 && (
                            <p className='py-4 text-[15px] text-muted-foreground'>
                                Ничего не нашлось
                            </p>
                        )}
                    </Group>

                    <div className='flex flex-col gap-4'>
                        <Group
                            title='Сайты'
                            footer={
                                sites?.unavailable ||
                                'Если сайт открывается не через все серверы пула или нужен из определённой страны, добавьте его сюда: панель проверит серверы и пустит сайт только через рабочие.'
                            }
                        >
                            {sites?.sites.map(site => (
                                <Row
                                    key={site.id}
                                    icon={
                                        site.lock ? (
                                            <IconTile
                                                color={
                                                    site.lock.blocked
                                                        ? '#ff453a'
                                                        : '#30d158'
                                                }
                                            >
                                                <IconLock
                                                    className='size-[17px]'
                                                    stroke={2.2}
                                                />
                                            </IconTile>
                                        ) : (
                                            <IconTile color='#ff9f0a'>
                                                <IconWorldWww
                                                    className='size-[17px]'
                                                    stroke={2.2}
                                                />
                                            </IconTile>
                                        )
                                    }
                                    label={siteLabel(site.domains)}
                                    hint={siteSummary(site)}
                                    onClick={() => setSiteId(site.id)}
                                    trailing={
                                        <IconChevronRight
                                            className='size-4 shrink-0 text-label-tertiary'
                                            stroke={2.6}
                                        />
                                    }
                                />
                            ))}
                            <Row
                                icon={
                                    <IconTile color='#0a84ff'>
                                        <IconPlus
                                            className='size-[17px]'
                                            stroke={2.4}
                                        />
                                    </IconTile>
                                }
                                label='Добавить сайт'
                                tone='tint'
                                disabled={!!sites?.unavailable}
                                onClick={() => setAddingSite(true)}
                            />
                        </Group>
                        {tiles}
                    </div>
                </div>
            )}

            {view === 'all' && (
                <>
                    {tiles}

                    {servers.length > 0 && (
                        <div className='flex flex-col gap-3'>
                            <SearchField
                                value={query}
                                onChange={setQuery}
                                className='lg:hidden'
                            />
                            <div
                                role='group'
                                aria-label='Страна'
                                className='-mx-4 flex gap-2 overflow-x-auto px-4 [mask-image:linear-gradient(to_right,transparent,black_16px,black_calc(100%-40px),transparent)] [-webkit-mask-image:linear-gradient(to_right,transparent,black_16px,black_calc(100%-40px),transparent)] [scrollbar-width:none]'
                            >
                                {['all', ...countries].map(c => (
                                    <button
                                        key={c}
                                        type='button'
                                        aria-pressed={c === country}
                                        onClick={() => setCountryFilter(c)}
                                        className={cn(
                                            'min-h-9 shrink-0 cursor-pointer select-none rounded-full px-4 text-[15px] tracking-[-0.24px] transition-colors',
                                            c === country
                                                ? 'bg-white font-semibold text-black'
                                                : 'border border-white/12 bg-white/6 font-medium hover:bg-white/10',
                                        )}
                                    >
                                        {c === 'all'
                                            ? 'Все'
                                            : countryName(c) || 'Без страны'}
                                    </button>
                                ))}
                            </div>
                        </div>
                    )}

                    <div className='flex flex-col gap-4 lg:block lg:columns-2 lg:gap-4'>
                        {groups.map(g => (
                            <Group
                                key={g.code}
                                title={groupTitle(g)}
                                className='lg:mb-4 lg:break-inside-avoid'
                            >
                                {g.list.map(s => (
                                    <ServerRow key={s.id} {...rowProps(s)} />
                                ))}
                            </Group>
                        ))}
                    </div>

                    {servers.length > 0 && groups.length === 0 && (
                        <p className='px-4 text-[15px] text-muted-foreground'>
                            Ничего не нашлось
                        </p>
                    )}
                </>
            )}

            <SubscriptionSheet
                open={sheetOpen}
                onClose={() => setSheetOpen(false)}
                subscriptions={subs}
                onAdd={payload => addSubscription.mutateAsync(payload)}
                onUpdate={payload => updateSubscription.mutateAsync(payload)}
                onRemove={id => removeSubscription.mutateAsync(id)}
            />
            <AddSiteSheet
                open={addingSite}
                onClose={() => setAddingSite(false)}
                onCreated={id => {
                    setAddingSite(false)
                    setSiteId(id)
                }}
            />
            <SiteSheet
                site={sites?.sites.find(s => s.id === siteId)}
                onClose={() => setSiteId(null)}
            />
        </>
    )
}

function matches(
    query: string,
    name: string,
    country?: string,
    subName?: string,
) {
    const q = query.trim().toLowerCase()
    return (
        !q ||
        name.toLowerCase().includes(q) ||
        countryName(country).toLowerCase().includes(q) ||
        (subName?.toLowerCase().includes(q) ?? false)
    )
}

// Latency never orders a list: every fresh ping would reshuffle it under the finger
function compareNames(a: string, b: string) {
    return a.localeCompare(b, 'ru', { numeric: true })
}

function siteLabel(domains: string[]) {
    return domains.length > 1
        ? `${domains[0]} и ещё ${domains.length - 1}`
        : domains[0]
}

function PoolRow({
    name,
    country,
    latency,
    current,
    excludedUntil,
    avoidedExit,
    member,
    busy,
    onSelect,
    onToggleMember,
    memberBusy,
}: {
    name: string
    country?: string
    latency: number
    current: boolean
    excludedUntil?: string
    avoidedExit?: PoolNode['avoided_exit']
    member: boolean
    busy: boolean
    onSelect: () => void
    onToggleMember?: () => void
    memberBusy: boolean
}) {
    const notes = [
        countryName(country),
        member && 'добавлен вручную',
        excludedUntil &&
            `не отвечал, вернётся в ${new Date(excludedUntil).toLocaleTimeString('ru', { hour: '2-digit', minute: '2-digit' })}`,
        avoidedExit &&
            `выход в ${avoidedExit.via}: ${countryName(avoidedExit.country) || avoidedExit.country}, автовыбор пропускает`,
    ].filter(Boolean)

    return (
        <div className='flex items-center gap-1'>
            <button
                type='button'
                onClick={onSelect}
                disabled={busy || current}
                className='flex min-h-[52px] min-w-0 flex-1 cursor-pointer items-center gap-3 py-2 text-left disabled:cursor-default'
            >
                <span className='min-w-0 flex-1'>
                    <span
                        className={cn(
                            'block break-words text-[17px] tracking-[-0.43px]',
                            (excludedUntil || avoidedExit) &&
                                'text-muted-foreground',
                        )}
                    >
                        {name}
                    </span>
                    {notes.length > 0 && (
                        <span className='mt-0.5 block text-[13px] text-muted-foreground'>
                            {notes.join(' · ')}
                        </span>
                    )}
                </span>
                <span
                    className={cn(
                        'shrink-0 text-right text-[15px] tabular-nums',
                        toneText[latencyTone(latency)],
                    )}
                >
                    {latency === 0 ? '' : latency < 0 ? '—' : `${latency} мс`}
                </span>
                <span className='flex w-6 justify-center'>
                    {current && (
                        <IconCheck
                            className='size-[18px] text-tint'
                            stroke={2.8}
                            aria-label='Сейчас используется'
                        />
                    )}
                </span>
            </button>
            {onToggleMember && (
                <MemberToggle
                    name={name}
                    member={member}
                    busy={memberBusy}
                    onToggle={onToggleMember}
                />
            )}
        </div>
    )
}

function MemberToggle({
    name,
    member,
    busy,
    onToggle,
}: {
    name: string
    member: boolean
    busy: boolean
    onToggle: () => void
}) {
    const Icon = member ? IconPinFilled : IconPin
    return (
        <button
            type='button'
            aria-label={
                member ? `Не держать ${name} в пуле` : `Держать ${name} в пуле`
            }
            aria-pressed={member}
            onClick={onToggle}
            disabled={busy}
            className={cn(
                'flex size-10 shrink-0 cursor-pointer items-center justify-center rounded-full disabled:opacity-50',
                member
                    ? 'text-tint'
                    : 'text-label-tertiary hover:text-muted-foreground',
            )}
        >
            <Icon className='size-[18px]' />
        </button>
    )
}

function groupTitle(g: CountryGroup) {
    return `${countryName(g.code) || 'Страна не определена'} · ${g.list.length}`
}

function byName(a: Server, b: Server) {
    if (a.active !== b.active) return a.active ? -1 : 1
    return compareNames(a.name, b.name)
}

function statusOf(server: Server) {
    if (server.active) return { label: 'Выбран', className: 'text-tint' }
    if (server.latency_ms === -1)
        return { label: 'Не отвечает', className: 'text-destructive' }
    if (server.pool_member)
        return {
            label: server.pool_tag ? 'В пуле · вручную' : 'Добавляется в пул…',
            className: 'text-muted-foreground',
        }
    if (server.pool_tag)
        return { label: 'В пуле', className: 'text-muted-foreground' }
    return null
}

const hostOf = (url: string) => url.replace(/^https?:\/\/([^/]+).*$/, '$1')

// Subscription links carry the account token, so only the host and both ends are shown
function maskUrl(url: string) {
    const m = url.match(/^https?:\/\/([^/]+)(\/.*)?$/)
    if (!m) return '…'
    const path = m[2] ?? ''
    return path.length > 16
        ? `${m[1]}${path.slice(0, 9)}…${path.slice(-4)}`
        : `${m[1]}${path}`
}

function SearchField({
    value,
    onChange,
    className,
}: {
    value: string
    onChange: (value: string) => void
    className?: string
}) {
    return (
        <label
            className={cn(
                'flex min-h-10 items-center gap-1.5 rounded-xl bg-fill px-2.5',
                className,
            )}
        >
            <IconSearch className='size-4 text-muted-foreground' stroke={2.2} />
            <span className='sr-only'>Поиск</span>
            <input
                type='search'
                value={value}
                onChange={e => onChange(e.target.value)}
                placeholder='Поиск'
                className='min-w-0 flex-1 bg-transparent text-[17px] tracking-[-0.43px] outline-none placeholder:text-muted-foreground'
            />
        </label>
    )
}

function ServerRow({
    server,
    showSub,
    busy,
    onSelect,
    onSetCountry,
    onToggleMember,
    memberBusy,
}: {
    server: Server
    showSub?: boolean
    busy: boolean
    onSelect: () => void
    onSetCountry: (country: string) => void
    onToggleMember?: () => void
    memberBusy: boolean
}) {
    const [editing, setEditing] = useState(false)
    const [value, setValue] = useState(serverCountry(server))
    const status = statusOf(server)
    const ping =
        server.latency_ms === 0
            ? ''
            : server.latency_ms < 0
              ? '—'
              : `${server.latency_ms} мс`

    if (editing) {
        return (
            <form
                className='flex min-h-12 items-center gap-2 py-2'
                onSubmit={e => {
                    e.preventDefault()
                    onSetCountry(value.trim().toUpperCase())
                    setEditing(false)
                }}
            >
                <span className='min-w-0 flex-1 truncate text-[17px]'>
                    {server.name}
                </span>
                <label className='sr-only' htmlFor={`country-${server.id}`}>
                    Код страны
                </label>
                <input
                    id={`country-${server.id}`}
                    value={value}
                    onChange={e =>
                        setValue(
                            e.target.value
                                .replace(/[^a-zA-Z]/g, '')
                                .slice(0, 2),
                        )
                    }
                    placeholder='NL'
                    autoFocus
                    className='h-9 w-14 rounded-lg bg-fill px-2 text-center text-[15px] uppercase outline-none'
                />
                <button
                    type='submit'
                    className='min-h-9 cursor-pointer px-2 text-[15px] font-semibold text-tint'
                >
                    Готово
                </button>
            </form>
        )
    }

    return (
        <div className='flex items-center gap-1'>
            <button
                type='button'
                onClick={onSelect}
                disabled={busy || server.active}
                className='flex min-h-[52px] min-w-0 flex-1 cursor-pointer items-center gap-3 py-2 text-left disabled:cursor-default'
            >
                <span className='min-w-0 flex-1'>
                    <span className='block break-words text-[17px] tracking-[-0.43px]'>
                        {server.name}
                    </span>
                    {(status || (showSub && server.subscription_name)) && (
                        <span
                            className={cn(
                                'mt-0.5 block text-[13px]',
                                status?.className ?? 'text-muted-foreground',
                            )}
                        >
                            {[
                                status?.label,
                                showSub && server.subscription_name,
                            ]
                                .filter(Boolean)
                                .join(' · ')}
                        </span>
                    )}
                </span>
                <span
                    className={cn(
                        'shrink-0 text-right text-[15px] tabular-nums',
                        toneText[latencyTone(server.latency_ms)],
                    )}
                >
                    {ping}
                </span>
                <span className='flex w-6 justify-center'>
                    {server.active && (
                        <IconCheck
                            className='size-[18px] text-tint'
                            stroke={2.8}
                            aria-label='Выбран'
                        />
                    )}
                </span>
            </button>
            <button
                type='button'
                aria-label={`Изменить страну для ${server.name}`}
                onClick={() => {
                    setValue(serverCountry(server))
                    setEditing(true)
                }}
                className='flex size-10 shrink-0 cursor-pointer items-center justify-center rounded-full text-label-tertiary hover:text-muted-foreground'
            >
                <IconPencil className='size-4' />
            </button>
            {onToggleMember && (
                <MemberToggle
                    name={server.name}
                    member={!!server.pool_member}
                    busy={memberBusy}
                    onToggle={onToggleMember}
                />
            )}
        </div>
    )
}

function SubscriptionSheet({
    open,
    onClose,
    subscriptions,
    onAdd,
    onUpdate,
    onRemove,
}: {
    open: boolean
    onClose: () => void
    subscriptions: SubscriptionItem[]
    onAdd: (payload: {
        name: string
        url: string
        use_in_pool: boolean
    }) => Promise<unknown>
    onUpdate: (payload: {
        id: string
        name?: string
        url?: string
        use_in_pool?: boolean
    }) => Promise<unknown>
    onRemove: (id: string) => Promise<unknown>
}) {
    const [name, setName] = useState('')
    const [url, setUrl] = useState('')
    const [useInPool, setUseInPool] = useState(true)
    const [saving, setSaving] = useState(false)
    const [busyId, setBusyId] = useState<string | null>(null)
    const [confirmDelete, setConfirmDelete] = useState<string | null>(null)
    const [copiedId, setCopiedId] = useState<string | null>(null)
    const [error, setError] = useState('')

    useEffect(() => {
        if (!open) return
        setName('')
        setUrl('')
        setUseInPool(true)
        setError('')
        setConfirmDelete(null)
    }, [open])

    const valid = /^https?:\/\/\S+$/.test(url.trim())

    const submit = async () => {
        if (!valid || saving) return
        setSaving(true)
        setError('')
        try {
            await onAdd({
                name: name.trim(),
                url: url.trim(),
                use_in_pool: useInPool,
            })
            setName('')
            setUrl('')
            setUseInPool(true)
            if (subscriptions.length === 0) onClose()
        } catch (e) {
            setError(
                e instanceof Error
                    ? e.message
                    : 'Не удалось загрузить подписку',
            )
        } finally {
            setSaving(false)
        }
    }

    const paste = async () => {
        try {
            setUrl((await navigator.clipboard.readText()).trim())
        } catch {
            setError(
                'Браузер не дал прочитать буфер обмена — вставьте ссылку вручную',
            )
        }
    }

    const copy = async (sub: SubscriptionItem) => {
        await navigator.clipboard?.writeText(sub.url)
        setCopiedId(sub.id)
        setTimeout(() => setCopiedId(c => (c === sub.id ? null : c)), 1500)
    }

    const togglePool = async (sub: SubscriptionItem, next: boolean) => {
        setBusyId(sub.id)
        setError('')
        try {
            await onUpdate({ id: sub.id, use_in_pool: next })
        } catch (e) {
            setError(e instanceof Error ? e.message : 'Не удалось обновить')
        } finally {
            setBusyId(null)
        }
    }

    const del = async (id: string) => {
        if (confirmDelete !== id) {
            setConfirmDelete(id)
            return
        }
        setBusyId(id)
        setError('')
        try {
            await onRemove(id)
            setConfirmDelete(null)
        } catch (e) {
            setError(e instanceof Error ? e.message : 'Не удалось удалить')
        } finally {
            setBusyId(null)
        }
    }

    return (
        <Sheet
            open={open}
            onClose={onClose}
            title={subscriptions.length > 1 ? 'Подписки' : 'Подписка'}
            done={
                valid
                    ? {
                          label: saving ? 'Загружаю…' : 'Добавить',
                          onClick: submit,
                          disabled: saving,
                      }
                    : undefined
            }
        >
            <Group
                title='Добавить подписку'
                footer={
                    error ? (
                        <span className='text-destructive'>{error}</span>
                    ) : (
                        'Можно добавить несколько подписок. Если выключить «В общем пуле», серверы этой подписки будут доступны во вкладке «Сайты» и для ручного выбора, не попадая в основной пул.'
                    )
                }
            >
                <form
                    className='flex min-h-[52px] items-center gap-2'
                    onSubmit={e => {
                        e.preventDefault()
                        submit()
                    }}
                >
                    <label htmlFor='subscription-url' className='sr-only'>
                        Ссылка на подписку
                    </label>
                    <input
                        id='subscription-url'
                        type='url'
                        inputMode='url'
                        autoComplete='off'
                        value={url}
                        onChange={e => setUrl(e.target.value)}
                        placeholder='https:// ссылка на подписку'
                        className='min-w-0 flex-1 bg-transparent text-[17px] tracking-[-0.43px] outline-none placeholder:text-label-tertiary'
                    />
                    {!url && (
                        <button
                            type='button'
                            onClick={paste}
                            className='min-h-9 shrink-0 cursor-pointer rounded-full bg-fill px-3 text-[15px] font-medium text-tint'
                        >
                            Вставить
                        </button>
                    )}
                </form>
                <div className='flex min-h-[52px] items-center gap-2'>
                    <label htmlFor='subscription-name' className='sr-only'>
                        Название подписки
                    </label>
                    <input
                        id='subscription-name'
                        type='text'
                        autoComplete='off'
                        value={name}
                        onChange={e => setName(e.target.value)}
                        placeholder='Название (необязательно)'
                        className='min-w-0 flex-1 bg-transparent text-[17px] tracking-[-0.43px] outline-none placeholder:text-label-tertiary'
                    />
                </div>
                <Row
                    label='Использовать в общем пуле'
                    trailing={
                        <Switch
                            checked={useInPool}
                            onChange={setUseInPool}
                            label='Использовать в общем пуле'
                        />
                    }
                />
                {valid && (
                    <Row
                        label={saving ? 'Загружаю…' : 'Добавить подписку'}
                        tone='tint'
                        disabled={saving}
                        onClick={submit}
                    />
                )}
            </Group>

            {subscriptions.map(sub => {
                const subUpdated = timeAgo(sub.last_updated)
                const busy = busyId === sub.id
                return (
                    <Group
                        key={sub.id}
                        title={sub.name}
                        footer={
                            sub.last_error ? (
                                <span className='text-destructive'>
                                    Ошибка обновления: {sub.last_error}
                                </span>
                            ) : undefined
                        }
                    >
                        <Row
                            label={
                                <span className='block truncate font-mono text-[15px]'>
                                    {maskUrl(sub.url)}
                                </span>
                            }
                            hint={`${sub.server_count} серверов${subUpdated ? ` · обновлена ${subUpdated} назад` : ''}`}
                            trailing={
                                <button
                                    type='button'
                                    onClick={() => copy(sub)}
                                    className='min-h-9 shrink-0 cursor-pointer px-1 text-[15px] text-tint'
                                >
                                    {copiedId === sub.id
                                        ? 'Скопировано'
                                        : 'Скопировать'}
                                </button>
                            }
                        />
                        <Row
                            label='В общем пуле'
                            trailing={
                                <Switch
                                    checked={sub.use_in_pool}
                                    onChange={next => togglePool(sub, next)}
                                    label={`Использовать ${sub.name} в общем пуле`}
                                    disabled={busy}
                                />
                            }
                        />
                        <Row
                            label={
                                confirmDelete === sub.id
                                    ? 'Точно удалить?'
                                    : 'Удалить подписку'
                            }
                            tone='destructive'
                            disabled={busy}
                            onClick={() => del(sub.id)}
                        />
                    </Group>
                )
            })}
        </Sheet>
    )
}
