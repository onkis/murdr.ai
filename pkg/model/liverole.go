package model

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"tiga-bot/pkg/cache"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// LiveRoleCacheTTL bounds how long a cached role can outlive a change that
// skipped ClearLiveRoleCache (e.g. a manual DB edit).
const LiveRoleCacheTTL = 60 * time.Second

// FindLiveRole returns the user's undeleted role in the org, cached
// for LiveRoleCacheTTL. found is false when the user has no live role
// (disabled or removed); that answer is never cached, so reactivation takes
// effect at once.
func FindLiveRole(ctx context.Context, db *gorm.DB, userId, orgId uuid.UUID) (role Role, found bool, err error) {
	key := cache.LiveRole(orgId, userId)
	if cached, ok := cache.Get(key); ok {
		if json.Unmarshal([]byte(cached), &role) == nil {
			return role, true, nil
		}
	}

	findErr := db.WithContext(ctx).Where("user_id = ? AND org_id = ?", userId, orgId).First(&role).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		return Role{}, false, nil
	} else if findErr != nil {
		return Role{}, false, findErr
	}

	if encoded, encErr := json.Marshal(role); encErr == nil {
		cache.Set(key, string(encoded), LiveRoleCacheTTL)
	}
	return role, true, nil
}

// ClearLiveRoleCache drops the cached role so the next request re-reads it.
// Call it after any change to a role's is_admin, permissions or deleted_at.
func ClearLiveRoleCache(orgId, userId uuid.UUID) {
	cache.Del(cache.LiveRole(orgId, userId))
}

// CountLiveAdmins counts the org's admins whose role is not deleted.
func CountLiveAdmins(db *gorm.DB, orgId uuid.UUID) (int64, error) {
	var count int64
	err := db.Model(&Role{}).Where("org_id = ? AND is_admin = ?", orgId, true).Count(&count).Error
	return count, err
}
