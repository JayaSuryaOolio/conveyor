# Chat bridge (Slack today)

**Modular:** `internal/chat` is transport-neutral (event cursor, status filter, comment/move/list
logic, on/off). A transport is ~3 methods (`chat.Transport`: `Ready`, `Send(Msg)`, `Listen`) and is
registered in `dispatch.go`. Slack is the only one; Teams/Telegram/WhatsApp = a new package that
implements `Transport`, plus one map entry. Hot path is unchanged (poll a local table, one HTTP post),
so the abstraction costs nothing at runtime.

**User-configurable** (`conveyor config set …`, re-read every few seconds, no restart):
- `chat_enabled` `on|off` - turn the bridge off while at the desktop; events during "off" are skipped, not replayed.
- `chat_transport` - which transport (default `slack`).
- `chat_statuses` - comma list from `needs_you,review,done,failed` that send a message.

Not configurable yet: destination (always a DM to `slack_user_id`) and per-feature toggles
(replies/commands are always on) - add when a second transport or a real need appears.

## Slack

Slack is **not** an "app" in the Graft sense. Apps (`internal/core/apps.go`) are *outbound
launchers*: Conveyor runs a command against a worktree. Slack is a *two-way client of Conveyor*: it
reacts to task events and sends commands back. That is the shape of the Jira importer and the
dispatcher, so it lives in `internal/slack` and runs inside the dispatcher (daemon or desktop app).

Socket Mode is used so Conveyor stays local: no public URL, no tunnel.

## Your own app, not the org's (user guide)

A Slack app always lives in *a* workspace, but it is only yours if you keep it that way: create it
from your own account and never distribute it. Nobody else can see or use it, and Conveyor only
obeys your `slack_user_id`. Two choices:
- **Personal workspace** (free, create at slack.com/get-started): fully yours, no org admin needed.
- **Org workspace, private app**: create it under your account; if the org restricts app creation,
  ask an admin or use a personal workspace.

**Communication.** Conveyor opens an *outbound* WebSocket to Slack (Socket Mode) and posts via the Web
API. Nothing listens on your machine, so no public URL or tunnel. Slack on your phone talks to Slack;
Slack relays to the running Conveyor. Conveyor must be running (desktop app or daemon) to answer.

**Yes, there is an App page.** Slack shows your app's Home tab: a task board (needs you, failed,
running, todo) built from Block Kit (not HTML; Slack allows nothing else there). Each task has a `⋯` menu
(view details, done, requeue, cancel). Buttons: **New task** (modal: repo + what to do), **View task**
(modal: type a key like `CV-12`, press VIEW for status, repos, PR links, last run and description),
**Refresh**, **Mute DMs / Unmute DMs** (same as sending `mute` / `unmute`: no task DMs while you work at
your laptop; nothing is replayed on unmute) and **Help**. Home is not live: it is drawn when Conveyor
connects and by these buttons, so press Refresh to see new tasks. The modals need *Interactivity* (below).
The **Messages** tab is on too: that is
the DM where you send commands and receive task updates. The app appears under *Apps* in your
sidebar; pin it or message it once and it shows in your DMs.

### Setup (once, ~3 min)
1. api.slack.com/apps → **Create New App → From manifest**, pick the workspace, paste:
```yaml
display_information: {name: Conveyor}
features:
  app_home: {home_tab_enabled: true, messages_tab_enabled: true, messages_tab_read_only_enabled: false}
  bot_user: {display_name: Conveyor}
  slash_commands:
    - {command: /conveyor, url: https://example.com, description: Control Conveyor tasks, usage_hint: help}
oauth_config: {scopes: {bot: [chat:write, im:history, reactions:write, files:read]}}
settings:
  event_subscriptions: {bot_events: [message.im]}
  interactivity: {is_enabled: true}
  socket_mode_enabled: true
```
2. **Basic Information → App-Level Tokens**: create one with `connections:write` (`xapp-…`).
   **Install App** to get the bot token (`xoxb-…`). Your member ID: profile → ⋮ → Copy member ID.
3. In Conveyor: Apps → Integrations → Slack, paste both tokens and the member ID (or
   `conveyor config set slack_bot_token|slack_user_token|slack_app_token|slack_app_refresh_token|slack_client_id|slack_client_secret|slack_user_id …`). No restart.

**Listen-only user token.** Conveyor always posts as the bot (task DMs, thread replies, command answers,
reactions, modals), into the DM with the bot. `slack_user_token` is optional and read-only: it is used
only for `conversations.history`, `conversations.replies` and `users.info` (names in a forwarded thread), never to post. To create one add
`oauth_config.scopes.user: [im:history]` to the manifest, reinstall and copy the *User OAuth Token* (`xoxp-…`).
Do not subscribe `user_events: [message.im]` yet: Conveyor treats every message you send in any DM as a
command, so it would answer your chats with other people. A user token alone does not make Conveyor ready;
the bot token is required.

**Relaying another app's notifications (planned, CV-282F).** An app that DMs you, such as Jira Cloud's Slack app,
cannot be read by the bot. The listen-only token is the groundwork for reading that DM from your side, so no
admin-installed app is needed. Nothing reads other DMs yet: Conveyor ignores messages from other senders until
CV-282F turns them into inbox items, and that task will add the channel guard that makes `message.im` safe.

**Rotating app token.** If Slack gave you an `xoxe.xapp-…` token (12h expiry) and an `xoxe-1-…` refresh token,
put them in `slack_app_token` and `slack_app_refresh_token`, and the app's Client ID and Client Secret
(Basic Information → App Credentials) in `slack_client_id` and `slack_client_secret`. When the token expires
Conveyor calls `oauth.v2.access` (`grant_type=refresh_token`) and saves the new pair itself.
(`tooling.tokens.rotate` only rotates app *configuration* tokens and answers `invalid_refresh_token` here.)

Only `slack_user_id` is DMed and obeyed; everyone else is ignored.

## Jira DM triage

Set `slack_user_token` (scope `im:history`) and `jira_dm_channel` (the `D…` id of your DM with the Jira Cloud app, `conveyor config set jira_dm_channel D…`). The dispatcher polls that DM every 30s; each card link (`/browse/KEY`) that is new since `jira_dm_cursor` becomes one repo-less task `Triage KEY` in todo (labels `no-pr`, `approach_discussed`; deduped by Jira key, so later DMs about the same card are ignored). Its description is the playbook (`triagePlaybook`, `internal/jira/dm.go`): read the card with twg, fetch org context fresh, decide mine / redirect / reply, write the proposal and end with `status: needs_you`. The normal chat bridge sends that proposal to you through the bot; your reply in the thread is the approval, and only then does the agent comment, reassign or create a repo task. The first poll only sets the cursor to now.

## Using it from your phone
Open the Conveyor DM. Type a plain message, no slash needed:
- `help` - the guide (also on the app's Home tab)
- `mute` / `unmute` - stop or resume task DMs (also on the Home tab)
- `list` - tasks waiting on you. Filters: `list status=running,todo repo=Accounts parent=CV-282 limit=10 recent`
  (any mix; `repo` and `parent` match case-insensitively; with `status` set it lists those statuses,
  otherwise needs_you and review; newest update first, 20 shown unless `limit=N`). The Home tab is also newest update first.
- `show CV-12` (or just `CV-12`) - status, repos, PRs, last agent message
- `CV-12 use the v2 API` - comment on CV-12 (requeues it)
- `move CV-12 done` - todo | done | cancelled
- `new your comment` - a task with no repo that starts at once (todo, labels `no-pr` and
  `approach_discussed`) and follows `routePlaybook` (`internal/chat/chat.go`): it reads the request, picks
  the repo from `conveyor repo list` and creates the repo task as its sub-task in todo.
  `new repo:NAME your comment` - a backlog task on that repo instead (`repo:` must be the first word; the
  name matches case-insensitively, an unknown one is refused with the list of repos).
  Forward a Slack message (images too) to the Conveyor DM, then send `new …` or `/conveyor new …`; or type
  the comment in the forward box. The description is your comment, the forwarded text with author and link,
  and its images (saved under `~/.conveyor/attachments`, needs `files:read`).
  When the forwarded message is part of a thread, the rest of the thread is added to the description; this
  reads the channel with `slack_user_token`, which then needs `channels:history` (`groups:history` for a
  private channel) and `users:read` for names. A mention of the bot at the start of a message is ignored.
  Slash commands only work in the app's DM; `@app` mentions in channels are not wired.
- Reply in a notification's thread, or to the `created KEY` answer to `new` - comments on that task.
  `move done`, `move to done`, `show`, `list` or `help` typed there run as commands on that task instead.
- DM commands are answered in their own thread; a task made by `new` gets its notifications in that thread.
  Slack redeliveries are ignored, and "also send to conversation" thread replies count as replies.

Notifications (needs_you, review, done, failed; pick which in settings) carry the agent's last
message (rendered as Markdown via a Block Kit `markdown` block) and PR links, plus buttons: **Done** / **Requeue** (while it needs you, is in review or failed)
and **Open PR**. Buttons need *Interactivity* on: in the manifest add `settings.interactivity: {is_enabled: true}`
(Socket Mode needs no request URL). Each task gets one
thread: later notifications for it, and the agent's answers to your thread replies, post into it.
Thread links are stored in settings (`slack_thread:CHANNEL:TS` -> task key, `slack_task:KEY` -> `CHANNEL:TS`), so
routing does not parse message text and survives restarts; only threads from before the links existed fall back to
reading the thread (`conversations.replies`). Rows are never pruned. They are part of the exported state, but Settings > General hides them; Settings > Integrations lists them under Slack in a paginated table.

Routing rules: a reply goes to the task linked to the thread it is in, so two threads about the same task (or two
tasks) never mix. The whole text is the comment, so other task keys inside it are plain text. A top-level DM
`CV-1 CV-2 text` comments on CV-1 only (the first word). A thread that is not linked and cannot be resolved gets a
hint instead of silence.

### Slack behaviours the bridge relies on (docs.slack.dev)
- A message is identified by channel + `ts`; `thread_ts == ts` marks a thread root, replies carry the root's `thread_ts`.
- Events not acked within 3s are redelivered (up to 3 times, ~1 and ~5 min later). The envelope is acked first, handling runs
  on one ordered worker, and handled `channel/ts` are remembered in memory so a redelivery is ignored.
- Our own posts come back as events (user token) and edits/deletes arrive as `message_changed` / `message_deleted`
  subtypes; only plain, `file_share` and `thread_broadcast` messages are handled.

## Not done (add when needed)
- Block Kit modals, channel mode, replying to an ephemeral `/conveyor` answer (Slack cannot thread them), token storage in
  Keychain (tokens sit in the local settings table like other settings).
