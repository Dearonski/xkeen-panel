export type Server = {
    id: number
    name: string
    address: string
    port: number
    protocol: 'vless' | 'vmess' | 'trojan' | 'shadowsocks'
    active: boolean
    latency_ms: number
    country?: string
    country_override?: string
    last_checked?: string
    pool_tag?: string
    pool_member?: boolean
    subscription_id?: string
    subscription_name?: string
    exclude_from_pool?: boolean
}

export type Status = {
    connected: boolean
    internet: boolean
    proxy_checked: boolean
    xray_running: boolean
    restarting: boolean
    current_server: string
    protocol: string
    latency_ms: number
    uptime: string
    last_check: string
    watchdog_active: boolean
    panel_version: string
    core: 'xray' | 'mihomo'
    mode: string
    xkeen_version: string
    generation: number
}

export type PoolStatus = {
    mode: 'single' | 'pool'
    core: string
    balancer_tag?: string
    pool_tags?: string[]
    proxy_tags?: string[]
    pinned_tag?: string
    pin_manual?: boolean
    pin_note?: string
    current_tag?: string
    api_available?: boolean
    nodes?: PoolNode[]
    members_missing?: number
}

export type PoolNode = {
    tag: string
    server_id: number
    name: string
    address: string
    port: number
    country?: string
    latency_ms: number
    excluded_until?: string
    avoided_exit?: { via: string; ip: string; country: string }
    member?: boolean
}

export type SiteNode = {
    key: string
    tag: string
    server_id: number
    name: string
    country?: string
    state: 'ok' | 'fail' | 'unknown'
    status?: number
    error?: string
    ms?: number
    exit_ip?: string
    exit_country?: string
    split_exit?: boolean
}

export type SiteLock = {
    node: string
    name: string
    exit_ip: string
    country: string
    locked_at: string
    blocked: boolean
    reason?: string
    blocked_at?: string
    verified_at?: string
    live: boolean
}

export type Site = {
    id: number
    domains: string[]
    ips: string[]
    check_url: string
    country_pattern?: string
    lock?: SiteLock
    checked_at?: string
    checking: boolean
    passing: number
    nodes: SiteNode[]
    source?: SiteSource
    fallback: boolean
    sticky?: string
}

export type SiteSource = {
    subscriptions?: string[]
    countries?: string[]
    nodes?: string[]
}

export type SiteSourceOptions = {
    subscriptions?: {
        id: string
        name: string
        servers: number
        use_in_pool: boolean
    }[]
    countries: { code: string; servers: number }[]
    servers: {
        key: string
        server_id: number
        name: string
        country?: string
        exit_country?: string
        latency_ms: number
        subscription_id?: string
        subscription_name?: string
    }[]
}

export type SitesResponse = {
    unavailable: string
    sites: Site[]
}

export type PoolSyncResult = {
    success: boolean
    changed: boolean
    added?: string[]
    removed?: string[]
    replaced?: string[]
    live: boolean
    restarting: boolean
}

export type SettingsResponse = {
    path: string
    settings: Record<string, any>
}

export type ListResponse = {
    path: string
    kind: 'ports' | 'ips'
    content: string
}

export type SelfTestResult = {
    success: boolean
    core: string
    output: string
    error?: string
}

export type SubscriptionItem = {
    id: string
    name: string
    url: string
    use_in_pool: boolean
    last_updated?: string
    last_error?: string
    server_count: number
}

export type SubscriptionInfo = {
    url: string
    last_updated: string
    server_count: number
    subscriptions?: SubscriptionItem[]
}

export type AuthStatus = {
    setup_required: boolean
    passkey_enabled?: boolean
}

export type SetupResponse = {
    totp_secret: string
    totp_qr: string
}

export type TokenResponse = {
    token: string
}

export type ApiError = {
    error: string
}

export type UpdateState = {
    current: string
    latest?: {
        tag: string
        notes: string
        url: string
        published_at: string
    }
    available: boolean
    supported: boolean
    reason?: string
    auto: boolean
    auto_hour: number
    skip?: string
    updating: boolean
    last_check?: string
    check_error?: string
    apply_error?: string
    failed_start?: string
}

export type Device = {
    mac: string
    name: string
    ip?: string
    active: boolean
    registered: boolean
    segment?: string
    policy?: string
    via?: 'host' | 'segment'
    vpn: boolean
}

export type DevicesResponse = {
    policy_found: boolean
    new_devices_vpn: boolean
    policy?: { name: string; description: string; mark: string }
    devices: Device[]
}

export type CoreUpdateState = {
    current: string
    latest?: {
        tag: string
        notes: string
        url: string
        published_at: string
    }
    available: boolean
    supported: boolean
    reason?: string
    updating: boolean
    step?: string
    last_check?: string
    check_error?: string
    apply_error?: string
}

export type InfraUpdateState = {
    xkeen: {
        current: string
        latest?: {
            tag: string
            notes: string
            url: string
            published_at: string
        }
        available: boolean
        supported: boolean
        reason?: string
        updating: boolean
        last_check?: string
        check_error?: string
        apply_error?: string
    }
    geo: {
        files: number
        updated_at?: string
        schedule?: string
        supported: boolean
        reason?: string
        updating: boolean
        apply_error?: string
    }
}
