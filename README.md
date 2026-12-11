# GitDCY

Private Git-only multi-device workspace client.

GitDCY keeps source repos native on each device while avoiding manual
`git fetch` and `git pull` across many projects. It is intentionally strict:

- Git is the sync layer.
- Ignored files are ignored unless explicitly allowlisted for private WIP sync.
- Pulls are fast-forward only.
- Dirty work can be moved through private WIP refs on a `sync` remote.
- No auto-merge, auto-rebase, or force-push.

The command line, `gitdcy`, is written in Go with nothing but Go's standard
library: no third-party modules (`go list -m all` lists only GitDCY itself).
Until 2026-11-08 it was Rust; that version and the desktop GUI (egui, which
still uses the Rust core) are kept in `rust/`.

## Run From Source

The command line needs Go (1.24 or newer) and Git on every device:

```bash
git clone https://github.com/<owner>/gitdcy.git
cd gitdcy
go run . doctor
```

Put it on `PATH` with one static build (no C compiler needed):

```bash
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o ~/.local/bin/gitdcy .
gitdcy doctor
```

On Windows (PowerShell) the same is
`$env:CGO_ENABLED=0; go build -trimpath -ldflags='-s -w' -o $HOME\.local\bin\gitdcy.exe .`,
or `go install -trimpath .`, which puts `gitdcy.exe` in `%USERPROFILE%\go\bin`.
Run the same command again after pulling updates.

The GUI is Rust (egui) and needs Rust, Cargo and Git:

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

Useful CLI checks:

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

## Sync Multiple Devices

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

A future pairing service could show simultaneous approval popups on two devices
over a private mesh network or LAN, and copy workspace settings between them.
The current release keeps the transport Git-only so it remains portable and
easy to audit.

## Daily Use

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

## Local Config

GitDCY reads machine-local settings from the app config directory as
`local.toml`, and keeps the workspace manifest there as `workspace.toml`. When
run from this source checkout, it also reads `.gitdcy.local.toml`; that file
is ignored by Git.

Until 2026-11-08 these files were YAML (`local.yaml`, `workspace.yaml`,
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

## Separate Git Identities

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

## Optional Local CI Checks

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

## Repository Rules

A repository's rules travel with the repository, not with a folder on one
device. They are declared once per repository in the owner's rules file, a
private TOML file, and found by the repository's identity: its first (root)
commit, with remote URLs as a hint. Each rule says:

- where the repository may be pushed: `selfhosted` (only remotes on hosts listed
  under `selfhosted`, localhost, or a path on this device; an SSH alias that
  resolves to a listed host counts), `nowhere` (no push at all), `anywhere`, or
  a list of allowed remote URL prefixes (a prefix ends at a path boundary, so
  `github.com/example-org` does not match `github.com/example-org-other`);
- protected branches, which take no direct push and are reached only through a
  pull request (deleting one on the remote is refused too);
- a note with the owner's reason, shown with a refusal.

```toml
# Hosts that count as self-hosted (names or addresses).
selfhosted = ["forge.example.com", "192.0.2.10"]

# The personal-data check on every push: the owner's own words, and private
# addresses that do belong in commits. Kept here, in the owner's private file,
# never in a repository.
personal = ["Jane Doe"]
allow = []

# Words that never leave for a host that is not self-hosted: a nickname,
# device names, the private network's name. A push to a self-hosted host may
# carry them (the owner's own notes do); any other push is refused for them.
# Each is matched as a whole word, in any case, so a short one ("jdoe") does
# not match inside another; binary files are not read for them. The
# repository's own name on the remote pushed to (the URL's last part, without
# ".git") is left out for that remote only, which already names it: a
# repository "widget" may say "widget" on github.com/example-org/widget, and
# any other repository is still refused for it.
outside = ["jdoe", "laptop-jane"]
# The same pushes are read for personal data by its shape (see below): home
# folder names, tailnet addresses, IBANs. A value that may leave goes in
# `allow`, exactly: "/home/jdoe" (or "jdoe"), "100.101.102.103",
# "host.tail1234.ts.net", an IBAN without spaces.

# Words that never go in a commit message, matched in any case and in the
# message alone (file content is not read for them): an AI tool's credit
# line, for instance. Each is policy, not personal data, so a refusal shows it.
message_words = ["generated by some-tool", "co-authored-by: some-bot"]

# Who may author and commit what a push sends: "Name <address>", or an address
# alone for any name. Without it there is no identity check.
identities = ["Jane Doe <jane@example.com>"]

[[repo]]
name = "example-app"
first_commit = "0123456789abcdef0123456789abcdef01234567"
remotes = ["ssh://git@forge.example.com:2222/team/example-app.git"]
push = "selfhosted"     # or "nowhere", "anywhere", or ["github.com/example-org/"]
protected = ["main"]
note = "Customer data: it stays on our own forge."
# This repository's own identities, in place of the list above.
identities = ["Jane Doe <jane@example.com>", "Sam Roe <sam@example.com>"]
# Values allowed in this repository alone, on top of the file's allow, of the
# same kinds: a service account's address in a private audit, or a made-up
# home folder in a test; also the path of a program or large file that
# belongs here (a folder ends in "/"; a bare name lets no file in).
allow = ["billing@example.com", "testdata/fixtures/"]
```

`git rev-list --max-parents=0 HEAD` shows a repository's first commit. A rule
without `first_commit` is found by its `remotes` alone; a shallow clone has a
different first commit, so give such a rule its `remotes` too. The file is
strict: an unknown key, an unknown `push` word, an empty list or two rules for
one repository is an error, and an error refuses the push.

GitDCY reads the rules file from `rules_file` in this device's own `local.toml`
(never from a `.gitdcy.local.toml` in the current folder, which a repository
could carry), else `rules.toml` in GitDCY's config folder. `--rules FILE`
overrides both.

```bash
gitdcy rules                       # which rule applies here, and why
gitdcy rules --format json         # the same, for scripts
gitdcy rules install               # pre-push hook and a copy of the rule into .git/
gitdcy rules check                 # what a push of this branch would be refused for
gitdcy rules scan                  # every checkout in the workspace against the rules
gitdcy rules scan --since all      # the same, over everything that ever reached a remote
gitdcy rules scan --mirrors DIR    # every bare repository in DIR, all history
```

`rules install` writes `.git/hooks/pre-push` and `.git/gitdcy-rules.toml`, a
copy of this one repository's rule and the self-hosted host list, so the rule
holds on a machine without the rules file. When the rules file has a rule for
the repository it wins, and `gitdcy rules` says when the copy is out of date.
The copy holds no personal words, message words, allowed addresses or the file's identities
(a rule's own identities and allow travel with it); without the rules file the check
reads for private mail addresses only. An existing pre-push hook is
moved aside as `pre-push.bak-YYYY-MM-DD` and runs after the check, with the same
arguments and input. When `core.hooksPath` sends git elsewhere and the hook
there does not call `.git/hooks/pre-push`, nothing is written and the command
says how to proceed. Running it twice changes nothing.

`rules check` is what the hook runs (`gitdcy rules check --stdin REMOTE URL`,
with the refs on standard input). It refuses a push to a remote or branch the
rule does not allow, and reads the commits being pushed (added lines, message,
author and committer) for private mail addresses (gmail, outlook, icloud, ...)
that are not the repository's own git identity, and for the owner's personal
words; a push to a remote that is not on a self-hosted host is read for the
`outside` words as well, and for personal data by its shape (below). A binary file (one git shows as "Binary files ... differ") that a pushed
commit adds or changes has its whole new content read for the personal words
too, as UTF-8 and as UTF-16LE (a Windows home folder path in a `.pyc`, `.pdb`
or `.dll`), ASCII letters in any case; a finding is `PATH: a word from the
personal list (in a binary file)`, masked like the others. No size is skipped:
a blob git cannot give refuses the push. Binary files are not read for
addresses or tokens. The commit message alone is read for `message_words`; a
finding names the commit and the word, and the refusal gives the fix: `git
commit --amend` for the last commit, or `git rebase -i BASE` marking the
commits `reword`. The rules file in use, when it lies inside the repository being checked
(compared by its resolved path), is not read for those words, which it lists
itself; it is still read for addresses and tokens. With `identities` set (in the rule, else at the top of the file), every
commit's author and committer must be on that list: an address matches in any
case, a name only where the entry gives one; an address on the list is no
personal-data finding either. Only what a push sends is read for identities,
never what already reached a remote (`rules scan`), where other people's
commits are. An identity refusal names the commit, the field and the
identity, and gives the line that rewrites the commits from the oldest refused
one with the identity git is set to (`git rebase -r BASE --exec 'git commit
--amend --no-edit --reset-author'`). A refusal names the commit and file and line, shows the value masked,
gives the way forward, and offers no way around it: a refusal is a question for
the repository's owner. Remote URLs are shown without user, password or port. A
missing gitdcy refuses the push too, so a rule is never skipped in silence.

What the remote pushed to has already is not read again. That is the commits
its own remote-tracking refs reach (`--remotes=REMOTE`), never another remote's:
a commit on a private remote is still read before it goes to a public one. The
remote's fetch and push URLs must be the same. Also left out, for every ref the
push sends: the commits each remote id git gives the hook reaches, and the
commits the refs the destination advertises reach (`git ls-remote`, asked once,
for at most 20 s; without an answer the check reads more, never less). Only ids
this repository has count. A deletion, and a ref set to a commit the
destination has, read nothing, so a mirror push of known commits answers in
about a second. A commit with the same patch (`git patch-id
--stable`), author and message as one of the remote's commits that the pushed
commit does not reach (a rebased pull request, a co-author's commit among it) is
read for its committer alone. A changed patch or message makes it a new commit,
read whole.

Exit codes: 0 when the push may go, 1 when it is refused or the command failed.
With `--format json` the result is the `gitdcy.response.v1` envelope
(operations `rules`, `rules.install`, `rules.check`, `rules.scan`), errors
included; a refusal is `data.refused = true` with one line per reason in
`data.reasons`.

### Programs and large files

Every push, wherever it goes, is refused for a file a pushed commit adds or
changes that is a compiled program or larger than 10 MiB: build output, which
git keeps in the history for good. A program is known by its first bytes:
ELF (Linux), PE (`MZ`, Windows) or Mach-O (macOS, a universal binary too;
a Java class file starts the same). Only files git shows as binary are read
for them, four bytes each; a file's size comes from `git cat-file
--batch-check`. A finding is `PATH: an executable program (ELF, 30.1 MiB)`
(kind `executable`) or `PATH: a file over 10 MiB (12.0 MiB)` (kind
`large-file`), and the refusal gives the fix: `git rm --cached PATH`, amend
or rebase the commit, and add the file to `.gitignore`. A deletion adds
nothing. A file that belongs in the repository goes in `allow`, the
repository rule's or the file's: its path exactly, as git shows it from the
repository's top (`tools/helper.exe`), or a folder ending in `/`
(`testdata/fixtures/`). Only a value that looks like a path (it has a `/` or
a `.`) lets a file in here: a bare name such as `tv` lets no program or large
file in, and is for the personal-data check alone. What already reached a
remote is not read for them (`rules scan`).

### Personal data by its shape

What goes to a host that is not self-hosted (a push, and in `rules scan` what
reached such a remote) is read, where the `outside` words are, for three
shapes no word list has to name:

- `home-path`: a home folder's name in a path: `/home/NAME/`, `/Users/NAME/`,
  `C:\Users\NAME\` (also with doubled backslashes, as JSON writes them, and
  `C:/Users/NAME/`). The path must start there (`example.com/home/news` is a
  URL, not a home folder). Placeholders are left alone: `user`, `username`,
  `you`, `me`, `name`, `example`, `runner`, `runneradmin`, `ubuntu`, `root`,
  `vagrant`, `codespace`, `node`, `app`, `builder`, `shared`, `public`,
  `default`, `linuxbrew`, `vscode`, `gitpod`, `test`, `tester`, `admin`,
  `administrator`, `guest`, a name starting with `your`, a name of one letter
  or starting with a dot, and any name with `$`, `%`, `<`, `>`, `{`, `}`, `*` or an ellipsis in it. The
  finding shows the folder and the name's first letter (`/home/j…`).
- `tailnet-address`: an address of a device on this device's tailnet, its
  MagicDNS suffix (`tail1234.ts.net`) or a name under it, and each device's
  MagicDNS name, as `tailscale status --json` gives them (asked once per run:
  this device and its peers). Any other address in Tailscale's ranges
  (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`) is a documentation or test value
  (`100.64.0.1`), not a device, and is no finding. Without tailscale (not
  installed, or not running) the kind is not read, and a scan's `detail` says
  so in one line. A scan's cache is read again when the tailnet changes (a
  device joins or leaves).
- `iban`: a bank account number of a known country's length that passes the
  IBAN check (mod 97), upper case, a space allowed between groups of four.
  Shown as its country code (`NL…`).

A value on `allow`, exactly and in any case, is no finding: a home folder as
`/home/NAME` (or the `NAME` alone, for every form of it), an address or MagicDNS
name as written, an IBAN without spaces. A self-hosted host may receive all
three.

### Tokens and private keys

The same read refuses credentials in the added lines and the message
(finding kind `token`): Supabase (`sbp_`, `sb_secret_`), GitHub (`ghp_`,
`gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_`), Anthropic (`sk-ant-`), OpenAI
(`sk-proj-`, `sk-svcacct-`, `sk-admin-`, and `sk-` with 48 letters and
digits), DeepSeek (`sk-` with 32 hex), AWS access key ids (`AKIA`, `ASIA`),
Google API keys (`AIza`), Stripe live keys (`sk_live_`, `rk_live_`; test keys
pass), Slack (`xoxa-`, `xoxb-`, `xoxp-`, `xoxr-`), Hugging Face (`hf_`) and PEM
private keys (a `BEGIN ... PRIVATE KEY` header followed by a line of the key).
Only these prefixed formats are looked for, each with its length and a word
boundary on both sides; a placeholder (`xxxx`, `EXAMPLE`) is no token. A
finding shows the first six characters and the length, never the value.
`rules scan` reports them in what already reached a remote, the same way.

What to do: first rotate the token at its provider (revoke it, make a new
one), because it is exposed the moment it is pushed, and one in a pushed
commit is exposed already. Then take it out of the commit (`git commit
--amend`, or the `git rebase -i` line the refusal gives for older commits),
and keep secrets in a file git ignores or in a vault. No `allow` entry passes
a token. A test that needs a token-shaped value builds it at run time
(`"sk_" + "live_" + ...`), so the source holds none.

### Every checkout at once

`gitdcy rules scan [PATH...] [--since DATE|all]` reads every checkout in the
workspace (or the ones named) against the rules, without changing anything:
per checkout its `rule` and where it may be pushed (`push`), its `remotes` with
`allowed` for each, the ones its rule `forbidden`s (a self-hosted-only
repository with a public remote), whether git runs the push check there
(`hook`), and personal data in what already reached a remote since `--since`
(`pushed_commits`, `pushed_findings`; the last 7 days by default, a bare date
from the start of that day, `--since all` for all of it; the commits on a
remote that is not on a self-hosted host are read for the `outside` words and
the shapes too, each remote but for the repository's own name on it). Words
added to the rules file later are only found in older history by a scan that
reaches it: run `--since all` after adding one. The text lists only checkouts with something to
say. A missing checkout is a warning; the exit code is 0 unless the command
itself failed.

A scan reads each pushed commit once. It keeps what it found in each commit
it read, by commit id (for the pass over every remote and, apart, for the pass
over the public ones), as long as the commit is still on a remote, in the user's cache folder (`gitdcy/pushed-read.json`
in `$XDG_CACHE_HOME`, else `~/.cache`, on Linux; `~/Library/Caches` on macOS;
`%LocalAppData%` on Windows). The next scan lists the commits in the window
without their diffs and reads only the ones it has not read; the findings are
the same as a full read gives, and a narrower scan keeps what a wider one read,
so a regular `--since all` reads only what was pushed since. A change to the
rules file, to the repository's own git identities or to gitdcy itself reads
every commit in the window again,
and so does a rewritten history (a force push), whose commits have new ids. The
file holds commit ids and what was found, masked as a scan shows it; removing it
costs one full read. `rules check`, the push check, reads every commit a push
sends that the remote does not have already, with no cache.

### Mirrors

`gitdcy rules scan --mirrors DIR [--since DATE] [--published-at URL]` reads
every bare repository directly in `DIR` (`NAME.git`): a forge's pull mirrors of
repositories that have no checkout anywhere. All branches and tags are read,
all history unless `--since` narrows it, as published to the URL the
repository's own config names for a remote (`origin` first): the self-hosted
test, the `outside` words (but for its own name), the shapes and `allow` apply
as for a pushed checkout. A repository whose config names no remote is
published at `--published-at` followed by its name (`--published-at
https://github.com/example-org/`), else read as published to a host that is not
self-hosted, which its `detail` says. Nothing is written in `DIR`; what was read
is kept in the same cache as above, so a repeated scan reads only new commits.
The JSON is the scan's own, one entry of `checkouts` per repository, with
`data.mirrors` set; mirrors have no rule and no reminders.

Mirrors of GitHub: with `--github-owner NAME`, or a folder named `github-NAME`
(as a forge names an owner's pull mirrors), `gh repo list NAME --limit 1000
--json name,isFork,visibility` is asked once, and each mirror is matched to a
repository by name in any case:

- a private (or internal) repository is read as one on a self-hosted host:
  for private mail addresses, the personal words and tokens, not for the
  `outside` words or the shapes;
- of a fork, only the commits one of the owner's identities authored are
  read (git's own `--author`; a commit the owner only rebased or
  cherry-picked is upstream's work): the global git identities, the rules file's `identities` (its own
  and its rules'), the identity profiles in `local.toml`, and GitHub's
  no-reply addresses `NAME@users.noreply.github.com` and
  `ID+NAME@users.noreply.github.com`. The upstream authors' commits are theirs;
- each entry gains `visibility` (`public`, `private`, `internal`) and `fork`.

A mirror GitHub does not list is read as before. Without gh, or with gh not
signed in, every mirror is read as before and `data.detail` says why.

### No dirty dishes

With a `[hygiene]` table in the rules file, `rules scan` and `rules check` also
remind of work left lying around, each reminder with what clears it:

- a dirty tree (local changes not committed) or a pull not done (commits on the
  upstream, as of the last fetch: nothing is fetched);
- commits on no remote from before today, so they stayed unpushed past a day's
  end (before a push: the ones that push leaves behind);
- a branch not merged into the default branch (`origin/HEAD`, else
  `origin/main` or `origin/master`, else a local `main` or `master`) for
  `branch_days` or more, counted from its oldest commit the default branch lacks;
- an open pull request on GitHub, read with `gh search prs` when `gh` is
  installed and signed in (one search per owner for a scan); otherwise their
  state is `unknown` and the reminder says why.

```toml
[hygiene]
branch_days = 3                       # default
skip = ["github.com/example-employer/"]   # repositories that keep their own rules
skip_folders = ["backups"]            # default: copies kept as they were
```

A repository whose remote starts with a `skip` prefix gets no reminders
(`hygiene_off` says why), and without the table there are none at all. Nor
does a checkout with a `skip_folders` name above it (`~/backups/2026-11-01/app`;
a checkout itself named so is still read; `skip_folders = []` for none), or an
empty checkout (no commit and no file). Open pull requests are asked only for
the GitHub repositories something was pushed to from the checkout, so a clone
of another person's project or a fork's upstream is not asked about. When
`gitdcy checkouts` had a fetch refused for want of a login (git could not ask
for a user name, a credential helper wanted a prompt, a 401 or 403, a refused
SSH key), the host is kept (`fetch-failures.json` in gitdcy's cache folder)
until a fetch from it goes through; a scan then says once per host that this
device cannot fetch there (`data.fetch_refused`: `host`, `at`, `error`,
`since`, the oldest last good fetch, and `checkouts`), and those checkouts'
`stale_remote` names it and they get no `behind`, `unpushed` or `branch`
reminders, which would be read against refs as old as that fetch. The push
check prints its reminders on one line on standard error and never refuses a
push for them; in JSON they are `data.reminders`, each with `kind` (`dirty`,
`behind`, `unpushed`, `branch`, `pull-request`, `pull-requests-unknown`),
`text` and `fix`. A scan's `hygiene` per checkout also holds the counts
(`changed`, `behind`, `unpushed`, `unpushed_before_today`), `fetched_at`, the
`branches` and the `pull_requests`; `data.pull_requests` says once for the
whole scan whether GitHub could be asked (`known`, `unknown` with
`pull_requests_detail`, or `not-asked`), and the text says it once too.

## Checkouts

`gitdcy checkouts [PATH...]` fetches each checkout's upstream and says where
it stands: `current`, `behind` (with the newest upstream commit), `ahead`,
`diverged`, `changed` (local changes only), `rewritten`, `rewritten-left`,
`followed`, `missing`, `no-upstream` or `error`.
Without paths it reads every repository in the workspace. `--no-fetch` shows
what the last fetch knew, for a view that refreshes often.

`gitdcy checkouts update [PATH...]` fast-forwards a checkout only when it is
behind with no local changes (untracked files included) and no local commits.
It never makes a merge commit, rebases, forces, or touches local changes; a
checkout that cannot be fast-forwarded is reported and left as it is.
`--rules` takes, in place of a path, the checkout that holds the rules file in
use (found as `gitdcy rules` finds it), so a daily job can keep every device's
push check on the current rules wherever they live; with no rules file, or one
in no git checkout, it says so and succeeds.

```bash
gitdcy checkouts
gitdcy checkouts ~/code/app ~/code/lib --format json
gitdcy checkouts update ~/code/app
gitdcy checkouts update --rules
```

A path is used as given and reported the same way, so a caller can match its
own list; a leading `~/` is the user's home, also on Windows, where the shell
does not expand it. A fetch never asks for a password (`GIT_TERMINAL_PROMPT=0`,
`GCM_INTERACTIVE=never`) and is stopped after 60 seconds; a failed fetch is
named in the checkout's `fetch_error`, and the rest is then as of the last
fetch.

With `--format json` the result is the `gitdcy.response.v1` envelope
(operations `checkouts` and `checkouts.update`); `data.checkouts` holds, per
path: `path`, `state`, `branch`, `tracking_branch`, `remote` (without user,
password or port), `behind`, `ahead`, `changed`, `files` (each changed path with
its two-letter `git status --porcelain` code; names only, never contents),
`head` and `upstream` (`hash date subject`), `head_time` (Unix seconds),
`updated`, `fetch_error`, `detail` and `rewrite` (below). A missing checkout, an error or a failed
fetch is also a warning, and makes the outcome `partial`. The exit code is 0
unless the command itself failed.

Any path can be named, so reading a checkout's state never runs its hooks or
its fsmonitor (both can be set by the repository's own config), takes no
optional locks and never prompts; only the fetch (skipped with `--no-fetch`)
and `update`'s fast-forward run git as you configured it.

`--facts` adds, per checkout that is not missing, what a tool moving or
retiring it needs so that no work is lost. It is slower, since it hashes local
changes, so views that refresh often leave it off. `facts` holds:

- `head` (full commit id), `branch` (`git symbolic-ref --short HEAD`),
  `upstream`, `ahead`, `behind`, and `origin` (its URL without user or
  password, the rest as configured);
- `changed` and `untracked`, counting each untracked file on its own
  (`--untracked-files=all`), or `status_error` when `git status` failed;
- `stashes` (commit ids), `unpushed_commits` and `unpushed_tips` (commits on
  local branches that no remote-tracking branch holds, and the branch tips
  among them);
- `ignored_state`: ignored files that usually cannot be rebuilt (`.env`, local
  databases, keys, `*.private.*`), by name only, never their contents;
- `fingerprints`: `sha256:HEX PATH` (or `link:HEX`, `dir`) for every file that
  differs from HEAD, deletions left out; null past 4096 files or 1 GiB;
- `tree`: the id `git add -A && git write-tree` would give, computed in a
  throwaway index and object folder so the repository is never written to;
  identical working trees give identical ids on every device;
- `carry_trees`: tree ids of commits under `refs/carry/`.

A git read inside `--facts` that answers more than 1 MiB or takes longer than
8 seconds counts as failed, and that fact falls back (for example no
fingerprints).

```bash
gitdcy checkouts --no-fetch --facts --format json -- /abs/path/to/repo
```

A tool that keeps checkouts level on several devices runs this on each one
(`--facts` when it moves or retires work), and GUITboard reads it for its
picture when GitDCY is installed.

### A rewritten upstream

A history rewritten on the remote (a force push, as after taking data out with
git-filter-repo) leaves every clone with the old commits, and the next pull
and push would bring them back. A checkout is `rewritten` when a fetch
force-updated a remote-tracking ref (its reflog says `forced-update`; the old
value is an old tip) and a local branch has commits beyond its upstream that
an old tip holds. `checkouts update` follows it when all of these hold: no
local changes to tracked files, no stash, no other worktree, and no local
branch with commits of its own (commits on no remote-tracking ref and in no
old tip). Following:

1. writes every branch, tag and old tip to `NAME.pre-rewrite-YYYY-MM-DD.bundle`
   beside the checkout (`-2`, `-3` when the name is taken), outside the
   working tree;
2. moves the checked-out branch to its upstream's new tip with
   `git reset --keep`, and other branches on the old history with
   `git update-ref`;
3. deletes a branch that is all old history only when the remote branch it
   follows is gone; any other branch on the old history is kept and named;
4. keeps untracked and ignored files; a file the rewritten history no longer
   has stays in the folder when that history ignores it (an `.env` taken out
   of the history), and otherwise leaves the folder, named in `removed`, its
   content in the bundle. A file the rewritten history adds that is here
   untracked or ignored makes it `rewritten-left`, since `reset --keep` would
   overwrite an ignored file.

Nothing runs gc or expires a reflog: the old objects stay in the repository,
reachable from no ref that a push sends. A ref that still holds an old tip
afterwards (a remote-tracking ref of a remote branch that is gone, a kept
branch, a tag) is named in `old_refs`; `git fetch --prune` clears the first
kind. Without a safe follow the state is `rewritten-left`, the checkout is not
touched, and the detail gives the reasons and the command a person runs: a
`git rebase --onto` that moves only the branch's own commits, or
`git reset --keep` for local changes or a stash. After a follow the state is
`followed` (`updated` true); the next read says `current`. A repository
without reflog files (the reftable backend) is read as before.

In `--format json`, `rewrite` is null, or holds `branches` (each `branch`,
`upstream`, `own` commits and `action`: `follow`, `delete` or `keep`), `left`
(the reasons; empty when update follows it), `command`, `bundle`, `removed`
and `old_refs`.

## Relate

`gitdcy relate A B` says how two commits or refs of one repository relate:
`equal`, `ahead` (A holds all of B and more), `behind`, `diverged` (each has
commits the other lacks, from a common ancestor), `unrelated` (no common
history) or `missing` (no repository at that path, or A or B is not in it),
with `ahead` and `behind` counting the commits only in A and only in B.
`--list N` also lists up to N of those commits on each side, newest first.
Nothing is fetched, and git runs without the repository's hooks or fsmonitor.

```bash
gitdcy relate main origin/main
gitdcy relate --repo ~/code/app 1a2b3c HEAD --format json
printf '%s\t%s\t%s\n' ~/code/app 1a2b3c HEAD | gitdcy relate --stdin --format json
```

`--stdin` reads `PATH<TAB>A<TAB>B` lines and answers each in order, so a tool
comparing many checkouts asks once. The JSON is the `gitdcy.response.v1`
envelope (operation `relate`); `data.relations` holds, per question: `repo`,
`a`, `b`, `a_commit` and `b_commit` (full ids, null when not there),
`relation`, `ahead`, `behind`, `detail` and, with `--list`, `only_a` and
`only_b` (`id`, `subject`). A `missing` answer is also a warning. The exit
code is 0 unless the command itself failed.

## Carry

`gitdcy carry` moves work between two checkouts of one repository (on two
devices, say) without overwriting or deleting anything on either side.

- `gitdcy carry send DEST --from NAME --operation ID` pushes into the checkout
  at `DEST` (as `git push` names it: `host:path`, a URL or a path) under
  `refs/carry/NAME/ID/`: each branch at a `--tip` (`heads/BRANCH`, or
  `tips/COMMIT` where no branch points at it), each `--stash` (`stash/N`,
  newest first), `--head COMMIT` (`head`) and, with `--worktree`, the working
  tree, untracked files included, as a commit on top of HEAD (`wip`). That
  commit is made in a throwaway index and object folder, so the sending
  checkout is not written to. `GIT_SSH_COMMAND` in the environment reaches
  the other side; neither side's hooks run.
- `gitdcy carry place --from NAME --operation ID`, in the receiving
  checkout, makes a branch only where its name is free (else
  `carry/NAME/BRANCH`, else the ref is kept), stores each stash entry once
  (`git stash store`), and applies the working tree only when the checkout is
  clean and at the commit the work was made on (else the branch
  `carry/NAME/wip-ID`, else the ref is kept). With `--fast-forward BRANCH` it
  instead moves that branch, when it is checked out, to the carried `head`,
  only when the branch is behind and only as a fast-forward.
- `gitdcy carry aside --as REF` stashes the uncommitted work, untracked files
  included, keeps it under `REF` and takes it off the stash list, once the
  work continues elsewhere: `git stash apply REF` brings it back. A clean
  checkout has nothing to set aside and is left alone.

```bash
gitdcy carry send desk:code/app --from laptop --operation 1 --tip feature --stash 'stash@{0}' --worktree
gitdcy carry place --repo ~/code/app --from laptop --operation 1
gitdcy carry aside --as refs/carry-aside/desk-1 --message 'continues on desk'
```

Each line `place` prints is one thing done or left (`branch NAME`,
`stash COMMIT`, `applied the working tree`, `kept REF`); with
`--format json` the envelope (operations `carry.send`, `carry.place`,
`carry.aside`) holds them as `data.placed` (`action`, `name`, `text`). The
refs under `refs/carry/` stay as the record of what arrived. A carry that
cannot be done exits 1 and says why.

## Configure Private WIP Sync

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

## Public Repo Safety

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

## Build Binaries

```bash
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy .
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy-darwin-arm64 .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy.exe .
cargo build --release --manifest-path rust/crates/gitdcy-gui/Cargo.toml
```

The Go build cross-compiles to every platform from any one of them. `go test
./...` runs the command line's tests; they give themselves a home folder of
their own, so they never read or change this machine's settings.

The Rust workspace in `rust/` (the old CLI and its core, `rust/Cargo.toml`,
with its own lock) still builds and tests (`cargo test --locked` in `rust/`):
the GUI uses that core, and the old CLI stays for comparison and rollback. The
GUI is its own Cargo workspace with its own `Cargo.lock`.

Binary paths:

- GUI: `rust/crates/gitdcy-gui/target/release/gitdcy-gui` (`.exe` on Windows)
- CLI: `gitdcy` (`gitdcy.exe` on Windows), where `-o` put it
