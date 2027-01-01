# taskroll

A task tracker for people and AI agents who work in the same code. Keep it in the git repository, or on a small server of your own; the everyday commands and the board are the same. A server adds projects, assignees and a trash.

![The board of a project on a server: To do, In progress, In review and Done columns of task cards with sizes, epics, labels, assignees and ready or blocked badges](docs/images/board.jpg)

| A task, with its comments | Epics and their progress | The list, in the dark theme |
|---|---|---|
| ![A task's page: the description, comments by three people, and its status, assignee, size, epic and dependencies at the side](docs/images/item.jpg) | ![The Epics view: each epic with a progress bar, opened to its tasks and their status](docs/images/epics.jpg) | ![The list of a project's tasks in the dark theme, with status, epic, size and assignee](docs/images/list-dark.jpg) |

The pictures show a project on a server.

## Why

Hand-edited markdown task lists drift: two branches renumber one task, a summary goes stale, an agent drops a row nobody notices. In taskroll:

- **Tasks are records**, one JSON line each, so a change is a one-line diff and branches merge task by task.
- **Only the commands write them.** Each change is validated, locked, and stamped with who and when.
- **The markdown is generated**, and `taskroll index --check` fails CI if somebody edited it by hand.
- **It fits your project.** Sizes, fields, markers and extra lists are [settings](docs/repository.md#settings).

## Try it

```sh
git clone https://github.com/hvish/taskroll && cd taskroll/examples/demo
go run ../../cmd/taskroll serve      # open the printed URL
```

It opens a made-up storefront project. Change what you like; `git checkout -- . && git clean -fd .`, in that directory, puts it back.

## Install

Download the binary for your machine from the [latest release](https://github.com/hvish/taskroll/releases/latest) (`darwin` is macOS, `amd64` is Intel):

```sh
f=taskroll-darwin-arm64             # or darwin-amd64, linux-arm64, linux-amd64
curl -fLO "https://github.com/hvish/taskroll/releases/latest/download/{$f,checksums.txt}"
grep "$f\$" checksums.txt | shasum -a 256 -c && sudo install -m 755 "$f" /usr/local/bin/taskroll
```

Or, with Go: `go install github.com/hvish/taskroll/cmd/taskroll@latest`.

## Start

**In a repository.** No server, account or network needed:

```sh
cd your-repo
taskroll init                        # writes .taskroll.json and docs/tasks/
git add .taskroll.json .gitattributes docs/tasks && git commit -m 'Start taskroll'
```

Every other clone runs `taskroll config merge-driver` once, so that git merges tasks by record.

**On a server**, for one list shared by several people, machines or repositories, with sign-in through your OpenID Connect provider. Once [it runs](docs/server.md):

```sh
taskroll init --server https://tasks.example.com --project SHOP
taskroll login
```

## Use

```sh
taskroll epic new --slug payments --title 'Payments'
taskroll add --epic epic-0-payments --id CARD-001 --title 'Card checkout' --size M
taskroll add --epic epic-0-payments --id CARD-002 --title 'Refunds' --depends CARD-001
taskroll list --ready                # what can be started now
taskroll status CARD-001 in_progress  # todo, in_progress, in_review, done, dropped
taskroll comment CARD-001 --body 'Waiting on the contract.'
taskroll done CARD-001
taskroll show CARD-001
taskroll serve                       # the board, for a tracker in a repository
```

A server gives out the ids itself (`SHOP-1`, `SHOP-2`), so leave out `--slug` and `--id` there.

**For AI agents:** use the commands and never edit the files under `data/` or the generated markdown. `list`, `show`, `epic list`, `velocity` and `config show` take `--json`, and `taskroll <command> --help` lists every flag. Pick work with `taskroll list --ready --json`.

## Documentation

| Page | What it covers |
| --- | --- |
| [Tracker in a repository](docs/repository.md) | files, settings, links to items, merging and parallel branches |
| [Server](docs/server.md) | running it, users, backup, upgrades, moving a tracker in or out |
| [Projects](docs/projects.md) | projects, order, assignees and the trash on a server |
| [Web UI](docs/web-ui.md) | the board, list, epics and item pages |
| [Compatibility](docs/compatibility.md) | what an upgrade changes, format versions, releases |
| [Embedding](docs/embedding.md) | the commands inside another Go program |

[Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT license](LICENSE)
