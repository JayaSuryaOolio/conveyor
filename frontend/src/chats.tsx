import {Anchor, Title} from '@mantine/core'
import {Group, Stack, Text} from './ui'
import {ChatRuns} from '../wailsjs/go/ui/App'
import {Nav, StatusBadge, Time} from './components'
import {useData} from './util'

/** Runs of repo-less tasks (Slack chats, Jira DM triage), newest first. A row opens its task page, which has the session log and terminal. */
export function ChatsPage({nav}: {nav: Nav}) {
    const {data, error} = useData(ChatRuns, [])
    return (
        <Stack style={{maxWidth: 1000}}>
            <Title order={3}>Chats &amp; Runs</Title>
            {error && <Text tone="danger">{error}</Text>}
            {data?.length === 0 && <Text tone="muted">No runs of repo-less tasks yet.</Text>}
            {data?.map(r => (
                <Stack key={r.run_id} gap={2}>
                    <Group gap="xs" wrap={false}>
                        <StatusBadge status={r.status === 'launching' || r.status === 'running' ? 'running' : r.task_status}/>
                        <Anchor component="button" size="sm" underline="hover" onClick={() => nav({name: 'task', key: r.key})}>{r.key} · {r.title}</Anchor>
                        <Time iso={r.started_at}/>
                        <Text size="xs" tone="muted">run {r.run_id}{r.runner ? ' · ' + r.runner : ''}</Text>
                    </Group>
                    {r.summary && <Text size="xs" tone="muted" clamp={2}>{r.summary}</Text>}
                </Stack>
            ))}
        </Stack>
    )
}
