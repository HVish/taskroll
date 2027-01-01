# Compatibility and releases

What an upgrade of taskroll may and may not do to a tracker.

## Compatibility

Install taskroll once per machine and upgrade it whenever you like: a newer release never rewrites a tracker it did not change.

- **The tracker names its format, `MAJOR.MINOR`.** `taskroll.json` carries `"format"`: absent or `1` means 1.0, and a minor is written as a string, `"1.2"`. Each epic record carries the record schema it was written in. `taskroll version` prints the newest of each major that the binary supports.
- **A major is anything an older binary could get wrong**: how the views render, what an existing setting means, a new record schema. A new record schema always comes with a new major, so the format alone tells an older binary to stop.
- **A minor only adds optional settings** that change no generated file and whose absence keeps the old behaviour. A file that uses one declares that minor, and taskroll refuses the setting under an older one.
- **Newer releases keep older output.** A release renders every major it supports exactly as that major always rendered, so after an upgrade `taskroll index --check` still passes and the next write changes only what it was asked to. A frozen fixture per major (`testdata/format-N/`) holds every release to this.
- **Moving to a newer format is a deliberate step**: `taskroll upgrade` changes the format in `taskroll.json` and nothing else, lists the settings the new format adds instead of writing them, and says which releases can read the result. Commit that one line on its own once everyone runs such a release. Upgrading taskroll never moves a tracker by itself, and `upgrade` is the only command that writes `taskroll.json`; a test runs every writing command against a newer-minor file to hold them to it.
- **Format 2 is for ids of the form `KEY-N`**, with record schema 2: the ids a server gives, epics included, the project's `key` in `taskroll.json`, `component` and `assignee` on tasks, and the time of a comment. An export writes it. `init` still starts format 1, which is not being retired, and `upgrade` does not lead from 1 to 2, because every id would change: import the tracker into a server and export it.
- **Older releases degrade or stop cleanly.** A binary that meets a newer minor of its major reads the tracker, ignores the settings it does not know and warns once a run, so a teammate who has not upgraded loses only the new feature. One that meets a newer major or record schema stops before touching anything. Both print the command that upgrades it. Releases before minors existed (v0.1.0 and v0.1.1) read only a whole-number format, so upgrade every machine before a tracker declares a minor.

## Releases

A published release has binaries. Download the one for your machine from the [latest release](https://github.com/hvish/taskroll/releases/latest) (`darwin` is macOS, `amd64` is Intel):

```sh
f=taskroll-darwin-arm64             # or darwin-amd64, linux-arm64, linux-amd64
curl -fLO "https://github.com/hvish/taskroll/releases/latest/download/{$f,checksums.txt}"
grep "$f\$" checksums.txt | shasum -a 256 -c && sudo install -m 755 "$f" /usr/local/bin/taskroll
```

Tags are `vX.Y.Z`; pushing one builds the binaries with `.github/scripts/build-release.sh` and publishes them, with their checksums, as a GitHub release. [CHANGELOG.md](../CHANGELOG.md) records each release. A change to the record format bumps `SchemaVersion`, the schema's `$id` and `FormatMajor`; a new optional setting bumps `FormatMinor` and the release's minor version.
