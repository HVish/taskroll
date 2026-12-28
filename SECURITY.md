# Security

`taskroll serve` runs a local web UI. It is meant for one person on their own machine: it listens on 127.0.0.1 only, requires a per-session token, checks Host, Origin and a CSRF header, and serves a strict Content-Security-Policy. A way around any of those is a vulnerability.

`taskroll server` hosts a tracker for several people behind an HTTPS proxy. People sign in with an OpenID Connect provider and only the listed accounts get in; the commands bring an access token, of which only a hash is stored. `taskroll login` gets its token through the browser with a one-time code and PKCE, sent only to 127.0.0.1. Getting in without either, acting as somebody else, reading a file of the server's through a command, or making a signed-in browser change something from another site is a vulnerability.

Report it privately through GitHub's [private vulnerability reporting](https://github.com/hvish/taskroll/security/advisories/new) rather than in a public issue. You should hear back within a week.

Only the latest release is supported.
