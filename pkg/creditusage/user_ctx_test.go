package creditusage_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/creditusage"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUserIdFrom(t *testing.T) {
	id := uuid.New()

	t.Run("round trip", func(t *testing.T) {
		require.Equal(t, id, creditusage.UserIdFrom(creditusage.WithUserId(context.Background(), id)))
	})

	t.Run("empty and nil ctx", func(t *testing.T) {
		require.Equal(t, uuid.Nil, creditusage.UserIdFrom(context.Background()))
		//nolint:staticcheck // nil ctx is a supported input
		require.Equal(t, uuid.Nil, creditusage.UserIdFrom(nil))
	})

	t.Run("string user_id key (fiber locals)", func(t *testing.T) {
		//nolint:staticcheck // mirrors fasthttp UserValue lookup by string key
		ctx := context.WithValue(context.Background(), "user_id", id.String())
		require.Equal(t, id, creditusage.UserIdFrom(ctx))
	})

	t.Run("invalid string is Nil", func(t *testing.T) {
		//nolint:staticcheck
		ctx := context.WithValue(context.Background(), "user_id", "nope")
		require.Equal(t, uuid.Nil, creditusage.UserIdFrom(ctx))
	})

	t.Run("typed key wins", func(t *testing.T) {
		//nolint:staticcheck
		ctx := context.WithValue(context.Background(), "user_id", uuid.New().String())
		require.Equal(t, id, creditusage.UserIdFrom(creditusage.WithUserId(ctx, id)))
	})

	t.Run("fiber RequestCtx exposes the user_id local", func(t *testing.T) {
		app := fiber.New()
		var got uuid.UUID
		app.Get("/", func(c fiber.Ctx) error {
			c.Locals("user_id", id.String())
			got = creditusage.UserIdFrom(c.RequestCtx())
			return nil
		})
		_, err := app.Test(httptest.NewRequest("GET", "/", nil))
		require.NoError(t, err)
		require.Equal(t, id, got)
	})
}

func TestDirectSpendUserId(t *testing.T) {
	id := uuid.New()
	ctx := creditusage.WithUserId(context.Background(), id)

	require.Equal(t, uuid.NullUUID{UUID: id, Valid: true}, creditusage.DirectSpendUserId(ctx, uuid.Nil))
	require.False(t, creditusage.DirectSpendUserId(ctx, uuid.New()).Valid, "agent spend is stamped with the owner elsewhere")
	require.False(t, creditusage.DirectSpendUserId(context.Background(), uuid.Nil).Valid)
}

func TestErrUserHasReachedCreditLimit(t *testing.T) {
	require.True(t, errors.Is(creditusage.ErrUserHasReachedCreditLimit, creditusage.ErrOrgHasReachedCreditLimit))
	require.False(t, errors.Is(creditusage.ErrOrgHasReachedCreditLimit, creditusage.ErrUserHasReachedCreditLimit))
	require.True(t, errors.Is(fmt.Errorf("wrapped: %w", creditusage.ErrUserHasReachedCreditLimit), creditusage.ErrUserHasReachedCreditLimit))
	require.Equal(t, "user has reached their personal credit limit", creditusage.ErrUserHasReachedCreditLimit.Error())
}

func TestLimitErrorMessage(t *testing.T) {
	require.Equal(t, "user has reached their personal credit limit",
		creditusage.LimitErrorMessage(fmt.Errorf("ai: %w", creditusage.ErrUserHasReachedCreditLimit)))
	require.Equal(t, "org has reached credit limit",
		creditusage.LimitErrorMessage(creditusage.ErrOrgHasReachedCreditLimit))
}

func TestErrAgentHasReachedCreditLimit(t *testing.T) {
	require.True(t, errors.Is(creditusage.ErrAgentHasReachedCreditLimit, creditusage.ErrOrgHasReachedCreditLimit))
	require.False(t, errors.Is(creditusage.ErrOrgHasReachedCreditLimit, creditusage.ErrAgentHasReachedCreditLimit))
	require.False(t, errors.Is(creditusage.ErrAgentHasReachedCreditLimit, creditusage.ErrUserHasReachedCreditLimit))
	require.Equal(t, "org has reached credit limit",
		creditusage.LimitErrorMessage(creditusage.ErrAgentHasReachedCreditLimit), "402 body (frontend modal) is unchanged for agents")
}

func TestLimitErrorDetail(t *testing.T) {
	require.Equal(t, "agent has reached its credit limit",
		creditusage.LimitErrorDetail(fmt.Errorf("ai: %w", creditusage.ErrAgentHasReachedCreditLimit)))
	require.Equal(t, "user has reached their personal credit limit",
		creditusage.LimitErrorDetail(fmt.Errorf("ai: %w", creditusage.ErrUserHasReachedCreditLimit)))
	require.Equal(t, "org has reached credit limit",
		creditusage.LimitErrorDetail(creditusage.ErrOrgHasReachedCreditLimit))
}
