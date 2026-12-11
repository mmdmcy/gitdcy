# Workspace: status, sync, identities, checks

The workspace is every Git checkout under the scan roots. These commands read it, keep it in step across devices, and guard commits and pushes.

## Read the workspace

```bash
gitdcy doctor
gitdcy status
gitdcy status --format json
gitdcy dashboard
gitdcy audit --all
gitdcy policy status --all
gitdcy identity status --all
gitdcy check --all
gitdcy rules
gitdcy checkouts
gitdcy relate main origin/main
gitdcy sync --all
```

`status --format json` is a read-only integration surface. It emits the
versioned `gitdcy.response.v1` envelope and deliberately omits remote URLs,
WIP object identifiers, and file contents. The default `status` output remains
the compact human-readable table. A health check that must not start a
workspace scan can run `gitdcy --help`. `GITDCY_CORRELATION_ID` sets the
envelope's `correlation_id`, so a caller can match an answer to its request.

A caller that polls status unattended (a dashboard, or a tool asking many
machines) sets `GITDCY_READ_ONLY_STATUS=1`. On Linux, GitDCY then bounds each
internal Git metadata command to two seconds and 256 KiB per output stream
through a process-group/cancellation-aware runner with parent-death
signaling, and uses at most eight status workers across at most 128
repositories. Standalone and mutating GitDCY workflows never use this mode.
Read-only workers run in batches with a 15-second wall-clock budget; late
repositories become structured partial-status errors rather than blocking the
full inventory. If a batch exceeds that budget, later batches are not started,
so timed-out workers cannot accumulate across the scan.
The read-only mode also avoids `gh`/`glab` visibility lookups and hostname
command fallback and disables Git lazy fetching, so status stays local and
network-free. A caller can also restrict allowed Git protocols to `file`
(`GIT_ALLOW_PROTOCOL=file`), so older Git versions that ignore
`GIT_NO_LAZY_FETCH` still cannot lazily contact SSH, HTTPS, or Git remotes.
Repository discovery skips directory symlinks and generated trees and enforces
directory, repository, and cooperative time limits on responsive local
filesystems. A read-only invocation without a saved manifest additionally
uses one-level fallback discovery under
`~/Documents/{github,gitlab,forgejo}` and does not implicitly scan the legacy
`~/Code` candidate; deeper or additional roots require an explicit GitDCY
manifest. Provider-local scan-root overrides are not consumed by this
no-manifest read-only fallback. Standalone discovery keeps its prior deep-scan
behavior within the common safety limits.

Sync, commit, push, policy, trust, clone and remote mutations stay explicit
GitDCY workflows, not meant to be scheduled by another tool, until their
locking, multi-generation WIP refs, remote privacy, device provenance, and
structured blocked/failure contracts are hardened for unattended use.
Unattended mutation also requires safety snapshots to exclude
ignored/private-file payloads; `.env`, `.gitpriv/`, and similar data must use a
separate encrypted private-file contract rather than Git WIP refs.

The default workspace root is `~/Code`. On first run, if no manifest exists, the
app scans configured roots and also looks for `~/Documents/github`,
`~/Documents/forgejo`, and `~/Documents/gitlab` when those folders exist.

## Sync several devices

GitDCY does not use a special pairing code. Device access is controlled by Git:
if a device can clone, fetch, and push to the configured Git remotes, GitDCY can
use those remotes for sync. In normal use, that means you sign in once per Git
host on a device, then GitDCY reuses those credentials across repos.

Set up each device like this:

1. Install GitDCY and Git.
2. Sign in to the Git hosts you use, usually with SSH keys, a credential helper,
   or the host's normal login flow.
3. Clone your repos into provider folders such as `~/Code/github`,
   `~/Code/gitlab`, or `~/Code/forgejo`.
4. Open the GUI and press **Refresh**.
5. For GitHub/GitLab repos, set a private **sync** remote for WIP refs. Forgejo
   repos can use Forgejo `origin` when that remote is private and reachable from
   your devices.
6. Press **Sync All**.

When a repo receives WIP from a device that has not been approved on this
machine, GitDCY stops before applying it. Select the repo and press **Trust
Device For All Repos** to approve that device once across the workspace, or
**Trust Incoming Device** to approve it only for the selected repo. The CLI
equivalents are:

```bash
gitdcy trust-device <device> --all
gitdcy trust-device <device> --repo <repo>
```

This approval is a local safety guard, not cryptographic MFA. The security
boundary is still the Git remote: remove a lost laptop's SSH key or token from
GitHub, GitLab, or Forgejo to revoke it.


## Daily use

1. Open the GUI.
2. Press **Refresh** to inspect all repos.
3. Press **Sync All** to fetch every remote, fast-forward clean branches, push
   dirty WIP snapshots, and apply incoming WIP when safe.
4. Use **Commit All Non-Ignored Changes** and **Push** when work is ready for the
   normal branch history.

Dirty sync uses private Git refs under `refs/gitdcy/wip/*`. GitHub and GitLab
repos need a private `sync` remote for this. Forgejo repos can use their Forgejo
`origin`.

For terminal-first work, run:

```bash
gitdcy dashboard
```

The TUI dashboard is read-focused by default: it shows all repos, dirty state,
remotes, safety findings, and lets you refresh or sync safe repos without
opening the GUI.

## Local config

GitDCY reads machine-local settings from the app config directory as
`local.toml`, and keeps the workspace manifest there as `workspace.toml`. When
run from this source checkout, it also reads `.gitdcy.local.toml`; that file
is ignored by Git.

Older versions wrote these files as YAML (`local.yaml`, `workspace.yaml`,
`.gitdcy.local.yaml`). GitDCY still reads a YAML file that has no TOML beside
it, and converts it: it writes the TOML, reads it back to check that every
value is the same, and only then moves the YAML aside as
`NAME.yaml.bak-YYYY-MM-DD` (a later rollback can copy it back). It reads the
YAML style GitDCY wrote and the same by hand (comments, quoted values,
`[a, b]` lists); anything else (anchors, tags, `|` blocks, `{a: b}`) is
refused with its line and the file is left as it is, which fails closed like
any unreadable config. A file that would lose something as TOML (a key that is
no GitDCY setting) is read as YAML and not converted. A folder's
`.gitdcy.local.yaml` is converted only where Git ignores it,
`.gitdcy.local.toml` and `.gitdcy.local.yaml.bak-*`, so the conversion never
leaves settings in front of `git add` or takes a tracked file away. With
`GITDCY_READ_ONLY_STATUS=1` nothing is converted. `gitdcy doctor` lists every
settings file that is still YAML, and why.

The GUI writes per-device settings, including the `.env` checkbox, to the app
config directory. Those settings are not committed to this repo.

## Separate Git identities

GitDCY can enforce a different Git commit identity for different repository
families. Identity profiles are machine-local and are matched using any
combination of path prefixes, provider, and remote URL/SSH-alias selectors.
Every selector group supplied on a profile must match; if zero or multiple
profiles match, GitDCY treats the repository as unsafe. A configured identity
profile also checks both the author and committer identity, including Git
identity environment overrides.

Add profiles to `local.toml` or the ignored `.gitdcy.local.toml` file. Identity
enforcement turns on automatically when profiles exist; set
`require_identity = true` explicitly to fail closed even before profiles are
written. GitDCY does not rewrite repository `.git/config`, global Git config,
SSH keys, credentials, or any repository content.

For a three-account layout, keep the private path prefixes and account values
in the ignored local config. A generic shape is:

```toml
scan_roots = [
  "~/Documents/private-workspace",
  "~/Documents/forgejo",
  "~/Documents/github",
]
require_identity = true

[identity_profiles.github-main]
name = "YOUR_MAIN_GITHUB_NAME"
email = "YOUR_MAIN_GITHUB_NOREPLY_EMAIL"
path_prefixes = ["~/Documents/private-workspace/project-a"]
remote_patterns = ["github.com/your-account/project-a"]

[identity_profiles.github-special]
name = "YOUR_SPECIAL_GITHUB_NAME"
email = "YOUR_SPECIAL_GITHUB_EMAIL"
path_prefixes = ["~/Documents/private-workspace/special-projects"]
remote_patterns = ["your-github-ssh-alias"]

[identity_profiles.forgejo-selfhosted]
name = "YOUR_FORGEJO_NAME"
email = "YOUR_FORGEJO_EMAIL"
providers = ["forgejo"]
```

`identity status --all` is read-only and shows the selected profile, expected
identity, actual author/committer identity, and any blocking reason. Once
profiles are configured, GitDCY checks them before `commit`, `push`, `sync`,
`clone`, and origin/public-remote changes. WIP commits use the selected profile
explicitly, so a correct ambient global identity cannot accidentally leak into
another profile.

## Local checks before a push

GitDCY can run explicit, machine-local check commands before a push. Check
profiles use the same path, provider, and remote selectors as identity profiles,
so a profile can be limited to one repository. Commands are executed directly
from the repository root with an argument list; GitDCY does not parse or run
GitHub Actions workflow steps and does not invoke a shell for configured
commands.

Use `check <repo>` while working on a repository, or `check --all` for the
workspace. A matching profile with `run_before_push = true` is run automatically
by `gitdcy push`. Push checks require a clean worktree by default so the local
result corresponds to the commit being pushed; manual checks still run against
the current worktree. Set `require_checks = true` to fail closed when a
repository has no matching profile. With no profiles configured, checks remain
disabled.

Example local-only configuration:

```toml
require_checks = false

[check_profiles.rust-project]
path_prefixes = ["~/Documents/github/my-rust-project"]
remote_patterns = ["github.com/your-account/my-rust-project"]
run_before_push = true
require_clean_worktree = true

[[check_profiles.rust-project.checks]]
name = "format"
program = "cargo"
args = ["fmt", "--all", "--check"]

[[check_profiles.rust-project.checks]]
name = "clippy"
program = "cargo"
args = ["clippy", "--all-targets", "--all-features", "--", "-D", "warnings"]
timeout_seconds = 900

[[check_profiles.rust-project.checks]]
name = "tests"
program = "cargo"
args = ["test"]
```

Each check has a bounded timeout and output capture. GitDCY sets `CI=true`,
disables Git credential prompts, and keeps check output local. This catches
known failures before a `gitdcy push`, but a direct `git push` bypasses GitDCY;
an optional hook can be added later if that stronger boundary is wanted.


## Configure private WIP sync

For GitHub/GitLab repos, create or choose a private Git mirror and set it as
the `sync` remote in the GUI.

Configure machine-specific paths and remote templates in a local ignored file:

```bash
cp .gitdcy.local.example.toml .gitdcy.local.toml
```

The CLI equivalent for setting one repo's private sync remote is:

```bash
gitdcy set-sync-remote <repo> ssh://git@example.internal/owner/<repo>.git
```

Provider-folder repos can also get default `origin` URLs from local ignored
templates. For example, a repo under `~/Code/github/my-app` can suggest
`https://github.com/YOUR_GITHUB_USERNAME/my-app.git`.

```bash
gitdcy set-origin-remote my-app
```

Ignored local files such as `.env` are not included by default. To move one
through private WIP sync, select a repo in the GUI and enable **Sync .env through
private WIP**. The local config equivalent is:

```toml
[local_sync_files]
"github/my-app" = [".env"]
```

This does not change normal commits. `Commit All Non-Ignored Changes` still
uses Git's normal tracked, untracked, and ignored-file rules.

## Public repository safety

GitDCY audits commits and pushes before they enter normal branch history. Public
targets are stricter than private repos: `AGENTS.md`, real `.env` files,
private folders, local runtime state, logs, uploads, keys, databases, and
generated dependency/build caches are blocked before commit or push. Local-only
repos and private Forgejo-style remotes are private by default. Repos with a
remote named `public` are treated as public targets. GitHub and GitLab
visibility is detected with `gh` and `glab` when available; unresolved hosted
targets are treated cautiously unless overridden in local config.

Run a workspace audit:

```bash
gitdcy audit --all
gitdcy audit --all --explain
```

Install GitDCY's conservative global ignore block:

```bash
gitdcy install-ignore --global
```

Use local-only visibility overrides for unusual remotes:

```toml
private_remote_patterns = ["forgejo-easy"]
public_export_remotes = ["public"]

[visibility_overrides]
"github/private-app" = "private"
"gitlab/public-export" = "public"
```

Check and apply repo policy drift:

```bash
gitdcy policy status --all
gitdcy policy plan <repo>
gitdcy policy apply <repo>
```


## GUI

The GUI is Rust (egui) and needs Rust, Cargo and Git.

### macOS

```bash
xcode-select --install
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh
cargo run --manifest-path rust/crates/gitdcy-gui/Cargo.toml
```

### Windows 11

Install Git for Windows and Rustup. If Rustup asks for native build tools,
install Visual Studio Build Tools with the C++ desktop workload.

```powershell
winget install Git.Git Rustlang.Rustup
cargo run --manifest-path rust/crates/gitdcy-gui/Cargo.toml
```

### Linux Mint / Ubuntu

```bash
sudo apt update
sudo apt install -y build-essential git pkg-config libx11-dev libxcb1-dev libxkbcommon-dev libwayland-dev libxrandr-dev libxi-dev libgl1-mesa-dev
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh
cargo run --manifest-path rust/crates/gitdcy-gui/Cargo.toml
```
