package model

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	WorkingGroupRoleLead       = "lead"
	WorkingGroupRoleSpecialist = "specialist"

	AgentRoleNameMaxLen        = 60
	AgentRoleDescriptionMaxLen = 1000
	WorkingGroupNameMaxLen     = 120
)

// Index names the model translates duplicate-key errors from. Pre-checks in
// each transaction catch the normal case; these are the race-safe backstop.
const (
	workingGroupOrgNameIndex  = "idx_agent_working_groups_org_name"
	workingGroupMemberAgentIx = "idx_agent_working_group_members_agent"
	workingGroupOneLeadIndex  = "agent_working_group_members_one_lead"
)

var (
	ErrWorkingGroupNotFound       = errors.New("working group not found")
	ErrWorkingGroupMemberNotFound = errors.New("working group member not found")
	ErrWorkingGroupAgentNotFound  = errors.New("agent not found")
	ErrWorkingGroupNameInvalid    = errors.New("working group name must be 1-120 characters")
	ErrWorkingGroupNameTaken      = errors.New("a working group with this name already exists")
	ErrAgentAlreadyInWorkingGroup = errors.New("agent is already in a working group")
	ErrWorkingGroupHasLead        = errors.New("working group already has a lead")
	ErrInvalidWorkingGroupRole    = errors.New("role must be lead or specialist")
	ErrAgentRoleTooLong           = errors.New("role name must be at most 60 characters and description at most 1000")
)

// AgentWorkingGroup is an org-scoped team of Tiga agents: one lead that
// delegates and N specialists it delegates to (Specs B–D add the runtime).
type AgentWorkingGroup struct {
	ID              uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId           uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_agent_working_groups_org_name,priority:1" json:"org_id"`
	Name            string    `gorm:"type:text;uniqueIndex:idx_agent_working_groups_org_name,priority:2" json:"name"`
	Description     string    `gorm:"type:text" json:"description"`
	CreatedByUserId uuid.UUID `gorm:"type:uuid" json:"created_by_user_id"`
	CreatedAt       time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func (g *AgentWorkingGroup) BeforeCreate(tx *gorm.DB) error {
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	return nil
}

// AgentWorkingGroupMember places one agent in one group. AgentConfigId is
// unique (one group per agent) and a partial unique index in migrate.go
// allows at most one lead per group. IsActive is the admin's on/off switch:
// an inactive member stays listed but takes no part in the group.
type AgentWorkingGroupMember struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId         uuid.UUID `gorm:"type:uuid;index" json:"org_id"`
	GroupId       uuid.UUID `gorm:"type:uuid;index" json:"group_id"`
	AgentConfigId uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_agent_working_group_members_agent" json:"agent_config_id"`
	Role          string    `gorm:"type:text" json:"role"`
	IsActive      bool      `gorm:"default:false" json:"is_active"`
	CreatedAt     time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt     time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func (m *AgentWorkingGroupMember) BeforeCreate(tx *gorm.DB) error {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	return nil
}

// WorkingGroupMemberView is one membership joined to its (non-deleted) agent.
type WorkingGroupMemberView struct {
	ID              uuid.UUID `json:"id"`
	GroupId         uuid.UUID `json:"group_id"`
	AgentConfigId   uuid.UUID `json:"agent_config_id"`
	AgentName       string    `json:"agent_name"`
	AgentStatus     int       `json:"agent_status"`
	RoleName        string    `json:"role_name"`
	RoleDescription string    `json:"role_description"`
	Role            string    `json:"role"`
	IsActive        bool      `json:"is_active"`
}

// WorkingGroupView is a group plus its members, lead first.
type WorkingGroupView struct {
	AgentWorkingGroup
	Members []WorkingGroupMemberView `json:"members"`
}

// AgentWorkingGroupSummary is the read-only group line shown on an agent's page.
type AgentWorkingGroupSummary struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	MemberRole string    `json:"member_role"`
	IsActive   bool      `json:"is_active"`
}

// AgentGroupMembership is what Specs B–D need at run time: the agent's
// group, its own membership, and the group's active members.
type AgentGroupMembership struct {
	Group         AgentWorkingGroup
	Member        AgentWorkingGroupMember
	ActiveMembers []WorkingGroupMemberView
}

func isValidWorkingGroupRole(role string) bool {
	return role == WorkingGroupRoleLead || role == WorkingGroupRoleSpecialist
}

// isUniqueViolation reports whether err is a Postgres duplicate-key error on
// the named index. GORM's TranslateError isn't enabled in this app, so match
// the SQLSTATE in the driver's message.
func isUniqueViolation(err error, index string) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "SQLSTATE 23505") && strings.Contains(s, index)
}

func normalizeWorkingGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > WorkingGroupNameMaxLen {
		return "", ErrWorkingGroupNameInvalid
	}
	return name, nil
}

// memberViews loads members of groupIds joined to their live agents, lead
// first then by agent name. activeOnly limits the result to IsActive rows.
func memberViews(db *gorm.DB, groupIds []uuid.UUID, activeOnly bool) ([]WorkingGroupMemberView, error) {
	out := []WorkingGroupMemberView{}
	if len(groupIds) == 0 {
		return out, nil
	}
	q := db.Table("agent_working_group_members AS m").
		Select(`m.id, m.group_id, m.agent_config_id, a.name AS agent_name, a.status AS agent_status,
			a.role_name, a.role_description, m.role, m.is_active`).
		Joins("JOIN agent_configs AS a ON a.id = m.agent_config_id AND a.deleted_at IS NULL").
		Where("m.group_id IN ?", groupIds)
	if activeOnly {
		q = q.Where("m.is_active = true")
	}
	err := q.Order("CASE WHEN m.role = 'lead' THEN 0 ELSE 1 END, a.name ASC").Scan(&out).Error
	return out, err
}

// ListWorkingGroups returns every group in orgId (by name) with its members.
func ListWorkingGroups(db *gorm.DB, orgId uuid.UUID) ([]WorkingGroupView, error) {
	var groups []AgentWorkingGroup
	if err := db.Where("org_id = ?", orgId).Order("name ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(groups))
	for i := range groups {
		ids[i] = groups[i].ID
	}
	members, err := memberViews(db, ids, false)
	if err != nil {
		return nil, err
	}
	byGroup := map[uuid.UUID][]WorkingGroupMemberView{}
	for _, m := range members {
		byGroup[m.GroupId] = append(byGroup[m.GroupId], m)
	}
	out := make([]WorkingGroupView, len(groups))
	for i, g := range groups {
		ms := byGroup[g.ID]
		if ms == nil {
			ms = []WorkingGroupMemberView{}
		}
		out[i] = WorkingGroupView{AgentWorkingGroup: g, Members: ms}
	}
	return out, nil
}

// GetWorkingGroupView returns one group in orgId with its members.
func GetWorkingGroupView(db *gorm.DB, orgId, groupId uuid.UUID) (*WorkingGroupView, error) {
	var g AgentWorkingGroup
	if err := db.Where("id = ? AND org_id = ?", groupId, orgId).First(&g).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWorkingGroupNotFound
		}
		return nil, err
	}
	members, err := memberViews(db, []uuid.UUID{g.ID}, false)
	if err != nil {
		return nil, err
	}
	return &WorkingGroupView{AgentWorkingGroup: g, Members: members}, nil
}

func CreateWorkingGroup(db *gorm.DB, orgId, userId uuid.UUID, name, description string) (*AgentWorkingGroup, error) {
	name, err := normalizeWorkingGroupName(name)
	if err != nil {
		return nil, err
	}
	g := AgentWorkingGroup{OrgId: orgId, Name: name, Description: strings.TrimSpace(description), CreatedByUserId: userId}
	if err := db.Create(&g).Error; err != nil {
		if isUniqueViolation(err, workingGroupOrgNameIndex) {
			return nil, ErrWorkingGroupNameTaken
		}
		return nil, err
	}
	return &g, nil
}

func UpdateWorkingGroup(db *gorm.DB, orgId, groupId uuid.UUID, name, description string) (*AgentWorkingGroup, error) {
	name, err := normalizeWorkingGroupName(name)
	if err != nil {
		return nil, err
	}
	var g AgentWorkingGroup
	if err := db.Where("id = ? AND org_id = ?", groupId, orgId).First(&g).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWorkingGroupNotFound
		}
		return nil, err
	}
	err = db.Model(&g).Updates(map[string]any{"name": name, "description": strings.TrimSpace(description)}).Error
	if isUniqueViolation(err, workingGroupOrgNameIndex) {
		return nil, ErrWorkingGroupNameTaken
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// DeleteWorkingGroup removes the group and all its memberships; agents are untouched.
func DeleteWorkingGroup(db *gorm.DB, orgId, groupId uuid.UUID) error {
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND org_id = ?", groupId, orgId).Delete(&AgentWorkingGroup{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrWorkingGroupNotFound
		}
		if err := tx.Where("group_id = ?", groupId).Delete(&AgentWorkingGroupMember{}).Error; err != nil {
			return err
		}
		return tx.Where("group_id = ?", groupId).Delete(&AgentGroupBoardPost{}).Error
	})
}

// lockWorkingGroup row-locks the group so concurrent membership changes on
// it (e.g. two "make lead" clicks) serialize behind each other's checks.
func lockWorkingGroup(tx *gorm.DB, orgId, groupId uuid.UUID) error {
	var g AgentWorkingGroup
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND org_id = ?", groupId, orgId).First(&g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrWorkingGroupNotFound
	}
	return err
}

// purgeOrphanedMembers drops memberships whose agent is soft-deleted — left
// behind when an add races the agent delete cascade. Listings already hide
// them, so without this an invisible lead would block every new lead with
// ErrWorkingGroupHasLead (and the partial unique index). Call with the
// group locked.
func purgeOrphanedMembers(tx *gorm.DB, groupId uuid.UUID) error {
	return tx.Exec(`DELETE FROM agent_working_group_members m
		USING agent_configs a
		WHERE m.group_id = ? AND a.id = m.agent_config_id AND a.deleted_at IS NOT NULL`, groupId).Error
}

func groupHasOtherLead(tx *gorm.DB, groupId, exceptMemberId uuid.UUID) (bool, error) {
	var n int64
	err := tx.Model(&AgentWorkingGroupMember{}).
		Where("group_id = ? AND role = ? AND id <> ?", groupId, WorkingGroupRoleLead, exceptMemberId).
		Count(&n).Error
	return n > 0, err
}

func translateMemberWriteErr(err error) error {
	switch {
	case isUniqueViolation(err, workingGroupMemberAgentIx):
		return ErrAgentAlreadyInWorkingGroup
	case isUniqueViolation(err, workingGroupOneLeadIndex):
		return ErrWorkingGroupHasLead
	}
	return err
}

func AddWorkingGroupMember(db *gorm.DB, orgId, groupId, agentId uuid.UUID, role string) (*AgentWorkingGroupMember, error) {
	if !isValidWorkingGroupRole(role) {
		return nil, ErrInvalidWorkingGroupRole
	}
	m := AgentWorkingGroupMember{OrgId: orgId, GroupId: groupId, AgentConfigId: agentId, Role: role}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockWorkingGroup(tx, orgId, groupId); err != nil {
			return err
		}
		if err := purgeOrphanedMembers(tx, groupId); err != nil {
			return err
		}
		var agentCount int64
		if err := tx.Model(&AgentConfig{}).Where("id = ? AND org_id = ?", agentId, orgId).Count(&agentCount).Error; err != nil {
			return err
		}
		if agentCount == 0 {
			return ErrWorkingGroupAgentNotFound
		}
		var existing int64
		if err := tx.Model(&AgentWorkingGroupMember{}).Where("agent_config_id = ?", agentId).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrAgentAlreadyInWorkingGroup
		}
		if role == WorkingGroupRoleLead {
			hasLead, err := groupHasOtherLead(tx, groupId, uuid.Nil)
			if err != nil {
				return err
			}
			if hasLead {
				return ErrWorkingGroupHasLead
			}
		}
		return translateMemberWriteErr(tx.Create(&m).Error)
	})
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// UpdateWorkingGroupMember changes a member's role and/or IsActive. A nil
// pointer leaves that field as is.
func UpdateWorkingGroupMember(db *gorm.DB, orgId, groupId, memberId uuid.UUID, role *string, isActive *bool) (*AgentWorkingGroupMember, error) {
	if role != nil && !isValidWorkingGroupRole(*role) {
		return nil, ErrInvalidWorkingGroupRole
	}
	var m AgentWorkingGroupMember
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockWorkingGroup(tx, orgId, groupId); err != nil {
			return err
		}
		if err := purgeOrphanedMembers(tx, groupId); err != nil {
			return err
		}
		if err := tx.Where("id = ? AND group_id = ? AND org_id = ?", memberId, groupId, orgId).First(&m).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWorkingGroupMemberNotFound
			}
			return err
		}
		updates := map[string]any{}
		if role != nil && *role != m.Role {
			if *role == WorkingGroupRoleLead {
				hasLead, err := groupHasOtherLead(tx, groupId, m.ID)
				if err != nil {
					return err
				}
				if hasLead {
					return ErrWorkingGroupHasLead
				}
			}
			updates["role"] = *role
		}
		if isActive != nil {
			updates["is_active"] = *isActive
		}
		if len(updates) == 0 {
			return nil
		}
		return translateMemberWriteErr(tx.Model(&m).Updates(updates).Error)
	})
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func RemoveWorkingGroupMember(db *gorm.DB, orgId, groupId, memberId uuid.UUID) error {
	res := db.Where("id = ? AND group_id = ? AND org_id = ?", memberId, groupId, orgId).Delete(&AgentWorkingGroupMember{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWorkingGroupMemberNotFound
	}
	return nil
}

// DeleteWorkingGroupMembershipForAgent drops the agent's membership, if any.
// Called from the agent delete cascade.
func DeleteWorkingGroupMembershipForAgent(db *gorm.DB, agentId uuid.UUID) error {
	return db.Where("agent_config_id = ?", agentId).Delete(&AgentWorkingGroupMember{}).Error
}

// GetWorkingGroupForAgent returns the agent's group, its membership and the
// group's active members, or gorm.ErrRecordNotFound when it has no group.
func GetWorkingGroupForAgent(db *gorm.DB, agentId uuid.UUID) (*AgentGroupMembership, error) {
	out := AgentGroupMembership{}
	if err := db.Where("agent_config_id = ?", agentId).First(&out.Member).Error; err != nil {
		return nil, err
	}
	if err := db.Where("id = ?", out.Member.GroupId).First(&out.Group).Error; err != nil {
		return nil, err
	}
	active, err := memberViews(db, []uuid.UUID{out.Group.ID}, true)
	if err != nil {
		return nil, err
	}
	out.ActiveMembers = active
	return &out, nil
}

// GetWorkingGroupSummaryForAgent returns nil, nil when the agent has no group.
func GetWorkingGroupSummaryForAgent(db *gorm.DB, agentId uuid.UUID) (*AgentWorkingGroupSummary, error) {
	var rows []AgentWorkingGroupSummary
	err := db.Table("agent_working_group_members AS m").
		Select("g.id, g.name, m.role AS member_role, m.is_active").
		Joins("JOIN agent_working_groups AS g ON g.id = m.group_id").
		Where("m.agent_config_id = ?", agentId).
		Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// SetAgentRole trims and stores the agent's role name and description.
func SetAgentRole(db *gorm.DB, orgId, agentId uuid.UUID, roleName, roleDescription string) error {
	roleName = strings.TrimSpace(roleName)
	roleDescription = strings.TrimSpace(roleDescription)
	if utf8.RuneCountInString(roleName) > AgentRoleNameMaxLen || utf8.RuneCountInString(roleDescription) > AgentRoleDescriptionMaxLen {
		return ErrAgentRoleTooLong
	}
	// Table, not Model(&AgentConfig{}): AgentConfig's BeforeSave/AfterSave
	// validate the (empty) model and would mint a proxy nonce on it.
	res := db.Table("agent_configs").
		Where("id = ? AND org_id = ? AND deleted_at IS NULL", agentId, orgId).
		Updates(map[string]any{"role_name": roleName, "role_description": roleDescription, "updated_at": time.Now()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWorkingGroupAgentNotFound
	}
	return nil
}
