# Checkouts, relate, carry

Contents: [Checkouts](#checkouts) · [Relate](#relate) · [Carry](#carry)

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
