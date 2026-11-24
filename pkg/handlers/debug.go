package handlers

import (
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"time"

	"github.com/gofiber/fiber/v3"
)

type DebugTimeResponse struct {
	UTCTimestamp               string `json:"utc_time"`
	UTCTimeReadable            string `json:"utc_time_readable"`
	UserTimeZone               string `json:"user_time_zone"`
	UserLocalTimestamp         string `json:"user_local_time"`
	UserLocalTimestampReadable string `json:"user_local_time_readable"`
}

func GetUTCTime(c fiber.Ctx) error {
	userId := middleware.GetUserIdFromSessionAsUUID(c)

	user := model.User{}
	err := database.DB.
		First(&user, "id = ?", userId).Error
	if err != nil {
		return err
	}

	// Load the user's timezone
	loc, err := time.LoadLocation(user.Timezone)
	if err != nil {
		return c.Status(400).SendString("user timezone is invalid")
	}

	var res = DebugTimeResponse{
		UTCTimestamp:               time.Now().UTC().Format(time.RFC3339),
		UTCTimeReadable:            time.Now().UTC().Format("2006-01-02 03:04 PM"),
		UserTimeZone:               user.Timezone,
		UserLocalTimestamp:         time.Now().In(loc).Format(time.RFC3339),
		UserLocalTimestampReadable: time.Now().In(loc).Format("2006-01-02 03:04 PM"),
	}

	return c.JSON(res)
}

func DebugHeaders(c fiber.Ctx) error {
	headers := make(map[string]string)
	c.Request().Header.VisitAll(func(key, value []byte) {
		headers[string(key)] = string(value)
	})
	return c.JSON(headers)
}

func HealthCheck(ctx fiber.Ctx) error {
	return ctx.SendStatus(200)
}
