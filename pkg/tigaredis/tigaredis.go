package tigaredis

import (
	"github.com/google/uuid"
)

/**
 * Keys for redis
 */
// AgentIsUnderLimit returns the Redis key used to cache that an agent is
// comfortably under its daily/weekly credit limits.
func AgentIsUnderLimit(agentId uuid.UUID) string {
	return "agent-is-under-limit::" + agentId.String()
}

// UserIsUnderLimit returns the Redis key used to cache that a user is
// comfortably under their daily/weekly credit limits in an org.
func UserIsUnderLimit(orgId, userId uuid.UUID) string {
	return "user-is-under-limit::" + orgId.String() + "::" + userId.String()
}

// LiveRole returns the Redis key caching a user's live role in an org, which
// RequiresUser reads on every request.
func LiveRole(orgId, userId uuid.UUID) string {
	return "live-role::" + orgId.String() + "::" + userId.String()
}
