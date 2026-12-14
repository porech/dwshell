# dwshell

A command-line client that opens a shell on a remote [DWService](https://www.dwservice.net)
machine straight from your terminal, SSH-style — for humans or automated agents.

DWService's browser client offers a "Shell" application; `dwshell` speaks the
same protocol from the terminal, so you get a real remote shell (with colors,
resize, and full-screen apps like `nano`/`vim`/`htop`) without a browser. It
works with machines you own (**agents**) and machines shared with you
(**shares**), on Linux, Windows, and macOS remotes.

There is no usable public API for this — the documented REST API is a separate
whitelabel product that only returns an iframe URL — so `dwshell` emulates the
browser client. The protocol is documented in [`docs/PROTOCOL.md`](docs/PROTOCOL.md);
the design in [`docs/DESIGN.md`](docs/DESIGN.md).

## Why?

DWService is, by far, my favourite remote-control service, and I think it should
be everyone's. These are some of the things I love the most about it:

- **The control client runs entirely in the browser.** You only install the
  agent on the machines you want to reach — nothing on the machine you connect
  from.
- **First-class Linux support, even on headless machines:** the install script
  works cleanly from the terminal.
- **You don't have to run a graphical session if you don't need one.** You can
  just transfer files or spawn a shell — a lifesaver when the agent side has
  little bandwidth and you only need to copy a small file or run a few commands.
- **Affordable, clear plans** with no obscure machinery to separate personal from
  commercial use.
- **A very generous free plan** — usually all you'll ever need.

Having the control side entirely in the browser is normally a plus, but with the
shell feature I sometimes missed being able to launch it without leaving my
terminal, the way I would with SSH. That's what this tool is for.

## Install

`dwshell` is a single self-contained binary (pure Go, no cgo). Pick one:

### Package managers (recommended)

**Homebrew (macOS & Linux)**

```sh
brew install porech/tap/dwshell
```

**Debian / Ubuntu (APT)**, **Fedora / RHEL / CentOS (DNF)**, **Alpine (APK)**:
signed repositories are hosted at
**<https://porech.github.io/dwshell/dist/>** — that page has copy-paste setup for
each. For example, APT:

```sh
sudo install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://porech.github.io/dwshell/dist/apt/key.asc | sudo tee /etc/apt/keyrings/dwshell.asc >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/dwshell.asc] https://porech.github.io/dwshell/dist/apt ./" | sudo tee /etc/apt/sources.list.d/dwshell.list
sudo apt update && sudo apt install dwshell
```

**Windows (Scoop)**

```powershell
scoop bucket add porech https://github.com/porech/scoop-bucket
scoop install dwshell
```

**Windows (MSI installer)**

Prefer a double-click installer? Download `dwshell_<version>_windows_amd64.msi`
from the **[latest release](https://github.com/porech/dwshell/releases/latest)**
and run it — it installs to `Program Files`, adds `dwshell` to your `PATH`, and
registers an uninstall entry. Since the installer is not code-signed, Windows
SmartScreen may warn "Windows protected your PC" — click **More info → Run
anyway**.

### Download a pre-built binary

Get the archive for your OS/arch from the **[latest release](https://github.com/porech/dwshell/releases/latest)**
(Linux/macOS/Windows, amd64/arm64), extract it, and put the `dwshell` binary on
your `PATH`. For example, on Linux/macOS:

```sh
# replace the URL with the asset matching your OS/arch from the release page
curl -sSL -o dwshell.tar.gz \
  https://github.com/porech/dwshell/releases/latest/download/dwshell_<version>_<os>_<arch>.tar.gz
tar -xzf dwshell.tar.gz dwshell
sudo mv dwshell /usr/local/bin/
```

On Windows, download the `.zip`, extract `dwshell.exe`, and place it in a folder
on your `PATH`.

### With `go install`

Requires Go 1.25+:

```sh
go install github.com/porech/dwshell/cmd/dwshell@latest
```

This installs `dwshell` into `$GOBIN` (or `$(go env GOPATH)/bin`).

### Build from source

```sh
git clone https://github.com/porech/dwshell.git
cd dwshell
go build -o dwshell ./cmd/dwshell
```

### Verifying

```sh
dwshell --version      # e.g. "dwshell v1.0.0 (abc123def456) 2026-…"
```

The version is baked in at release time; `go install` reports the module version,
and source builds report the commit (plus a `-dirty` marker when the working tree
has uncommitted changes).

## Quick start

```sh
# 1. Authenticate once with your DWService account (email + password).
#    This is the only command that ever asks for a password.
$ dwshell login
User (email): you@example.com
Password: ********
logged in; session saved (trusted device registered) to ~/.config/dwshell/config.json

# 2. See which machines you can reach (owned agents + shares shared with you).
$ dwshell list
myserver        Linux    online  own     aBcD...
buildbox        Windows  online  shared  wXyZ...

# 3. Open an interactive shell (SSH-style).
$ dwshell myserver
root@myserver:~#

# 4. Or run a single command and capture its output / exit code.
$ dwshell myserver -c "uname -sr"
Linux 6.8.0
```

After `login`, control commands (`list`, `<agent>`, `-c`) reuse the saved session
and **never prompt** for the account password. When the session expires they
refresh silently via the trusted device, or, if there is none, tell you to run
`dwshell login` again. Leave an interactive shell with `exit` (or Ctrl-D).

If your account has **two-factor authentication**, `login` handles it: it prompts
for the code (TOTP, or the code emailed to you), or waits while you approve the
sign-in on a trusted device (device 2FA). A registered trusted device refreshes
the session without any of this. To supply a code non-interactively, see
[Environment variables](#environment-variables).

### Authentication protocol updates

Before a new login or trusted-device refresh, dwshell fetches the official login
configuration, its distribution manifest and the current access bundle over
HTTPS. It extracts only the SCF field name and literal checksum indexes using
a restricted parser; it never runs downloaded JavaScript and needs no browser
or graphical environment. Metadata is fetched fresh once per authentication
attempt (20-second total deadline, bounded responses), not on every command
that reuses a valid session. There is no persistent protocol cache to go stale.

Rotating the field or index sequence no longer requires a new release. An
unknown algorithm fails closed with `DWService auth protocol: ...`, rather than
claiming your password expired. Authentication steps are not automatically
replayed: a subsequent invocation fetches fresh metadata. Password/2FA prompts
and trusted-device credentials retain their existing semantics. The parser
supports the observed concatenation grammar, not arbitrary future JavaScript.

### Commands

| Command | Description |
|---|---|
| `dwshell login [--user U] [--no-trusted]` | Authenticate and persist the session (and, by default, a trusted device). |
| `dwshell logout [--all]` | Forget the selected account's credentials, deregistering its trusted device (`--all` for every account). |
| `dwshell account list\|default\|rm` | Manage accounts, once you log in with more than one. |
| `dwshell list [--json]` | List machines with OS, online state, and owned/shared. |
| `dwshell <agent>` | Open an interactive shell. |
| `dwshell <agent> -c "cmd"` | Run a command non-interactively; exit code is propagated. |
| `dwshell shell <agent>` | Explicit form of the above. |
| `dwshell ls <agent>[:<path>]` | List a remote directory (root if the path is omitted). |
| `dwshell get [-r] <agent>:<remote> [local]` | Download a file (or directory with `-r`). |
| `dwshell put [-r] <local> <agent>:<remote>` | Upload a file (or directory with `-r`). |
| `dwshell rm [-r] <agent>:<path> [...]` | Remove remote file(s) (directories with `-r`). |
| `dwshell sync [flags] <src> <dst>` | One-way sync (size+mtime or `--checksum`); one side is `agent:path`. |
| `dwshell agent create <name>` | Register a new agent and print its installation code. |
| `dwshell agent code <agent>` | Print the code of an agent still awaiting installation. |
| `dwshell agent reinstall <agent>` | Mint a fresh code, invalidating the current one. |
| `dwshell agent rm <agent>` | Delete an agent from the account. |
| `dwshell agent group <agent> <group>` | Move an agent into a group (`--none` to remove it). |
| `dwshell version` | Print the version and exit. |
| `dwshell help` | Show usage. |

#### File transfer

`ls`, `get`, `put`, and `rm` operate on the DWService filesystem app. Remote endpoints
are written `agent:path` (the split is on the first colon, so a remote Windows
path like `GHE:C:\Users` works):

```sh
dwshell ls GHE                          # list the root ("dwshell ls GHE:" too)
dwshell ls GHE:/etc                     # list a remote directory
dwshell get GHE:/etc/os-release         # download into ./os-release
dwshell get GHE:/var/log/syslog -       # download to stdout
dwshell put ./report.pdf GHE:/tmp/      # upload (trailing / keeps the name)
cat data | dwshell put - GHE:/tmp/data  # upload from stdin
dwshell rm GHE:/tmp/old.log GHE:/tmp/x  # remove one or more files
dwshell put -r ./site GHE:/var/www/site # upload a directory tree
dwshell get -r GHE:/etc/nginx ./nginx   # download a directory tree
dwshell rm -r GHE:/tmp/build            # remove a directory tree
dwshell sync ./site GHE:/var/www/site   # upload-sync (only changed files)
dwshell sync -n GHE:/data ./data        # dry-run download-sync
```

Single-file transfers, recursive `get -r` / `put -r` / `rm -r`, and one-way
`sync` (transfers only files that differ by size or mtime). `sync` takes exactly
one `agent:path` side; direction is inferred. It preserves mtimes (locally on
download; on upload it sets the remote mtime via the shell — falling back to
size-only when that is unavailable, e.g. on Windows remotes). `--size-only` compares by size only; `--checksum` compares by SHA-256 (hashing
the remote via the shell); `--delete` removes destination entries missing from
the source; `-n` is a dry run.
`--own` / `--shared` disambiguate the agent as elsewhere.

Remote paths are always rooted at `/`, so `GHE:/etc` and a relative `GHE:etc`
address the same directory, and an omitted path means the root. On Windows `/` is
the root and lists the drives; address a drive as `agent:/C:/dir` or `agent:C:/dir`
(`/` and `\` are interchangeable, and a bare `agent:C:` means the drive root).

### Creating agents

`dwshell agent create` registers a machine on your account and prints the code
that binds an installation to it:

```sh
$ dwshell agent create web-01
Agent "web-01" created.

Installation code: 281-407-902

Download the agent on the target machine and enter this code when the installer
asks for it:
     https://www.dwservice.net/download.html
```

`agent create` also takes `--description <text>` and `--group <name>`, the group
being one that already exists.

The code is then read back with `dwshell agent code web-01` for as long as the
machine has not been installed — `dwshell list` shows such an agent as
`pending`. `dwshell agent reinstall` mints a new one and invalidates the old.

Deleting an agent and regenerating a code both ask for confirmation, and refuse
outright when there is no terminal unless you pass `--yes`, so a script cannot
remove a machine by accident. Every subcommand takes `--json`.

Groups have to exist already: `dwshell agent group web-01 prod` fails and lists
the groups you do have rather than creating one from a typo. These commands work
only on agents you own — a share is someone else's agent, and is refused.

**Installing is still a manual step.** dwshell does not download the installer:
the download page is where the licence is accepted. The agent's unattended mode
(`-silent`) is not documented here either, because the service refuses to serve
it — an install attempted that way answers *"Silent installation forbidden.
Please contact the support."*

### More than one account

Log in twice with different emails and dwshell keeps both. Until you do, nothing
changes: with a single account there is no default to think about and no flag to
pass, and an existing configuration is carried over the first time dwshell saves
anything.

```sh
$ dwshell login                             # the email is the account's identity
User (email) [ale@example.net]: info@example.com
Password: …

$ dwshell account list
ale@example.net  (default)
info@example.com

$ dwshell list                              # the default account
$ dwshell list --account info@example.com   # the other one
$ DWSHELL_ACCOUNT=info@example.com dwshell list      # for a whole session
```

`login` asks which email to use, offering the account you already have: press
Enter to refresh it, or type another to register a second. `--user` answers the
question up front, and without a terminal — a script — the default account is
used and nothing is asked.

The first account you log in with becomes the default; change it with
`dwshell account default <email>`. Logging in again with an email already
registered just refreshes that account.

`dwshell logout` forgets the selected account, `--all` forgets every one, and
`dwshell account rm <email>` forgets a named one — each deregistering that
account's trusted device, and each asking for confirmation unless you pass
`--yes`. Remove the default and, if a single account is left, it takes over; if
several remain, dwshell asks you to pick one rather than choosing for you.

#### Agent name vs subcommand

`dwshell <agent>` is a convenience shortcut: the first argument that is not a
flag (or a flag's value) is treated as an agent **unless** it exactly matches one
of the subcommands in the [Commands](#commands) table above. So `dwshell version` prints the version, it
does not connect to a machine.

If you actually have a machine named like one of those, use the explicit `shell`
subcommand, which always treats its argument as an agent:

```sh
dwshell shell version      # connect to the agent named "version"
dwshell shell list -c "id" # run a command on the agent named "list"
```

`<agent>` is a machine **name** or **id**, optionally prefixed `user@` (SSH-style;
defaults to your local username). If a name is ambiguous (a name shared between an
owned agent and a share, or duplicate share names), pass the id or add `--own` /
`--shared`. The `user@` part matters only when the agent requires authentication
(below); when it does not, the shell runs as the agent's own user and an
explicitly given `user@` is ignored with a note.

### Agent-side authentication

Some agents require an OS login to open the shell (`shell.enable_authentication`).
`dwshell` handles it SSH-style: it sends the username automatically (from `user@`
or your local username) and asks for the password **only when the agent requires
it**. For `-c`, provide the remote password via `DWSHELL_REMOTE_PASSWORD` (it is
never taken from the command line). Access-restricted users
(`shell.users_allowed`) are enforced by the agent.

```sh
dwshell alice@myserver              # log in as alice; prompts for her password if required
DWSHELL_REMOTE_PASSWORD=… dwshell alice@myserver -c "id"
```

### Flags

- `-c <command>` — run a command non-interactively and exit with its code.
  Long commands are fine — they are split across several protocol messages, the
  way typing them would be — but the *remote shell* still caps how long a single
  command line may be, and the cap differs from shell to shell: `bash` and `zsh`
  take about a megabyte, shells without line editing (`sh`, `dash`, `ash`) are
  cut by the tty at 4094 characters, and `cmd.exe` at 8190. Past that cap the
  remote truncates the line silently and runs what is left of it, and since the
  exit-code marker goes with it, `-c` waits for output that never arrives — so
  pass a bigger script with `dwshell put` and run it by path instead.
- `--own` / `--shared` — resolve `<agent>` among owned agents / incoming shares only.
- `--term <value>` — TERM to send to a *nix remote (default: your local `$TERM`).
- `--no-term` — do not send a TERM to the remote.
- `--timeout <dur>` — command timeout for `-c` (default: none; e.g. `30s`, `5m`).
- `--config <path>` — config file location.
- `--account <email>` — which account to use, when more than one is logged in
  (see [More than one account](#more-than-one-account)).
- `--json` — machine-readable output, on `list`, `account list` and the
  `agent` commands.
- `--yes` — skip the confirmation on `agent rm`, `agent reinstall` and
  `account rm`. Required when there is no terminal.

Flags may be written anywhere on the line: `dwshell list --account a@b` and
`dwshell --account a@b list` are the same command. Everything after a bare `--`
is a positional, for an agent or path that begins with a dash.

### Environment variables

- `DWSHELL_PASSWORD` — account password for `login` (avoids the prompt).
- `DWSHELL_TOTP_CODE` — a ready TOTP code (only TOTP; an emailed code can't be
  known in advance, so provide it at the prompt or on stdin).
- `DWSHELL_REMOTE_PASSWORD` — remote OS password when the agent requires shell
  authentication (used by `-c`, and by interactive before the first prompt).
- `DWSHELL_CONFIG` — override the config file path.
- `DWSHELL_ACCOUNT` — which account to use, for a whole shell session or script;
  `--account` overrides it.

Passwords are never read from command-line arguments.

**Advanced:** `DWSHELL_TOTP_SECRET` — the TOTP shared secret; when set, `login`
generates the code itself, enabling fully unattended login. Storing the secret
alongside the password largely defeats the point of a second factor, so use this
only for automation where you accept that trade-off.

## Authentication

Two credentials are stored (config file, mode 0600):

- the **account session** — reused across invocations until it expires
  (DWService freezes idle sessions after ~20 min, destroys them after 24 h);
- a **trusted device** token (unless `--no-trusted`) — a permanent passwordless
  credential used to refresh an expired session without a password.

Trusted-device registrations are capped per account, so `dwshell` registers at
most one and reuses it; `dwshell logout` deregisters it to free the slot.

The config file lives at `~/.config/dwshell/config.json` (or `$XDG_CONFIG_HOME`)
on Linux/macOS and `%AppData%\dwshell\config.json` on Windows, overridable with
`--config` or `DWSHELL_CONFIG`. It is created mode 0600 and holds the session
signing key and trusted-device token — treat it as a secret.

## Terminal behavior

The remote is a real PTY (ConPTY on Windows), so colors, cursor control, resize
(`SIGWINCH`), and full-screen apps work. `TERM` is a *nix concept, so `dwshell`
propagates your local `$TERM` to Unix remotes (falling back to `xterm-256color`
when unset, e.g. on Windows) and sends nothing to Windows remotes. Override with
`--term`, disable with `--no-term`. If a remote lacks the terminfo entry for your
`$TERM` (curses apps complain), pass `--term xterm-256color`.

**Disconnecting.** Exiting the remote shell (`exit`, `Ctrl-D`) ends the session
on Unix remotes. Windows agents never report that their shell exited, so `exit`
there leaves the session open — use the SSH-style escape **`~.`** typed at the
start of a line to disconnect. (`~~` at the start of a line sends a literal `~`;
elsewhere `~` is an ordinary character.)

## Scope

v1 focuses on the shell. The code is structured so other DWService apps can be
added as sibling packages without reworking the core: file transfer (the
`filesystem` app), graphical session takeover (the `desktop` app), and a possible
native UI all reuse the same login/session/connect libraries under `internal/`.

## Status

Reverse-engineered and verified end-to-end against the live service on Linux and
Windows remotes. Unit tests cover the crypto, request framing, and agent
resolution; `go test ./...`.

## Legal & disclaimer

`dwshell` is an **independent, unofficial** client. It is **not affiliated with,
authorized, sponsored, or endorsed by** DWService or its owner. "DWService" and
any related names or logos are trademarks of their respective owner and are used
here only nominatively, to describe compatibility.

- **No DWService code is included.** This project is a clean-room reimplementation
  based on observable protocol facts (endpoints, message formats, field names).
  DWService's browser client ("the Application") is proprietary and is **not**
  copied, bundled, or redistributed here. `docs/PROTOCOL.md` documents the wire
  protocol for interoperability; it contains no DWService source code.
- **Interoperability.** The project exists to interoperate with a service the
  user already has an account on. In the EU, creating an independent, compatible
  program is supported by the Software Directive (2009/24/EC, art. 6).
- **Your responsibility.** Use `dwshell` only with your own DWService account and
  only to reach machines you are authorized to access. You remain bound by
  DWService's Terms & Conditions; using a non-official client is your decision and
  risk. DWService's terms permit personal use of the service but restrict copying/
  redistributing *their* Application — which this project does not do.
- **License.** `dwshell`'s own source is released under the [MIT License](LICENSE).

This section is informational, not legal advice. If you need certainty for your
situation, consult a lawyer or request written authorization/clarification from
DWService.

> Note for contributors: never commit DWService's client/agent source or assets.
> A local `/.reverse-engineering/` scratch directory (if you recreate one) is
> git-ignored for this reason.

## Updates

Stable release binaries check for a new stable GitHub release on interactive
startup. Like [ActionLay](https://github.com/porech/actionlay), dwshell offers
**Yes / Not now / Skip this version / Don't ask again**. Downloads are bounded,
matched to the OS/CPU and verified against GitHub's SHA-256 asset digest before
staging a replacement. Drafts, prereleases and development builds are excluded.
No browser, DWService login, background daemon or scheduler is required.

```sh
dwshell update --check        # explicit check, no installation
dwshell update               # check and ask before installing
dwshell update --yes         # explicitly accept installation without a TTY
dwshell update --disable     # don't ask again at startup
dwshell update --enable      # restore startup checks
dwshell update --skip 1.5.0   # skip one stable release
dwshell update --reset-skip   # ask again for skipped releases
```

Manual `update` / `update --check` ignore the startup opt-out and skipped version.
`DWSHELL_NO_UPDATE=1` suppresses startup checks for one invocation. Automatic checks
are omitted for noninteractive sessions, JSON, `-c`, help and version; update
messages and prompts always go to stderr. Startup network errors are nonfatal
and the check has a three-second timeout. There is no unattended installation.
For CI/shared-IP API rate limits, `DWSHELL_GITHUB_TOKEN` is an optional GitHub
credential, sent only to the exact release API endpoint and never forwarded to
downloads or redirects; normal use requires no token.

**Installation ownership matters:** dwshell checks the executable actually in
use (after resolving symlinks), not merely which package managers are installed.
APT/DEB, RPM, pacman, APK, Homebrew, Scoop, tagged `go install` and the Windows MSI
installation receive an availability notice and the appropriate update command;
the updater never overwrites their executable or escalates privileges. For a
locally installed package without a configured repository, install the new package
from [Releases](https://github.com/porech/dwshell/releases/latest) with your package
manager. A separate portable archive copy can still update itself.

Portable Linux/macOS binaries are staged beside the executable and atomically
renamed, preserving executable permissions. Portable Windows binaries use an
unelevated PowerShell helper after exit, with rollback on replacement failure;
errors are reported at the next interactive startup. Unlike a GUI restart,
dwshell exits after an accepted update: **run it again yourself**. A pending
remote command is never executed or replayed by the updater. Permission failures
leave the original binary intact; no `sudo` or UAC request is made.

Preferences are separate from DWService credentials: the user configuration
folder's `dwshell/updates.json`, or `<custom --config path>.updates.json`.
An agent actually named `update` remains accessible as `dwshell shell update`.

### Try the next release before merging

The PR's `updater-native` CI jobs publish `updater-preview-*` artifacts (14-day
retention). Extract the matching preview (on Unix, `chmod +x dwshell`) to a **separate writable folder**, not
over a package-managed install. It reports the current stable base version but
includes the updater. When the next stable release is published, run
`./dwshell update --check`, then `./dwshell update` (Windows: `./dwshell.exe`).
The offered archive must contain dwshell's updater too if subsequent releases
are expected to continue self-updating. No release or tag is created by this PR.
