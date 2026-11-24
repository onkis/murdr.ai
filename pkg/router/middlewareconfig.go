package router

import (
	"net/http"
	"os"
	"strings"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/static"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
	"github.com/gofiber/fiber/v3/middleware/helmet"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/recover"
	staticmw "github.com/gofiber/fiber/v3/middleware/static"
)

func MiddlewareConfig(app *fiber.App) {

	//Logger must be first so everything gets logged
	// The v2 default format, kept so log lines parse as before (v3 changed it).
	app.Use(logger.New(logger.Config{
		Format: "${time} | ${status} | ${latency} | ${ip} | ${method} | ${path} | ${error}\n",
	}))

	// app.Use(func(ctx fiber.Ctx) error {
	// 	ctx.Locals("inline_nonce", util.RandomString(56))
	// 	return ctx.Next()
	// })

	app.Use(helmet.New(helmet.Config{
		// helmet defaults this to "require-corp" when unset, which blocks
		// cross-origin subresources (e.g. Google Fonts, jsdelivr) that don't
		// send a Cross-Origin-Resource-Policy header. "unsafe-none" is also
		// the browser's own default absent this header.
		CrossOriginEmbedderPolicy: "unsafe-none",
	}))

	// HSTS must be set explicitly: Helmet skips it when it doesn't see HTTPS
	// on the origin request, but CloudFront terminates TLS and forwards HTTP.
	// Browsers ignore HSTS on non-HTTPS responses, so unconditional is safe.
	app.Use(func(c fiber.Ctx) error {
		c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		return c.Next()
	})

	app.Use(func(c fiber.Ctx) error {
		c.Set("Permissions-Policy", "geolocation=(), microphone=(self), camera=(), payment=(), usb=(), magnetometer=(), gyroscope=(), accelerometer=(), xr-spatial-tracking=()")
		return c.Next()
	})

	// CSP in Report-Only during the observation window. 'unsafe-inline' is
	// retained while inline scripts/styles in Pug templates remain; violations
	// get POSTed to /csp-report. Flip header name to Content-Security-Policy
	// once the violation log is clean.
	csp := "default-src 'self'; " +
		"script-src 'self' 'unsafe-inline' https://cdn.jsdelivr.net; " +
		"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; " +
		"font-src 'self' https://fonts.gstatic.com; " +
		"img-src 'self' data: https:; " +
		"connect-src 'self'; " +
		"frame-src 'self'; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"form-action 'self'; " +
		"report-uri /csp-report"
	app.Use(func(c fiber.Ctx) error {
		c.Set("Content-Security-Policy-Report-Only", csp)
		return c.Next()
	})
	app.Use(recover.New(recover.Config{
		Next:              nil,
		EnableStackTrace:  true,
		StackTraceHandler: recover.ConfigDefault.StackTraceHandler,
	}))

	/* IP RATE LIMITERS */
	// The global limiter is keyed on the client IP, which behind a tunnel or
	// Docker is one address for every sandbox. The LLM proxy and the agent
	// API authenticate every request with a token or key, so they skip it.
	RUN_ENV := os.Getenv("RUN_ENV")
	app.Use(limiter.New(limiter.Config{
		Next:       isTokenAuthenticatedPath,
		Max:        globalRateLimitMax(),
		Expiration: 30 * time.Second,
	}))

	// Sign-in routes get a tighter limit of their own.
	app.Use(limiter.New(limiter.Config{
		Next:       func(c fiber.Ctx) bool { return !isAuthPath(c) },
		Max:        authRateLimitMax(),
		Expiration: time.Minute,
	}))

	//TODO: http only, secure only
	app.Use(encryptcookie.New(encryptcookie.Config{
		Key: os.Getenv("COOKIE_SECRET"),
	}))

	/* Middleware will rebuild tailwind if ENV == "dev" */
	app.Use(middleware.RunBuildClientAssets)

	app.Use(func(c fiber.Ctx) error {
		routeName := c.OriginalURL()

		if routeName == "/static/b1_cp.png" {
			c.Set("Cache-Control", "public, max-age=31536000, immutable")
			c.Set("Expires", time.Now().AddDate(1, 0, 0).Format(http.TimeFormat))
		}

		return c.Next()
	})

	/* Serving static files */
	// Fiber v3 dropped app.Static and the filesystem middleware; the static
	// middleware serves both a disk directory and an fs.FS, and like before
	// falls through to the next handler (the 404 page) for a missing file.
	if RUN_ENV == "DEV" {
		app.Use("/static", staticmw.New("pkg/static/files", staticmw.Config{
			Compress:      true,
			CacheDuration: 10 * time.Second,
		}))
	} else {
		// root "files" plays the part of the old PathPrefix.
		app.Use("/static", staticmw.New("files", staticmw.Config{
			FS:     static.EmbedStaticDir,
			MaxAge: 0,
			Browse: false,
		}))
	}

}

// globalRateLimitMax is the per-IP request cap per 30s for browser traffic.
func globalRateLimitMax() int {
	if os.Getenv("RUN_ENV") == "DEV" {
		return 1000
	}
	return 500
}

// authRateLimitMax is the per-IP request cap per minute for sign-in routes.
func authRateLimitMax() int {
	if os.Getenv("RUN_ENV") == "DEV" {
		return 300
	}
	return 30
}

// isTokenAuthenticatedPath reports routes that authenticate each request with
// a token or API key: the LLM proxy and the agent API.
func isTokenAuthenticatedPath(c fiber.Ctx) bool {
	path := c.Path()
	return strings.HasPrefix(path, "/llm-proxy/") || strings.HasPrefix(path, "/api/v1/")
}

// isAuthPath reports the sign-in routes: /auth/* and /login*.
func isAuthPath(c fiber.Ctx) bool {
	path := c.Path()
	return strings.HasPrefix(path, "/auth/") || strings.HasPrefix(path, "/login")
}
