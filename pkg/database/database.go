package database

import (
	"gorm.io/gorm"
)

// DB gorm connector
// TODO: do we need to do anything with connection pooling with this guy?
// something we should probably research soon....
var DB *gorm.DB
