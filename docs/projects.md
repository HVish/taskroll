# Projects on a server

Projects, the order of work, assignees and deleting, for a tracker on a [server](server.md).

## Projects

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

## Order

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
- **In a repository** `reorder` moves the task's line. Epics go by their number there; only a tracker of [format 2](compatibility.md) can sort them. If two branches sort one epic differently, the merge keeps our order and stops for a person.

## Assignees

```sh
taskroll add --epic SHOP-1 --title 'Refunds' --assignee me
taskroll edit SHOP-2 --assignee robin            # or none
taskroll list --assignee me                      # or a name, or none; repeat it for more
```

A task is for one person or for nobody, and starts with nobody. An epic has no assignee. On the board, set it in the details of a task or when creating one. Cards, lists and an epic's child items show it, and "Only mine" and "Assignee" among the filters go by it.

- **Those to choose from** are the [users](server.md#users) with access. `me` is whoever the token belongs to. A name that nobody has, or that several have, is refused with the choices listed.
- **A person is a user, not a name.** Their tasks follow when the name changes. Where two have the same one, a number tells them apart: `robin#3`, which is also how to choose. The number is the server's own. The provider's id stays on the server: the board, the commands and exports never show it. An e-mail address is never shown or stored as a name: a user that has no other goes by `account 3`. So does one whose name would choose somebody else, such as `robin#3` or `none`. `--json` has `assignee_gone` for one without access.
- **A user without access** keeps their tasks, marked "no access", and gets no new ones. Give them to somebody else with `--assignee`.
- **An export has the name.** An import gives a task to the user with access that has exactly that name, if there is just one, and prints whom it gave how many. Any other name stays on its tasks, marked "no access", also when somebody of that name is added later.
- **In a repository** there are no users, so `--assignee` is refused. Names that came with an export are kept and shown.

## Deleting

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
