package util

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/rand"
	"strconv"
	"tiga-bot/pkg/creditusage"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/joho/godotenv"
)

var letters = []rune("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")

const SPENDING_LIMIT_REDIS_KEY = "has_reached_spending_limit_v2"

// Adapted from https://stackoverflow.com/questions/22892120/how-to-generate-a-random-string-of-a-fixed-length-in-go/22892986#22892986
func RandomString(n int) string {

	b := make([]rune, n)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	return string(b)
}

// LoadENV loads .env from the working directory. A missing file is fine:
// containers (docker compose) pass the variables in the process environment.
func LoadENV() {
	log.Println("🧑🏻‍💻 Loading Environment Variables...")
	LoadEnvByPath(".env")
}

// LoadEnvByPath loads the .env file at path when it exists. Variables already
// set in the process environment win over the file.
func LoadEnvByPath(path string) {
	err := godotenv.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("no %s file; using the process environment", path)
		return
	}
	if err != nil {
		log.Fatal("😩 Error loading .env file", err)
	}
}

func ParseBool(val interface{}) bool {
	parsed, err := strconv.ParseBool(fmt.Sprint(val))

	if err != nil {
		return false
	} else {
		return parsed
	}
}

// RandomDuration returns a random duration between min and max.
// If max is less than or equal to min, it just returns min.
// min and max are time.Duration values, like 100*time.Millisecond or 2*time.Second.
func RandomDuration(min, max time.Duration) time.Duration {
	// If the max is not bigger than min, we can't pick a random value between them.
	// So we just return min to avoid negative or zero ranges.
	if max <= min {
		return min
	}
	// Calculate the gap between max and min.
	delta := max - min
	// Pick a random number between 0 and delta (exclusive), then add min.
	// This gives us a duration between min and max.
	return min + time.Duration(rand.Int63n(int64(delta)))
}

// ErrorOrgHasReachedCreditLimit aliases the shared value so errors.Is matches
// ai.ErrOrgHasReachedCreditLimit and creditusage.ErrUserHasReachedCreditLimit.
var ErrorOrgHasReachedCreditLimit = creditusage.ErrOrgHasReachedCreditLimit

// HasOrgReachedSpendingLimit reports whether the org has spent its whole
// max credit budget (orgs.max_credit_budget; 0 means no org cap). The answer
// is cached in Redis for OrgSpendingLimitCacheTTL: reconcileAPIUseAccounting refreshes it for orgs with
// new usage, and a budget change refreshes it at once. On a cache miss it is
// computed from Postgres and cached, so a missing key never lets an org past
// its budget.
func HasOrgReachedSpendingLimit(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
	orgId uuid.UUID,
) (bool, error) {
	/* 💂 Validation(s) */
	if ctx == nil {
		return false, errors.New("ctx is nil")
	}
	if redisClient == nil {
		return false, errors.New("redisClient is nil")
	}
	if orgId == uuid.Nil {
		return false, errors.New("orgId is nil")
	}

	value, redisErr := redisClient.Get(ctx, OrgSpendingLimitRedisKey(orgId)).Result()
	if redisErr != nil && redisErr != redis.Nil {
		return false, fmt.Errorf("problem getting key from redis %w", redisErr)
	}

	if redisErr == nil {
		hasReachedSpendLimit, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			return false, fmt.Errorf("problem parsing value from redis %w", parseErr)
		}
		return hasReachedSpendLimit, nil
	}

	if db == nil {
		log.Println("no spending limit key in redis and no db provided, defaulting to false")
		return false, nil
	}

	hasReached, err := RefreshOrgSpendingLimitCache(ctx, db, redisClient, orgId)
	if err != nil {
		return false, fmt.Errorf("computing spending limit from db: %w", err)
	}
	return hasReached, nil
}

// OrgSpendingLimitCacheTTL bounds the cached budget answer, so a stale value
// (a refresh racing a budget change's DEL) heals itself.
const OrgSpendingLimitCacheTTL = 60 * time.Second

// OrgSpendingLimitRedisKey is the Redis key caching whether the org has
// reached its max credit budget.
func OrgSpendingLimitRedisKey(orgId uuid.UUID) string {
	return fmt.Sprintf("%s::%s", orgId.String(), SPENDING_LIMIT_REDIS_KEY)
}

// OrgCreditsSpent is the org's all-time credit spend: the sum of
// api_uses.credits_used, the same source the per-user and per-agent limits
// read.
func OrgCreditsSpent(db *gorm.DB, orgID uuid.UUID) (int64, error) {
	if db == nil {
		return 0, errors.New("db is nil")
	}
	var spent int64
	if err := db.Table("api_uses").
		Select("COALESCE(SUM(credits_used), 0)").
		Where("org_id = ?", orgID).
		Scan(&spent).Error; err != nil {
		return 0, fmt.Errorf("summing api_uses: %w", err)
	}
	return spent, nil
}

// OrgBudgetReached is the budget rule: a zero budget never caps the org;
// otherwise the org is blocked once spend reaches the budget.
func OrgBudgetReached(spent int64, budget int64) bool {
	return budget > 0 && spent >= budget
}

// RefreshOrgSpendingLimitCache recomputes whether the org has reached its
// max credit budget from Postgres and stores the answer in Redis.
func RefreshOrgSpendingLimitCache(ctx context.Context, db *gorm.DB, redisClient *redis.Client, orgId uuid.UUID) (bool, error) {
	if db == nil {
		return false, errors.New("db is nil")
	}
	if redisClient == nil {
		return false, errors.New("redisClient is nil")
	}

	var budget int64
	if err := db.Table("orgs").Select("max_credit_budget").Where("id = ?", orgId).Scan(&budget).Error; err != nil {
		return false, fmt.Errorf("loading org budget: %w", err)
	}

	var spent int64
	if budget > 0 {
		var err error
		if spent, err = OrgCreditsSpent(db, orgId); err != nil {
			return false, err
		}
	}

	hasReached := OrgBudgetReached(spent, budget)
	if err := redisClient.Set(ctx, OrgSpendingLimitRedisKey(orgId), hasReached, OrgSpendingLimitCacheTTL).Err(); err != nil {
		return false, fmt.Errorf("caching spending limit: %w", err)
	}
	return hasReached, nil
}
