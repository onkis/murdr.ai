package model_test

import (
	"path/filepath"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstanceIDIsStableAndPerDatabase(t *testing.T) {
	first, err := model.InstanceID(database.DB)
	require.NoError(t, err)
	assert.Regexp(t, `^[0-9a-f]{12}$`, first)

	again, err := model.InstanceID(database.DB)
	require.NoError(t, err)
	assert.Equal(t, first, again, "the id is created once and then read back")

	other, err := database.OpenSQLite(filepath.Join(t.TempDir(), "other.db"))
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := other.DB(); err == nil {
			sqlDB.Close()
		}
	})
	require.NoError(t, other.AutoMigrate(&model.KVStore{}))
	otherID, err := model.InstanceID(other)
	require.NoError(t, err)
	assert.NotEqual(t, first, otherID, "another database is another instance")
}

// The id must survive the sweep that deletes expired kv rows.
func TestInstanceIDHasNoExpiry(t *testing.T) {
	_, err := model.InstanceID(database.DB)
	require.NoError(t, err)
	var rec model.KVStore
	require.NoError(t, database.DB.First(&rec, "key = ?", "instance:id").Error)
	assert.Nil(t, rec.ExpireAt)
}
