import {useState} from 'react'
import {Textarea, TextInput, Title} from '@mantine/core'
import {Button, Group, Stack, Text} from './ui'
import {AcceptLearning, ApplyLearnings, EditLearning, Learnings as ListLearnings, RejectLearning, RejectLearningCategory, RejectSimilarLearnings} from '../wailsjs/go/ui/App'
import {ui} from '../wailsjs/go/models'
import {Nav, errMsg} from './components'
import {useData} from './util'

export function LearningsPage({nav}: {nav: Nav}) {
    const {data, error, reload} = useData(ListLearnings, [])
    const groups: Record<string, ui.LearningRow[]> = {}
    data?.forEach(l => (groups[l.repo || '(personal)'] ||= []).push(l))
    return (
        <Stack style={{maxWidth: 1000}}>
            <Title order={3}>Learnings</Title>
            {error && <Text tone="danger">{error}</Text>}
            <Group gap="xs">
                {['placeholder', 'personal-env'].map(c => (
                    <Button key={c} size="xs" variant="secondary" tone="danger" onClick={() => RejectLearningCategory(c).then(reload, errMsg)}>Reject all {c}</Button>
                ))}
            </Group>
            {data?.length === 0 && <Text tone="muted">Nothing proposed.</Text>}
            {Object.keys(groups).sort().map(repo => (
                <Stack key={repo} gap="xs">
                    <Group justify="between">
                        <Title order={5}>{repo}</Title>
                        {repo !== '(personal)' && groups[repo].some(l => l.status === 'accepted') && (
                            <Button size="xs" onClick={() => ApplyLearnings(repo).then(k => k && nav({name: 'task', key: k}), errMsg)}>Apply to {repo}</Button>
                        )}
                    </Group>
                    {groups[repo].map(l => <LearningItem key={l.id} l={l} reload={reload}/>)}
                </Stack>
            ))}
        </Stack>
    )
}

function LearningItem({l, reload}: {l: ui.LearningRow; reload: () => void}) {
    const [body, setBody] = useState(l.body)
    const [target, setTarget] = useState(l.target ?? (l.repo ? 'local' : 'CLAUDE.md'))
    const done = () => reload()
    return (
        <Group wrap={false} gap="xs" align="start">
            <Text size="xs" tone="muted" title="Learning ID, as in `conveyor learning reject ID`" style={{minWidth: 32}}>#{l.id}</Text>
            <Textarea style={{flex: 1}} autosize minRows={3} maxRows={8} value={body} onChange={e => setBody(e.target.value)}/>
            <Button size="xs" variant="secondary" disabled={body === l.body} onClick={() => EditLearning(l.id, body).then(done, errMsg)}>Save</Button>
            <TextInput size="xs" w={110} title="local = Conveyor's LEARNINGS.md for this repo, loaded into its tasks; a repo file (CLAUDE.md) = PR via Apply" value={target} onChange={e => setTarget(e.target.value)}/>
            <Button size="xs" tone={l.status === 'accepted' ? 'success' : undefined} disabled={l.status === 'accepted' && target === l.target} onClick={() => AcceptLearning(l.id, target).then(done, errMsg)}>
                {l.status === 'accepted' ? 'Accepted' : 'Accept'}
            </Button>
            <Button size="xs" variant="secondary" tone="danger" onClick={() => RejectLearning(l.id).then(done, errMsg)}>Reject</Button>
            <Button size="xs" variant="secondary" tone="danger" title="Reject every proposed learning starting with the same 40 characters" onClick={() => RejectSimilarLearnings(l.id).then(done, errMsg)}>Reject similar</Button>
        </Group>
    )
}
