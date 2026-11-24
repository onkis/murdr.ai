package model

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	BoardKindUpdate   = "update"
	BoardKindDecision = "decision"
	BoardKindClaim    = "claim"
	BoardKindWarning  = "warning"

	BoardPostBodyMaxLen  = 2000
	BoardPageDefault     = 20
	BoardPageMax         = 50
	BoardDigestPinnedMax = 10
	BoardDigestRecentMax = 20
)

var (
	ErrInvalidBoardPostKind = errors.New("kind must be update, decision, claim or warning")
	ErrBoardPostBodyInvalid = errors.New("body must be 1-2000 characters")
	ErrBoardPostNotFound    = errors.New("board post not found")
)

// AgentGroupBoardPost is one entry on a working group's board — an agent's
// update or a human's note. Exactly one of AuthorAgentId / AuthorUserId is
// set. Posts are never edited; admins soft-delete them.
type AgentGroupBoardPost struct {
	ID             uuid.UUID      `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId          uuid.UUID      `gorm:"type:uuid;index" json:"org_id"`
	GroupId        uuid.UUID      `gorm:"type:uuid;index:idx_agent_group_board_posts_group_created,priority:1" json:"group_id"`
	AuthorAgentId  *uuid.UUID     `gorm:"type:uuid" json:"author_agent_id"`
	AuthorUserId   *uuid.UUID     `gorm:"type:uuid" json:"author_user_id"`
	Kind           string         `gorm:"type:text" json:"kind"`
	Body           string         `gorm:"type:text" json:"body"`
	PinnedAt       *time.Time     `json:"pinned_at"`
	PinnedByUserId *uuid.UUID     `gorm:"type:uuid" json:"pinned_by_user_id"`
	CreatedAt      time.Time      `gorm:"autoCreateTime;index:idx_agent_group_board_posts_group_created,priority:2,sort:desc" json:"created_at"`
	DeletedAt      gorm.DeletedAt `gorm:"index" json:"-"`
}

func (p *AgentGroupBoardPost) BeforeCreate(tx *gorm.DB) error {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	return nil
}

// BoardAuthor names who wrote a post; build it with AgentAuthor or UserAuthor.
type BoardAuthor struct {
	AgentId *uuid.UUID
	UserId  *uuid.UUID
}

func AgentAuthor(id uuid.UUID) BoardAuthor { return BoardAuthor{AgentId: &id} }
func UserAuthor(id uuid.UUID) BoardAuthor  { return BoardAuthor{UserId: &id} }

// BoardPostView is a post with its author's display name and role.
type BoardPostView struct {
	ID             uuid.UUID  `json:"id"`
	GroupId        uuid.UUID  `json:"group_id"`
	Kind           string     `json:"kind"`
	Body           string     `json:"body"`
	PinnedAt       *time.Time `json:"pinned_at"`
	CreatedAt      time.Time  `json:"created_at"`
	AuthorKind     string     `json:"author_kind"`
	AuthorName     string     `json:"author_name"`
	AuthorRoleName string     `json:"author_role_name"`
	AuthorAgentId  *uuid.UUID `json:"author_agent_id"`
	AuthorUserId   *uuid.UUID `json:"author_user_id"`
}

type ListBoardPostsOpts struct {
	// BeforeId is a keyset cursor: only posts older than this one.
	BeforeId      *uuid.UUID
	Limit         int
	Query         string
	PinnedOnly    bool
	ExcludePinned bool
}

// BoardDigestData is what an active member's AGENTS.md board section shows.
type BoardDigestData struct {
	GroupName     string
	MemberRole    string
	RoleName      string
	ActiveMembers []WorkingGroupMemberView
	Pinned        []BoardPostView
	Recent        []BoardPostView
}

func isValidBoardKind(kind string) bool {
	switch kind {
	case BoardKindUpdate, BoardKindDecision, BoardKindClaim, BoardKindWarning:
		return true
	}
	return false
}

// ClampBoardLimit applies the default page size and the 1-50 bounds.
func ClampBoardLimit(n int) int {
	if n <= 0 {
		return BoardPageDefault
	}
	if n > BoardPageMax {
		return BoardPageMax
	}
	return n
}

// boardPostViews selects live posts joined to their author. The agent join
// deliberately ignores deleted_at so a deleted agent's posts keep its name.
func boardPostViews(db *gorm.DB) *gorm.DB {
	return db.Table("agent_group_board_posts AS p").
		Select(`p.id, p.group_id, p.kind, p.body, p.pinned_at, p.created_at,
			p.author_agent_id, p.author_user_id,
			CASE WHEN p.author_agent_id IS NOT NULL THEN 'agent' ELSE 'user' END AS author_kind,
			COALESCE(a.name, u.name, '') AS author_name,
			COALESCE(a.role_name, '') AS author_role_name`).
		Joins("LEFT JOIN agent_configs AS a ON a.id = p.author_agent_id").
		Joins("LEFT JOIN users AS u ON u.id = p.author_user_id").
		Where("p.deleted_at IS NULL")
}

func getBoardPostView(db *gorm.DB, postId uuid.UUID) (*BoardPostView, error) {
	var rows []BoardPostView
	if err := boardPostViews(db).Where("p.id = ?", postId).Limit(1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrBoardPostNotFound
	}
	return &rows[0], nil
}

func CreateBoardPost(db *gorm.DB, orgId, groupId uuid.UUID, author BoardAuthor, kind, body string) (*BoardPostView, error) {
	if !isValidBoardKind(kind) {
		return nil, ErrInvalidBoardPostKind
	}
	body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(body); n == 0 || n > BoardPostBodyMaxLen {
		return nil, ErrBoardPostBodyInvalid
	}
	if (author.AgentId == nil) == (author.UserId == nil) {
		return nil, errors.New("board post needs exactly one author")
	}
	p := AgentGroupBoardPost{
		OrgId: orgId, GroupId: groupId,
		AuthorAgentId: author.AgentId, AuthorUserId: author.UserId,
		Kind: kind, Body: body,
	}
	if err := db.Create(&p).Error; err != nil {
		return nil, err
	}
	return getBoardPostView(db, p.ID)
}

// ListBoardPosts returns live posts in the group, newest first (pinned-only
// lists are ordered, and paged, by pin time). Ties break on id so keyset
// paging neither skips nor repeats posts.
func ListBoardPosts(db *gorm.DB, orgId, groupId uuid.UUID, opts ListBoardPostsOpts) ([]BoardPostView, error) {
	q := boardPostViews(db).Where("p.org_id = ? AND p.group_id = ?", orgId, groupId)
	if opts.PinnedOnly {
		q = q.Where("p.pinned_at IS NOT NULL")
	}
	if opts.ExcludePinned {
		q = q.Where("p.pinned_at IS NULL")
	}
	if s := strings.TrimSpace(opts.Query); s != "" {
		q = q.Where("p.body ILIKE ?", "%"+s+"%")
	}
	if opts.BeforeId != nil {
		// The cursor must key on the same column the list is ordered by.
		col := "created_at"
		if opts.PinnedOnly {
			col = "pinned_at"
		}
		q = q.Where(fmt.Sprintf(`(p.%[1]s, p.id) < (
			SELECT c.%[1]s, c.id FROM agent_group_board_posts AS c WHERE c.id = ? AND c.group_id = ?)`, col),
			*opts.BeforeId, groupId)
	}
	if opts.PinnedOnly {
		q = q.Order("p.pinned_at DESC").Order("p.id DESC")
	} else {
		q = q.Order("p.created_at DESC").Order("p.id DESC")
	}
	out := []BoardPostView{}
	err := q.Limit(ClampBoardLimit(opts.Limit)).Scan(&out).Error
	return out, err
}

func SetBoardPostPinned(db *gorm.DB, orgId, groupId, postId, userId uuid.UUID, pinned bool) (*BoardPostView, error) {
	updates := map[string]any{"pinned_at": nil, "pinned_by_user_id": nil}
	if pinned {
		updates = map[string]any{"pinned_at": time.Now(), "pinned_by_user_id": userId}
	}
	res := db.Model(&AgentGroupBoardPost{}).
		Where("id = ? AND org_id = ? AND group_id = ?", postId, orgId, groupId).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrBoardPostNotFound
	}
	return getBoardPostView(db, postId)
}

// DeleteBoardPost soft-deletes a post.
func DeleteBoardPost(db *gorm.DB, orgId, groupId, postId uuid.UUID) error {
	res := db.Where("id = ? AND org_id = ? AND group_id = ?", postId, orgId, groupId).Delete(&AgentGroupBoardPost{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrBoardPostNotFound
	}
	return nil
}

// UserOwnsGroupMemberAgent reports whether userId owns a live agent that is a
// member (active or not) of the group — the non-admin board access rule.
func UserOwnsGroupMemberAgent(db *gorm.DB, orgId, groupId, userId uuid.UUID) (bool, error) {
	var n int64
	err := db.Table("agent_working_group_members AS m").
		Joins("JOIN agent_configs AS a ON a.id = m.agent_config_id AND a.deleted_at IS NULL").
		Where("m.group_id = ? AND m.org_id = ? AND a.user_id = ?", groupId, orgId, userId).
		Count(&n).Error
	return n > 0, err
}

// LoadBoardDigestForAgent returns the board digest for an active member, or
// nil, nil when the agent has no group or its membership is off.
func LoadBoardDigestForAgent(db *gorm.DB, agentId uuid.UUID) (*BoardDigestData, error) {
	ms, err := GetWorkingGroupForAgent(db, agentId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !ms.Member.IsActive {
		return nil, nil
	}
	d := BoardDigestData{
		GroupName:     ms.Group.Name,
		MemberRole:    ms.Member.Role,
		ActiveMembers: ms.ActiveMembers,
	}
	for _, m := range ms.ActiveMembers {
		if m.AgentConfigId == agentId {
			d.RoleName = m.RoleName
		}
	}
	if d.Pinned, err = ListBoardPosts(db, ms.Group.OrgId, ms.Group.ID, ListBoardPostsOpts{PinnedOnly: true, Limit: BoardDigestPinnedMax}); err != nil {
		return nil, err
	}
	if d.Recent, err = ListBoardPosts(db, ms.Group.OrgId, ms.Group.ID, ListBoardPostsOpts{ExcludePinned: true, Limit: BoardDigestRecentMax}); err != nil {
		return nil, err
	}
	return &d, nil
}
