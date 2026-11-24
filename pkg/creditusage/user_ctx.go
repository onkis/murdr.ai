package creditusage

import (
	"context"

	"github.com/google/uuid"
)

type userIdKey struct{}

// sessionUserIdKey is the Fiber local RequiresUser and API-key auth set.
// fasthttp's RequestCtx.Value returns UserValue (where Fiber keeps locals),
// so handlers passing c.RequestCtx() down carry the session user for free.
// (Fiber v3's c.Context() is a plain context.Background() that does not.)
const sessionUserIdKey = "user_id"

// WithUserId records the user who started this work, for credit attribution
// and the user credit limit. Workers call it with the job's user id.
func WithUserId(ctx context.Context, userId uuid.UUID) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, userIdKey{}, userId)
}

// UserIdFrom returns the user set by WithUserId, else the Fiber session
// user_id, else uuid.Nil.
func UserIdFrom(ctx context.Context) uuid.UUID {
	if ctx == nil {
		return uuid.Nil
	}
	if id, ok := ctx.Value(userIdKey{}).(uuid.UUID); ok && id != uuid.Nil {
		return id
	}
	switch v := ctx.Value(sessionUserIdKey).(type) {
	case uuid.UUID:
		return v
	case string:
		if id, err := uuid.Parse(v); err == nil {
			return id
		}
	}
	return uuid.Nil
}

// DirectSpendUserId is the user_id for a spend row with no agent. Agent rows
// return Null: ApiUse.BeforeCreate stamps them with the agent's owner.
func DirectSpendUserId(ctx context.Context, agentId uuid.UUID) uuid.NullUUID {
	if agentId != uuid.Nil {
		return uuid.NullUUID{}
	}
	id := UserIdFrom(ctx)
	return uuid.NullUUID{UUID: id, Valid: id != uuid.Nil}
}
