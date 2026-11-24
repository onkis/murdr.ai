package model

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"tiga-bot/pkg/creditusage"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// CheckAgentAndUserSpendingLimit is the per-call credit gate for paths that
// enforce agent limits. It returns nil when the call may spend, or:
//   - creditusage.ErrAgentHasReachedCreditLimit when the agent is over its own
//     limit (matches creditusage.ErrOrgHasReachedCreditLimit under errors.Is,
//     the error those paths returned before user limits existed)
//   - creditusage.ErrUserHasReachedCreditLimit when the responsible user is
//     over theirs. That user is the agent's owner, or with no agent the user
//     in ctx (creditusage.UserIdFrom).
//
// AI email replies are exempt from the user limit, as they are from the org
// limit. With no agent and no user in ctx the call is allowed and logged, so
// unattributed paths can be found.
func CheckAgentAndUserSpendingLimit(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
	orgId uuid.UUID,
	agentId uuid.UUID,
	feature string,
) error {
	userId := uuid.Nil

	if agentId != uuid.Nil {
		if orgId == uuid.Nil {
			return errors.New("orgId is nil | spendinglimitcheck.go#CheckAgentAndUserSpendingLimit")
		}
		ac := AgentConfig{}
		if err := db.Where("id = ?", agentId).Where("org_id = ?", orgId).First(&ac).Error; err != nil {
			return err
		}
		reached, _, err := ac.HasAgentReachedSpendingLimit(ctx, db, redisClient)
		if err != nil {
			return err
		}
		if reached {
			return creditusage.ErrAgentHasReachedCreditLimit
		}
		userId = ac.UserId
	} else {
		userId = creditusage.UserIdFrom(ctx)
	}

	return CheckUserSpendingLimitForOwner(ctx, db, redisClient, orgId, userId, feature)
}

// CheckUserSpendingLimitForOwner applies only the user half of
// CheckAgentAndUserSpendingLimit, for callers that already checked the agent
// themselves (the LLM proxy, AgentMustHaveCredits).
func CheckUserSpendingLimitForOwner(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
	orgId uuid.UUID,
	userId uuid.UUID,
	feature string,
) error {
	if feature == creditusage.FeatureEmailReply {
		return nil
	}
	if userId == uuid.Nil {
		logMissingCreditUser(feature)
		return nil
	}

	reached, _, err := HasUserReachedSpendingLimit(ctx, db, redisClient, userId, orgId)
	if err != nil {
		return err
	}
	if reached {
		return creditusage.ErrUserHasReachedCreditLimit
	}
	return nil
}

var (
	missingCreditUserMu     sync.Mutex
	missingCreditUserLogged = map[string]time.Time{}
)

// logMissingCreditUser warns, at most hourly per feature, that a gated call
// had no user to attribute or limit.
func logMissingCreditUser(feature string) {
	missingCreditUserMu.Lock()
	defer missingCreditUserMu.Unlock()
	if last, ok := missingCreditUserLogged[feature]; ok && time.Since(last) < time.Hour {
		return
	}
	missingCreditUserLogged[feature] = time.Now()
	log.Printf("user credit attribution missing feature=%q | spendinglimitcheck.go#CheckUserSpendingLimitForOwner", feature)
}
