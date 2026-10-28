# bergamot design notes

Decisions made before the first line of code. Update this file when a decision
changes; the code should match it.

## Runtime

- Single Go binary. Web framework: Fiber v3 (fasthttp underneath, so no
  `net/http` handlers or `http.FileServer`).
- Storage: Badger v4 for posts and metadata; uploads live as files on disk.
- Logging: one zap logger for the whole process, console-encoded to stderr
  or `--logfile`, filtered by `--loglevel`. Sub-loggers are named by source
  (`http` for the per-request access log via the fiberzap middleware,
  `fiber` for Fiber's own log package, `badger`, `config`, `upload`).
  Badger's info-level chatter is demoted to debug.
- Reaper: pruning and moderation only hide. An hourly reaper deletes
  hidden threads and hidden replies, with their files, once they have been
  hidden longer than the board's `retain` (default 168h; 0s keeps them
  forever), and sweeps the uploads directory for files that no record
  points at (skipping anything newer than 15 minutes, since a file lands
  before its post's record). What it removes is counted into the stats as
  `reaped_posts` and `reaped_files`; orphan files go under the pseudo-board
  `-`, so they show up in the all-boards view only.
- Stats: page views, new threads and new replies are counted per board
  per UTC hour. Handlers bump an in-memory map; a goroutine flushes it to
  Badger every 10s (`stat:<board>:<metric>:<hour>` keys) and once more at
  shutdown, so a crash loses at most ten seconds of counts. The admin
  stats page zero-fills a 24h/7d/30d series (hourly or daily rows) with
  CSS bars, or returns the series as JSON.
- Monitor: the Fiber contrib monitor is mounted app-wide (so every request
  is counted) but only serves its dashboard at `<admin>/monitor`, and only
  to a logged-in moderator; anyone else gets the admin login redirect.
  `Accept: application/json` on that URL returns the raw snapshot.
- Invocation: `bergamot [--logfile FILE] [--loglevel LEVEL] [--templates DIR]
  [--static DIR] [--bind ip:port] [--admin-bind ip:port] INSTANCE_DIR`.
- `--templates` / `--static` override the embedded defaults. Without them the
  binary is self-contained.
- HTTPS is out of scope; put a reverse proxy in front if needed.
- Rate limiting and captchas are deferred.

## Instance directory

```
INSTANCE_DIR/
  config.yaml      site + board + moderator configuration
  db/              Badger database
  uploads/         <uuid>.<ext> files; original names kept in Badger
  static/          optional; served at /static/ ahead of the embedded files
```

`static/` is how an instance adds per-board stylesheets or replaces
`style.css` without rebuilding or passing `--static`.

## Configuration

YAML, hot reloaded. Boards and moderators are defined in it. Admin tooling
writes the file and the server reloads it; the file is also polled for
changes so hand edits are picked up without a restart.

Board tunables live under `board_defaults`. A board entry carries its
`name`, `title` and `description` plus any defaults it wants to override.
Boards are decoded on top of the defaults, so an explicit `max_age: 0s`
on a board overrides a non-zero default; only keys that are absent fall
through. Built-in fallbacks fill anything `board_defaults` leaves out.

Each board may set `css`: a bare filename is linked as `/static/<name>`
(put the file in the instance's `static/`), a value starting with `/` or
`http` is linked as is.

Moderator passwords are stored as bcrypt hashes. `bergamot --hash-password`
prints a hash for pasting into the config; the admin Staff pages hash a
typed password themselves.

Structured edits (`config.Manager.PutBoard`, `PutModerator`, `DeleteBoard`,
`DeleteModerator`) work on the yaml.v3 node tree of the current file
rather than re-marshalling the `Config` struct, so comments and key order
outside the touched entry survive; yaml.v3 drops blank lines between
sections, and comments inside the edited entry are lost. A board entry is
rewritten with only the keys the form left non-blank, so a board keeps
inheriting `board_defaults` for everything else. Edits are serialised by
a package-level lock, re-validated as a whole before the atomic write, and
may carry an extra invariant check (the staff pages refuse a config with
no admin left).

## Boards and threads

- Multiple boards per instance, each with its own post counter.
- Thread lifetime is governed by all of:
  - bump limit: past it a thread no longer bumps;
  - page limit: threads past `pages * threads_per_page` are culled once a
    grace period has elapsed since their last bump;
  - age limit: a thread is culled when `now - last_bump` exceeds the board
    limit or the thread's own limit, whichever is shorter. A thread limit is
    set by moderators.
- Culled threads are hidden, not deleted. Moderators still see them and can
  restore or hard-delete them. Hard delete removes upload files too.

## Posting

- Anonymous by default. Name, subject, body, optional file, `sage` in the
  email field.
- Tripcodes: `Name#secret` gives a public trip, `Name##secret` gives a secure
  trip salted with the instance secret. Trips are SHA-256 based, 10 chars,
  and intentionally not compatible with DES-crypt tripcodes.
- Moderators posting while logged in get a capcode.
- Markup: `>greentext`, `>>123` quote links, auto-linked URLs, `[spoiler]`,
  `[code]`. Everything else is escaped.
- Each visitor gets a session ID cookie. It is stored on posts for later
  analysis and nothing else.
- Stored per post: IP, hash(IP), session ID, timestamps.

## Uploads

- All file types allowed by default; boards can restrict.
- Pipeline on upload: size cap, MIME sniff (content, not extension),
  SHA-256 against the blocklist, optional external filter script, optional
  metadata strip (JPEG and PNG), then move into place as `<uuid>.<ext>`.
- Filter script: invoked with the temp file path as the only argument.
  Exit 0 accepts. Anything else rejects, with stdout used as the reason.
  Configurable timeout.
- Served at `/uploads/<uuid>/<original filename>`. The filename in the URL
  must match the one stored with the post or the request 404s; the same
  name is sent in `Content-Disposition`.
- Thumbnails are deferred.

## JSON API

Content negotiation, not separate routes. `WantsJSON` picks JSON when the
Accept header prefers `application/json` or `text/json` over `text/html`;
browsers and bare curl keep getting HTML. The JSON types live in
`server/json.go`. Moderator-only fields (ip, session, hidden) appear only
when the request carries a valid mod cookie, same as the HTML.

## Admin

- Web interface. Mounted at `/admin/` on the public listener, or on its own
  listener when `--admin-bind` is given (separate `fiber.App`, same store).
  When mounted it must be registered before the board routes, since
  `/:board/` is a wildcard that would otherwise capture it.
- Cookie session after bcrypt login.
- Actions: hide/restore/delete post and thread, ban IP, sticky, lock, set
  thread age limit, manage upload hash blocklist, edit config with reload.
- Roles (package `authz`, casbin RBAC): `admin` and `mod`. The policy is
  static and built in: a mod may act on posts and threads (`post:*`), see
  a board's admin listing and hidden content (`board:view`) and its stats;
  an admin inherits that for every board and holds the site-wide objects
  (`bans`, `hashes`, `config`, `monitor`, `staff`, `board-config`,
  all-board `stats`). Which role a
  login has and which boards a mod covers come from the config and are
  read per request, so reloads apply at once. Site-wide admin routes are
  gated by the Fiber casbin middleware with the role as subject; board
  routes check in the handler because the board is a route parameter.
  The admin action name doubles as the casbin action.
- In-situ tools: when a moderator is logged in and the admin UI is mounted
  on the same listener, every post on the board and thread pages carries
  inline hide/delete/ban buttons (plus sticky/lock on the OP). They post to
  the same admin action endpoint with a `back` field, which must be a
  same-site path, and return to where the moderator was.
- Bans are single IPs or CIDR ranges. Lookup tries the exact IP first,
  then scans range entries. The post page can ban the poster's /N range.
- Staff and board management pages (`/staff`, `/boards`, admin-only) are
  forms over the structured config edits above. Removals require typing
  the entry's name; there is no JavaScript confirm. An admin cannot remove
  or demote themself. Removing a board takes it off every mod's board
  list, and removes the logins of mods who had only that board (the form
  names them first). By default the store is untouched: the board's keys
  stay under the old name and a re-added board picks them up, while the
  reaper keeps collecting its hidden content under `board_defaults`'
  retain (it takes its board list from the store, not the config). With "purge" ticked the server
  runs `store.PurgeBoard` after the config write: every thread is
  deleted in its own transaction, then the id, stat and sequence keys are
  swept by prefix, then the upload files are removed. A crash midway
  leaves a partly emptied board that a second purge finishes.
- Planned: passkey (WebAuthn) login for admins, as the only factor. The
  natural shape is a `passkeys:` list on each moderator entry registered
  from the Staff edit page, with `password_hash` becoming optional once a
  login has at least one credential.

## Badger key layout

```
seq:<board>                       per-board post counter (badger Sequence)
thread:<board>:<id>               Thread JSON (id == OP post id)
post:<board>:<thread>:<id>        Post JSON
pid:<board>:<id>                  -> thread id, for >>123 lookups
upload:<uuid>                     Upload JSON (name, mime, size, hash, post)
hashblock:<sha256hex>             reason string
ban:<ip>                          Ban JSON
session:<id>                      first-seen timestamp
```

IDs are zero-padded in keys so prefix scans come back in order.

## UI

HTML 4.01 strict, CSS2 with a little CSS3, minimal JS, no frames, no tables
for layout.
