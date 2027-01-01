# Embedding

Using the commands inside another Go program.

A host program mounts the commands and plugs in what is its own (an index page, a status report, a ledger of retired ids):

```go
root.AddCommand(cli.Commands(cli.Hooks{
	Invocation: "mytool tasks",
	Open:       func(dir string) (*taskroll.Project, error) { /* OpenProject, then set Views and Reserved */ },
	Views:      []string{"INDEX.md"},
	CheckViews: func(dir string) error { /* fail on a stale view */ },
})...)
```
