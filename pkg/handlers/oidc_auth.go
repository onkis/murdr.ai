package handlers

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"sync"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/oidcauth"
	"time"

	"github.com/gofiber/fiber/v3"
)

const (
	// The __Host- prefix prevents sibling subdomains from fixing or shadowing
	// the production browser-binding cookie with a Domain cookie.
	OIDCBrowserBindingCookieName = "__Host-tiga_oidc_binding"
	oidcDevelopmentBindingCookie = "tiga_oidc_binding_dev"
)

type OIDCFlowService interface {
	Begin(ctx context.Context, provider oidcauth.Provider, intent oidcauth.Intent, browserBinding string) (oidcauth.AuthorizationRequest, error)
	Complete(ctx context.Context, provider oidcauth.Provider, response oidcauth.AuthorizationResponse, browserBinding string) (oidcauth.AuthorizationResult, error)
}

type OIDCVerifiedIdentityHandler func(fiber.Ctx, oidcauth.AuthorizationResult) error

var oidcHandlerRuntime struct {
	sync.RWMutex
	service         OIDCFlowService
	verifiedHandler OIDCVerifiedIdentityHandler
}

// SetOIDCVerifiedIdentityHandler connects the protocol layer to application
// account creation, login, and explicit account-linking policy.
func SetOIDCVerifiedIdentityHandler(handler OIDCVerifiedIdentityHandler) {
	oidcHandlerRuntime.Lock()
	oidcHandlerRuntime.verifiedHandler = handler
	oidcHandlerRuntime.Unlock()
}

// SetOIDCFlowService overrides lazy environment initialization. It is useful
// for focused HTTP tests and for applications that construct dependencies at
// startup rather than using package globals.
func SetOIDCFlowService(service OIDCFlowService) {
	oidcHandlerRuntime.Lock()
	oidcHandlerRuntime.service = service
	oidcHandlerRuntime.Unlock()
}

// HandleOIDCAuthorize starts GET /auth/oidc/:provider?intent=signup|login.
func HandleOIDCAuthorize(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	provider, err := oidcauth.ParseProvider(c.Params("provider"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "provider_unavailable"})
	}
	intent, err := oidcauth.ParseIntent(c.Query("intent"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid_request"})
	}

	service, err := oidcFlowService()
	if err != nil {
		log.Printf("OIDC configuration error: %v", err)
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "provider_unavailable"})
	}
	binding, err := oidcBrowserBinding(c)
	if err != nil {
		log.Printf("OIDC browser binding generation failed: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "provider_error"})
	}
	request, err := service.Begin(c.Context(), provider, intent, binding)
	if err != nil {
		log.Printf("OIDC authorization start failed for %s: %v", provider, err)
		status := fiber.StatusInternalServerError
		if errors.Is(err, oidcauth.ErrProviderDisabled) {
			status = fiber.StatusServiceUnavailable
		}
		return c.Status(status).JSON(fiber.Map{"error": publicOIDCError(err, provider)})
	}
	return c.Redirect().Status(fiber.StatusFound).To(request.URL)
}

// HandleOIDCCallback completes either provider's distinct callback route. The
// application hook receives an identity only after signature and claim checks.
func HandleOIDCCallback(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	provider, err := oidcauth.ParseProvider(c.Params("provider"))
	if err != nil {
		return finishOIDCWithError(c, "", "provider_unavailable", "")
	}
	service, err := oidcFlowService()
	if err != nil {
		log.Printf("OIDC configuration error: %v", err)
		return finishOIDCWithError(c, "", "provider_unavailable", provider)
	}

	result, err := service.Complete(c.Context(), provider, oidcauth.AuthorizationResponse{
		State:            c.Query("state"),
		Code:             c.Query("code"),
		Error:            c.Query("error"),
		ErrorDescription: c.Query("error_description"),
	}, c.Cookies(oidcBindingCookieName()))
	if err != nil {
		log.Printf("OIDC callback failed for %s: %v", provider, err)
		return finishOIDCWithError(c, result.Intent, publicOIDCError(err, provider), provider)
	}

	oidcHandlerRuntime.RLock()
	handler := oidcHandlerRuntime.verifiedHandler
	oidcHandlerRuntime.RUnlock()
	if handler == nil {
		log.Printf("OIDC verified-identity handler is not configured")
		return finishOIDCWithError(c, result.Intent, "provider_unavailable", provider)
	}
	return handler(c, result)
}

func oidcFlowService() (OIDCFlowService, error) {
	oidcHandlerRuntime.RLock()
	service := oidcHandlerRuntime.service
	oidcHandlerRuntime.RUnlock()
	if service != nil {
		return service, nil
	}

	oidcHandlerRuntime.Lock()
	defer oidcHandlerRuntime.Unlock()
	if oidcHandlerRuntime.service != nil {
		return oidcHandlerRuntime.service, nil
	}
	configured, err := oidcauth.NewServiceFromEnvironment(database.REDIS)
	if err != nil {
		return nil, err
	}
	oidcHandlerRuntime.service = configured
	return configured, nil
}

func oidcBrowserBinding(c fiber.Ctx) (string, error) {
	binding := c.Cookies(oidcBindingCookieName())
	if !oidcauth.ValidBrowserBinding(binding) {
		var err error
		binding, err = oidcauth.GenerateBrowserBinding()
		if err != nil {
			return "", err
		}
	}

	const lifetime = 10 * time.Minute
	c.Cookie(&fiber.Cookie{
		Name:     oidcBindingCookieName(),
		Value:    binding,
		Path:     "/",
		MaxAge:   int(lifetime.Seconds()),
		Expires:  time.Now().Add(lifetime),
		Secure:   os.Getenv("RUN_ENV") != "DEV",
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteLaxMode,
	})
	return binding, nil
}

func oidcBindingCookieName() string {
	if os.Getenv("RUN_ENV") == "DEV" {
		// Browsers reject a non-Secure __Host- cookie on a local HTTP server.
		return oidcDevelopmentBindingCookie
	}
	return OIDCBrowserBindingCookieName
}

func publicOIDCError(err error, provider oidcauth.Provider) string {
	switch {
	case errors.Is(err, oidcauth.ErrPersonalAccount):
		if provider == oidcauth.ProviderGoogle {
			return "google_workspace_required"
		}
		return "microsoft_organization_required"
	case errors.Is(err, oidcauth.ErrAuthorizationDenied):
		return "access_denied"
	case errors.Is(err, oidcauth.ErrInvalidState), errors.Is(err, oidcauth.ErrInvalidBrowserBinding):
		return "session_expired"
	case errors.Is(err, oidcauth.ErrProviderDisabled), errors.Is(err, oidcauth.ErrInvalidConfiguration):
		return "provider_unavailable"
	case errors.Is(err, oidcauth.ErrIDTokenInvalid), errors.Is(err, oidcauth.ErrIDTokenMissing), errors.Is(err, oidcauth.ErrEmailMissing):
		return "invalid_identity"
	default:
		return "provider_error"
	}
}

// FinishOIDCWithError allows the account-integration hook to report safe
// application-level outcomes such as account_not_found
// using the same callback contract as protocol errors.
func FinishOIDCWithError(c fiber.Ctx, intent oidcauth.Intent, code string, provider oidcauth.Provider) error {
	return finishOIDCWithError(c, intent, code, provider)
}

// finishOIDCWithError lands on the same same-origin handoff page as a success,
// so the login page that shows the error reads the visitor's strict session.
// There is no signup page, so every intent's errors land on /login.
func finishOIDCWithError(c fiber.Ctx, _ oidcauth.Intent, code string, provider oidcauth.Provider) error {
	query := url.Values{"oidc_error": {code}}
	if provider != "" {
		query.Set("oidc_provider", string(provider))
	}
	return oidcHandoff(c, "/login?"+query.Encode())
}
