# bergamot: a simple, chan-style message board.


Bergamot is a single-executable chan-style message board server. It is intended for lightweight browsers and low resource usage on the server side.

It supports uploads, thread lifetime, upload filtering, etc.

# quick start

```
go build -o bergamot ./cmd/bergamot
./bergamot --init ./instance          # writes instance/config.yaml with a random secret
./bergamot --hash-password            # paste the hash under moderators: in config.yaml
./bergamot --bind 127.0.0.1:8080 ./instance
```

That first login is the only one you need to create by hand. Once an
admin is logged in, boards and further staff logins are added, edited and
removed from the admin UI (**Boards** and **Staff** on the admin home).

Boards are at `/<name>/`, the moderator UI at `/admin/` (or on its own
address with `--admin-bind`). The config file is reloaded live when it
changes, whether from the admin UI or a text editor.

## development

[air](https://github.com/air-verse/air) is declared as a module tool, so
no separate install is needed:

```
go tool air
```

It builds the binary into `tmp/`, runs it on port 8080 against a local
`instance/` directory (create it first with `--init`; both are ignored by
git), and rebuilds and restarts whenever Go sources, templates or static
files change. `.claude/launch.json` runs the same command.

## configuration

```yaml
board_defaults:          # inherited by every board
  threads_per_page: 10
  pages: 10
  bump_limit: 300
  max_age: 0s            # thread lifetime after last bump; 0s = forever
  grace: 24h             # how long a thread lingers past the last page
  retain: 168h           # hidden posts are deleted for good after this; 0s = never
  css: ""                # extra stylesheet, served from INSTANCE_DIR/static/

boards:
  - name: b
    title: Random
    description: The default board.
  - name: slow
    title: Slow board
    max_age: 720h        # overrides the default
    css: slow.css        # -> /static/slow.css
```

Staff logins live under `moderators:`. Each has a `role`: an **admin** can
do anything on any board and manages the site-wide pages (bans, blocked
hashes, config, monitor); a **mod** can act on posts and threads only on
the boards listed under `boards:` (`["*"]` for all of them). A login with
no `role` is an admin, so older configs keep working.

Admins manage all of this from the admin UI: **Staff** adds and removes
logins, sets passwords, roles and board assignments; **Boards** adds,
edits and removes boards, with blank fields inheriting `board_defaults`.
Both write the config file in place (comments and key order survive,
blank lines between sections do not) and reload it. The raw YAML editor
under **Config** remains for everything else. An admin cannot remove or
demote their own login, and the last admin cannot be removed. Removing a
board drops it from every mod's board list (mods who had only that board
lose their login, and the form says who) and, if you tick the option,
deletes its threads, posts, files and stats for good. Left unticked, the
posts stay in the database and reappear if a board of the same name is
added again.

```yaml
moderators:
  - name: alice
    password_hash: "$2a$10$..."   # from: bergamot --hash-password
    role: admin
  - name: bob
    password_hash: "$2a$10$..."
    role: mod
    boards: [b]
    capcode: Mod
```

Files in `INSTANCE_DIR/static/` are served at `/static/` ahead of the
built-in assets, so an instance can add board stylesheets or replace
`style.css` outright. Bans accept single IPs or CIDR ranges.

## JSON API

Every public page doubles as a JSON endpoint. Send `Accept: application/json`
(or `text/json`) and the same URL returns data instead of HTML:

```
curl -H 'Accept: application/json' http://localhost:8080/            # boards
curl -H 'Accept: application/json' http://localhost:8080/b/          # page 1
curl -H 'Accept: application/json' http://localhost:8080/b/2         # page 2
curl -H 'Accept: application/json' http://localhost:8080/b/thread/17 # a thread
curl -H 'Accept: application/json' -F thread=17 -F body=hi http://localhost:8080/b/post
```

Posts carry both the raw `body` and the rendered `html`. `POST /<board>/post`
answers `201 {"id","thread","board","url"}` instead of a redirect, and errors
come back as `{"error","status"}` with the matching HTTP status.

## logging and monitoring

Everything logs through one [zap](https://github.com/uber-go/zap) logger:
console-style lines to stderr, or to `--logfile`, filtered at `--loglevel`
(`debug`, `info`, `warn`, `error`). Lines are tagged by source: `http` is
the per-request access log (2xx/3xx at info, 4xx at warn, 5xx at error),
`fiber` is the framework's own logging, `badger` the database (its chatter
only shows at `debug`), plus `config` and `upload`.

```
2026-10-27T12:33:44.923-0700  INFO  http  request  {"latency": "3.7ms", "status": 200, "method": "GET", "url": "/b/", "ip": "127.0.0.1"}
```

A logged-in moderator can open `/admin/monitor` for live runtime and HTTP
statistics (goroutines, memory, request rates and status classes), and
`/admin/stats` for page views, new threads and new replies over the last
24 hours, 7 days or 30 days, per board or across all of them, along with
what the reaper deleted. Both answer `Accept: application/json` with the
raw data.

Culled and moderated posts are only hidden at first. An hourly reaper
deletes them, and their files, once they have been hidden longer than the
board's `retain`, and removes upload files that no post refers to. It
covers boards that have been removed from the config too, using the
`retain` from `board_defaults`.

See [DESIGN.md](DESIGN.md) for the decisions behind the layout.

# design

 - `server/` - primary server tooling.
 - `admin/`  - Moderator web interface.
 - `ui/`     - UI rendering incl. template/html templates

Web framework: [Fiber v3](https://gofiber.io). Database:
[Badger v4](https://github.com/dgraph-io/badger).



 The server is started with the following:

 ```
 bergamot [--logfile FILE] [--loglevel LEVEL]
          [--templates DIR] [--static DIR]
          [--bind ip:port]  [--admin-bind ip:port] INSTANCE_DIR
 ```

INSTANCE_DIR contains all relevant content:

* Post database
* site configuration
* site uploads
* etc. 

## UI design: 

* HTML4.0 strict. Minimal JS. CSS2 and a little CSS3. 
* no frames. no tables for layout.
