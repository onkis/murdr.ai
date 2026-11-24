package database

import (
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// DB gorm connector
// TODO: do we need to do anything with connection pooling with this guy?
// something we should probably research soon....
var DB *gorm.DB

var REDIS *redis.Client
