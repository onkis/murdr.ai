package model

import (
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// agentOwnerCacheTTL bounds how long a spend row can keep going to an agent's
// previous owner after an ownership change made by another process. Changes
// made in this process call InvalidateAgentOwnerCache and take effect at once.
const agentOwnerCacheTTL = 10 * time.Minute

type agentOwnerEntry struct {
	ownerId   uuid.UUID
	expiresAt time.Time
}

// agentOwnerKey scopes a cached owner to one org, so a usage row whose org
// doesn't own the agent can never pick up a cached owner from another org.
type agentOwnerKey struct {
	orgId   uuid.UUID
	agentId uuid.UUID
}

var (
	agentOwnerCacheMu sync.Mutex
	agentOwnerCache   = map[agentOwnerKey]agentOwnerEntry{}
)

// AgentOwnerId returns agent_configs.user_id for agentId within orgId,
// including soft-deleted agents so their late spend is still attributed. The
// org filter keeps a usage row from being stamped with another tenant's user
// when its org and agent don't match. It is cached in-process because
// ApiUse.BeforeCreate calls it on every agent spend row and has no Redis
// client. An agent not found in orgId returns uuid.Nil and no error.
func AgentOwnerId(db *gorm.DB, orgId, agentId uuid.UUID) (uuid.UUID, error) {
	if db == nil {
		return uuid.Nil, errors.New("db is nil | agentowner.go#AgentOwnerId")
	}
	if orgId == uuid.Nil || agentId == uuid.Nil {
		return uuid.Nil, nil
	}

	key := agentOwnerKey{orgId: orgId, agentId: agentId}
	now := time.Now()
	agentOwnerCacheMu.Lock()
	entry, ok := agentOwnerCache[key]
	agentOwnerCacheMu.Unlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.ownerId, nil
	}

	var owners []uuid.UUID
	err := db.Unscoped().
		Table("agent_configs").
		Where("id = ? AND org_id = ?", agentId, orgId).
		Limit(1).
		Pluck("user_id", &owners).Error
	if err != nil {
		return uuid.Nil, err
	}
	if len(owners) == 0 {
		return uuid.Nil, nil
	}

	agentOwnerCacheMu.Lock()
	agentOwnerCache[key] = agentOwnerEntry{ownerId: owners[0], expiresAt: now.Add(agentOwnerCacheTTL)}
	agentOwnerCacheMu.Unlock()

	return owners[0], nil
}

// InvalidateAgentOwnerCache drops cached owners of orgId's agents, e.g. after
// an agent changes hands, so the next spend row is attributed to the new owner.
func InvalidateAgentOwnerCache(orgId uuid.UUID, agentIds ...uuid.UUID) {
	agentOwnerCacheMu.Lock()
	defer agentOwnerCacheMu.Unlock()
	for _, id := range agentIds {
		delete(agentOwnerCache, agentOwnerKey{orgId: orgId, agentId: id})
	}
}
