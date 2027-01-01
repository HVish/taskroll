# A tracker on a server

Running and administering a server, and using it from a machine. For projects, order, assignees and the trash see [Projects](projects.md).

A tracker lives in the repository by default, and that needs no server, account or network. When several people, machines or agents should share one list without merging it, put it on a server instead:

| | In the repository | On a server |
| --- | --- | --- |
| `.taskroll.json` | `{"dir": "docs/tasks"}` | `{"server": "https://tasks.example.com", "project": "SHOP"}` |
| Signing in | none | OpenID Connect in the browser, an access token for the commands |
| Holds | one tracker | many [projects](projects.md) |
| Works offline | yes | no |
| History of changes | git | the server's log |

A tracker has one home. Nothing syncs between the two, so there is never a second copy to reconcile. A server keeps its tasks in a SQLite database. [Moving a tracker](#moving-a-tracker-in-or-out) in or out is a command.

## Run the server

It speaks plain HTTP and belongs behind a proxy that adds HTTPS and passes the `Host` header on. Register `https://tasks.example.com/login/callback` as the redirect address with your OpenID Connect provider (Forgejo, GitLab, Keycloak and the like), then:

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

## Use it

In a repository, on any machine:

```sh
taskroll init --server https://tasks.example.com --project SHOP
taskroll login                      # opens the browser: sign in, approve this machine
taskroll list --ready               # and every other command, as before
```

The project has to exist; [create it](projects.md) on the board or with a command.

A machine needs only the server's address, never the provider's details. `login` gives it a token of its own, whose name the server's log has with every change it makes; revoking it on the board stops only that one. A token runs the tracker's commands and nothing else. For a machine without a browser, make a token on the board, under your name, and use `taskroll login --paste`. Where nothing can be stored, set `TASKROLL_TOKEN`, and `TASKROLL_SERVER` to the server it is for. `https://tasks.example.com/SHOP-12` opens that item.

What belongs to a machine rather than a repository is in `~/.taskroll`: `tokens.json` for the servers it signed in to, and the server's settings where one runs. Set `TASKROLL_HOME` to keep it elsewhere.

## A project's settings

`fmt`, `index`, `upgrade`, `serve` and the merge driver are about files in a repository, so they say so and stop. A project's settings (sizes, fields, markers, collections) are changed where the server's data is, also while it runs:

```sh
taskroll server settings SHOP > shop.json        # print them, then edit the file
taskroll server settings SHOP shop.json          # check them, and replace the old
```

The key and the format stay as they are. Settings that a record would no longer pass, such as a size still in use, are refused with the records named, and nothing changes.

## Users

```sh
taskroll server user add 7                       # sign in once: the page shows the id to add
taskroll server user list                        # numbers, names, access and logins
taskroll server user disable 2                   # stop somebody, at once; enable lets them sign in again
taskroll server user link 1 a81b --issuer https://sso.example.com
```

These commands run where the server's data is, also while it runs. Whoever can write there is the administrator; there is no other. Everybody you add sees and changes [every project](projects.md#projects), and can [delete one for good](projects.md#deleting) on the board. In a container, give `--data` and `--issuer`, as for the server.

- **A user is a number, a name and one or more logins.** Tasks, access tokens and access go by the number, so they stay when the name or the login changes.
- **A login is a provider and its own id for somebody** (`sub`). The same id at another provider is somebody else. Nothing is linked by a name or an e-mail address, which can be given to another person.
- **The name is the user's own.** The first sign-in takes the full name the provider has, or without one the user name. From then on it changes only here: in the account menu on the board, or with `server user rename`. Nobody can take a name that another user has; only `rename` can give two people one. Names of letters from different alphabets can still look alike: the log of changes has the user's number.
- **To change the provider**, link everybody's login at the new one first, then run `server setup` with it and start the server again. One provider is used at a time. `unlink` ends a login that is no longer wanted, and its sessions; the user keeps the access tokens.
- **Disabling somebody ends their sessions and access tokens for good.** After `enable` they sign in and run `taskroll login` again.
- **What somebody creates, closes, comments or deletes is theirs by number too**, and is shown under the name they have now. An export has the names, and an import finds the user of a name as it does for [assignees](projects.md#assignees): it trusts the names in the files, and prints how much it gave to whom. `server user list` ends with the names that are no user's, and `server user credit 1 'robin (laptop)'` gives everything signed with one to a user. The server's log is not rewritten: it says what was done under the name of then.

## Backup

Back up the data directory as a whole. It holds the tasks (`taskroll.db`), the tokens' hashes (`server/tokens.json`) and the log of every change (`server/audit.jsonl`). A plain copy of a database can catch it in the middle of a write, so copy that file with `sqlite3 taskroll.db ".backup copy.db"`, which is safe while the server runs. Run it where the server runs: a container and its host may not see each other's locks.

## Upgrade

Copy the database before an upgrade. A new release brings `taskroll.db` up to date when it first opens it, with any command, and an earlier release refuses it from then on. So stop the server first. Everybody has to sign in again after a restart, as always. To go back, stop the server, put the copy in its place (without a `taskroll.db-journal` beside it), and run the earlier release; what was written since the copy is lost.

## Moving a tracker in or out

```sh
taskroll server import SHOP docs/tasks --name 'Web shop' --map ids.tsv
taskroll server export SHOP out/tasks
taskroll server export --all out                 # every project, in out/SHOP and so on
```

Run both where the server's data is. Import gives every record of a repository's tracker an id of the project: each epic followed by its tasks in order, then the entries, then what is archived, so `epic-0-payments` becomes `SHOP-1` and its first task `SHOP-2`. Every mention of an old id in the records and the archive follows, and `--map` writes the pairs for what is outside them. It refuses a tracker whose text already holds one of the new ids for something else; choose another key. Before anything is kept, the new ids are mapped back and compared with the files. The tracker's `README.md` is not copied.

An export is a tracker of [format 2](compatibility.md), with the same ids. Put it in a repository, point `.taskroll.json` at it, and it goes on from there with every command; or import it into a server under the same key.

It is a snapshot of one project, not a backup: it has no tokens and no log, and what is archived is in it only as the archive's lines, without comments or former ids. What is in the [trash](projects.md#deleting) is left out, and its numbers stay spent. Back up the [data directory](#backup) for that. To take several projects elsewhere use `--all`, which writes them as of one moment; between two single exports a task can move, and be in both or in neither.
