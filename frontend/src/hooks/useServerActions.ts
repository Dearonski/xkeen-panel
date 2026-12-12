import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '@/lib/api'
import type { Server, Status } from '@/types'

export function useServerActions() {
    const qc = useQueryClient()
    const refreshAll = () => {
        qc.invalidateQueries({ queryKey: ['servers'] })
        qc.invalidateQueries({ queryKey: ['status'] })
        qc.invalidateQueries({ queryKey: ['pool'] })
        qc.invalidateQueries({ queryKey: ['subscription'] })
        qc.invalidateQueries({ queryKey: ['site-sources'] })
    }

    const select = useMutation({
        mutationFn: (id: number) =>
            api.post<{ restarting?: boolean }>('/api/servers/select', { id }),
        onMutate: id =>
            qc.setQueryData<Server[]>(['servers'], old =>
                old?.map(s => ({ ...s, active: s.id === id })),
            ),
        onSuccess: res => {
            if (res.restarting) {
                qc.setQueryData<Status>(['status'], old =>
                    old ? { ...old, restarting: true } : old,
                )
            }
        },
        onSettled: refreshAll,
    })

    const auto = useMutation({
        mutationFn: () => api.post('/api/pool/auto'),
        onSettled: refreshAll,
    })

    // Turning auto off keeps whatever node traffic uses now, only as a manual pick
    const pin = useMutation({
        mutationFn: (tag: string) => api.post('/api/pool/pin', { tag }),
        onSettled: refreshAll,
    })

    const refreshSubscription = useMutation({
        mutationFn: () => api.post('/api/subscription/refresh'),
        onSettled: refreshAll,
    })

    const setSubscription = useMutation({
        mutationFn: (url: string) => api.post('/api/subscription', { url }),
        onSettled: refreshAll,
    })

    const addSubscription = useMutation({
        mutationFn: (payload: {
            name: string
            url: string
            use_in_pool: boolean
        }) => api.post('/api/subscriptions', payload),
        onSettled: refreshAll,
    })

    const updateSubscription = useMutation({
        mutationFn: ({
            id,
            ...payload
        }: {
            id: string
            name?: string
            url?: string
            use_in_pool?: boolean
        }) => api.put(`/api/subscriptions/${encodeURIComponent(id)}`, payload),
        onSettled: refreshAll,
    })

    const removeSubscription = useMutation({
        mutationFn: (id: string) =>
            api.del(`/api/subscriptions/${encodeURIComponent(id)}`),
        onSettled: refreshAll,
    })

    const setCountry = useMutation({
        mutationFn: ({ id, country }: { id: number; country: string }) =>
            api.post('/api/servers/country', { id, country }),
        onSettled: () => qc.invalidateQueries({ queryKey: ['servers'] }),
    })

    const setMember = useMutation({
        mutationFn: ({ id, keep }: { id: number; keep: boolean }) =>
            api.post('/api/pool/members', { server_id: id, keep }),
        onMutate: ({ id, keep }) =>
            qc.setQueryData<Server[]>(['servers'], old =>
                old?.map(s => (s.id === id ? { ...s, pool_member: keep } : s)),
            ),
        onSettled: () => {
            refreshAll()
            qc.invalidateQueries({ queryKey: ['sites'] })
        },
    })

    return {
        select,
        auto,
        setMember,
        pin,
        refreshSubscription,
        setSubscription,
        addSubscription,
        updateSubscription,
        removeSubscription,
        setCountry,
    }
}
