package database

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func ConnectDB() {
	var err error // define error here to prevent overshadowing the global DB

	env := os.Getenv("PG_CONN")

	if env == "" {
		// env = "postgresql://postgres:" + os.Getenv("POSTGRES_PASSWORD") + "@" + os.Getenv("POSTGRES_HOST") +
		// 	":" + os.Getenv("POSTGES_PORT") + "/" + os.Getenv("POSTGRES_DB")

		env = "host=" + os.Getenv("POSTGRES_HOST") +
			" user=" + os.Getenv("POSTGRES_USER") + " password=" + os.Getenv("POSTGRES_PASSWORD") +
			" dbname=" + os.Getenv("POSTGRES_DB") +
			" port=" + os.Getenv("POSTGRES_PORT")
		//TODO determine if we should use this in prod and the performance overhead
		//" sslmode=require"
	}

	var parameterizedQueries = true
	if os.Getenv("RUN_ENV") == "DEV" {
		parameterizedQueries = false
	}

	lgCfg := logger.Config{
		SlowThreshold:             time.Second,          // Slow SQL threshold
		LogLevel:                  logger.Warn,          // Log level
		IgnoreRecordNotFoundError: true,                 // Ignore ErrRecordNotFound error for logger
		ParameterizedQueries:      parameterizedQueries, // Don't include params in the SQL log
		Colorful:                  true,                 // Disable color
	}

	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		lgCfg.LogLevel = logger.Error
	}

	dbLogger := logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags), // io writer
		lgCfg,
	)

	DB, err = gorm.Open(postgres.Open(env), &gorm.Config{
		Logger: dbLogger,
	}) //TODO pass better options
	if err != nil {
		log.Fatal("issue with postgres db conn", err)
	}

	sqlDB, err := DB.DB()

	if err != nil {
		log.Fatalln("problem getting connection pool", err)
	}

	//https://www.alexedwards.net/blog/configuring-sqldb
	sqlDB.SetMaxIdleConns(25)

	max, convErr := strconv.Atoi(os.Getenv("PG_MAX_CONN"))
	if convErr != nil {
		max = 100
	}
	sqlDB.SetMaxOpenConns(max) // prod is 100 and stage is 25

	sqlDB.SetConnMaxLifetime(5 * time.Minute)

	redisClient, redisErr := ConnectToRedis(os.Getenv("REDIS"))
	if redisErr != nil {
		log.Fatal("issue with redis db conn", redisErr)
	}

	REDIS = redisClient
}

type ConnectResult struct {
	PostgresClient *gorm.DB
	RedisClient    *redis.Client
}

func ConnectToTestDB() (ConnectResult, error) {
	env := os.Getenv("PG_TEST_CONN")
	testRedisEnv := os.Getenv("REDIS_TEST_CONN")

	db, err := ConnectToDB(env)
	if err != nil {
		return ConnectResult{}, fmt.Errorf("issue with postgres db conn | %w", err)
	}

	DB = db

	redisClient, redisErr := ConnectToRedis(testRedisEnv)
	if redisErr != nil {
		return ConnectResult{}, fmt.Errorf("issue with redis conn | %w", redisErr)
	}

	REDIS = redisClient

	return ConnectResult{PostgresClient: DB, RedisClient: REDIS}, nil
}

func ConnectToDB(env string) (*gorm.DB, error) {
	var err error // define error here to prevent overshadowing the global DB

	lgCfg := logger.Config{
		SlowThreshold:             time.Second, // Slow SQL threshold
		LogLevel:                  logger.Warn, // Log level
		IgnoreRecordNotFoundError: true,        // Ignore ErrRecordNotFound error for logger
		ParameterizedQueries:      false,       // Don't include params in the SQL log
		Colorful:                  true,        // Disable color
	}

	dbLogger := logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags), // io writer
		lgCfg,
	)

	databaseConnection, err := gorm.Open(postgres.Open(env), &gorm.Config{
		Logger: dbLogger,
	})
	if err != nil {
		return nil, fmt.Errorf("issue with postgres db conn | %w", err)
	}

	sqlDB, err := databaseConnection.DB()
	if err != nil {
		return nil, fmt.Errorf("problem getting connection pool | %w", err)
	}

	//https://www.alexedwards.net/blog/configuring-sqldb
	sqlDB.SetMaxIdleConns(25)

	max, convErr := strconv.Atoi(os.Getenv("PG_MAX_CONN"))
	if convErr != nil {
		max = 100
	}

	sqlDB.SetMaxOpenConns(max) // prod is 100 and stage is 25
	sqlDB.SetConnMaxLifetime(5 * time.Minute)

	return databaseConnection, nil
}

func ConnectToRedis(redisConnection string) (*redis.Client, error) {
	opt, redisErr := redis.ParseURL(redisConnection)
	if redisErr != nil {
		return nil, fmt.Errorf("failed to connect to redis | %w", redisErr)
	}

	return redis.NewClient(opt), nil
}
