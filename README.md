# GitDCY

Git workspace client for several devices: it keeps every checkout in step through Git alone, and refuses a push that breaks the repository's rules.

Pulls are fast-forward only. No auto-merge, no auto-rebase, no force-push.
The command line is Go, standard library only; the desktop GUI is Rust (egui).


## Layout

- `*.go`: The `gitdcy` command.
- `rust/`: The earlier Rust command line, its core, and the GUI (`rust/crates/gitdcy-gui`), which still uses that core.
- `testdata/`: Fixtures for the tests.
- `docs/`: [Workspace: status, sync, identities, checks](docs/workspace.md), [repository rules](docs/rules.md), [checkouts, relate, carry](docs/checkouts.md).
- `.gitdcy.local.example.toml`: Example of the machine-local settings file.


## Status

| Part                | Linux | macOS | Windows |
|---------------------|-------|-------|---------|
| `gitdcy` builds     | Y     | Y     | Y       |
| `go vet`, `go test` | Y     | N     | N       |

N: not run there. The macOS and Windows builds are cross-compiled from Linux.
The GUI is not in this table; its build is in [docs/workspace.md](docs/workspace.md).


## Use

```sh
gitdcy doctor                 # workspace root, repositories found, config, findings
gitdcy status                 # every checkout: branch, dirty, ahead, behind
gitdcy dashboard              # the same as a terminal UI
gitdcy sync --all             # fetch, fast-forward clean branches, move dirty work through private WIP refs
gitdcy audit --all            # what may not go to a public remote
gitdcy rules                  # which rule applies here, and why
gitdcy rules install          # pre-push hook that runs `gitdcy rules check`
gitdcy rules scan --since all # every checkout against the rules, all pushed history
gitdcy checkouts              # fetch each upstream and say where each checkout stands
gitdcy checkouts update       # fast-forward only what is safe
gitdcy relate main origin/main
gitdcy carry send HOST:PATH --from NAME --operation ID --worktree
```

| Command | Does |
|---------|------|
| `doctor`, `status`, `dashboard` | Read the workspace. `status --format json` gives the `gitdcy.response.v1` envelope. |
| `sync`, `commit`, `push`, `clone` | Move work. Dirty work goes through `refs/gitdcy/wip/*` on a private `sync` remote. |
| `trust-device` | Accepts WIP from another device, for one repository or `--all`. |
| `identity`, `check`, `audit`, `policy`, `install-ignore` | Commit identity per repository family, local checks before a push, public-remote safety. |
| `set-sync-remote`, `set-origin-remote`, `save-manifest` | Remotes and the workspace manifest. |
| `rules` | Where a repository may be pushed, protected branches, personal data, tokens, programs and large files in a push. |
| `checkouts`, `relate`, `carry` | Checkouts against their upstream, how two commits relate, work moved between two checkouts. |

Settings: `local.toml` and `workspace.toml` in the app config folder; the rules in a private `rules.toml`.
Device access is the Git host's: a device that can fetch and push can sync.


## Build

Go 1.24 or newer and Git:

```sh
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy.exe .
GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o gitdcy-darwin-arm64 .
go vet ./... && go test ./...
cargo build --release --manifest-path rust/crates/gitdcy-gui/Cargo.toml
```

The tests use a home folder of their own and never read this machine's settings.


## License

MIT, see [LICENSE](LICENSE).
