package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"tiga-bot/pkg/awsemail"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"log"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// getCurrentUserResponse is GET /api/current-user: the user plus their role
// in the session org.
type getCurrentUserResponse struct {
	model.User
	IsAdmin     bool              `json:"is_admin"`
	Permissions model.Permissions `json:"permissions"`
}

// GetCurrentUser handles GET /api/current-user
// Get current authenticated user details (requires user authentication)
func GetCurrentUser(ctx fiber.Ctx) error {
	userId := middleware.GetUserIdFromSessionAsUUID(ctx)
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	db := database.DB

	/* 📝 Get Role */
	role := model.Role{}
	rolesErr := db.
		Where("user_id = ?", userId).
		Where("org_id = ?", orgId).
		First(&role).Error
	if errors.Is(rolesErr, gorm.ErrRecordNotFound) {
		return ctx.Status(401).SendString("Not Authorized")
	} else if rolesErr != nil {
		return rolesErr
	}

	/* 📝 Get User */
	user := model.User{}
	findErr := db.
		Where("id = ?", userId).
		First(&user).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		return ctx.Status(404).SendString("user is not found")
	} else if findErr != nil {
		return findErr
	}

	return ctx.JSON(getCurrentUserResponse{
		User:        user,
		IsAdmin:     role.IsAdmin,
		Permissions: role.Permissions,
	})
}

type getUserResponse struct {
	Email       string            `json:"email"`
	Name        string            `json:"name"`
	Timezone    string            `json:"timezone"`
	RoleId      uuid.UUID         `json:"role_id"`
	IsAdmin     bool              `json:"is_admin"`
	Permissions model.Permissions `json:"permissions"`
}

// GetUser handles GET /api/user/:id
// Get specific user details (requires user authentication)
// Path params: id - User ID
func GetUser(c fiber.Ctx) error {
	paramUserId, parseIdErr := uuid.Parse(c.Params("id"))
	if parseIdErr != nil {
		return c.Status(400).SendString("userId is invalid")
	}

	userId := middleware.GetUserIdFromSessionAsUUID(c)
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	isAdmin, _ := c.Locals("is_admin").(bool)

	if paramUserId != userId && !isAdmin {
		return c.SendStatus(401)
	}

	db := database.DB
	var user model.User

	/* Get User's Role | Must Match OrgId */
	role := model.Role{}
	findRoleErr := db.
		Where("user_id = ?", paramUserId).
		Where("org_id = ?", orgId).
		First(&role).Error
	if errors.Is(findRoleErr, gorm.ErrRecordNotFound) {
		return c.Status(404).SendString("role not found")
	} else if findRoleErr != nil {
		return findRoleErr
	}

	findErr := db.
		Where("id = ?", role.UserId).
		First(&user).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		return c.Status(404).SendString("user is not found")
	} else if findErr != nil {
		return findErr
	}

	return c.JSON(getUserResponse{
		Email:       user.Email,
		Name:        user.Name,
		Timezone:    user.Timezone,
		RoleId:      role.ID,
		IsAdmin:     role.IsAdmin,
		Permissions: role.Permissions,
	})
}

type updateUserRequest struct {
	Name     *string `json:"name"`
	Timezone *string `json:"timezone"`
}

// UpdateUser handles PUT /api/user/:id
// Update a user's profile (requires user authentication). Users edit
// themselves; org admins may edit any member of their org. Only name and
// timezone are editable; other keys in the body are ignored.
// Request body: {name?, timezone?}
func UpdateUser(c fiber.Ctx) error {
	userId := middleware.GetUserIdFromSessionAsUUID(c)
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	isAdmin, _ := c.Locals("is_admin").(bool)

	paramUserIdUUID, parseErr := uuid.Parse(c.Params("id"))
	if parseErr != nil {
		return c.Status(400).SendString("userId is invalid")
	}

	if paramUserIdUUID != userId && !isAdmin {
		return c.SendStatus(401)
	}

	body := updateUserRequest{}
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return c.Status(400).SendString("invalid request body")
	}

	updates := map[string]any{}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if name == "" {
			return c.Status(400).SendString("name must not be empty")
		}
		updates["name"] = name
	}
	if body.Timezone != nil {
		timezone := strings.TrimSpace(*body.Timezone)
		if _, err := time.LoadLocation(timezone); timezone == "" || err != nil {
			return c.Status(400).SendString("timezone must be an IANA timezone")
		}
		updates["timezone"] = timezone
	}

	db := database.DB

	/*
	 * Find the user through their role in the session org, so an admin can
	 * only update members of their own org.
	 */
	role := model.Role{}
	findRoleErr := db.Model(&model.Role{}).Where("user_id = ? AND org_id = ? ", paramUserIdUUID, orgId).First(&role).Error
	if findRoleErr != nil && errors.Is(findRoleErr, gorm.ErrRecordNotFound) {
		return c.Status(404).SendString("role not found | handlers/user.go#UpdateUser")
	} else if findRoleErr != nil {
		return fmt.Errorf("error getting role | %w", findRoleErr)
	}

	if len(updates) == 0 {
		return c.SendStatus(200)
	}

	// Load the row so the User save hooks validate the real user, not an
	// empty struct.
	user := model.User{}
	findErr := db.Where("id = ?", role.UserId).First(&user).Error
	if findErr != nil && errors.Is(findErr, gorm.ErrRecordNotFound) {
		return c.Status(404).SendString("user not found | handlers/user.go#UpdateUser")
	} else if findErr != nil {
		return fmt.Errorf("error getting user | %w", findErr)
	}

	updateErr := db.Model(&user).Updates(updates).Error
	if updateErr != nil {
		return fmt.Errorf("error updating user | %w", updateErr)
	}

	// The session caches the signed-in user's own name.
	if name, ok := updates["name"]; ok && role.UserId == userId {
		session, err := middleware.GetSession(c)
		if err != nil {
			return err
		}
		session.Set("user_name", name)
		saveErr := session.Save()
		session.Release()
		if saveErr != nil {
			return saveErr
		}
	}

	return c.SendStatus(200)
}

type createUserForOrgRequest struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

/* Admin Only Route */
// CreateUserForOrg handles POST /api/user
// Adds a user to the caller's org as a member and emails them an invite with
// the login URL. A user who is already a live member gets 409; a disabled
// member is reactivated. If the invite cannot be sent the add is undone (502),
// so the admin can retry. The email is sent after the transaction commits: a
// transaction holds the database write lock, and a slow mail call inside it
// would block every other writer.
// Request body: {email, name}
func CreateUserForOrg(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	db := database.DB

	var body createUserForOrgRequest
	parseErr := c.Bind().Body(&body)
	if parseErr != nil {
		log.Println("error parsing request | handlers/user.go#CreateUserForOrg", parseErr)
		return c.SendStatus(400)
	}

	email := model.NormalizeEmail(body.Email)
	name := strings.TrimSpace(body.Name)
	if email == "" || name == "" {
		log.Println("missing email or name | handlers/user.go#CreateUserForOrg")
		return c.SendStatus(400)
	}

	inviterName := ""
	if inviterId, err := uuid.Parse(fmt.Sprint(c.Locals("user_id"))); err == nil {
		inviter := model.User{}
		if db.Select("name").Where("id = ?", inviterId).First(&inviter).Error == nil {
			inviterName = inviter.Name
		}
	}

	errAlreadyMember := errors.New("user is already a member of this org")

	var newUser model.User
	/* What the transaction did, so a failed send can undo exactly that. */
	var createdUser bool
	var createdRoleId uuid.UUID
	var reactivatedRole *model.Role
	txErr := db.Transaction(func(tx *gorm.DB) error {
		/* Find Or Create User (case-insensitive on email) */
		var err error
		newUser, err = model.FindUserByEmail(tx, email)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			newUser = model.User{
				Email: email,
				Name:  name,
			}
			if createErr := tx.Create(&newUser).Error; createErr != nil {
				log.Println("error creating user | handlers/user.go#CreateUserForOrg", createErr)
				return createErr
			}
			createdUser = true
		} else if err != nil {
			log.Println("error finding user | handlers/user.go#CreateUserForOrg", err)
			return err
		}

		existingRole := model.Role{}
		roleErr := tx.Unscoped().
			Where("user_id = ? AND org_id = ?", newUser.ID, orgId).
			First(&existingRole).Error
		if roleErr != nil && !errors.Is(roleErr, gorm.ErrRecordNotFound) {
			log.Println("error finding role | handlers/user.go#CreateUserForOrg", roleErr)
			return roleErr
		}
		switch {
		case roleErr == nil && !existingRole.DeletedAt.Valid:
			return errAlreadyMember
		case roleErr == nil:
			/* Previously disabled in this org: reactivate rather than add a second role. */
			if reactivateErr := reactivateUserInOrg(tx, orgId, newUser.ID); reactivateErr != nil {
				log.Println("error reactivating user | handlers/user.go#CreateUserForOrg", reactivateErr)
				return reactivateErr
			}
			reactivatedRole = &existingRole
		default:
			newRole := model.Role{UserId: newUser.ID, OrgId: orgId}
			if createErr := tx.Create(&newRole).Error; createErr != nil {
				log.Println("error creating role | handlers/user.go#CreateUserForOrg", createErr)
				return createErr
			}
			createdRoleId = newRole.ID
		}
		return nil
	})
	switch {
	case errors.Is(txErr, errAlreadyMember):
		return c.Status(fiber.StatusConflict).SendString("A user with that email is already on this team")
	case txErr != nil:
		return txErr
	}

	/* Send the invite; a failed send undoes the add. */
	loginURL := strings.TrimRight(os.Getenv("HOST"), "/") + "/login"
	html := awsemail.InviteEmailBody(inviterName, loginURL)
	if sendErr := sendHTMLEmail(c.RequestCtx(), newUser.Email, awsemail.InviteEmailSubject, html); sendErr != nil {
		log.Println("error sending invite email | handlers/user.go#CreateUserForOrg", "user_id:", newUser.ID, "err:", sendErr)
		undoErr := db.Transaction(func(tx *gorm.DB) error {
			if createdRoleId != uuid.Nil {
				if err := tx.Unscoped().Where("id = ?", createdRoleId).Delete(&model.Role{}).Error; err != nil {
					return err
				}
			}
			if reactivatedRole != nil {
				if err := tx.Unscoped().Model(&model.Role{}).Where("id = ?", reactivatedRole.ID).
					Update("deleted_at", reactivatedRole.DeletedAt).Error; err != nil {
					return err
				}
			}
			if createdUser {
				// Not if someone else has attached to the user since the add
				// committed (another org inviting the same address).
				return tx.Unscoped().
					Where("id = ?", newUser.ID).
					Where("NOT EXISTS (SELECT 1 FROM roles WHERE roles.user_id = users.id)").
					Where("NOT EXISTS (SELECT 1 FROM auth_identities WHERE auth_identities.user_id = users.id)").
					Delete(&model.User{}).Error
			}
			return nil
		})
		if undoErr != nil {
			log.Println("error undoing user add after failed invite | handlers/user.go#CreateUserForOrg", "user_id:", newUser.ID, "err:", undoErr)
			return c.Status(fiber.StatusInternalServerError).SendString("Could not send the invite email, and the user could not be removed again. Disable the user, then try again.")
		}
		model.ClearLiveRoleCache(orgId, newUser.ID)
		return c.Status(fiber.StatusBadGateway).SendString("Could not send the invite email. The user was not added; please try again.")
	}

	return c.JSON(newUser)
}
