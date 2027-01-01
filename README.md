# taskroll

A work tracker kept in git. Epics, tasks and entries are JSONL records in the repository; the markdown people read is generated from them; every change goes through the CLI, which validates it, stamps who made it and when, and regenerates the views under a lock. It is built for a team of people and AI agents working in one repository, often in parallel branches and worktrees.

![The board of a project on a server: To do, In progress, In review and Done columns of task cards with sizes, epics, labels, assignees and ready or blocked badges](docs/images/board.jpg)

| A task, with its comments | Epics and their progress | The list, in the dark theme |
|---|---|---|
| ![A task's page: the description, comments by three people, and its status, assignee, size, epic and dependencies at the side](docs/images/item.jpg) | ![The Epics view: each epic with a progress bar, opened to its tasks and their status](docs/images/epics.jpg) | ![The list of a project's tasks in the dark theme, with status, epic, size and assignee](docs/images/list-dark.jpg) |

The pictures are of a [server](#hosting-trackers) with the sample project. A tracker in a repository has the same views, without projects and assignees.

## Try it

The repository carries a sample project, a fictional storefront with three epics, work in every status, dependencies, comments, a debt list and some ideas:

```sh
git clone https://github.com/hvish/taskroll && cd taskroll
go run ./cmd/taskroll --help
cd examples/demo
go run ../../cmd/taskroll list --ready
go run ../../cmd/taskroll serve      # open the printed URL
```

Changes you make there are ordinary file changes; `git checkout -- examples` puts the demo back.

## Why records, not markdown

Hand-edited markdown task lists drift: two branches renumber the same task, a status changes in one file and not in the summary that copies it, and an agent rewriting a table drops a row nobody notices. taskroll keeps one source and derives everything else from it:

- **Records are the only source.** Each item is one JSON object on one line, keys in a fixed order, so a change is a one-line diff and a merge is per record.
- **Only the CLI writes them.** Every write validates against a published JSON Schema, refuses unknown keys, stamps who and when, and regenerates the views before releasing the lock.
- **Views are generated and gated.** `taskroll index --check` fails CI when a generated file differs from what the records produce, so a hand edit cannot survive review.
- **The core knows nothing about your project.** Sizes, fields, markers and collections come from `taskroll.json`; extra views plug in through hooks.

## Start a tracker in a repository

Download the binary for your machine from the [latest release](https://github.com/hvish/taskroll/releases/latest) (`darwin` is macOS, `amd64` is Intel):

```sh
f=taskroll-darwin-arm64             # or darwin-amd64, linux-arm64, linux-amd64
curl -fLO "https://github.com/hvish/taskroll/releases/latest/download/{$f,checksums.txt}"
grep "$f\$" checksums.txt | shasum -a 256 -c && sudo install -m 755 "$f" /usr/local/bin/taskroll
```

With Go, `go install github.com/hvish/taskroll/cmd/taskroll@latest` does the same. Then:

```sh
cd your-repo
taskroll init                       # writes .taskroll.json and docs/tasks/ (use --dir for elsewhere)
taskroll config user 'Your Name'    # optional; defaults to git config user.name
git add .taskroll.json .gitattributes docs/tasks && git commit -m 'Start taskroll'
```

`init` also installs the record merge driver in the clone's `.git/config` and routes the tracker's files to it in `.gitattributes`. Every other clone runs `taskroll config merge-driver` once: git never takes a merge driver from a committed file, because drivers run commands. A binary inside the repository is named by its path relative to the repository root, so every worktree runs its own build; if that binary is missing, the merge falls back to git's conflict markers rather than silently keeping one side.

Then:

```sh
taskroll epic new --slug payments --title 'Payments'
taskroll add --epic epic-0-payments --id PAY-001 --title 'Card checkout' --size M
taskroll add --epic epic-0-payments --series PAY --title 'Refunds' --depends PAY-001
taskroll status PAY-001 in_progress
taskroll done PAY-001 --on 2026-10-02        # the date it shipped
taskroll comment PAY-002 --body 'Waiting on the PSP contract.'
taskroll edit PAY-002 --epic epic-1-orders   # it keeps its id
taskroll reorder PAY-004 --before PAY-003    # what comes first is done first; also --after, --first, --last
taskroll list --ready --json                 # every read command takes --json
taskroll show PAY-002
taskroll velocity --weeks 8
taskroll burndown --group-by week --period quarter   # also month, fy, last-quarter, --since/--until
taskroll index --check                       # the CI gate
taskroll config show                         # every setting, set or default
taskroll upgrade --dry-run                   # move the tracker to the newest format
```

## What is in the tracker directory

| Path | What it is |
| --- | --- |
| `taskroll.json` | The tracker's definition: sizes and the points velocity counts them at, the task-line fields and markers, the legend a new epic starts with, and the collections of entries kept beside the epics. Edit it by hand; unknown keys are refused. |
| `data/<epic>.jsonl` | One epic per file, its record first, its tasks after it in the order they were written, or [sorted](#order) into. The source of truth. |
| `data/<collection>.jsonl` | One file per collection (debt, say), no epic record. |
| `epics/`, `<collection>/` | Generated markdown. Never edit it; the gate fails if it differs from what the records produce. |
| `archive/YYYY-QN.jsonl` | Closed entries and completed epics, swept at a release by `taskroll archive`. Append-only. |

A record is one JSON object per line, keys in a fixed order, so a change to one item is a one-line diff. The schema is [`item.schema.json`](item.schema.json); `taskroll version` prints the schema versions the binary reads, and a file written by a newer schema is refused rather than half-read.

## Settings

A tracker with no `taskroll.json` gets the defaults, which `init` writes out in full, every key at its default; `taskroll config show` lists each setting in effect and whether the file sets it. A project that sizes work by story points, tracks a quarter per task and keeps a list of ideas beside its epics would write:

```json
{
  "browse_url": "https://github.com/acme/shop/blob/main/docs/tasks",
  "sizes": [{ "name": "1", "points": 1 }, { "name": "3", "points": 3 }, { "name": "8", "points": 8 }],
  "epic": {
    "legend": "> Sizes are story points.",
    "fields": [{ "key": "quarter", "label": "Quarter", "pattern": "^Q[1-4]$" }],
    "markers": [{ "label": "urgent", "marker": "Urgent" }],
    "close_titles": false
  },
  "collections": [
    { "dir": "ideas", "type": "opportunity", "keys": ["title", "type", "status", "source", "opened"],
      "required": ["source"], "values": { "source": ["customer", "team"] } }
  ]
}
```

A financial year that does not open in January is set with `"fiscal_year_start": 4` (April), which `burndown --period quarter` and `--period fy` count from. It arrived in format 1.1, so a file that sets it declares `"format": "1.1"`; releases before v0.2.0 cannot read it.

`"name": "Acme Shop"` names the project, and `taskroll serve` shows it in the browser tab as `Acme Shop - taskroll` (with the item's id in front while one is open) and in the board's header, so boards of several projects open at once can be told apart. Without it the tab reads `taskroll`. It arrived in format 1.2, so a file that sets it declares `"format": "1.2"`; run `taskroll upgrade` first.

Each epic field becomes a flag (`--quarter Q3`) and each marker a switch (`--urgent`) on `add` and `edit`; each collection is filed with `taskroll new <type>` and its fields become flags too. A collection with a `series` numbers its entries (`TD-001`); one without names them by a slug from the title. The workflow is fixed (`todo`, `in_progress`, `in_review`, `done`, `dropped`): merging, velocity and every view depend on what the statuses mean.

## Linking to items

Every task line in a generated epic file carries an anchor named after its id, so `epics/epic-0-payments.md#pay-001` lands on that task in GitHub, GitLab or any browser of the repository. Set `browse_url` in `taskroll.json` to where the tracker directory is browsable, and every item gets a permanent link for docs, issues and chat:

```sh
taskroll show PAY-001
# ...
# link:       https://github.com/acme/shop/blob/main/docs/tasks/epics/epic-0-payments.md#pay-001
```

Entries in a collection link to their own file. `show --json` and `list --json` carry the link as `url`, and the web UI's copy-link button copies it. Ids are never reused, so an id means the same item for good. A link into the repository names the epic's file, so it changes when a task moves to another epic; the id, and a link to a [hosted tracker](#hosting-trackers), do not. The demo sets `browse_url`, so its links open the demo's files in this repository.

## The web UI

```sh
taskroll serve             # prints http://127.0.0.1:PORT/?token=...; open that URL
```

- **Board, List and Epics**, as tabs. Drag a card to change its status; the Done column shows the last 14 days unless you ask for all. Epics shows how far each one is, and a row opens to its tasks. The sidebar lists the open epics; the button beside one shows only its tasks on the board or list. On a server it also lists the [projects](#projects).
- **An item** opens in a dialog, in a panel beside the view, or on a page of its own at `/items/PAY-002`; the button at its top right changes which, and `⌘` or `Ctrl` and a click opens a new tab. Drag the dividers to resize the sidebar, the panel and the details. Click its title, description, size, epic, labels or dependencies to change them. If somebody changed the same field while you were editing, nothing is overwritten: you see their version beside yours and choose.
- **Finding things.** `⌘K` or `Ctrl-K` searches ids and titles. The filters are in the page's address, so a filtered view can be linked, and survives a reload and Back.
- **An epic** opens the same way, from its name anywhere or at `/items/epic-0-payments`: its title, description and comments, and under "Child items" how far it is and each task with its status, which you can change there. Add a task with only a title, or with "All fields". Dropped tasks stay in the list and are not counted. "Show on board" leads to the board with its tasks only.
- **The path** above an item is made of links: its project's board, its epic, and its own page.
- **Markdown** in descriptions, comments and epic intros is rendered, GitHub-flavoured, with a preview while you write. HTML in it is shown as text, links go only to the web, a mail address or the same page, and an image is a link rather than loaded, so a task cannot tell its author who reads it.

An item's copy-link button gives you the item's permanent link (see [Linking to items](#linking-to-items)). Opening the local server without its session shows a page that says how to start one. The UI writes through the same rules and lock as the commands, so the generated files stay current, and it follows your system's light or dark setting unless you choose one in the account menu, where you can also pick a colour.

It is for one person on their own machine: it listens on 127.0.0.1 only, needs the per-session token in the printed URL, refuses other hosts and origins, and runs under a strict Content-Security-Policy with no inline script (the one inline style its components need is admitted by a per-page nonce).

## Hosting trackers

A tracker lives in the repository by default, and that needs no server, account or network. When several people, machines or agents should share one list without merging it, put it on a server instead:

| | In the repository | On a server |
| --- | --- | --- |
| `.taskroll.json` | `{"dir": "docs/tasks"}` | `{"server": "https://tasks.example.com", "project": "SHOP"}` |
| Signing in | none | OpenID Connect in the browser, an access token for the commands |
| Holds | one tracker | many [projects](#projects) |
| Works offline | yes | no |
| History of changes | git | the server's log |

A tracker has one home. Nothing syncs between the two, so there is never a second copy to reconcile. A server keeps its tasks in a SQLite database. [Moving a tracker](#moving-a-tracker-in-or-out) in or out is a command.

**Run the server.** It speaks plain HTTP and belongs behind a proxy that adds HTTPS and passes the `Host` header on. Register `https://tasks.example.com/login/callback` as the redirect address with your OpenID Connect provider (Forgejo, GitLab, Keycloak and the like), then:

```sh
taskroll server setup               # asks for the address, the provider and the client secret
taskroll server
```

`setup` checks the provider, makes an empty database if there is none, and writes `~/.taskroll/server.json`; run it again to change something. Nobody gets in until you say so: see [Users](#users).

```json
{
  "url": "https://tasks.example.com",
  "listen": "127.0.0.1:8080",
  "data": "/home/me/.taskroll/data",
  "login": {
    "issuer": "https://id.example.com",
    "client_id": "taskroll",
    "client_secret_file": "/home/me/.taskroll/client-secret"
  }
}
```

Every setting is also a flag of `taskroll server`, which is enough for a container; the `Dockerfile` builds an image of the same command. Changes are dated in the server's time zone, so set `TZ` if it is not yours.

**Use it.** In a repository, on any machine:

```sh
taskroll init --server https://tasks.example.com --project SHOP
taskroll login                      # opens the browser: sign in, approve this machine
taskroll list --ready               # and every other command, as before
```

The project has to exist; [create it](#projects) on the board or with a command.

A machine needs only the server's address, never the provider's details. `login` gives it a token of its own, whose name the server's log has with every change it makes; revoking it on the board stops only that one. A token runs the tracker's commands and nothing else. For a machine without a browser, make a token on the board, under your name, and use `taskroll login --paste`. Where nothing can be stored, set `TASKROLL_TOKEN`, and `TASKROLL_SERVER` to the server it is for. `https://tasks.example.com/SHOP-12` opens that item.

What belongs to a machine rather than a repository is in `~/.taskroll`: `tokens.json` for the servers it signed in to, and the server's settings where one runs. Set `TASKROLL_HOME` to keep it elsewhere.

`fmt`, `index`, `upgrade`, `serve` and the merge driver are about files in a repository, so they say so and stop. A project's settings (sizes, fields, markers, collections) are changed where the server's data is, also while it runs:

```sh
taskroll server settings SHOP > shop.json        # print them, then edit the file
taskroll server settings SHOP shop.json          # check them, and replace the old
```

The key and the format stay as they are. Settings that a record would no longer pass, such as a size still in use, are refused with the records named, and nothing changes.

**Back up the data directory as a whole.** It holds the tasks (`taskroll.db`), the tokens' hashes (`server/tokens.json`) and the log of every change (`server/audit.jsonl`). A plain copy of a database can catch it in the middle of a write, so copy that file with `sqlite3 taskroll.db ".backup copy.db"`, which is safe while the server runs. Run it where the server runs: a container and its host may not see each other's locks.

**Copy the database before an upgrade.** A new release brings `taskroll.db` up to date when it first opens it, with any command, and an earlier release refuses it from then on. So stop the server first. Everybody has to sign in again after a restart, as always. To go back, stop the server, put the copy in its place (without a `taskroll.db-journal` beside it), and run the earlier release; what was written since the copy is lost.

### Users

```sh
taskroll server user add 7                       # sign in once: the page shows the id to add
taskroll server user list                        # numbers, names, access and logins
taskroll server user disable 2                   # stop somebody, at once; enable lets them sign in again
taskroll server user link 1 a81b --issuer https://sso.example.com
```

These commands run where the server's data is, also while it runs. Whoever can write there is the administrator; there is no other. In a container, give `--data` and `--issuer`, as for the server.

- **A user is a number, a name and one or more logins.** Tasks, access tokens and access go by the number, so they stay when the name or the login changes.
- **A login is a provider and its own id for somebody** (`sub`). The same id at another provider is somebody else. Nothing is linked by a name or an e-mail address, which can be given to another person.
- **The name is the user's own.** The first sign-in takes the full name the provider has, or without one the user name. From then on it changes only here: in the account menu on the board, or with `server user rename`. Nobody can take a name that another user has; only `rename` can give two people one. Names of letters from different alphabets can still look alike: the log of changes has the user's number.
- **To change the provider**, link everybody's login at the new one first, then run `server setup` with it and start the server again. One provider is used at a time. `unlink` ends a login that is no longer wanted, and its sessions; the user keeps the access tokens.
- **Disabling somebody ends their sessions and access tokens for good.** After `enable` they sign in and run `taskroll login` again.
- **What somebody creates, closes, comments or deletes is theirs by number too**, and is shown under the name they have now. An export has the names, and an import finds the user of a name as it does for [assignees](#assignees): it trusts the names in the files, and prints how much it gave to whom. `server user list` ends with the names that are no user's, and `server user credit 1 'robin (laptop)'` gives everything signed with one to a user. The server's log is not rewritten: it says what was done under the name of then.

### Projects

One server holds many projects. Each has a key, such as `SHOP`, that never changes, and a name that can. A key is 2 to 10 letters and digits, starting with a letter, so a whole word will do.

```sh
taskroll project new SHOP --name 'Web shop'      # or the + beside Projects on the board
taskroll project list
taskroll project rename SHOP --name 'Shop'
taskroll epic new --title 'Payments'             # SHOP-1
taskroll add --epic SHOP-1 --title 'Refunds'     # SHOP-2
taskroll list --project API                      # another project, for one command; or all
taskroll edit SHOP-2 --project API --epic API-1  # move it
```

- **Ids are `KEY-N`**, epics included, from one counter per project. A number is not given out twice while the project exists, and there is nothing to choose, so `--id`, `--series` and `--slug` are refused.
- **Capitals do not matter** in a key or an id you type, in a command, a link or a dependency: `shop-2` is `SHOP-2`.
- **A task can move to another project.** It gets a new id there. The old one leads to it, in commands, in links and in what other tasks depend on, for as long as the project it left exists. An epic stays where it is.
- **A task can wait for one in any project**: `--depends API-7`. A condition in words must not begin with an id.
- **A component** says which part of a project a task is about, for a project of several repositories. `"component": "api"` in a repository's `.taskroll.json` (`init --component api`) is given to what is added there; `--component` on `add`, `edit` and `list` sets or picks another. There is no list to keep: the ones in use are offered.
- **Every user with access sees and changes every project**, and may create one. If you ever need projects that some users cannot see, know that two things tell of them today: a former id says that its task moved, and a new project is refused a key that is taken.

All of it can be done in the browser, from the first project on: the + beside "Open epics" and the Epics view create an epic, and so does Create in a project that has none yet. An epic's title and description change where the epic is open.

The board of one project is at `/projects/SHOP`, and that of all together at `/projects/all`.

### Order

What comes first matters most: epics in their order, and in each its tasks. The board's columns, the list, the Epics view, the sidebar and `list --ready` all follow it, and entries of no epic come after the epics.

```sh
taskroll reorder SHOP-7 --first                  # an epic, among the epics of its project
taskroll reorder SHOP-9 --before SHOP-8          # a task, among those of its epic
taskroll reorder SHOP-9 --after SHOP-4           # or --last
```

On the board, drag the handle at the left of an epic in the Epics view, or of a task where its epic is open. Click the handle for a menu, or use `Alt` with the up and down keys on it. Dragging a card to another column changes its status and nothing else.

- **What is new goes last**, and so does a task moved from another epic or project. What comes back from the trash goes between the neighbours it had.
- **A move names its neighbours**, not a position, so two people can sort at once. If a neighbour was deleted or moved meanwhile, nothing changes and the command says why.
- **An export and an import keep the order.** Tasks are in the order of their lines. An epic's record has an `order` once the epics have been sorted.
- **In a repository** `reorder` moves the task's line. Epics go by their number there; only a tracker of [format 2](#compatibility) can sort them. If two branches sort one epic differently, the merge keeps our order and stops for a person.

### Assignees

```sh
taskroll add --epic SHOP-1 --title 'Refunds' --assignee me
taskroll edit SHOP-2 --assignee robin            # or none
taskroll list --assignee me                      # or a name, or none; repeat it for more
```

A task is for one person or for nobody, and starts with nobody. An epic has no assignee. On the board, set it in the details of a task or when creating one. Cards, lists and an epic's child items show it, and "Only mine" and "Assignee" among the filters go by it.

- **Those to choose from** are the [users](#users) with access. `me` is whoever the token belongs to. A name that nobody has, or that several have, is refused with the choices listed.
- **A person is a user, not a name.** Their tasks follow when the name changes. Where two have the same one, a number tells them apart: `robin#3`, which is also how to choose. The number is the server's own. The provider's id stays on the server: the board, the commands and exports never show it. An e-mail address is never shown or stored as a name: a user that has no other goes by `account 3`. So does one whose name would choose somebody else, such as `robin#3` or `none`. `--json` has `assignee_gone` for one without access.
- **A user without access** keeps their tasks, marked "no access", and gets no new ones. Give them to somebody else with `--assignee`.
- **An export has the name.** An import gives a task to the user with access that has exactly that name, if there is just one, and prints whom it gave how many. Any other name stays on its tasks, marked "no access", also when somebody of that name is added later.
- **In a repository** there are no users, so `--assignee` is refused. Names that came with an export are kept and shown.

### Deleting

```sh
taskroll delete SHOP-2                           # to the project's trash
taskroll delete SHOP-1 --with-tasks              # an epic and the tasks it has
taskroll trash                                   # what is there, when it was deleted and by whom
taskroll restore SHOP-1                          # back as it was, with the tasks that went with it
```

On the board, Delete is in the menu (three dots) of an open item, and Trash is at the foot of the sidebar.

- **What is in the trash is in no view, list, count, search or export.** Work that depended on it no longer waits, and waits again once it is restored. Its ids are not given out again; they lead to a note of who deleted it and when.
- **An epic takes its tasks with it**, and brings back exactly those. A task deleted before its epic comes back only after the epic.
- **Nothing leaves the trash for good**, except with its project.
- **Deleting a project is final.** Everything in it goes: items, trash, archive and ids. Its key is free again and numbers start at 1, so an old link may lead to something new. Tasks that had moved to another project stay there, without their ids of the deleted one. Dependencies on its items are removed elsewhere; text is left as written. Only a person signed in on the board can do it, in the project's menu, by typing the key. No command does, so an agent with a token cannot. Take an export or a copy of the database first if you may want it back.

In a repository there is no trash: Git has what was there, and the status `dropped` gives an item up.

### Moving a tracker in or out

```sh
taskroll server import SHOP docs/tasks --name 'Web shop' --map ids.tsv
taskroll server export SHOP out/tasks
taskroll server export --all out                 # every project, in out/SHOP and so on
```

Run both where the server's data is. Import gives every record of a repository's tracker an id of the project: each epic followed by its tasks in order, then the entries, then what is archived, so `epic-0-payments` becomes `SHOP-1` and its first task `SHOP-2`. Every mention of an old id in the records and the archive follows, and `--map` writes the pairs for what is outside them. It refuses a tracker whose text already holds one of the new ids for something else; choose another key. Before anything is kept, the new ids are mapped back and compared with the files. The tracker's `README.md` is not copied.

An export is a tracker of [format 2](#compatibility), with the same ids. Put it in a repository, point `.taskroll.json` at it, and it goes on from there with every command; or import it into a server under the same key.

It is a snapshot of one project, not a backup: it has no tokens and no log, and what is archived is in it only as the archive's lines, without comments or former ids. What is in the [trash](#deleting) is left out, and its numbers stay spent. Back up the [data directory](#hosting-trackers) for that. To take several projects elsewhere use `--all`, which writes them as of one moment; between two single exports a task can move, and be in both or in neither.

## Working in parallel

- **Ids never collide.** Allocation counts past every id in the records, the archive, every local and remote-tracking branch, and the uncommitted files of other worktrees.
- **Writes never lose each other.** Every write holds an exclusive lock on the tracker for the few milliseconds it takes, so two agents cannot overwrite each other's change. Every worktree of a clone shares the lock, because allocation reads the other worktrees' uncommitted records.
- **Merges are by record.** Two branches appending to one epic merge cleanly; a record changed on both sides merges field by field. A conflict keeps our side, stops the merge for a person, and leaves the other side's record as a comment on the item, so nothing is lost if the file is added without reading. After a merge that touched `data/`, run `taskroll index`.
- **A task can move to another epic on one branch.** Git merges each epic's file on its own, so a move leaves a note on the epic it left, and the merge reads it. If the other branch left the task alone, the merge is clean. If it changed the task, the merge stops: the task is in its new epic, and the other branch's version stays in the old one as `PAY-003.1` or the like, for you to copy from and drop. If both branches moved it, to different epics, the merge stops and every command refuses until you delete its line from one of the two files. Releases before this one do not know moves, so upgrade every machine before you move a task.

- **In a tracker of format 2 all ids share one series**, so two clones that have not fetched each other give out the same number more often. In one epic the merge stops and renumbers the other branch's task, with what depends on it there. In different epics git sees no conflict: every command then refuses, names both places and the next free number, and you change one line by hand. If both made a new epic, the two become one, for you to take apart. Fetch before you add, or keep such a tracker on a server.

## Embedding

A host program mounts the commands and plugs in what is its own (an index page, a status report, a ledger of retired ids):

```go
root.AddCommand(cli.Commands(cli.Hooks{
	Invocation: "mytool tasks",
	Open:       func(dir string) (*taskroll.Project, error) { /* OpenProject, then set Views and Reserved */ },
	Views:      []string{"INDEX.md"},
	CheckViews: func(dir string) error { /* fail on a stale view */ },
})...)
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md): building and testing (including the web UI and the end-to-end suite) and the commit conventions CI checks.

## Releases

Tags are `vX.Y.Z`; pushing one builds the binaries with `.github/scripts/build-release.sh` and publishes them, with their checksums, as a GitHub release. [CHANGELOG.md](CHANGELOG.md) records each release. A change to the record format bumps `SchemaVersion`, the schema's `$id` and `FormatMajor`; a new optional setting bumps `FormatMinor` and the release's minor version. See Compatibility below.

## Compatibility

Install taskroll once per machine and upgrade it whenever you like: a newer release never rewrites a tracker it did not change.

- **The tracker names its format, `MAJOR.MINOR`.** `taskroll.json` carries `"format"`: absent or `1` means 1.0, and a minor is written as a string, `"1.2"`. Each epic record carries the record schema it was written in. `taskroll version` prints the newest of each major that the binary supports.
- **A major is anything an older binary could get wrong**: how the views render, what an existing setting means, a new record schema. A new record schema always comes with a new major, so the format alone tells an older binary to stop.
- **A minor only adds optional settings** that change no generated file and whose absence keeps the old behaviour. A file that uses one declares that minor, and taskroll refuses the setting under an older one.
- **Newer releases keep older output.** A release renders every major it supports exactly as that major always rendered, so after an upgrade `taskroll index --check` still passes and the next write changes only what it was asked to. A frozen fixture per major (`testdata/format-N/`) holds every release to this.
- **Moving to a newer format is a deliberate step**: `taskroll upgrade` changes the format in `taskroll.json` and nothing else, lists the settings the new format adds instead of writing them, and says which releases can read the result. Commit that one line on its own once everyone runs such a release. Upgrading taskroll never moves a tracker by itself, and `upgrade` is the only command that writes `taskroll.json`; a test runs every writing command against a newer-minor file to hold them to it.
- **Format 2 is for ids of the form `KEY-N`**, with record schema 2: the ids a server gives, epics included, the project's `key` in `taskroll.json`, `component` and `assignee` on tasks, and the time of a comment. An export writes it. `init` still starts format 1, which is not being retired, and `upgrade` does not lead from 1 to 2, because every id would change: import the tracker into a server and export it.
- **Older releases degrade or stop cleanly.** A binary that meets a newer minor of its major reads the tracker, ignores the settings it does not know and warns once a run, so a teammate who has not upgraded loses only the new feature. One that meets a newer major or record schema stops before touching anything. Both print the command that upgrades it. Releases before minors existed (v0.1.0 and v0.1.1) read only a whole-number format, so upgrade every machine before a tracker declares a minor.

## License

[MIT](LICENSE)
