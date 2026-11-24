package model

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"tiga-bot/pkg/tigaredis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// UserCreditLimitSettings is a user's per-org credit ceiling, stored on
// Role.CreditLimits. Like AgentCreditLimitSettings, a limit's number is kept
// even when disabled so re-enabling it restores the last configured cap.
// Unlike agents there is no default daily cap: nothing enforced means the
// user is unlimited.
type UserCreditLimitSettings struct {
	DailyLimit         int  `json:"daily_limit"`
	DailyLimitEnabled  bool `json:"daily_limit_enabled"`
	WeeklyLimit        int  `json:"weekly_limit"`
	WeeklyLimitEnabled bool `json:"weekly_limit_enabled"`
}

// DailyEnforced is true when the daily limit is on and has a positive cap.
func (s UserCreditLimitSettings) DailyEnforced() bool {
	return s.DailyLimitEnabled && s.DailyLimit > 0
}

// WeeklyEnforced is true when the weekly limit is on and has a positive cap.
func (s UserCreditLimitSettings) WeeklyEnforced() bool {
	return s.WeeklyLimitEnabled && s.WeeklyLimit > 0
}

// IsUnlimited is true when neither window is enforced.
func (s UserCreditLimitSettings) IsUnlimited() bool {
	return !s.DailyEnforced() && !s.WeeklyEnforced()
}

func (s *UserCreditLimitSettings) Scan(value interface{}) error {
	*s = UserCreditLimitSettings{}
	switch v := value.(type) {
	case nil:
		return nil
	case []byte:
		if len(v) == 0 {
			return nil
		}
		return json.Unmarshal(v, s)
	case string:
		if v == "" {
			return nil
		}
		return json.Unmarshal([]byte(v), s)
	default:
		return fmt.Errorf("unsupported type %T for UserCreditLimitSettings", value)
	}
}

func (s UserCreditLimitSettings) Value() (driver.Value, error) {
	return json.Marshal(s)
}

// LoadUserCreditLimits returns the credit limits on the user's live role in
// orgId. A missing or soft-deleted role reads as unlimited rather than an
// error, so a spend check never fails just because the role is gone.
func LoadUserCreditLimits(db *gorm.DB, userId, orgId uuid.UUID) (UserCreditLimitSettings, error) {
	if db == nil {
		return UserCreditLimitSettings{}, errors.New("db is nil | usercreditlimit.go#LoadUserCreditLimits")
	}

	role := Role{}
	err := db.
		Select("credit_limits").
		Where("user_id = ? AND org_id = ?", userId, orgId).
		First(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return UserCreditLimitSettings{}, nil
	} else if err != nil {
		return UserCreditLimitSettings{}, err
	}

	return role.CreditLimits, nil
}

// UserSpendingLimitStatus reports which of a user's limits are exceeded.
type UserSpendingLimitStatus struct {
	IsDailyLimitExceeded  bool `json:"is_daily_limit_exceeded"`
	IsWeeklyLimitExceeded bool `json:"is_weekly_limit_exceeded"`
}

// Reached is true if any limit is exceeded.
func (s UserSpendingLimitStatus) Reached() bool {
	return s.IsDailyLimitExceeded || s.IsWeeklyLimitExceeded
}

// userUnderLimitCacheTTL matches the agent fast path (AgentIsUnderLimit).
const userUnderLimitCacheTTL = 25 * time.Second

// userLimitCacheBuffer is the headroom a window needs before "under limit" is
// cached. Agents use a flat 10k; user limits can be small, so scale it.
func userLimitCacheBuffer(limit int) int64 {
	buffer := int64(limit) / 10
	if buffer < 100 {
		buffer = 100
	}
	return buffer
}

// HasUserReachedSpendingLimit checks the user's spend in orgId (direct spend
// plus spend of agents they own, both stamped into api_uses.user_id) against
// the limits on their role. An unlimited user costs one role lookup and no
// spend query.
func HasUserReachedSpendingLimit(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
	userId uuid.UUID,
	orgId uuid.UUID,
) (bool, UserSpendingLimitStatus, error) {
	var status UserSpendingLimitStatus

	/* 💂 Validation(s) */
	if ctx == nil {
		return false, status, errors.New("ctx is nil | usercreditlimit.go#HasUserReachedSpendingLimit")
	}
	if db == nil {
		return false, status, errors.New("db is nil | usercreditlimit.go#HasUserReachedSpendingLimit")
	}
	if redisClient == nil {
		return false, status, errors.New("redisClient is nil | usercreditlimit.go#HasUserReachedSpendingLimit")
	}
	if userId == uuid.Nil || orgId == uuid.Nil {
		return false, status, nil
	}

	limits, err := LoadUserCreditLimits(db, userId, orgId)
	if err != nil {
		return false, status, fmt.Errorf("loading user credit limits: %w", err)
	}
	if limits.IsUnlimited() {
		return false, status, nil
	}

	// Fast path, as for agents: a recent check found plenty of headroom.
	cacheKey := tigaredis.UserIsUnderLimit(orgId, userId)
	if cachedVal, cacheErr := redisClient.Get(ctx, cacheKey).Result(); cacheErr == nil {
		if underLimit, parseErr := strconv.ParseBool(cachedVal); parseErr == nil && underLimit {
			return false, status, nil
		}
	}

	spent, err := creditsSpentWindows(db, creditWindowLocation(), "user_id", userId, orgId, limits.WeeklyEnforced(), false)
	if err != nil {
		return false, status, fmt.Errorf("summing user spend: %w", err)
	}

	headroomOK := true
	if limits.DailyEnforced() {
		status.IsDailyLimitExceeded = spent.Daily >= int64(limits.DailyLimit)
		headroomOK = headroomOK && int64(limits.DailyLimit)-spent.Daily > userLimitCacheBuffer(limits.DailyLimit)
	}
	if limits.WeeklyEnforced() {
		status.IsWeeklyLimitExceeded = spent.Weekly >= int64(limits.WeeklyLimit)
		headroomOK = headroomOK && int64(limits.WeeklyLimit)-spent.Weekly > userLimitCacheBuffer(limits.WeeklyLimit)
	}

	// Best effort; a failed write must not fail the spend check.
	if headroomOK {
		redisClient.Set(ctx, cacheKey, true, userUnderLimitCacheTTL)
	}

	return status.Reached(), status, nil
}

// ClearUserUnderLimitCache drops the cached "under limit" flag so a changed
// limit applies to the very next check.
func ClearUserUnderLimitCache(ctx context.Context, redisClient *redis.Client, orgId, userId uuid.UUID) {
	if ctx == nil || redisClient == nil {
		return
	}
	redisClient.Del(ctx, tigaredis.UserIsUnderLimit(orgId, userId))
}

// UserCreditsSpentWindows is one user's spend in the current day and week.
type UserCreditsSpentWindows struct {
	UserId uuid.UUID `gorm:"column:user_id"`
	Daily  int64     `gorm:"column:daily"`
	Weekly int64     `gorm:"column:weekly"`
}

// UserCreditsSpentByOrg returns every user's spend in orgId for the current
// day and week, in one grouped query. Users with no spend are absent.
func UserCreditsSpentByOrg(db *gorm.DB, orgId uuid.UUID) (map[uuid.UUID]UserCreditsSpentWindows, error) {
	if db == nil {
		return nil, errors.New("db is nil | usercreditlimit.go#UserCreditsSpentByOrg")
	}

	dailySince, weeklySince := creditWindowStarts(time.Now(), creditWindowLocation())

	var rows []UserCreditsSpentWindows
	err := db.
		Table(API_USE_TABLE).
		Select("user_id, "+
			"COALESCE(SUM(credits_used) FILTER (WHERE created_at > ?), 0) AS daily, "+
			"COALESCE(SUM(credits_used), 0) AS weekly", dailySince).
		Where("org_id = ?", orgId).
		Where("user_id IS NOT NULL").
		Where("created_at > ?", weeklySince).
		Group("user_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	spent := make(map[uuid.UUID]UserCreditsSpentWindows, len(rows))
	for _, row := range rows {
		spent[row.UserId] = row
	}
	return spent, nil
}
