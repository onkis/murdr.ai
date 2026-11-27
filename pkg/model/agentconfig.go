package model

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"tiga-bot/pkg/tigaredis"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const OpenHandsTokenPrefix = "tgp_live_"

// DefaultCreditWindowTimezone is the IANA zone used to compute calendar-day
// and calendar-week boundaries for agent credit usage windows (reset at
// midnight daily, Sunday midnight weekly). Threaded through
// creditsSpentRollup as a *time.Location parameter (rather than hardcoding
// time.Now() calls inline) so a later per-org/per-agent timezone can be
// plugged in without touching the windowing logic itself.
const DefaultCreditWindowTimezone = "America/New_York"

// creditWindowLocation resolves DefaultCreditWindowTimezone, falling back to
// UTC if the timezone database entry can't be loaded (e.g. a minimal
// container image without tzdata).
func creditWindowLocation() *time.Location {
	loc, err := time.LoadLocation(DefaultCreditWindowTimezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Container lifecycle status for AgentConfig.Status.
//
// NOTFOUND is the zero value so a freshly-inserted row defaults to
// "row exists, no live sandbox" — it's set both at creation (before a
// sandbox is provisioned) and whenever a live status refresh finds
// no sandbox behind the agent. The DELETING / TERMINATED / DEACTIVATED
// values mirror the sandbox's teardown and termination states; ERRORED is now
// reserved for a hard sandbox failure. See MapSandboxStatus in
// pkg/agentruntime/provision.go for the mapping.
const (
	OH_AGENT_STATUS_NOTFOUND    = 0
	OH_AGENT_STATUS_STARTING    = 1
	OH_AGENT_STATUS_RUNNING     = 2
	OH_AGENT_STATUS_ERRORED     = 3
	OH_AGENT_STATUS_DELETING    = 4
	OH_AGENT_STATUS_TERMINATED  = 5
	OH_AGENT_STATUS_DEACTIVATED = 6
)

type AgentConfig struct {
	ID     uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId  uuid.UUID `gorm:"type:uuid;" json:"org_id"`
	UserId uuid.UUID `gorm:"type:uuid;" json:"user_id"`

	Name         string                   `gorm:"type:varchar(255);" json:"name" validate:"required"`
	Status       int                      `gorm:"type:integer;default:0;" json:"status"`
	Settings     AgentSettings            `gorm:"type:jsonb;default:'{}'" json:"settings"`
	CreditLimits AgentCreditLimitSettings `gorm:"type:jsonb;default:'{}'" json:"agent_credit_limits"`

	// HasApiKey mirrors whether Settings.APIKey is set, for API responses
	// only — Settings.APIKey itself is blanked before a config ever reaches
	// JSON (see redactAgent in pkg/handlers/openhands.go), so this is the
	// only way a client can tell a BYOK agent from one on the Tiga proxy.
	// gorm:"-" keeps it out of the jsonb column; callers must set it
	// explicitly (redactAgent does), it is never populated by a plain query.
	HasApiKey bool `gorm:"-" json:"has_api_key"`

	// RoleName / RoleDescription describe this agent's specialty inside a
	// working group (e.g. "Researcher"). Spec B–D surface them to the
	// group's lead so it knows whom to delegate to. Set only by agent
	// admins via SetAgentRole.
	RoleName        string `gorm:"type:varchar(60);default:''" json:"role_name"`
	RoleDescription string `gorm:"type:text;default:''" json:"role_description"`

	// WorkingGroup is the agent's group membership, for API responses only
	// (GetOpenHandsAgent fills it). gorm:"-" — never stored on this row.
	WorkingGroup *AgentWorkingGroupSummary `gorm:"-" json:"working_group"`

	// SetupStage and SetupError describe a new agent's sandbox setup, for API
	// responses only (the handlers fill them from agentruntime.SandboxSetupStatus).
	// SetupStage is the current step while the sandbox is being created;
	// SetupError is why that failed. gorm:"-": never stored on this row.
	SetupStage string `gorm:"-" json:"setup_stage"`
	SetupError string `gorm:"-" json:"setup_error"`

	CreatedAt time.Time      `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime" json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at"`

	// Proxy auth: when Settings.APIKey is empty (non-BYOK), the per-agent bearer
	// token injected into the container is derived from agent_id + ProxyTokenNonce
	// HMAC'd with LLM_PROXY_TOKEN_SECRET. Lives on the config (not in settings
	// JSONB) so it can have json:"-" without breaking persistence — settings uses
	// json.Marshal for its Value() which would otherwise strip the nonce. Rotate
	// this (clear to null) to invalidate all outstanding tokens for this agent.
	ProxyTokenNonce []byte `gorm:"type:bytea" json:"-"`

	// True once the claude CLI has been invoked at least once with
	// `--session-id <ID>` in the current sandbox — meaning subsequent
	// messages should use `--resume <ID>` and ship only the new user
	// message (Claude already has the system prompt + full transcript on
	// disk under ~/.claude/projects/...). Flipped back to false by the
	// runOneMessage detect-and-retry path when claude reports "No
	// conversation found" (typically after sandbox recycle wipes
	// ~/.claude). Top-level column rather than inside Settings JSONB
	// because it's operational state, not user-set configuration.
	ClaudeSessionStarted bool `gorm:"default:false" json:"claude_session_started"`

	// AgentContext slugs (type=skill) currently written to this sandbox at
	// /root/.claude/skills/<slug>/. Keyed by slug, not id, so a slug is
	// still locatable/removable after its AgentContext row is gone. Mutate
	// only via AddLoadedSkillSlug / RemoveLoadedSkillSlug — never load, edit
	// in Go, and Save() the row — to avoid racing concurrent syncs.
	LoadedSkillSlugs AgentSkillSlugSet `gorm:"type:text[];default:'{}'" json:"loaded_skill_slugs"`
}

// AgentSkillSlugSet backs LoadedSkillSlugs as a native Postgres text[].
// Slugs are already constrained to [a-z0-9-]+ (agentContextSlugPattern), so
// the literal encoding below skips quoting/escaping.
type AgentSkillSlugSet []string

func (s AgentSkillSlugSet) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "{}", nil
	}
	return "{" + strings.Join(s, ",") + "}", nil
}

func (s *AgentSkillSlugSet) Scan(value interface{}) error {
	if value == nil {
		*s = nil
		return nil
	}
	var raw string
	switch v := value.(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		return fmt.Errorf("unsupported type %T for AgentSkillSlugSet", value)
	}
	raw = strings.TrimSuffix(strings.TrimPrefix(raw, "{"), "}")
	if raw == "" {
		*s = AgentSkillSlugSet{}
		return nil
	}
	*s = AgentSkillSlugSet(strings.Split(raw, ","))
	return nil
}

// AddLoadedSkillSlug is a direct SQL UPDATE (not read-modify-write) so
// concurrent syncs for the same agent can't clobber each other.
func AddLoadedSkillSlug(db *gorm.DB, agentConfigId uuid.UUID, slug string) error {
	return db.Exec(`
		UPDATE agent_configs
		SET loaded_skill_slugs = array_append(
			array_remove(COALESCE(loaded_skill_slugs, '{}'), ?),
			?
		)
		WHERE id = ?
	`, slug, slug, agentConfigId).Error
}

// RemoveLoadedSkillSlug is the inverse of AddLoadedSkillSlug.
func RemoveLoadedSkillSlug(db *gorm.DB, agentConfigId uuid.UUID, slug string) error {
	return db.Exec(`
		UPDATE agent_configs
		SET loaded_skill_slugs = array_remove(COALESCE(loaded_skill_slugs, '{}'), ?)
		WHERE id = ?
	`, slug, agentConfigId).Error
}

type AgentSettings struct {
	Model    string `json:"model"`     // e.g. "anthropic/claude-sonnet-4-5-20250929"
	APIKey   string `json:"api_key"`   // LLM provider API key
	BaseURL  string `json:"base_url"`  // Optional custom LLM endpoint
	MaxIters int    `json:"max_iters"` // Max agent iterations (default 50)
	WorkDir  string `json:"work_dir"`  // Default working directory

	// Which agent runner runs inside the sandbox when a message is
	// submitted: "opencode" (also the meaning of "") or "pi". A thread keeps
	// the runner it started with; see pkg/agentruntime/harness.go.
	Runner string `json:"runner,omitempty"`

	// Sandbox identity. Populated by ProvisionSandbox at agent
	// creation; users do not set this directly.
	SandboxName string `json:"sandbox_name,omitempty"`

	// Image used when creating the sandbox. Empty falls back to
	// the default opencode image in pkg/agentruntime.
	ContainerImage string `json:"container_image,omitempty"`

	// Deprecated: no longer used. The sandbox image is pre-baked; tiga-bot
	// runs no bootstrap step.
	BootstrapCommand string `json:"bootstrap_command,omitempty"`

	// Memory in MB. Currently unused by provisioning, which hardcodes a
	// default. CPU and tmpfs sizing follow from the sandbox memory.
	MemoryMB int64 `json:"memory_mb"`

	// Identifier of the api_keys row issued for this agent's Tiga API
	// access. Provisioned lazily in runStartAsync on first session start
	// and reused for the lifetime of the agent. Empty until then.
	TigaApiKeyId string `json:"tiga_api_key_id,omitempty"`

	Skills []AgentSkill `json:"skills"`

	// Subagents holds the explicit choice of the user for each opencode
	// subagent, keyed by subagent name. A missing key means the agent uses the
	// default of the subagent registry in pkg/agentruntime. Recording only the
	// explicit choices lets a new subagent ship with its own default and
	// without a migration.
	Subagents map[string]bool `json:"subagents,omitempty"`

	// Secrets holds the credentials the user gives this agent, such as API
	// keys. Each value is encrypted (see AgentSecret). Only the dedicated
	// secrets endpoints write this field, and redactAgent removes it from
	// every agent response.
	Secrets []AgentSecret `json:"secrets,omitempty"`
}

type AgentCreditLimitSettings struct {
	SessionLimit int `json:"session_limit"`

	DailyLimit int `json:"daily_limit"`
	// DailyLimitEnabled decides whether DailyLimit's own number is enforced;
	// when false, DailyLimit is still stored (so re-enabling it in the UI
	// restores the last configured cap) but DefaultAgentDailyCreditLimit
	// applies instead — daily always has an effective ceiling, unlike
	// weekly/absolute, which are simply unenforced when disabled.
	DailyLimitEnabled bool `json:"daily_limit_enabled"`

	WeeklyLimit        int  `json:"weekly_limit"`
	WeeklyLimitEnabled bool `json:"weekly_limit_enabled"`

	AbsoluteLimit        int  `json:"absolute_limit"`
	AbsoluteLimitEnabled bool `json:"absolute_limit_enabled"`

	// IsCreditLimitLockedByAdmin, when true, means only an agent admin may
	// change this agent's credit limits — the owner's own edit paths
	// (EditAgentModal, OpenHandsAgentPage's Customize tab) are blocked
	// server-side. Defaults to false: existing agents stay owner-editable
	// until an admin explicitly locks them. Only an agent admin can ever set
	// this to true or back to false — see UpdateOpenHandsAgent.
	IsCreditLimitLockedByAdmin bool `json:"is_credit_limit_locked_by_admin"`
}

// DefaultAgentDailyCreditLimit is applied when an agent has no DailyLimit
// configured (zero value). Unlike WeeklyLimit/AbsoluteLimit, an unset daily
// limit is not treated as unlimited — every agent gets a sane daily ceiling.
const DefaultAgentDailyCreditLimit = 35000

// AgentSpendingLimitStatus reports which of the agent's daily/weekly/absolute
// credit limits, if any, have been exceeded. More than one can be true at once
// (e.g. hitting the absolute limit on the same check that trips the daily one).
type AgentSpendingLimitStatus struct {
	IsDailyLimitExceeded    bool `json:"is_daily_limit_exceeded"`
	IsWeeklyLimitExceeded   bool `json:"is_weekly_limit_exceeded"`
	IsAbsoluteLimitExceeded bool `json:"is_absolute_limit_exceeded"`
}

// Reached is true if any of the individual limits were exceeded.
func (s AgentSpendingLimitStatus) Reached() bool {
	return s.IsDailyLimitExceeded || s.IsWeeklyLimitExceeded || s.IsAbsoluteLimitExceeded
}

// HasAgentReachedSpendingLimit checks this agent's credit spend against its
// daily, weekly, and absolute (all-time) limits. The returned bool is true if
// ANY of them has been reached, meaning the caller should stop letting this
// agent spend; the returned AgentSpendingLimitStatus says which one(s).
func (ac AgentConfig) HasAgentReachedSpendingLimit(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
) (bool, AgentSpendingLimitStatus, error) {
	var status AgentSpendingLimitStatus

	/* 💂 Validation(s) */
	if ctx == nil {
		return false, status, errors.New("ctx is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if db == nil {
		return false, status, errors.New("db is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if redisClient == nil {
		return false, status, errors.New("redisClient is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if ac.OrgId == uuid.Nil {
		return false, status, errors.New("agent orgId is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if ac.ID == uuid.Nil {
		return false, status, errors.New("agent id is nil | util.go#hasAgentReachedSpendingLimit")
	}

	// Fast path: if we recently cached that this agent has plenty of headroom
	// left (see the cache write below), trust it and skip the credits rollup
	// entirely instead of hitting Postgres on every check. Any cache-lookup
	// failure (redis down, corrupt value, etc.) is swallowed — we just fall
	// through and compute the real answer from Postgres.
	if cachedVal, cacheErr := redisClient.Get(ctx, tigaredis.AgentIsUnderLimit(ac.ID)).Result(); cacheErr == nil {
		if underLimit, parseErr := strconv.ParseBool(cachedVal); parseErr == nil && underLimit {
			return false, status, nil
		}
	}

	// Only bother summing weekly/absolute if a limit is actually enabled for
	// them. Absolute has no start date, so skipping it when unused avoids an
	// all-time table scan on every check.
	includeWeekly := ac.CreditLimits.WeeklyLimitEnabled && ac.CreditLimits.WeeklyLimit > 0
	includeAbsolute := false /* WE ARE GOING TO IGNORE THIS FOR NOW */
	// includeAbsolute := ac.CreditLimits.AbsoluteLimitEnabled && ac.CreditLimits.AbsoluteLimit > 0

	// One DB round trip gets us credits spent in each window we need.
	spent, err := ac.creditsSpentRollup(db, creditWindowLocation(), includeWeekly, includeAbsolute, false)
	if err != nil {
		return false, status, fmt.Errorf("summing agent spend: %w", err)
	}

	// Daily limit: unlike weekly/absolute, disabled does NOT mean unlimited —
	// it falls back to a default cap so every agent always has a daily
	// ceiling. DailyLimit itself is preserved either way so re-enabling it
	// restores the configured number instead of resetting to the default.
	dailyLimit := ac.CreditLimits.DailyLimit
	if !ac.CreditLimits.DailyLimitEnabled || dailyLimit == 0 {
		dailyLimit = DefaultAgentDailyCreditLimit
	}
	status.IsDailyLimitExceeded = spent.Daily >= int64(dailyLimit)

	// Weekly limit: disabled (or unset) means the org doesn't want it
	// enforced, so skip the check.
	if includeWeekly {
		status.IsWeeklyLimitExceeded = spent.Weekly >= int64(ac.CreditLimits.WeeklyLimit)
	}

	// Absolute limit: disabled (or unset) means the org doesn't want it
	// enforced, so skip the check.
	if includeAbsolute {
		status.IsAbsoluteLimitExceeded = spent.Absolute >= int64(ac.CreditLimits.AbsoluteLimit)
	}

	// Cache a flag when the agent has plenty of headroom left (>10,000 credits
	// under both its daily and weekly limits) — best effort; a write failure
	// shouldn't fail the spend check itself.
	const spendingLimitCacheBuffer = 10_000
	dailyRemaining := int64(dailyLimit) - spent.Daily
	weeklyOK := true
	if includeWeekly {
		weeklyOK = int64(ac.CreditLimits.WeeklyLimit)-spent.Weekly > spendingLimitCacheBuffer
	}
	if dailyRemaining > spendingLimitCacheBuffer && weeklyOK {
		redisClient.Set(ctx, tigaredis.AgentIsUnderLimit(ac.ID), true, 25*time.Second)
	}

	return status.Reached(), status, nil
}

func HasAgentReachedSpendingLimitByAgentId(
	ctx context.Context,
	db *gorm.DB,
	redisClient *redis.Client,
	agentId uuid.UUID,
	orgId uuid.UUID,
) (bool, AgentSpendingLimitStatus, error) {
	/* 💂 Validation(s) */
	if ctx == nil {
		return false, AgentSpendingLimitStatus{}, errors.New("ctx is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if db == nil {
		return false, AgentSpendingLimitStatus{}, errors.New("db is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if redisClient == nil {
		return false, AgentSpendingLimitStatus{}, errors.New("redisClient is nil | util.go#hasAgentReachedSpendingLimit")
	}
	if orgId == uuid.Nil {
		return false, AgentSpendingLimitStatus{}, errors.New("orgId is nil | util.go#hasAgentReachedSpendingLimit")
	}

	/*
	 * No agentId, no agent spend
	 */
	if agentId == uuid.Nil {
		return false, AgentSpendingLimitStatus{}, nil
	}

	/* 📝 Get Agent Config */
	ac := AgentConfig{}
	err := db.
		Where("id = ?", agentId).
		Where("org_id = ?", orgId).
		First(&ac).Error
	if err != nil {
		return false, AgentSpendingLimitStatus{}, err
	}

	return ac.HasAgentReachedSpendingLimit(ctx, db, redisClient)
}

// CreditsSpentDailyAndWeekly returns credits_used summed over the current
// calendar day and calendar week (see creditsSpentRollup) for this agent, for
// surfacing usage-metrics (spent/limit/percentage) to the caller — unlike
// HasAgentReachedSpendingLimit, which only reports whether a limit was
// crossed, this exposes the raw totals.
func (ac AgentConfig) CreditsSpentDailyAndWeekly(db *gorm.DB) (daily int64, weekly int64, err error) {
	rollup, err := ac.creditsSpentRollup(db, creditWindowLocation(), true, false, false)
	if err != nil {
		return 0, 0, fmt.Errorf("summing agent spend: %w", err)
	}
	return rollup.Daily, rollup.Weekly, nil
}

// CreditsSpentBreakdown returns this agent's credits_used summed over the
// current calendar day, calendar week, and all time, together with the same
// three numbers broken out per feature (ApiUse.Feature) in ByFeature — e.g.
// for surfacing "what did this agent spend credits on" in a usage dashboard.
func (ac AgentConfig) CreditsSpentBreakdown(db *gorm.DB) (AgentSpendRollup, error) {
	rollup, err := ac.creditsSpentRollup(db, creditWindowLocation(), true, true, true)
	if err != nil {
		return rollup, fmt.Errorf("summing agent spend: %w", err)
	}
	return rollup, nil
}

// AgentFeatureCredit is one feature's credits_used within a single window
// (daily, weekly, or absolute) — see AgentSpendRollup.ByFeatureDaily/Weekly/Absolute.
type AgentFeatureCredit struct {
	Feature string `json:"feature"`
	Credits int64  `json:"credits"`
}

// featureSpendRow is the raw per-feature scan target for creditsSpentRollup's
// by-feature query — one row per feature with all three windows, which then
// gets split into AgentSpendRollup's three per-window slices.
type featureSpendRow struct {
	Feature  string `gorm:"column:feature"`
	Daily    int64  `gorm:"column:daily"`
	Weekly   int64  `gorm:"column:weekly"`
	Absolute int64  `gorm:"column:absolute"`
}

// AgentSpendRollup holds credits_used summed over up to three windows for one
// agent. Weekly/Absolute are left as zero when their query wasn't included.
// The ByFeature* slices are left nil unless requested, and — when populated —
// list only the features with nonzero spend in that specific window, sorted
// by that window's credits descending (biggest spenders first). A feature
// can appear in ByFeatureAbsolute but not ByFeatureDaily if it wasn't used
// today.
type AgentSpendRollup struct {
	Daily    int64 `json:"daily" gorm:"column:daily"`
	Weekly   int64 `json:"weekly" gorm:"column:weekly"`
	Absolute int64 `json:"absolute" gorm:"column:absolute"`

	ByFeatureDaily    []AgentFeatureCredit `json:"by_feature_daily,omitempty" gorm:"-"`
	ByFeatureWeekly   []AgentFeatureCredit `json:"by_feature_weekly,omitempty" gorm:"-"`
	ByFeatureAbsolute []AgentFeatureCredit `json:"by_feature_absolute,omitempty" gorm:"-"`
}

// creditsSpentRollup sums api_uses.credits_used for this agent in one query,
// then optionally runs a second query to break that same sum out per
// feature. Daily and weekly are calendar-based windows in loc, not rolling
// windows: daily resets at midnight, weekly resets Sunday midnight. Each of
// weekly/absolute/by-feature is only queried (and therefore only costs
// anything) when its include flag is true — HasAgentReachedSpendingLimit
// runs this on a hot path and doesn't need the feature breakdown.
func (ac AgentConfig) creditsSpentRollup(
	db *gorm.DB,
	loc *time.Location,
	includeWeekly bool,
	includeAbsolute bool,
	includeByFeature bool,
) (AgentSpendRollup, error) {
	dailySince, weeklySince := creditWindowStarts(time.Now(), loc)
	since := dailySince
	if includeWeekly {
		since = weeklySince
	}

	rollup, err := creditsSpentWindows(db, loc, "agent_id", ac.ID, ac.OrgId, includeWeekly, includeAbsolute)
	if err != nil {
		return rollup, err
	}

	if includeByFeature {
		byFeatureSQL := "feature, " +
			"COALESCE(SUM(credits_used) FILTER (WHERE created_at > ?), 0) AS daily, " +
			"COALESCE(SUM(credits_used) FILTER (WHERE created_at > ?), 0) AS weekly, " +
			"COALESCE(SUM(credits_used), 0) AS absolute"

		byFeatureQuery := db.
			Table(API_USE_TABLE).
			Select(byFeatureSQL, dailySince, weeklySince).
			Where("agent_id = ?", ac.ID).
			Where("org_id = ?", ac.OrgId).
			Group("feature")

		if !includeAbsolute {
			byFeatureQuery = byFeatureQuery.Where("created_at > ?", since)
		}

		var perFeature []featureSpendRow
		err = byFeatureQuery.Scan(&perFeature).Error
		if err != nil {
			return rollup, err
		}

		rollup.ByFeatureDaily = featureCreditsForWindow(perFeature, func(r featureSpendRow) int64 { return r.Daily })
		rollup.ByFeatureWeekly = featureCreditsForWindow(perFeature, func(r featureSpendRow) int64 { return r.Weekly })
		rollup.ByFeatureAbsolute = featureCreditsForWindow(perFeature, func(r featureSpendRow) int64 { return r.Absolute })
	}

	return rollup, err
}

// creditWindowStarts returns the start of the current calendar day and the
// current calendar week (Sunday midnight) in loc.
func creditWindowStarts(now time.Time, loc *time.Location) (dailySince, weeklySince time.Time) {
	nowInLoc := now.In(loc)
	dailySince = time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), 0, 0, 0, 0, loc)
	// time.Weekday: Sunday == 0, so subtracting today's weekday from
	// midnight-today always lands on the most recent Sunday midnight.
	weeklySince = dailySince.AddDate(0, 0, -int(dailySince.Weekday()))
	return dailySince, weeklySince
}

// CreditWindowResets returns when the current daily and weekly credit
// windows end (next midnight, next Sunday midnight) in the credit timezone.
func CreditWindowResets(now time.Time) (dailyReset, weeklyReset time.Time) {
	dailySince, weeklySince := creditWindowStarts(now, creditWindowLocation())
	return dailySince.AddDate(0, 0, 1), weeklySince.AddDate(0, 0, 7)
}

// creditsSpentWindows sums api_uses.credits_used for one agent or one user
// (column is "agent_id" or "user_id") in a single query: today, and
// optionally this week and all time. Shared by the agent and user limit
// checks so both use the same calendar windows.
func creditsSpentWindows(
	db *gorm.DB,
	loc *time.Location,
	column string,
	id uuid.UUID,
	orgId uuid.UUID,
	includeWeekly bool,
	includeAbsolute bool,
) (AgentSpendRollup, error) {
	if column != "agent_id" && column != "user_id" {
		panic("creditsSpentWindows: unsupported column " + column)
	}

	dailySince, weeklySince := creditWindowStarts(time.Now(), loc)

	selectSQL := "COALESCE(SUM(credits_used) FILTER (WHERE created_at > ?), 0) AS daily"
	args := []interface{}{dailySince}

	if includeWeekly {
		selectSQL += ", COALESCE(SUM(credits_used) FILTER (WHERE created_at > ?), 0) AS weekly"
		args = append(args, weeklySince)
	}
	if includeAbsolute {
		selectSQL += ", COALESCE(SUM(credits_used), 0) AS absolute"
	}

	// If we don't need all-time totals, skip old rows instead of scanning
	// the whole history.
	since := dailySince
	if includeWeekly {
		since = weeklySince
	}

	var rollup AgentSpendRollup
	query := db.
		Table(API_USE_TABLE).
		Select(selectSQL, args...).
		Where(column+" = ?", id).
		Where("org_id = ?", orgId)

	if !includeAbsolute {
		query = query.Where("created_at > ?", since)
	}

	err := query.Scan(&rollup).Error
	return rollup, err
}

// featureCreditsForWindow projects perFeature down to one window (via
// windowCredits), drops features with zero spend in that window, and sorts
// the rest by credits descending.
func featureCreditsForWindow(perFeature []featureSpendRow, windowCredits func(featureSpendRow) int64) []AgentFeatureCredit {
	credits := make([]AgentFeatureCredit, 0, len(perFeature))
	for _, row := range perFeature {
		if c := windowCredits(row); c > 0 {
			credits = append(credits, AgentFeatureCredit{Feature: row.Feature, Credits: c})
		}
	}
	sort.Slice(credits, func(i, j int) bool { return credits[i].Credits > credits[j].Credits })
	return credits
}

// OrgAgentCreditsSpentToday sums credits_used across every agent in the org
// for "today", and returns that single number.
//
// A few things worth understanding if you're new to this file:
//   - This looks at the api_uses table (aliased as API_USE_TABLE), which has
//     one row per billable API call. Each row records how many credits_used
//     it cost, which org_id/agent_id it belongs to, and when it happened
//     (created_at).
//   - "credits_used across every agent" means we filter to rows where
//     agent_id IS NOT NULL — i.e. spend that was actually caused by running
//     an agent, as opposed to other org spend that shares this same
//     table but has no agent attached.
//   - "Today" is a calendar day (midnight to midnight), not a rolling
//     24-hour window. creditWindowLocation() gives us the timezone the org
//     uses to decide when "midnight" happens, and dailySince is the
//     timestamp for the most recent midnight in that timezone. We then only
//     sum rows created after that timestamp.
//   - COALESCE(SUM(...), 0) is a SQL safety net: SUM() on zero rows returns
//     NULL, not 0, which would fail to scan into an int64. COALESCE swaps
//     that NULL for a plain 0 so the query always returns a usable number.
//
// This powers the "Credit Spend Today" stat card on the admin fleet console
// (see AdminAgentsSpendSummary in pkg/handlers/openhands.go).
func OrgAgentCreditsSpentToday(db *gorm.DB, orgId uuid.UUID) (int64, error) {
	loc := creditWindowLocation()
	now := time.Now().In(loc)
	dailySince := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	var total int64
	err := db.
		Table(API_USE_TABLE).
		Select("COALESCE(SUM(credits_used), 0) AS total").
		Where("org_id = ?", orgId).
		Where("agent_id IS NOT NULL").
		Where("created_at > ?", dailySince).
		Scan(&total).Error
	return total, err
}

// OrgAgentLifetimeCreditsSpent is almost identical to
// OrgAgentCreditsSpentToday above, except it has no created_at filter at
// all — so instead of "today's spend" it adds up every credit an agent in
// this org has ever spent, since the very first one. That's why we call it
// "lifetime": there's no time window to reset.
//
// Everything else works the same way: we're summing credits_used from
// api_uses, scoped to this org, and only counting rows caused by an agent
// (agent_id IS NOT NULL) rather than other org spend.
//
// This powers the "Total Agent Spend" stat card on the admin fleet console.
func OrgAgentLifetimeCreditsSpent(db *gorm.DB, orgId uuid.UUID) (int64, error) {
	var total int64
	err := db.
		Table(API_USE_TABLE).
		Select("COALESCE(SUM(credits_used), 0) AS total").
		Where("org_id = ?", orgId).
		Where("agent_id IS NOT NULL").
		Scan(&total).Error
	return total, err
}

// AgentCreditsSpentTodayByAgentId returns today's credits_used, summed per
// agent, for the given agent ids — meant to be called with just the ids on
// the current page of a list endpoint (e.g. ListOpenHandsAgents), not every
// agent in the org. One grouped query regardless of how many ids are passed,
// so listing a page of agents doesn't cost one credits query per agent.
// Agents with no spend today are simply absent from the returned map — treat
// a missing key as 0, not an error.
func AgentCreditsSpentTodayByAgentId(
	db *gorm.DB,
	orgId uuid.UUID,
	agentIds []uuid.UUID,
) (map[uuid.UUID]int64, error) {
	/* 💂 Validation(s) */
	if db == nil {
		return nil, errors.New("db is nil | agentconfig.go#AgentCreditsSpentTodayByAgentId")
	}
	if orgId == uuid.Nil {
		return nil, errors.New("orgId is nil | agentconfig.go#AgentCreditsSpentTodayByAgentId")
	}
	if agentIds == nil {
		return map[uuid.UUID]int64{}, nil
	}

	out := make(map[uuid.UUID]int64, len(agentIds))
	if len(agentIds) == 0 {
		return out, nil
	}

	loc := creditWindowLocation()
	now := time.Now().In(loc)
	dailySince := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	var rows []struct {
		AgentId uuid.UUID `gorm:"column:agent_id"`
		Credits int64     `gorm:"column:credits"`
	}
	// Raw rather than the query builder: it's a single fixed shape (group by
	// agent_id, sum credits_used, filtered to this org/these ids/today), so
	// there's nothing gained from building it clause-by-clause.
	err := db.Raw(`
		SELECT agent_id, COALESCE(SUM(credits_used), 0) AS credits
		FROM `+API_USE_TABLE+`
		WHERE org_id = ?
			AND agent_id IN ?
			AND created_at > ?
		GROUP BY agent_id
	`, orgId, agentIds, dailySince).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, r := range rows {
		out[r.AgentId] = r.Credits
	}

	return out, nil
}

// GetAgentIdsFromBulkActionFilter resolves a bulk-action request into a
// concrete list of agent ids to act on — either the explicit agentIds the
// caller sent, or (when selectAll is true) every agent matching the same
// scope + search the list view would show, minus excludedAgentIds. Mirrors
// GetPeopleIdsFromBulkActionFilter's ids/excluded_ids/select_all shape, but
// simpler: agent_configs isn't a per-org dynamic table and has no
// list-membership concept, so there's no Filter/list_id to apply — just the
// same owner-scoping and search_term ILIKE that ListOpenHandsAgents uses.
func GetAgentIdsFromBulkActionFilter(
	db *gorm.DB,
	orgId uuid.UUID,
	userId uuid.UUID,
	agentIds []uuid.UUID,
	excludedAgentIds []uuid.UUID,
	searchTerm string,
	selectAll bool,
	isAgentAdmin bool,
	// filterUserId/status mirror the list view's ?user_id=/?status= filters
	// (see ListOpenHandsAgents) — when set, select_all only resolves to
	// agents matching them, so "select all" targets what's actually on
	// screen instead of every org agent matching just the search term.
	// filterUserId uuid.Nil means no owner filter is applied.
	filterUserId uuid.UUID,
	status *int,
) ([]uuid.UUID, error) {
	/* 💂 Validation(s) */
	if orgId == uuid.Nil {
		return nil, errors.New("orgId is nil")
	}

	// Not in "select all" mode and no explicit ids given — nothing to do.
	// Matches GetPeopleIdsFromBulkActionFilter: return empty rather than error.
	if !selectAll && len(agentIds) == 0 {
		return []uuid.UUID{}, nil
	}

	if !selectAll {
		return agentIds, nil
	}

	q := db.
		Table("agent_configs").
		Where("agent_configs.org_id = ?", orgId).
		Where("agent_configs.deleted_at IS NULL")

	if !isAgentAdmin {
		q = q.Where("agent_configs.user_id = ?", userId)
	}

	if filterUserId != uuid.Nil {
		q = q.Where("agent_configs.user_id = ?", filterUserId)
	}

	if status != nil {
		q = q.Where("agent_configs.status = ?", *status)
	}

	if search := strings.TrimSpace(searchTerm); search != "" {
		like := "%" + search + "%"
		q = q.
			Joins("LEFT JOIN users ON users.id = agent_configs.user_id").
			Where("agent_configs.name ILIKE ? OR users.name ILIKE ? OR agent_configs.settings->>'model' ILIKE ?", like, like, like)
	}

	if len(excludedAgentIds) > 0 {
		q = q.Where("agent_configs.id NOT IN ?", excludedAgentIds)
	}

	var ids []uuid.UUID
	if err := q.Pluck("agent_configs.id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

type AgentSkill struct {
	// Slug is the stable identifier used to install/remove the plugin in the
	// sandbox (it names the ~/.claude/skills/<slug> directory) and to address
	// the plugin in the API. System plugins have fixed slugs from the Go
	// catalog; user-uploaded plugins use their generated uuid as the slug.
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Publisher   string `json:"publisher"`
	// SourceUrl is the S3 object key of the plugin's zip, fetched server-side on
	// install: skills/<slug>.zip for system plugins, user-skills/<uuid>.zip for
	// user-uploaded plugins.
	SourceUrl string `json:"source_url"`
	IsEnabled bool   `json:"is_enabled"`
}

// ProviderFromModel maps an opencode "provider/model" id to a proxy provider key.
func (a AgentSettings) ProviderFromModel() string {
	switch {
	case strings.HasPrefix(a.Model, "anthropic/"):
		return "anthropic"
	case strings.HasPrefix(a.Model, "openai/"):
		return "openai"
	case strings.HasPrefix(a.Model, "xai/"):
		return "xai"
	}
	return ""
}

// TigaAPIKey returns the key value of the api_keys row named by
// TigaApiKeyId. db must already be scoped to the owning org
// (Where("org_id = ?", orgId)); this helper only adds the id filter, so an
// unscoped db would return a key belonging to any organization.
func (a AgentSettings) TigaAPIKey(db *gorm.DB) (string, error) {
	if a.TigaApiKeyId == "" {
		return "", errors.New("no TigaAPIKey Set")
	}
	id, err := uuid.Parse(a.TigaApiKeyId)
	if err != nil {
		return "", errors.New("TigaAPIKey not set correctly")
	}
	apiKey := ApiKey{}
	err = db.
		Where("id = ?", id).
		First(&apiKey).Error
	if err != nil {
		return "", err
	}
	return apiKey.Key, nil
}

// BeforeCreate - Set ID => UUID, default credit limits
func (c *AgentConfig) BeforeCreate(tx *gorm.DB) (err error) {
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	// Only on create, so a later explicit reset to 0 sticks.
	if c.CreditLimits.DailyLimit == 0 {
		c.CreditLimits.DailyLimit = DefaultAgentDailyCreditLimit
	}
	c.CreditLimits.DailyLimitEnabled = true
	// Mirrors the old implicit "a nonzero limit is an enforced one" convention,
	// for any caller that sets Weekly/AbsoluteLimit directly instead of going
	// through SetCreditLimitsModal's explicit *Enabled toggles (e.g. scripts,
	// tests, or a future createOpenHandsAgentForUser caller).
	if c.CreditLimits.WeeklyLimit > 0 {
		c.CreditLimits.WeeklyLimitEnabled = true
	}
	if c.CreditLimits.AbsoluteLimit > 0 {
		c.CreditLimits.AbsoluteLimitEnabled = true
	}
	return c.Validate()
}

// BeforeSave mints a proxy token nonce when the agent is in proxy mode
// (APIKey == ""). Idempotent — once a nonce exists, we keep it until an
// admin clears it.
func (c *AgentConfig) BeforeSave(tx *gorm.DB) (err error) {
	if c.Settings.APIKey == "" && len(c.ProxyTokenNonce) == 0 {
		nonce := make([]byte, 8)
		if _, rerr := rand.Read(nonce); rerr != nil {
			return fmt.Errorf("mint proxy nonce: %w", rerr)
		}
		c.ProxyTokenNonce = nonce
	}
	return c.Validate()
}

func (c *AgentConfig) AfterSave(tx *gorm.DB) (err error) {
	return c.Validate()
}

func (c AgentConfig) Validate() error {
	v := validator.New()
	return v.Struct(c)
}

// DeriveToken produces the opaque bearer token for this agent.
// Format: tgp_live_<b64url(agent_id[16] || nonce)>.<b64url(hmac_sha256(secret, payload)[:16])>
func (c *AgentConfig) DeriveToken(secret []byte) string {
	payload := make([]byte, 0, 16+len(c.ProxyTokenNonce))
	payload = append(payload, c.ID[:]...)
	payload = append(payload, c.ProxyTokenNonce...)

	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	sig := mac.Sum(nil)[:16]

	enc := base64.RawURLEncoding
	return OpenHandsTokenPrefix + enc.EncodeToString(payload) + "." + enc.EncodeToString(sig)
}

// Value Marshal
func (s AgentSettings) Value() (driver.Value, error) {
	return json.Marshal(s)
}

// Scan Unmarshal
func (s *AgentSettings) Scan(value interface{}) error {
	b, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(b, &s)
}

// Value Marshal
func (l AgentCreditLimitSettings) Value() (driver.Value, error) {
	return json.Marshal(l)
}

// Scan Unmarshal
func (l *AgentCreditLimitSettings) Scan(value interface{}) error {
	b, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(b, &l)
}

type OpenHandsJob struct {
	AgentConfigId uuid.UUID `json:"agent_config_id"`
	Task          string    `json:"task"`
}
