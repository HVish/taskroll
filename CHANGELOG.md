# Changelog

## v0.5.0 (2027-01-01)

A server for several people, projects with their own ids, and a new web UI.

Formats 1.2 and 2, record schemas 1 and 2. A tracker kept in its repository is unchanged, and stays format 1. A repository that names a server needs this release on every machine: earlier ones stop on its `.taskroll.json` with an unknown `server` key.

- `taskroll server` hosts a tracker for several people and machines: the board with OpenID Connect sign-in for the users you add, access tokens for the commands, a link per item (`/SHOP-12`) and a log of every change. See [Server](docs/server.md).
- A server holds many projects, each with a key and a name, created and renamed on the board or with `taskroll project`. `"project"` in `.taskroll.json`, written by `init --project`, is the one a repository adds to; `--project` names another for one command. The board lists them, and shows one or all together.
- On a server the board creates epics too, and changes their title and description, so a new project needs no command. A board of a repository leaves epics to `taskroll epic new`.
- In a project every id is `KEY-N`, epics included, and is not given out twice. `edit --project KEY --epic ID` moves a task to another project; its old ids lead to it. Dependencies work across projects.
- `taskroll delete`, `restore` and `trash`, and the same on the board: on a server an item goes to its project's trash and comes back as it was. An epic goes with its tasks and brings the same ones back. What depended on it does not wait meanwhile, and its ids stay spent. A tracker in a repository has no trash and says so.
- `taskroll reorder ID --before ID`, `--after ID`, `--first` or `--last` sorts epics, and the tasks in each, by priority. On the board they are dragged by a handle, which also has a menu and takes `Alt` with the arrow keys. Every view and `list --ready` follow the order. A repository's tracker can sort tasks, and in format 2 epics too.
- A task on a server can have an assignee, one of the users with access: on the board, and with `--assignee NAME|me|none` on `add`, `edit` and `list`. The board filters by person and by "Only mine". What is archived says whose it was.
- A user of a server is a number, a name and one or more logins, each of one provider. `taskroll server user` adds, lists, links, unlinks, renames, disables and enables them, and counts at once. The first sign-in takes the name the provider has; after that it is changed in the account menu on the board. A changed provider lets nobody in by an old id, and disabling somebody ends their sessions and tokens for good.
- **Upgrading a server that ran an unreleased build:** `--account` and `accounts` are gone. Stop the server, copy its data directory, and run `taskroll server user adopt --issuer URL` with the provider it had, then `taskroll server user enable N` for each user. Those who had signed in with a build of database version 4 are kept, without access until then. From an older one nobody is, so add them, and everybody runs `taskroll login` again.
- What a user of a server creates, closes, comments or deletes shows the name they have now, without the name of the access token, which only the log has. `taskroll server user credit N NAME` gives what is signed with an older name to a user.
- A comment on a server says when it was made, in the web UI and in `show`, and the web UI says that the newest is first. Comments from before this release, and those in a tracker of format 1, have their date only.
- A project is deleted for good, with everything in it, on the board only and by typing its key. The key can then be used again. No command does it.
- An epic created in a project records when and by whom.
- `edit` refuses a task's flags, such as `--size`, on an epic, where they used to do nothing. In a project `--description` changes an epic's text, and `show` prints it.
- The server's database moves to version 6 when this release first opens it. Stop the server and copy it before, and run no command of the new build on it while an earlier one still runs: that one would go on writing without what is new. Earlier builds refuse to open it then.
- `component` on a task says which part of a project it is about. A repository can set it for what is added there.
- A server keeps its tasks in a SQLite database, `taskroll.db`: a change is saved whole or not at all, and is on the disk before it is reported. `server import KEY DIR` copies a tracker's files in as a project, gives every record an id of the project, and checks the copy; `--map` writes the old and new ids. `server export KEY DIR` writes a project as files that a repository can go on with, and `--all DIR` every project as of one moment. A tracker in a repository stays files.
- `server settings KEY` prints a project's settings, and `server settings KEY FILE` replaces them, also while the server runs. Settings that existing records would no longer pass are refused.
- On a server and in format 2, capitals do not matter in a key or an id that is typed. Text that reads as the note taskroll writes for a move is refused there, and so is a task that depends on itself or on its own epic.
- A field, marker or entry key named like one of a command's own flags no longer stops the command: the flag stays the command's, and the field is set with `--field`, which `new` now has for such a case.
- Format 2, record schema 2: a tracker whose ids are `KEY-N`, with the project's key in `taskroll.json` components and assignees on tasks, the time of a comment, and an `order` on epics that were sorted. An export writes it, and every command works on it. Earlier releases stop on it. `upgrade` does not lead there from format 1. Later releases can add optional keys to its records without a new major: this one stops on a record that has one and changes nothing.
- An id that the tracker's own `README.md` mentions is not taken. The one `init` writes gives `PAY-001` as an example, so a new tracker refused that id once the file was committed.
- The README is short, and the details are in [docs](docs/).
- `"server"` in `.taskroll.json`, written by `init --server`, says the tracker is on a server. The commands then run there, with the same flags and output.
- `taskroll login` signs a machine in through the browser and gives it an access token of its own; `--paste` takes one made on the board. `logout` forgets it.
- `taskroll server setup` writes the server's settings, any OpenID Connect provider's among them, to `~/.taskroll` (or `TASKROLL_HOME`).
- The web UI has a new look and layout: search and Create at the top, the project and its open epics at the side, and tabs for the board, the list and the epics, which open to their tasks. Each epic has a colour. An item or an epic opens in a dialog, in a panel beside the view or on a page of its own, whichever you chose last, and is edited in place. The sidebar, the panel and an item's details can be resized. The account menu has the theme: light, dark or the system's, and one of seven colours. A new task can be given its description. The page asks you to save or cancel before it leaves text you have not saved, also on Back, and Escape does not close a dialog that holds some. `⌘K` or `Ctrl-K` searches everything, and filters stay in the page's address. It works at a phone's width.
- An epic opens with its tasks: progress, each one's status to change in place, and a line to add another. It has comments, and its title and description are edited there, on the board of a repository too. The id of an epic in an address opens it, where it used to show the board with its tasks.
- The path above an item, and above a view, is made of links.
- An edit in the browser names the value it started from. If that has changed since, the server answers 409 and saves nothing, and the page shows both versions. A status change does the same.
- Descriptions, comments and epic intros are rendered as GitHub-flavoured markdown in the web UI. HTML is shown as text, links are limited to `http`, `https`, `mailto` and the page itself, and images are links.
- `edit --epic` moves a task to another epic. It keeps its id, and the id stays spent in both. The move is noted as a comment on the task and on the epic it left, so the merge driver can tell a move from a deletion: a task moved on one branch and changed on another is a conflict that keeps both versions. Upgrade every machine before moving a task: an earlier merge driver takes a move for a deletion.
- `edit` keeps the case of a condition in words. `--add-depends`, `--remove-depends` and the same for `closes` upper-cased all of it, so such a condition could not be removed again; now only an id is.
- Releases carry binaries for macOS and Linux with their checksums.
- `Dockerfile` builds the server as an image.
- Built with Go 1.26.12, which fixes GO-2026-7049, GO-2026-7051 and GO-2026-7052 in `net/http`.
- Go API, changed: `Item.CreatedBy`, `Item.ClosedBy` and `Comment.Author` are a `Person`, which is a name in JSON as before.
- Go API: `Project.User`, `Store.User`, `Comment.At`, `Item.Assignee`, `Person`, `PickPerson`, `PersonName`, `CheckPersonName`, `ErrNoAccounts`, `Edit.Assignee`, `NewTask.Assignee`, `Filter.Assignees`, `Index.Assigned`, `Index.PickAssignees` and `Writing.Person`; `Project.Reorder` with `Place` and `ErrSwapped`; `Records`, `Change`, `NewProject`, `Project.Records` and `Project.SettingEntries` for records kept elsewhere than in files, `SortFiles`, `NewTask.Description`, `NewEpic.Description`, `Edit.Intro`, `Project.Edit` with `Edit` and `ListEdit`, `Store.If`, `Index.Ref`, `Config.Server`, `Config.Project`, `Config.Component`, `ServerURL`, `InitServer` and `Project.Link`; `CheckKey`, `KeyedRef`, `KeyedSettings`, `Settings.Key`, `Item.Component`, `Item.Order`, `Links`, `LinkedIndex` and `Project.Transfer` for trackers with a project's key; `ProjectKey`, `AllProjects`, `MaxNumber`, `Item.MapText`, `Project.Unfit`, `ReplacementSettings`, `ArchivedError`, `DeletedError` and `BurndownOptions.Max`. A host that reads `Config.Dir` itself must expect it to be empty when `Server` is set.

## v0.4.0 (2026-12-05)

Format 1.2, record schema 1. Built with Go 1.26.11, which fixes two vulnerabilities reachable from `serve`, so upgrade every machine that runs it. `init` now starts a tracker at format 1.2. Existing trackers stay at their format until someone runs `taskroll upgrade`. A tracker that sets `name` must be format 1.2: v0.1.2 to v0.3.1 read it with a warning and show the plain title, and v0.1.0 and v0.1.1 cannot read it.

- `name` in `taskroll.json` (format 1.2) names the project: the web UI's browser tab reads `<name> - taskroll`, with the open item's id in front (`PAY-001 - Acme Shop - taskroll`), and the board's header shows it beside the wordmark. Without it the tab reads `taskroll` as before. It is one line of at most 80 characters.
- `examples/demo` is format 1.2 and names its project, `Demo Storefront`.
- Built with Go 1.26.11, which fixes GO-2026-6859 (an HTTP/1 server crash from a `MaxBytesReader` race in `net/http`, which `serve` uses on every write) and GO-2026-6809 (compromised intermediate certificates still trusted by `crypto/x509`).
- Go API: `web.Title`, and `Meta.Name` in `/api/meta`.

## v0.3.1 (2026-10-11)

Format 1.1, record schema 1. Upgrade every machine: an older release still lets `done --on` write a date that is no calendar day, and once one is committed this release refuses the tracker until that line is fixed by hand.

- Dates must be days that exist. A ship date, a comment date or an archive record's `archived_on` of the right shape but no calendar day (`2026-02-30`) was accepted, from a hand edit and from `done --on` alike, and later charted wrong; it is now refused when written and when read, naming the file and line. A tracker that already holds one stops loading until that line is fixed by hand.
- A key given twice in one object, in a record, `taskroll.json` or `.taskroll.json`, is refused, naming the file and line. JSON readers keep the last and drop the first silently, and `fmt` or the next write to that file made the loss permanent; `index --check` saw only "not in canonical form". The check adds about 5% to loading a large tracker.
- A record that does not read now says how to get past it: every command refuses the tracker until it reads, the one that would correct it included, so the error names the line to fix by hand and `taskroll index` to run after. Go API: such errors are a `*RecordError` (path, line and cause); the message is unchanged.

## v0.3.0 (2026-10-11)

Format 1.1, record schema 1. `init` now starts a tracker at format 1.1, which v0.1.0 and v0.1.1 cannot read: make sure everyone runs v0.1.2 or later before creating one. Existing trackers stay at their format until someone runs `taskroll upgrade` and commits it.

- `taskroll upgrade` moves a tracker to the newest format, or `--to` one, and `--dry-run` shows what it would do. It changes the format in `taskroll.json` and nothing else, every other byte included, lists the settings the new format adds with their defaults instead of writing them, and says which releases can read the result. It refuses a downgrade and a tracker newer than its build. A tracker without `taskroll.json` gets one with every setting at its default.
- `taskroll config show` lists every setting with the value in effect, marked `custom` where it differs from the default (so `init`'s file, which spells every default out, shows none), and which need a newer format; `--json` also says whether the file sets each key.
- `init` writes every setting at its default, as it said it did: `browse_url`, `fiscal_year_start`, the epic's `legend`, `fields`, `markers` and `close_titles`, and `collections` were left out. A new tracker is therefore format 1.1, which v0.1.0 and v0.1.1 cannot read.

## v0.2.0 (2026-10-11)

Format 1.1, record schema 1. A tracker that sets `fiscal_year_start` is format 1.1: v0.1.2 reads it with a warning, and v0.1.0 and v0.1.1 cannot read it, so upgrade every machine to v0.1.2 or later first. Trackers that do not set it stay format 1.

- `burndown --group-by day|week|month`: weeks are labelled by their Monday and months as `YYYY-MM`, and a week or month with nothing done still gets a row, so a stall shows.
- `burndown --period month|quarter|fy|last-month|last-quarter|last-fy` charts one reporting window, and `--since`/`--until` any other. Within a window `CUM` and the bar count from its start, the footer gives the window's figure beside the overall one, and `LEFT` stays the whole backlog.
- `fiscal_year_start` in `taskroll.json` (format 1.1) sets the month the financial year opens, which quarters and years count from; `--fy-start` overrides it for a run. A tracker that does not set it stays format 1.
- `burndown` reads the tracker once instead of twice, about twice as fast on a large one.
- `burndown` refuses a ship date of the right shape that is no calendar day (`2026-02-30`), naming the task, instead of charting it: records check only the shape, and in a week series such a date filled every week since year 1.
- Go API: `Burndown` and `RenderBurndown` take `BurndownOptions`, and `Burndown` returns a `BurndownReport`; `Period` resolves a named window.

## v0.1.2 (2026-10-11)

Format 1.0, record schema 1. Install it on every machine before any tracker declares a format minor such as `"1.1"`: v0.1.0 and v0.1.1 read only a whole-number format.

- Built with Go 1.26.9, which fixes GO-2026-6603, -6607, -6608, -6609, -6611, -6612, -6613 and -6617 in the standard library's `net/http`, `crypto/tls` and `net/textproto` (reachable from `serve`).
- The tracker format is `MAJOR.MINOR`. A minor only adds optional settings that change no generated file, so a binary that meets a newer minor of its major reads the tracker, ignores the settings it does not know and warns once a run, instead of refusing it; a newer major still stops it. `"format"` stays a number while the minor is 0 (`init` still writes `1`), and a minor is a string, `"1.2"`. `taskroll version` prints the format as `1.0`.
- A settings key added in a minor must come with that minor declared in `"format"`, so older binaries know to ignore it rather than refuse it.
- No command rewrites `taskroll.json`; a test runs every writing command against a newer-minor file and holds it to that, since ignoring unknown settings is only safe while they cannot be dropped.
- Go API, additive: `Format`, `CurrentFormat`, `FormatMajor`, `FormatMinor`, `Settings.FormatMinor` and `Settings.Version`. `FormatVersion` is deprecated in favour of `FormatMajor`.

## v0.1.1 (2026-10-04)

Format 1, record schema 1. Install it on every machine before a release with format 2 exists: only binaries from this release on can tell you to upgrade.

- Trackers name their format: `taskroll.json` takes `"format"` (absent means 1, and `init` writes it), and `taskroll version` prints the newest format and record schema the binary supports.
- An older binary that meets a newer format or record schema stops before parsing and prints the command that upgrades it, instead of failing on an unknown key. Any other unknown key in the settings, the config or the records now suggests an upgrade too.
- Format 1 output is frozen in `testdata/format-1/` and checked on every build, so upgrading taskroll leaves existing trackers unchanged.

## v0.1.0 (2026-10-04)

First public release. Record schema 1.

- JSONL records as the only source; epic and collection markdown generated from them and gated by `index --check`.
- Commands: `init`, `epic new|list`, `add`, `new`, `status`, `done`, `edit`, `comment`, `list`, `show`, `velocity`, `burndown`, `index`, `archive`, `fmt`, `whoami`, `config user|merge-driver`, `version`.
- `taskroll.json` settings: sizes and points, task-line fields with patterns, markers, epic legend, closing full stops, collections with series, keys, required fields and vocabularies.
- An exclusive write lock around every change, shared by every worktree of a clone; allocation inside it.
- Branch-safe ids (other branches and worktrees counted) and a record-level git merge driver that keeps the losing side of a conflict as a comment. The driver names an in-repository binary relatively and falls back to conflict markers when it is missing.
- `serve`: a local web UI built with React, Tailwind CSS and shadcn/ui (board and list, a details panel with status and comments, new tasks, light and dark themes, an address per item at `/items/<ID>`) behind a loopback-only listener, a per-session token, host, origin and CSRF checks and a strict CSP with a per-page style nonce, writing through the locked store.
- Audit stamps (`created_at`/`created_by`, `closed_at`/`closed_by`) and velocity from them.
- Links to items: every task line in a generated epic file carries an anchor named after its id, and `browse_url` in `taskroll.json` gives each item a permanent link, printed by `show`, carried as `url` in the JSON and copied by the web UI.
- `examples/demo`: a sample project that is both the demo and the fixture of an end-to-end suite (`e2e/`) driving the built binary through the commands, git merges and the web server.
