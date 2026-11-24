package setup_test

import (
	"errors"
	"os"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/setup"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) {
	testhelper.InitializeTestDatabase()
	os.Exit(m.Run())
}

// emptyInstance returns a transaction in which no org exists, rolled back
// when the test ends, so each test sees a fresh, un-bootstrapped instance.
func emptyInstance(t *testing.T) *gorm.DB {
	t.Helper()
	tx := database.DB.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { tx.Rollback() })
	require.NoError(t, tx.Exec("DELETE FROM orgs").Error)
	return tx
}

func countOrgs(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(&model.Org{}).Count(&n).Error)
	return n
}

func TestBootstrap_CreatesAdmin(t *testing.T) {
	db := emptyInstance(t)

	user, org, err := setup.Bootstrap(db, "  Admin@X.com ", "Ada Admin", "Acme")
	require.NoError(t, err)

	assert.Equal(t, "admin@x.com", user.Email)
	assert.Equal(t, "Ada Admin", user.Name)
	assert.Equal(t, "Acme", org.Name)
	assert.EqualValues(t, 1, countOrgs(t, db))

	role := model.Role{}
	require.NoError(t, db.Where("user_id = ? AND org_id = ?", user.ID, org.ID).First(&role).Error)
	assert.True(t, role.IsAdmin, "bootstrapped role must be an org admin")
	assert.True(t, role.Permissions.IsAgentAdmin, "bootstrapped role must be an agent admin")
}

func TestBootstrap_Twice_ErrAlreadyBootstrapped(t *testing.T) {
	db := emptyInstance(t)

	_, _, err := setup.Bootstrap(db, "admin@x.com", "Ada Admin", "Acme")
	require.NoError(t, err)

	_, _, err = setup.Bootstrap(db, "other@x.com", "Other", "Other Org")
	assert.True(t, errors.Is(err, setup.ErrAlreadyBootstrapped), "got %v", err)
	assert.EqualValues(t, 1, countOrgs(t, db))
}

func TestBootstrapFromEnv_EmptyNoop(t *testing.T) {
	db := emptyInstance(t)
	t.Setenv("BOOTSTRAP_ADMIN_EMAIL", "")
	t.Setenv("BOOTSTRAP_ADMIN_NAME", "Ada Admin")
	t.Setenv("BOOTSTRAP_ORG_NAME", "Acme")

	require.NoError(t, setup.BootstrapFromEnv(db))
	assert.EqualValues(t, 0, countOrgs(t, db))
}

func TestBootstrapFromEnv_CreatesWithDefaultOrgAndIsIdempotent(t *testing.T) {
	db := emptyInstance(t)
	t.Setenv("BOOTSTRAP_ADMIN_EMAIL", "Admin@X.com")
	t.Setenv("BOOTSTRAP_ADMIN_NAME", "Ada Admin")
	t.Setenv("BOOTSTRAP_ORG_NAME", "")

	require.NoError(t, setup.BootstrapFromEnv(db))
	org := model.Org{}
	require.NoError(t, db.First(&org).Error)
	assert.Equal(t, "My Team", org.Name)

	// A restart re-runs it; an already-bootstrapped instance is not an error.
	require.NoError(t, setup.BootstrapFromEnv(db))
	assert.EqualValues(t, 1, countOrgs(t, db))
}
