package main

import (
	"context"
	"errors"
	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"time"

	"log"
	"os"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/router"
	"tiga-bot/pkg/setup"

	"runtime/debug"
	"tiga-bot/pkg/util"
	"tiga-bot/pkg/views"

	"github.com/gofiber/fiber/v3"
)

func main() {
	util.LoadENV()

	pugEngine := views.Initialize()

	//setup the db
	database.ConnectDB()

	// `docker compose up` replaces this container, and a new container starts
	// outside every sandbox network. Rejoin them so sandboxes can call the
	// server and the server can reach them. No-op while sandboxes are off.
	func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		agentruntime.ReconcileSandboxNetworks(ctx)
	}()

	// First run: create the org and admin from BOOTSTRAP_ADMIN_EMAIL (no-op
	// when unset or already bootstrapped).
	if err := setup.BootstrapFromEnv(database.DB); err != nil {
		log.Fatalln("bootstrap from env failed:", err)
	}

	//setup session store
	middleware.InitSession()

	app := fiber.New(fiber.Config{
		Views:             pugEngine,
		ReadBufferSize:    1024 * 16,        /**16kb */
		BodyLimit:         10 * 1024 * 1024, /* 10mb */
		PassLocalsToViews: true,
		ErrorHandler: func(c fiber.Ctx, err error) error {
			// Status code defaults to 500
			code := fiber.StatusInternalServerError

			// Retrieve the custom status code if it's a *fiber.Error
			var e *fiber.Error
			if errors.As(err, &e) {
				code = e.Code
			}

			// Set Content-Type: text/plain; charset=utf-8
			c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
			log.Printf("Server Crasher code: %d Route That caused crash: %s %s OrgId: %s User Id: %s Server Error Object: %s Stack: %s",
				code, c.Method(), c.OriginalURL(), c.Locals("org_id"), c.Locals("user_id"), err, debug.Stack())
			// Return status code with error message
			return c.Status(code).SendString(err.Error())
		},
	})

	router.Initialize(app)
	log.Println("starting up...")
	/* PORT */
	app.Listen(os.Getenv("PORT"))
}
