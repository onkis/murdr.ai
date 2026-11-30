package model

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const instanceIDKey = "instance:id"

// InstanceID returns the id of this tiga-bot instance: a random value created
// once and kept in kv_stores with no expiry. Sandboxes are labelled with it,
// so two installs sharing one Docker engine leave each other's sandboxes
// alone, and an install keeps its sandboxes when its data directory moves.
func InstanceID(db *gorm.DB) (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("instance id: %w", err)
	}
	// Insert-if-absent, then read: whoever inserts first wins, also when two
	// processes (server and admin CLI) start at once.
	candidate := KVStore{Key: instanceIDKey, Value: hex.EncodeToString(buf)}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
		return "", fmt.Errorf("instance id: %w", err)
	}
	var rec KVStore
	if err := db.First(&rec, "key = ?", instanceIDKey).Error; err != nil {
		return "", fmt.Errorf("instance id: %w", err)
	}
	return rec.Value, nil
}
