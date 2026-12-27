import {useEffect, useState} from 'react'
import {RunMap} from '../wailsjs/go/ui/App'
import {transcript} from '../wailsjs/go/models'
import {Text} from './ui'

const COLOR: Record<string, string> = {
    You: 'grape', Model: 'violet', Files: 'blue', Shell: 'teal', Network: 'orange',
    Agents: 'pink', Skills: 'lime', Hooks: 'gray', Memory: 'yellow',
}
const col = (s: string) => `var(--mantine-color-${COLOR[s] ?? 'gray'}-6)`
const dur = (ms: number) => ms < 1000 ? ms + 'ms' : ms < 60000 ? (ms / 1000).toFixed(1) + 's' : Math.floor(ms / 60000) + 'm ' + Math.round(ms % 60000 / 1000) + 's'
const W = 720, BOX = W / 9, LANE = 14, LABEL = 64

/** What a run did, lot-map style: a count per station (red = failed), then a timeline of its tool calls with one lane per station. Re-fetched 3s after each load while the run is active. */
export function RunMapView({runID, active}: {runID: number; active: boolean}) {
    const [m, setM] = useState<transcript.RunMap>()
    const [err, setErr] = useState('')
    useEffect(() => {
        // Each load re-reads the whole transcript, so the next one waits for the last to finish.
        let stop = false, timer: ReturnType<typeof setTimeout>
        const load = () => RunMap(runID).then(r => { if (!stop) { setM(r); setErr('') } }, e => { if (!stop) setErr(String(e)) })
            .finally(() => { if (!stop && active) timer = setTimeout(load, 3000) })
        load()
        return () => { stop = true; clearTimeout(timer) }
    }, [runID, active])
    if (!m) return err ? <Text size="xs" tone="muted">{err}</Text> : null
    if (!m.steps.length && !m.stations.some(s => s.count)) return <Text size="xs" tone="muted">No map for this run.</Text>
    const lanes = m.stations.map(s => s.name)
    const t = (s: transcript.Step) => Date.parse(s.at) || 0 // 0 = no time: drawn at the start
    const ts = m.steps.map(t).filter(Boolean)
    const start = ts.length ? Math.min(...ts) : 0, end = Math.max(...m.steps.map(s => t(s) + s.ms), start + 1)
    const x = (ms: number) => LABEL + (Math.max(ms, start) - start) / (end - start) * (W - LABEL)
    const top = 52, rows = m.steps.length ? lanes.length : 0 // no steps: stations only
    return (
        <svg viewBox={`0 0 ${W} ${rows ? top + rows * LANE + 16 : 46}`} width="100%" style={{maxWidth: W, fontSize: 11}} role="img" aria-label="Run map">
            {m.stations.map((s, i) => (
                <g key={s.name} transform={`translate(${i * BOX},0)`} opacity={s.count ? 1 : 0.4}>
                    <rect x={2} y={2} width={BOX - 4} height={40} rx={6} fill="none" stroke={col(s.name)} strokeWidth={1.5}/>
                    <text x={BOX / 2} y={18} textAnchor="middle" fill="currentColor">{s.name}</text>
                    <text x={BOX / 2} y={34} textAnchor="middle" fill="currentColor" fontWeight={600}>
                        {s.count}{s.failed > 0 && <tspan fill="var(--mantine-color-red-6)"> ✕{s.failed}</tspan>}
                    </text>
                    {s.name === 'Model' && m.model && <title>{m.model}</title>}
                </g>
            ))}
            {lanes.slice(0, rows).map((n, i) => (
                <g key={n}>
                    <text x={0} y={top + i * LANE + 10} fill="currentColor" opacity={0.6}>{n}</text>
                    <line x1={LABEL} x2={W} y1={top + i * LANE + LANE / 2} y2={top + i * LANE + LANE / 2} stroke="currentColor" opacity={0.08}/>
                </g>
            ))}
            {m.steps.map((s, i) => {
                const y = top + lanes.indexOf(s.station) * LANE + 2
                return (
                    <rect key={i} x={x(t(s))} y={y} height={LANE - 4} rx={2} width={Math.max(2, x(t(s) + s.ms) - x(t(s)))}
                          fill={s.failed ? 'var(--mantine-color-red-6)' : col(s.station)}>
                        <title>{`${s.label} · ${s.ms ? dur(s.ms) : 'no result'}${s.failed ? ' · failed' : ''}`}</title>
                    </rect>
                )
            })}
            {rows > 0 && <>
                <text x={LABEL} y={top + rows * LANE + 12} fill="currentColor" opacity={0.6}>{m.steps.length} steps</text>
                <text x={W} y={top + rows * LANE + 12} textAnchor="end" fill="currentColor" opacity={0.6}>{dur(end - start)}</text>
            </>}
        </svg>
    )
}
