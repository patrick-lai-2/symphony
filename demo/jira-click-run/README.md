# Symphony Jira Demo Launcher

This folder contains a small click-to-run launcher for a Jira backed Symphony demo. It is intentionally separate from the main Elixir implementation so it can be built, zipped, and handed to a product manager without changing the core app.

The launcher opens a local browser UI. The user points it at a Jira board, clicks reset, then starts Symphony.

Default board:

```text
https://plai2.atlassian.net/jira/software/projects/CHK/boards/40
```

## What it does

- Parses a Jira board URL and discovers the site, board id, and project key.
- Resets all currently visible board issues to `To Do`, or another configured reset status.
- Starts Symphony with a generated Jira workflow.
- Uses `In Progress` as the pickup state. A human moves tickets there to dispatch Symphony.
- Uses `Done` as the terminal state. Once a ticket reaches Done, Symphony stops watching it.
- Opens the Jira board in the browser so the audience can watch the board change.

## What it does not do

- It does not create Jira issues yet.
- It does not embed Jira credentials in the binary.
- It does not automate the Jira browser UI.
- It does not require Node, Docker, or a repo checkout for the person running the built app.

## Credentials

The UI asks for:

- Jira email
- Jira API token

On macOS, the launcher tries to load saved Jira credentials from Keychain. If a token is found, the UI shows a masked token field instead of the real value.

A pasted email or token overrides the Keychain value for the current run. The override is not saved back to Keychain unless Keychain does not have a complete Jira credential yet.

The API token is held in process memory and passed to the Symphony child process through `JIRA_API_TOKEN`. The generated `WORKFLOW.md` only contains `$JIRA_API_TOKEN`, not the token value.

Create a token at:

```text
https://id.atlassian.com/manage-profile/security/api-tokens
```

The Jira account needs permission to browse the project and transition issues on the target board.

## Local development

```bash
cd demo/jira-click-run
go test ./...
go run ./cmd/symphony-jira-demo
```

The app will open a browser window automatically.

## Build a macOS app

```bash
cd demo/jira-click-run
./scripts/build-mac-app.sh
```

Output:

```text
demo/jira-click-run/dist/Symphony Jira Demo.app
```

Create a zip for sharing:

```bash
ditto -c -k --keepParent "dist/Symphony Jira Demo.app" "dist/Symphony Jira Demo.zip"
```

For broader distribution, sign and notarize the app using the normal Apple Developer flow.

## PM demo flow

1. Double-click `Symphony Jira Demo.app`.
2. Keep the default CHK board URL or paste a different Jira board URL.
3. Enter Jira email and API token.
4. Click **Open board**.
5. Click **Reset board to To Do**.
6. Click **Start Symphony**.
7. Move one or more tickets into **In Progress** on the Jira board.
8. Watch Symphony pick them up.
9. Move completed tickets to **Done**, or let the Jira workflow move them there if configured.

## Status names

Defaults:

```text
Reset status: To Do
Pickup status: In Progress
Done status: Done
```

The reset field accepts comma separated fallbacks, for example:

```text
To Do, TODO, Backlog
```

Jira only allows transitions that exist from the issue's current workflow state. If reset reports that a ticket cannot transition to To Do, the board workflow does not expose that direct transition. Move that issue manually or add a Jira workflow transition for the demo.

## Symphony command

The launcher tries to find Symphony in this order:

1. `symphony` on PATH
2. A bundled `Contents/Resources/symphony` file inside the macOS app
3. `../../elixir/bin/symphony` relative to the launcher
4. `symphony`, letting the OS resolve it when started

For this repo, build Symphony first if needed:

```bash
cd elixir
mise exec -- mix build
```

The macOS build script copies `elixir/bin/symphony` and the local Erlang runtime into the app bundle when they exist. That avoids the common `env: escript: No such file or directory` failure on machines that only have Codex installed. If Erlang is not available during packaging, the built app will still need `escript` on the target PATH.

Then set the command in the UI to the built binary path if it was not found automatically.

## Optional project repo

If `Project repo path` is blank, each Jira issue gets a lightweight workspace with a README. This keeps the demo low friction.

If you want real code work, set `Project repo path` to a local git repo. Symphony will clone it per issue and create a branch named after the Jira issue.
