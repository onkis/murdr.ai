package database

import (
	"log"
)

// ConnectDB opens the database file (see DataFile) and sets DB. It exits the
// process on failure.
func ConnectDB() {
	path, err := DataFile()
	if err != nil {
		log.Fatalln("problem locating the database file:", err)
	}
	db, err := OpenSQLite(path)
	if err != nil {
		log.Fatalln("problem opening the database:", err)
	}
	DB = db
}

// Close closes the connection pool, which also checkpoints the WAL file.
func Close() error {
	if DB == nil {
		return nil
	}
	sqlDB, err := DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
