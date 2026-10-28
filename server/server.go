// Package server serves the public board pages.
package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/gofiber/template/html/v3"
	"go.uber.org/zap"

	"github.com/indrora/bergamot/auth"
	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/upload"
)

// SessionCookie is the anonymous visitor session cookie.
const SessionCookie = "bergamot_sid"

// StaticVersion is appended to static URLs so browsers refetch assets
// after a restart instead of serving a stale cached copy.
var StaticVersion = strconv.FormatInt(time.Now().Unix(), 36)

// Server holds everything the handlers need.
type Server struct {
	Cfg     *config.Manager
	Store   *store.Store
	Uploads *upload.Pipeline
	Log     *zap.SugaredLogger
	// AdminBase is the URL prefix of the admin UI on this listener, or
	// empty when it is served elsewhere.
	AdminBase string

	// stats holds activity counters not yet written to the store; see
	// stats.go.
	stats statsCollector
}

// NewApp builds the public Fiber application. If adminApp is non-nil it is
// mounted at AdminBase before the board routes, which is required: the
// board routes are wildcards and would otherwise capture /admin/.
func (s *Server) NewApp(engine *html.Engine, static []fiber.Handler, adminApp *fiber.App) *fiber.App {
	app := fiber.New(fiber.Config{
		Views:        engine,
		ViewsLayout:  "layouts/main",
		BodyLimit:    int(s.Cfg.Get().Uploads.MaxSize) + 1<<20,
		ErrorHandler: s.errorHandler,
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
		ServerHeader: "bergamot",
		// Startup banner is disabled in ListenConfig (see cmd/bergamot).
	})
	// Order matters here. The monitor counts everything below it and must
	// be outside recover so a panic registers as a 5xx; the request log
	// sits next so it records the final status; then recover.
	if adminApp != nil && s.AdminBase != "" {
		app.Use(s.Monitor(s.AdminBase + "/monitor"))
	}
	app.Use(s.RequestLog())
	app.Use(recover.New())
	app.Use(s.sessionMiddleware)

	for _, h := range static {
		app.Use("/static", h)
	}
	// Fiber v3 mounts a sub-app through Use; the prefix is stripped before
	// the admin app sees the path.
	if adminApp != nil && s.AdminBase != "" {
		app.Use(s.AdminBase, adminApp)
	}
	app.Get("/", s.handleIndex)
	app.Get("/uploads/:uuid/:name", s.handleUpload)
	app.Get("/:board/", s.handleBoard)
	app.Get("/:board/thread/:id", s.handleThread)
	app.Post("/:board/post", s.handlePost)
	app.Get("/:board/:page", s.handleBoard)
	return app
}

// NewStatic builds the static file handlers, in lookup order: the
// instance's own static/ directory (if it exists) so an instance can add
// per-board stylesheets or replace style.css without a rebuild, then the
// --static override or the embedded files. The static middleware falls
// through on a miss, so registering them in sequence does the right thing.
func NewStatic(overrideDir, instanceStaticDir string) ([]fiber.Handler, error) {
	var out []fiber.Handler
	if instanceStaticDir != "" {
		if st, err := os.Stat(instanceStaticDir); err == nil && st.IsDir() {
			out = append(out, static.New("", static.Config{
				FS:     os.DirFS(instanceStaticDir),
				Browse: false,
				MaxAge: 3600,
			}))
		}
	}
	fsys, err := staticFS(overrideDir)
	if err != nil {
		return nil, err
	}
	out = append(out, static.New("", static.Config{
		FS:     fsys,
		Browse: false,
		MaxAge: 3600,
	}))
	return out, nil
}

// --- request helpers -------------------------------------------------------

// sessionMiddleware ensures every visitor has a session cookie.
func (s *Server) sessionMiddleware(c fiber.Ctx) error {
	sid := c.Cookies(SessionCookie)
	if !validSession(sid) {
		sid = newSessionID()
		c.Cookie(&fiber.Cookie{
			Name:     SessionCookie,
			Value:    sid,
			Path:     "/",
			HTTPOnly: true,
			SameSite: "Lax",
			Expires:  time.Now().Add(365 * 24 * time.Hour),
		})
	}
	c.Locals("sid", sid)
	return c.Next()
}

func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fall back to a time-based id rather than failing the request.
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func validSession(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// SessionID returns the visitor session id for the request.
func SessionID(c fiber.Ctx) string {
	if v, ok := c.Locals("sid").(string); ok {
		return v
	}
	return ""
}

// ClientIP returns the poster's IP, honouring X-Forwarded-For only when
// the config says the proxy is trusted. Checked per request so a config
// reload takes effect immediately.
func ClientIP(c fiber.Ctx, cfg *config.Config) string {
	if cfg != nil && cfg.TrustProxy {
		if xff := c.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
	}
	return c.IP()
}

// HashIP produces the stored IP hash.
func HashIP(secret, ip string) string {
	sum := sha256.Sum256([]byte("ip:" + secret + ":" + ip))
	return hex.EncodeToString(sum[:8])
}

// Mod returns the logged-in moderator for this request, if any.
func (s *Server) Mod(c fiber.Ctx) (*config.Moderator, bool) {
	cfg := s.Cfg.Get()
	name, ok := auth.Verify(cfg.Secret, c.Cookies(auth.CookieName), time.Now())
	if !ok {
		return nil, false
	}
	return cfg.Moderator(name)
}

// --- errors ----------------------------------------------------------------

// httpError carries a status and a poster-facing message.
type httpError struct {
	Status  int
	Message string
	Back    string
}

func (e *httpError) Error() string { return e.Message }

func fail(status int, msg string) error { return &httpError{Status: status, Message: msg} }

func failBack(status int, msg, back string) error {
	return &httpError{Status: status, Message: msg, Back: back}
}

func (s *Server) errorHandler(c fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	msg := "Something went wrong."
	back := ""
	var he *httpError
	var fe *fiber.Error
	switch {
	case errors.As(err, &he):
		status, msg, back = he.Status, he.Message, he.Back
	case errors.As(err, &fe):
		status = fe.Code
		if status == fiber.StatusNotFound {
			msg = "Not found."
		} else if status < 500 {
			msg = fe.Message
		}
	case errors.Is(err, store.ErrNotFound):
		status, msg = fiber.StatusNotFound, "Not found."
	}
	if status >= 500 && s.Log != nil {
		s.Log.Errorw("request failed", "path", c.Path(), "err", err)
	}
	c.Status(status)
	if WantsJSON(c) {
		return c.JSON(fiber.Map{"error": msg, "status": status})
	}
	data := s.base(c)
	data["Title"] = strconv.Itoa(status)
	data["Message"] = msg
	data["Back"] = back
	if rerr := c.Render("error", data); rerr != nil {
		return c.SendString(msg)
	}
	return nil
}

// base returns the template data every page needs.
func (s *Server) base(c fiber.Ctx) fiber.Map {
	cfg := s.Cfg.Get()
	m := fiber.Map{
		"SiteName":  cfg.SiteName,
		"Boards":    cfg.Boards,
		"AdminBase": s.AdminBase,
		"StaticVer": StaticVersion,
		"Mod":       "",
		"Title":     "",
		"BodyClass": "",
		"BoardCSS":  "",
	}
	if mod, ok := s.Mod(c); ok && s.AdminBase != "" {
		m["Mod"] = mod.Name
	}
	return m
}

// modCtx carries what the post partial needs to render inline mod tools.
type modCtx struct {
	Mod  bool
	CSRF string
	// Back is where the admin action should return to.
	Back string
}

// modContext builds the modCtx for a request on board. Inline tools need
// the admin UI on this listener, so Mod is false when AdminBase is empty,
// and they only appear on boards the moderator may moderate.
func (s *Server) modContext(c fiber.Ctx, board string) modCtx {
	if s.AdminBase == "" {
		return modCtx{}
	}
	if !s.Can(c, board, authz.ObjBoard, authz.ActView) {
		return modCtx{}
	}
	return modCtx{
		Mod:  true,
		CSRF: auth.CSRF(s.Cfg.Get().Secret, c.Cookies(auth.CookieName)),
		Back: c.OriginalURL(),
	}
}
