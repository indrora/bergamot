package server

import (
	fiberzap "github.com/gofiber/contrib/v3/zap"
	"github.com/gofiber/fiber/v3"
)

// RequestLog returns the per-request access log middleware, writing one
// zap line per request under the "http" logger name. It sits inside the
// monitor and outside recover so it sees the final status of everything,
// including recovered panics. Successful requests log at info, 4xx at
// warn, 5xx at error, so --loglevel warn keeps only the interesting ones.
func (s *Server) RequestLog() fiber.Handler {
	return fiberzap.New(fiberzap.Config{
		Logger:   s.Log.Desugar().Named("http"),
		Fields:   []string{"latency", "status", "method", "url", "ip"},
		Messages: []string{"request failed", "request rejected", "request"},
	})
}
