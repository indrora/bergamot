# bergamot: a simple, chan-style message board.


Bergamot is a single-executable chan-style message board server. It is intended for lightweight browsers and low resource usage on the server side.

It supports uploads, thread lifetime, upload filtering, etc.

# design

 - `server/` - primary server tooling.
 - `admin/`  - Administation tooling. 
 - `ui/`     - UI rendering incl. template/html templates

Database: https://github.com/dgraph-io/badger 



 The server is started with the following:

 ```
 bergamot [--logfile FILE] [--loglevel LEVEL]
          [--templates DIR] [--static DIR]
          [--bind ip:port]  INSTANCE_DIR
 ```

INSTANCE_DIR contains all relevant content:

* Post database
* site configuration
* site uploads
* etc. 

## UI design: 

* HTML4.0 strict. Minimal JS. CSS2 and a little CSS3. 
* no frames. no tables for layout.
