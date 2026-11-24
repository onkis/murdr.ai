package model

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"tiga-bot/pkg/tigaredis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// LiveRoleCacheTTL bounds how long a cached role can outlive a change that
// skipped ClearLiveRoleCache (e.g. a manual DB edit).
const LiveRoleCacheTTL = 60 * time.Second

// FindLiveRole returns the user's undeleted role in the org, cached in Redis
// for LiveRoleCacheTTL. found is false when the user has no live role
// (disabled or removed); that answer is never cached, so reactivation takes
// effect at once.
func FindLiveRole(ctx context.Context, db *gorm.DB, redisClient *redis.Client, userId, orgId uuid.UUID) (role Role, found bool, err error) {
	key := tigaredis.LiveRole(orgId, userId)
	if redisClient != nil {
		if cached, getErr := redisClient.Get(ctx, key).Result(); getErr == nil {
			if json.Unmarshal([]byte(cached), &role) == nil {
				return role, true, nil
			}
		}
	}

	findErr := db.WithContext(ctx).Where("user_id = ? AND org_id = ?", userId, orgId).First(&role).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		return Role{}, false, nil
	} else if findErr != nil {
		return Role{}, false, findErr
	}

	if redisClient != nil {
		if encoded, encErr := json.Marshal(role); encErr == nil {
			redisClient.Set(ctx, key, encoded, LiveRoleCacheTTL)
		}
	}
	return role, true, nil
}

// ClearLiveRoleCache drops the cached role so the next request re-reads it.
// Call it after any change to a role's is_admin, permissions or deleted_at.
func ClearLiveRoleCache(ctx context.Context, redisClient *redis.Client, orgId, userId uuid.UUID) {
	if ctx == nil || redisClient == nil {
		return
	}
	redisClient.Del(ctx, tigaredis.LiveRole(orgId, userId))
}

// CountLiveAdmins counts the org's admins whose role is not deleted.
func CountLiveAdmins(db *gorm.DB, orgId uuid.UUID) (int64, error) {
	var count int64
	err := db.Model(&Role{}).Where("org_id = ? AND is_admin = ?", orgId, true).Count(&count).Error
	return count, err
}
