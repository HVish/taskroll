# A tracker in a repository

How a tracker kept in git is laid out, configured, linked to and merged. To start one, see the [README](../README.md#start).

## Starting one

`taskroll init` writes `.taskroll.json` and `docs/tasks/`; `--dir` puts the tracker elsewhere. Changes are signed with git's `user.name`, unless you set another with `taskroll config user 'Your Name'`.

## Commands

```sh
taskroll epic new --slug payments --title 'Payments'
taskroll add --epic epic-0-payments --id CARD-001 --title 'Card checkout' --size M
taskroll add --epic epic-0-payments --series CARD --title 'Refunds' --depends CARD-001
taskroll status CARD-001 in_progress
taskroll done CARD-001 --on 2026-10-02             # the date it shipped
taskroll comment CARD-002 --body 'Waiting on the PSP contract.'
taskroll edit CARD-002 --epic epic-1-orders        # it keeps its id
taskroll reorder CARD-004 --before CARD-003        # what comes first is done first; also --after, --first, --last
taskroll list --ready --json                       # also show, epic list, velocity, config show
taskroll show CARD-002
taskroll velocity --weeks 8
taskroll burndown --group-by week --period quarter # also month, fy, last-quarter, --since/--until
taskroll index --check                             # the CI gate
taskroll config show                               # every setting, set or default
taskroll upgrade --dry-run                         # move the tracker to the newest format
```

`taskroll <command> --help` has every flag.

## The merge driver

`init` also installs the record merge driver in the clone's `.git/config` and routes the tracker's files to it in `.gitattributes`. Every other clone runs `taskroll config merge-driver` once: git never takes a merge driver from a committed file, because drivers run commands. A binary inside the repository is named by its path relative to the repository root, so every worktree runs its own build; if that binary is missing, the merge falls back to git's conflict markers rather than silently keeping one side.

## What is in the tracker directory

| Path | What it is |
| --- | --- |
| `taskroll.json` | The tracker's definition: sizes and the points velocity counts them at, the task-line fields and markers, the legend a new epic starts with, and the collections of entries kept beside the epics. Edit it by hand; unknown keys are refused. |
| `data/<epic>.jsonl` | One epic per file, its record first, its tasks after it in the order they were written, or [sorted](projects.md#order) into. The source of truth. |
| `data/<collection>.jsonl` | One file per collection (debt, say), no epic record. |
| `epics/`, `<collection>/` | Generated markdown. Never edit it; the gate fails if it differs from what the records produce. |
| `archive/YYYY-QN.jsonl` | Closed entries and completed epics, swept at a release by `taskroll archive`. Append-only. |

A record is one JSON object per line, keys in a fixed order, so a change to one item is a one-line diff. The schema is [`item.schema.json`](../item.schema.json); `taskroll version` prints the schema versions the binary reads, and a file written by a newer schema is refused rather than half-read.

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

Every task line in a generated epic file carries an anchor named after its id, so `epics/epic-0-payments.md#card-001` lands on that task in GitHub, GitLab or any browser of the repository. Set `browse_url` in `taskroll.json` to where the tracker directory is browsable, and every item gets a permanent link for docs, issues and chat:

```sh
taskroll show CARD-001
# ...
# link:       https://github.com/acme/shop/blob/main/docs/tasks/epics/epic-0-payments.md#card-001
```

Entries in a collection link to their own file. `show --json` and `list --json` carry the link as `url`, and the web UI's copy-link button copies it. Ids are never reused, so an id means the same item for good. A link into the repository names the epic's file, so it changes when a task moves to another epic; the id, and a link to a [hosted tracker](server.md), do not. The demo sets `browse_url`, so its links open the demo's files in this repository.

## Working in parallel

- **Ids do not collide** within a clone, or with branches you have fetched. Allocation counts past every id in the records, the archive, every local and remote-tracking branch, and the uncommitted files of other worktrees.
- **Writes never lose each other.** Every write holds an exclusive lock on the tracker for the few milliseconds it takes, so two agents cannot overwrite each other's change. Every worktree of a clone shares the lock, because allocation reads the other worktrees' uncommitted records.
- **Merges are by record.** Two branches appending to one epic merge cleanly; a record changed on both sides merges field by field. A conflict keeps our side, stops the merge for a person, and leaves the other side's record as a comment on the item, so nothing is lost if the file is added without reading. After a merge that touched `data/`, run `taskroll index`.
- **A task can move to another epic on one branch.** Git merges each epic's file on its own, so a move leaves a note on the epic it left, and the merge reads it. If the other branch left the task alone, the merge is clean. If it changed the task, the merge stops: the task is in its new epic, and the other branch's version stays in the old one as `CARD-003.1` or the like, for you to copy from and drop. If both branches moved it, to different epics, the merge stops and every command refuses until you delete its line from one of the two files. Releases before this one do not know moves, so upgrade every machine before you move a task.
- **In a tracker of format 2 all ids share one series**, so two clones that have not fetched each other give out the same number more often. In one epic the merge stops and renumbers the other branch's task, with what depends on it there. In different epics git sees no conflict: every command then refuses, names both places and the next free number, and you change one line by hand. If both made a new epic, the two become one, for you to take apart. Fetch before you add, or keep such a tracker on a server.
