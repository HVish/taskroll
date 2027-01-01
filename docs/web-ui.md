# The web UI

The board for a tracker in a repository and for one on a [server](server.md), which adds projects, assignees and the trash.

```sh
taskroll serve             # prints http://127.0.0.1:PORT/?token=...; open that URL
```

- **Board, List and Epics**, as tabs. Drag a card to change its status; the Done column shows the last 14 days unless you ask for all. Epics shows how far each one is, and a row opens to its tasks. The sidebar lists the open epics; the button beside one shows only its tasks on the board or list. On a server it also lists the [projects](projects.md).
- **An item** opens in a dialog, in a panel beside the view, or on a page of its own at `/items/CARD-002`; the button at its top right changes which, and `⌘` or `Ctrl` and a click opens a new tab. Drag the dividers to resize the sidebar, the panel and the details. Click its title, description, size, epic, labels or dependencies to change them. If somebody changed the same field while you were editing, nothing is overwritten: you see their version beside yours and choose.
- **Finding things.** `⌘K` or `Ctrl-K` searches ids and titles. The filters are in the page's address, so a filtered view can be linked, and survives a reload and Back.
- **An epic** opens the same way, from its name anywhere or at `/items/epic-0-payments`: its title, description and comments, and under "Child items" how far it is and each task with its status, which you can change there. Add a task with only a title, or with "All fields". Dropped tasks stay in the list and are not counted. "Show on board" leads to the board with its tasks only.
- **The path** above an item is made of links: its project's board, its epic, and its own page.
- **Markdown** in descriptions, comments and epic intros is rendered, GitHub-flavoured, with a preview while you write. HTML in it is shown as text, links go only to the web, a mail address or the same page, and an image is a link rather than loaded, so a task cannot tell its author who reads it.

An item's copy-link button gives you the item's permanent link (see [Linking to items](repository.md#linking-to-items)). Opening the local server without its session shows a page that says how to start one. The UI writes through the same rules and lock as the commands, so the generated files stay current, and it follows your system's light or dark setting unless you choose one in the account menu, where you can also pick a colour.

`taskroll serve` is for one person on their own machine: it listens on 127.0.0.1 only, needs the per-session token in the printed URL, refuses other hosts and origins, and runs under a strict Content-Security-Policy with no inline script (the one inline style its components need is admitted by a per-page nonce).
