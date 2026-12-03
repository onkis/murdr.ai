package handlers

import (
	"encoding/json"
	"errors"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// errOrgCredentialsInput marks an error whose message is safe and useful to
// show to the admin as a 400.
type errOrgCredentialsInput struct{ error }

// orgIdForCredentials returns the org in the path when it is the session's
// org. The routes also require an admin (middleware.RequiresUserIsAdmin).
func orgIdForCredentials(ctx fiber.Ctx) (uuid.UUID, error) {
	orgId, err := uuid.Parse(ctx.Params("id"))
	if err != nil {
		return uuid.Nil, ctx.Status(fiber.StatusBadRequest).SendString("org id is invalid")
	}
	if orgId != middleware.GetOrgIdFromSessionAsUUID(ctx) {
		return uuid.Nil, ctx.SendStatus(fiber.StatusUnauthorized)
	}
	return orgId, nil
}

// changeOrgProviderCredentials applies change to the org's credentials and
// responds with the new view. The row is locked for the read and the write,
// so saving the AWS keys and the OpenAI key at the same time loses neither.
func changeOrgProviderCredentials(ctx fiber.Ctx, change func(*model.OrgProviderCredentials) error) error {
	orgId, err := orgIdForCredentials(ctx)
	if orgId == uuid.Nil {
		return err
	}

	var creds model.OrgProviderCredentials
	txErr := database.DB.Transaction(func(tx *gorm.DB) error {
		org := model.Org{}
		if err := tx.
			Select("provider_credentials").Where("id = ?", orgId).First(&org).Error; err != nil {
			return err
		}
		creds = org.ProviderCredentials
		if err := change(&creds); err != nil {
			return errOrgCredentialsInput{err}
		}
		return model.SaveOrgProviderCredentials(tx, orgId, creds)
	})
	var inputErr errOrgCredentialsInput
	if errors.As(txErr, &inputErr) {
		return ctx.Status(fiber.StatusBadRequest).SendString(inputErr.Error())
	}
	if txErr != nil {
		return txErr
	}
	return ctx.JSON(creds.View())
}

// GetOrgProviderCredentials handles GET /api/org/:id/provider-credentials
// Says which provider keys the org has set (requires org admin). The
// response has last-4 hints and never a key.
func GetOrgProviderCredentials(ctx fiber.Ctx) error {
	orgId, err := orgIdForCredentials(ctx)
	if orgId == uuid.Nil {
		return err
	}
	creds, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	if err != nil {
		return err
	}
	return ctx.JSON(creds.View())
}

// SetOrgAWSCredentials handles PUT /api/org/:id/provider-credentials/aws
// Saves the AWS key pair the org's agents use for Bedrock (requires org admin)
// Request body: access_key_id, secret_access_key
func SetOrgAWSCredentials(ctx fiber.Ctx) error {
	body := struct {
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}{}
	if err := json.Unmarshal(ctx.Body(), &body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("request body is invalid")
	}
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		return c.SetAWS(body.AccessKeyID, body.SecretAccessKey)
	})
}

// DeleteOrgAWSCredentials handles DELETE /api/org/:id/provider-credentials/aws
// Removes the org's AWS key pair (requires org admin)
func DeleteOrgAWSCredentials(ctx fiber.Ctx) error {
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		c.ClearAWS()
		return nil
	})
}

// setOrgAPIKey reads {api_key} from the body and saves it with set.
func setOrgAPIKey(ctx fiber.Ctx, set func(c *model.OrgProviderCredentials, apiKey string) error) error {
	body := struct {
		APIKey string `json:"api_key"`
	}{}
	if err := json.Unmarshal(ctx.Body(), &body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("request body is invalid")
	}
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		return set(c, body.APIKey)
	})
}

// SetOrgOpenAIKey handles PUT /api/org/:id/provider-credentials/openai
// Saves the OpenAI API key the org's agents use (requires org admin)
// Request body: api_key
func SetOrgOpenAIKey(ctx fiber.Ctx) error {
	return setOrgAPIKey(ctx, (*model.OrgProviderCredentials).SetOpenAI)
}

// SetOrgOpenRouterKey handles PUT /api/org/:id/provider-credentials/openrouter
// Saves the OpenRouter API key the org's agents use (requires org admin)
// Request body: api_key
func SetOrgOpenRouterKey(ctx fiber.Ctx) error {
	return setOrgAPIKey(ctx, (*model.OrgProviderCredentials).SetOpenRouter)
}

// DeleteOrgOpenRouterKey handles DELETE /api/org/:id/provider-credentials/openrouter
// Removes the org's OpenRouter API key (requires org admin)
func DeleteOrgOpenRouterKey(ctx fiber.Ctx) error {
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		c.ClearOpenRouter()
		return nil
	})
}

// DeleteOrgOpenAIKey handles DELETE /api/org/:id/provider-credentials/openai
// Removes the org's OpenAI API key (requires org admin)
func DeleteOrgOpenAIKey(ctx fiber.Ctx) error {
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		c.ClearOpenAI()
		return nil
	})
}

// SetOrgScrapingBeeKey handles PUT /api/org/:id/provider-credentials/scrapingbee
// Saves the ScrapingBee API key the org's agents use for web search (requires org admin)
// Request body: api_key
func SetOrgScrapingBeeKey(ctx fiber.Ctx) error {
	return setOrgAPIKey(ctx, (*model.OrgProviderCredentials).SetScrapingBee)
}

// DeleteOrgScrapingBeeKey handles DELETE /api/org/:id/provider-credentials/scrapingbee
// Removes the org's ScrapingBee API key (requires org admin)
func DeleteOrgScrapingBeeKey(ctx fiber.Ctx) error {
	return changeOrgProviderCredentials(ctx, func(c *model.OrgProviderCredentials) error {
		c.ClearScrapingBee()
		return nil
	})
}
