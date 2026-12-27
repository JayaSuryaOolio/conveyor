---
name: playwright-browser
description: Drive a real browser that is signed in as a test user, with playwright-cli (Playwright, plus remote debugging when needed). Use it to run, check, screenshot or record a web app that needs a sign-in (accounts web, sso.oolio.dev, localhost), including in Conveyor tasks. Not for proof outside the browser, such as whether an email was sent.
---

# Signed-in browser with playwright-cli

## Files (all in `~/.playwright/`)

- `cli.config.json`: playwright-cli config. Its `secrets` map holds the passwords. **Never read, print, copy or edit it. Never ask for a password.** Create it only when it is missing (see Setup). Do not edit it at any other time.
- `accounts.json`: the test users and cookie files. No passwords in it. You may read it.
- `cookies/<name>.json`: Playwright storage-state files (cookies and local storage). Pass them only to `state-load` and `state-save`. Do not `cat` or read them.
- `state/`: notes that help later tasks (see Shared state). Task-only state goes in the task workspace, never here.
- `output/`: screenshots and video.

`accounts.json`:

```json
{
  "users": [
    {"name": "admin", "role": "owner of the test org", "email": "admin@example.com", "secrets": ["ADMIN_EMAIL", "ADMIN_PASSWORD"], "notes": "MFA off"}
  ],
  "cookies": [
    {"name": "admin-dev", "user": "admin", "origin": "https://accounts.oolio.dev", "file": "cookies/admin-dev.json"}
  ]
}
```

Each user has two secrets in `cli.config.json`: `<NAME>_EMAIL` and `<NAME>_PASSWORD` (name in capitals). The human adds both when they add a user to `accounts.json`. A user whose secrets are missing or empty is not usable: ask the human to add them. You fill fields with the secret's name. playwright-cli swaps in the value and prints `<secret>NAME</secret>` in output.

## Pick the user

1. The task or human names the users to test with? Use those.
2. If not, read `accounts.json` and pick the users the check needs by `role` and `notes` (for example one admin and one restricted user for a permission check). Say which users you chose and why.
3. No user fits? Stop and ask the human.

## Setup (skip each step that is already done)

1. `command -v playwright-cli`. Missing? Run `npm i -g @playwright/cli` (version 0.1.27 worked), then `playwright-cli install-browser chromium`.
2. Still not found after install? On some machines `npm i -g` puts binaries in `~/.hermes/node/bin`, which is not on `PATH`. Run `ln -s ~/.hermes/node/bin/playwright-cli ~/.local/bin/playwright-cli`, or run `npm prefix -g` and look in its `bin` folder. If it is still missing, stop and ask the human.
3. `~/.playwright/cli.config.json` missing? Create it. **Never overwrite an existing file.**
   Run this block exactly as written (the `JSON` line must start in column 0):

```bash
mkdir -p ~/.playwright/output ~/.playwright/cookies ~/.playwright/state
[ -e ~/.playwright/cli.config.json ] || (umask 077; cat > ~/.playwright/cli.config.json <<'JSON'
{"browser": {"browserName": "chromium", "isolated": true, "launchOptions": {"headless": true}},
 "outputDir": "REPLACE_WITH_HOME/.playwright/output",
 "secrets": {"ADMIN_EMAIL": "", "ADMIN_PASSWORD": ""}}
JSON
)
[ -e ~/.playwright/cli.config.json ] && chmod 600 ~/.playwright/cli.config.json
```
   Replace `REPLACE_WITH_HOME` with the real home path (`echo $HOME`). Then ask the human to fill the secrets.
4. `~/.playwright/accounts.json` missing? Create it with `{"users": [], "cookies": []}`. Ask the human to list the users.
5. A secret is empty, or the field shows the literal text `ADMIN_EMAIL`? The config is not filled in. Stop and ask the human.

## Use

One session for each task: `-s=<task key>`. Parallel tasks then never share a browser. The browser stays alive between commands.

```bash
playwright-cli -s=CV-1 open <login url>            # --headed if the human wants to watch
playwright-cli -s=CV-1 snapshot                    # get element refs
playwright-cli -s=CV-1 fill <email ref> ADMIN_EMAIL
playwright-cli -s=CV-1 fill <password ref> ADMIN_PASSWORD --submit
playwright-cli -s=CV-1 snapshot                    # same browser, now signed in
playwright-cli -s=CV-1 screenshot
playwright-cli -s=CV-1 close                       # always, when you finish
```

- Cookie file for the user and origin in `accounts.json`? Try `playwright-cli -s=CV-1 state-load ~/.playwright/cookies/admin-dev.json`, then `goto` the app. A sign-in page still shows? The cookies are old: sign in with the secrets. After a good sign-in you may save a fresh file: `state-save ~/.playwright/cookies/admin-dev.json`, and add it to `accounts.json` if it is not there.
- Two users in one task (for example admin and a restricted user)? Use one session for each: `-s=CV-1-admin`, `-s=CV-1-staff`.
- Remote debugging: to inspect a page that is already open in a browser with remote debugging on, run `playwright-cli -s=CV-1 attach --cdp=<endpoint url>`. That browser is already signed in with the human's own session. Do not fill secrets in it. Use `detach`, not `close`, at the end.
- `playwright-cli --help` lists all commands.

## Guard rails

- Sign in only on localhost or `*.oolio.dev`. Never fill a secret on any other origin.
- MFA or captcha: stop and ask the human.
- Always `close` (or `detach`) at the end, also after a failure.
- Never `cat` or read `cli.config.json` or any file in `cookies/`. Never print or paste a cookie value or a secret value in a comment, a PR or a file.

## Shared state

`~/.playwright/state/` is for facts that help later tasks on this machine. Keep each note short.

- Good: `login-urls.md` (the login URL for each environment), `quirks.md` (a captcha on the staging login, a slow redirect), which user fits which check.
- Not allowed: passwords, cookie values, anything about one task. Task state (screenshots for a PR, a to-do list) goes in the task workspace.
- Read the folder before you start. Add a note when you learn something the next task needs.

## Not for

Checks that need proof outside the browser: whether an email was sent, a webhook arrived, or a row is in the database. Use the logs, the database or the mail tool. The browser shows only what the page shows.
