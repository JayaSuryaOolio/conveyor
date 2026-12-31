# Claude cloud, Claude Duet and Conveyor: comparison and a proposed day

Research for CV-282A, done 2026-12-21. The question: for one developer on the Accounts team, whose
work runs from a Jira card to a merged GitHub PR, what do Claude cloud and Claude Duet cover, what
does Conveyor still add, and what should a working day look like.

Sources are Anthropic's own docs, changelog and help centre, and this repo's `docs/guide.md` and
`docs/slack.md`. Links are in [Sources](#sources). **UNVERIFIED** marks anything the pages did not
state. Nothing here was tested hands-on: no cloud session or Duet task was run for this document.

"claude-duet" has two meanings. This document is about **Claude Duet**, Anthropic's always-on agent
app. The npm package `claude-duet` (EliranG, shared Claude Code sessions for two developers) is a
different thing and is not covered.

## Short answer

- **Claude Duet does not replace Conveyor.** It is a proactive assistant for mail, calendar,
  documents and errands. Its docs name no GitHub or Jira connector and say nothing about pull
  requests. Its one link to code is that it can start a Claude Code session and message it.
- **Claude cloud overlaps with about half of Conveyor**: running a task away from the laptop,
  pushing a branch, and fixing CI failures and review comments on the PR. It is the better choice
  when the laptop is closed and the repo builds from the public internet.
- **Conveyor still owns the part before the code**: the Jira intake and triage, the Approach you
  approve, recorded decisions, task relations and stacks, and work that needs your machine's
  network (VPN, private registries, local services).
- **Suggested split:** Conveyor stays the board and the gate. Claude cloud becomes an optional place
  to run a task, and its PR auto-fix can replace Conveyor's review loop where the org has the
  Claude GitHub App. Duet is a morning brief at most.

## Comparison

| | Claude cloud (Claude Code cloud sessions) | Claude Duet | Conveyor |
|---|---|---|---|
| **What it does** | Runs a Claude Code session on a fresh Ubuntu VM with the repo cloned. Pushes a branch; you create the PR from claude.ai/code. Can watch a PR and fix CI failures and review comments (auto-fix). | A separate app (iOS, Android, Mac, claude.ai/duet) where Claude acts first: a morning brief, checks of connected apps every few hours, tasks and routines you hand it. Out of research preview 10 Dec 2026. | A local kanban. One task is one git worktree and a real Claude Code background session. A comment starts the next run. Watches the PR until it merges. |
| **How work starts** | claude.ai/code, mobile, desktop app, `claude --cloud "<task>"`, scheduled tasks. Scheduled-task triggers: schedule, HTTP API, GitHub PR and release events. A Jira event as a trigger is UNVERIFIED (not in the list). | It picks work up from connected apps, or you ask. | Board, CLI, Slack DM, cron automations, `conveyor import jira --jql`, Jira epic polling. |
| **Where it runs** | Anthropic-managed VM, or a self-hosted environment inside your network (public beta). | Its own cloud VM with its own browser. Laptop and phone can be off. | Your Mac, or `conveyor serve` on a machine that stays on. |
| **Networking** | Levels: None, Limited (default, package managers allowed), Full. GitHub goes through a proxy that keeps credentials outside the VM. Private networks, VPN and internal registries are not reachable unless self-hosted. | Public web through its browser. Cannot see files on your computer except ones you attach; the Mac app can use apps and folders you allow. Private network access: not stated. | Whatever your machine reaches: VPN, private registries, local Docker and Tilt, your logged-in `gh`, `twg` and AWS profiles. |
| **Connectors** | GitHub App or local `gh` token. Built-in GitHub tools (issues, PRs, diffs, comments); `gh pr` and `gh issue` are blocked by the proxy, `gh api` REST works. claude.ai connectors (MCP) reach cloud sessions, including Atlassian (Jira create, edit, transition, comment, JQL, with your Jira permissions). Local `.mcp.json` servers do not. | Gmail, Google Calendar and Drive, Slack (limited), QuickBooks, HubSpot, Docusign, Calendly and others; "over 15,000 connectors and plugins". GitHub, Jira and MCP: not stated. Can start and message Claude Code sessions (asks first; a Team owner controls it). | Your CLIs: `gh` for PRs, `twg` for Jira, Slack over Socket Mode with your own private app. Manifest connectors wrap any shell command. No hosted connectors. |
| **Approval gates** | Sessions run in auto mode: a classifier allows or blocks each action, and repeated blocks wait for a person. No plan-approval step of its own. The PR is the gate; merging follows GitHub branch rules. Claude Ship adds Code Review (comments, never approves or blocks), PR Steward (pushes fixes; refuses to approve) and Claude Approvals (`.claude/approvals.yml`; can post an approving review where the policy allows). | Asks before important actions (send, pay, delete) with a card showing action, destination and content. Small changes and some routine steps go ahead without asking. Standing rules in Settings; payments always ask. | First run posts an Approach and stops in `needs_you` until you ack. A completion gate checks commit, push, PR and tests before `done`. Epics wait at a plan gate. Agents run with `bypassPermissions` inside the worktree. A human merges. |
| **Cost** | Counts against the same plan limits as all your Claude use (Pro, Max, Ultra, Team, Enterprise seats with Claude Code). No separate VM charge. Code Review, PR Steward and Approvals are billed as usage credits, separate from the plan. | No extra cost on Pro, Max, Ultra, Team. Uses the same plan limits; the brief and background checks count toward the weekly limit. | Free. Sessions use your Claude Code subscription on your machine. |
| **Status and limits** | Scheduled tasks: research preview. Self-hosted environments, PR Steward, Approvals: public beta. Code Review: GA on Team and Enterprise. GitHub only for pushing results. Teleport is one way (cloud to local). | Not in the EEA, UK or Switzerland. Enterprise is a private beta. On Team, an owner turns it on. Can misread a thread or misjudge urgency. | One operator, one machine. Stops when the machine sleeps unless `serve` runs elsewhere. |

## What Conveyor still adds

1. **The gate before the code.** Cloud sessions and Duet both start working from a prompt. Conveyor's
   first run is an Approach that waits for your ack, and the ack is stored as decisions that every
   later run reads. `docs/research/cv-117b-117i-study.md` measured about 8 PR rounds for tasks that
   skipped this.
2. **Your network.** Accounts work that needs the VPN, a private registry or a local stack runs
   where those already work. The cloud equivalent is a self-hosted environment, which is an org
   decision and still in beta.
3. **Jira as the front door.** Conveyor imports cards with `twg` and polls Jira epics. The planned
   DM-to-inbox pipeline (CV-282F) adds triage and a propose-then-wait step. Cloud scheduled tasks
   have no Jira trigger in their docs; a schedule plus the Atlassian connector could poll instead.
4. **Structure across tasks.** Parent and sub-tasks, `blocks` links, stacked branches, epics, task
   messages, learnings. Cloud sessions are independent of each other.
5. **Repo-native, attachable sessions.** The session is a normal Claude Code session in a normal
   checkout, with your local skills, agents and MCP servers. You can attach to it.

## What Claude cloud does better

1. **Laptop closed.** No `conveyor serve` box to keep up.
2. **PR follow-through.** Auto-fix and PR Steward react to CI failures and review comments from
   GitHub events. Conveyor does the same with `pr-sweep` and the review-webhook listener, which
   needs `gh webhook forward` and repo admin.
3. **Connectors without CLIs.** Jira and other tools arrive as hosted connectors with your
   permissions, with no local login to keep alive.
4. **GitHub-event and API triggers** for scheduled tasks.

## Open questions for the owner

These decide how much of the cloud column is usable, and none can be answered from docs:

- Does the Oolio GitHub org have, or allow, the Claude GitHub App? Auto-fix and Claude Ship need it.
- Is the Atlassian connector enabled for the org's Claude workspace?
- Do the accounts and events repos build and test with only public network access?
- Which Claude plan is the seat on, and has an owner turned Duet on?

## Proposed day

This uses what exists today. Steps that depend on unbuilt work name the task.

| When | You | Agents | Approval sits with |
|---|---|---|---|
| Start of day, 10 min | Open Conveyor Focus (or the Slack Home tab). Read the triage proposals for new Jira cards. | Overnight: Conveyor pulled cards assigned to you and proposed, per card, take up, reply, or redirect. Today this is `conveyor import jira --jql` on a cron automation; triage is CV-282F. | **You**: accept, redirect or drop each card. Nothing is written to Jira before this. |
| Next 20 min | Read each Approach: which module, which existing API, what names. Ack or correct in one comment. | First runs post an Approach and stop. | **You**: the Approach ack. This is the one gate that should never be delegated. |
| Morning | Your own deep work. Answer `needs_you` questions when Slack pings. | Build runs in worktrees, up to `max_parallel`. Each ends with commit, push, PR and a review loop by a fresh subagent. | Completion gate (automatic). |
| After lunch, 30 min | Read the first diff of each new PR yourself, before the bots. | Bot review comments and CI failures come back to the task and are fixed. Where the Claude GitHub App is allowed, hand this loop to cloud auto-fix instead and let Conveyor only watch for the merge. | **You**: the first-diff read. Reviewers: GitHub approval. |
| Afternoon | Merge approved PRs. Batch feedback into one comment per task. | Follow-up runs. Stacked sub-tasks rebuild on their blockers. | **You** and branch protection: merge. Agents do not merge. |
| Away from the desk | Reply to tasks from the Slack DM. For a task that needs no private network, start it with `claude --cloud` and pull it back later with `claude --teleport`. | Cloud session pushes a branch. | PR, as above. |
| End of day, 5 min | Accept or reject proposed learnings. Check nothing sits in `needs_you`. | Jira write-back for merged work. | **You**: learnings. |

Where Duet fits: only as the morning brief over mail, calendar and Slack, if an owner enables it.
It should not hold the Jira or GitHub steps, because its docs do not show it can do them, and its
"acts first" model is the opposite of the propose-then-wait rule this workflow depends on.

Three approvals stay yours all day: **take the card, ack the Approach, merge the PR.** Everything
between them can run without you.

## Sources

Claude cloud:
- https://code.claude.com/docs/en/claude-code-on-the-web.md
- https://code.claude.com/docs/en/cloud-environments.md
- https://code.claude.com/docs/en/self-hosted-environments.md
- https://code.claude.com/docs/en/scheduled-tasks.md
- https://code.claude.com/docs/en/mcp.md
- https://www.claude.com/connectors/atlassian
- https://code.claude.com/docs/en/claude-ship.md
- https://code.claude.com/docs/en/approvals.md
- https://code.claude.com/docs/en/pr-steward-security.md
- https://code.claude.com/docs/en/code-review.md
- https://code.claude.com/docs/en/code-review-costs.md
- https://claude.com/pricing

Claude Duet:
- https://claude.com/changelog/claude-duet-research-preview
- https://claude.com/changelog/claude-duet-out-of-research-preview
- https://claude.com/resources/articles/claude-duet
- https://claude.com/resources/articles/claude-duet-waitlist-lifted
- https://claude.com/resources/articles/claude-duet-safety-privacy-and-security
- https://support.claude.com/en/articles/17631495-get-started-with-claude-duet

Conveyor: `docs/guide.md`, `docs/slack.md`, `docs/research/cv-117b-117i-study.md`, and the CV-282
thread for the planned Jira pipeline.
