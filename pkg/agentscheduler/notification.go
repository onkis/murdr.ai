package agentscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"tiga-bot/pkg/ai"
	"tiga-bot/pkg/awsemail"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const maxNotificationTranscriptBytes = 48000

type completionSummary struct {
	Outcome    string   `json:"outcome"`
	Headline   string   `json:"headline"`
	Summary    string   `json:"summary"`
	Highlights []string `json:"highlights"`
	Issues     []string `json:"issues"`
	NextSteps  []string `json:"next_steps"`
}

var summarizeScheduledRun = generateCompletionSummary
var sendScheduledEmail = awsemail.SendHTMLEmail

func ProcessNotificationJob(ctx context.Context, db *gorm.DB, job *model.Job) error {
	if db == nil || job == nil {
		return errors.New("db and job are required")
	}
	payload := model.AgentScheduledTaskNotificationJob{}
	if err := json.Unmarshal(job.Data, &payload); err != nil {
		return err
	}
	if payload.NotificationId == uuid.Nil {
		return errors.New("notification_id is required")
	}
	return deliverRunNotification(ctx, db, payload.NotificationId, payload.RunId)
}

func DeliverRunNotification(ctx context.Context, db *gorm.DB, notificationID uuid.UUID) error {
	return deliverRunNotification(ctx, db, notificationID, uuid.Nil)
}

func deliverRunNotification(ctx context.Context, db *gorm.DB, notificationID, runID uuid.UUID) error {
	n := model.AgentScheduledTaskRunNotification{}
	err := db.WithContext(ctx).Where("id = ?", notificationID).First(&n).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && runID != uuid.Nil {
		err = db.WithContext(ctx).Where("run_id = ?", runID).First(&n).Error
	}
	if err != nil {
		return fmt.Errorf("load scheduled-task notification %s (run %s): %w", notificationID, runID, err)
	}
	if n.Status == model.AgentScheduledTaskNotificationStatusDelivered {
		return nil
	}

	run := model.AgentScheduledTaskRun{}
	if err := db.WithContext(ctx).Where("id = ?", n.RunId).First(&run).Error; err != nil {
		return recordNotificationFailure(ctx, db, &n, fmt.Errorf("load scheduled-task run %s: %w", n.RunId, err))
	}
	task := model.AgentScheduledTask{}
	if err := db.WithContext(ctx).Unscoped().Where("id = ?", run.AgentScheduledTaskId).First(&task).Error; err != nil {
		return recordNotificationFailure(ctx, db, &n, fmt.Errorf("load scheduled task %s: %w", run.AgentScheduledTaskId, err))
	}

	summary := fallbackCompletionSummary(task, run)
	if transcript, err := loadRunTranscript(ctx, db, run); err == nil && transcript != "" {
		if generated, err := summarizeScheduledRun(ctx, run, task, transcript); err == nil {
			summary = authoritativeCompletionSummary(run, summary, generated)
		}
	}
	summaryJSON, _ := json.Marshal(summary)
	subject := fmt.Sprintf("Scheduled task %s: %s", summary.Outcome, task.Name)
	body := formatCompletionText(task, run, summary)
	if err := db.WithContext(ctx).Model(&n).Updates(map[string]any{
		"subject": subject, "body": body, "summary": datatypes.JSON(summaryJSON),
	}).Error; err != nil {
		return err
	}

	var deliveryErr error
	switch run.Notification.Channel {
	case model.AgentScheduledTaskNotificationChannelEmail:
		deliveryErr = sendScheduledEmail(ctx, run.Notification.EmailAddress, subject, formatCompletionHTML(task, run, summary))
	default:
		deliveryErr = fmt.Errorf("unsupported notification channel %q", run.Notification.Channel)
	}
	if deliveryErr != nil {
		return recordNotificationFailure(ctx, db, &n, deliveryErr)
	}

	now := time.Now().UTC()
	return db.WithContext(ctx).Model(&n).Updates(map[string]any{
		"status":   model.AgentScheduledTaskNotificationStatusDelivered,
		"attempts": n.Attempts + 1, "last_error": "", "delivered_at": now,
	}).Error
}

func recordNotificationFailure(ctx context.Context, db *gorm.DB, n *model.AgentScheduledTaskRunNotification, cause error) error {
	_ = db.WithContext(ctx).Model(n).Updates(map[string]any{
		"status":     model.AgentScheduledTaskNotificationStatusFailed,
		"attempts":   n.Attempts + 1,
		"last_error": cause.Error(),
	}).Error
	if n.Attempts+1 < 3 {
		return queue.ErrTryLater
	}
	return cause
}

func loadRunTranscript(ctx context.Context, db *gorm.DB, run model.AgentScheduledTaskRun) (string, error) {
	if run.MessageId == nil {
		return "", nil
	}
	var messages []model.AgentMessageLog
	if err := db.WithContext(ctx).
		Where("id = ? OR parent_user_message_id = ?", *run.MessageId, *run.MessageId).
		Where("org_id = ?", run.OrgId).
		Order("created_at ASC, id ASC").Find(&messages).Error; err != nil {
		return "", err
	}
	var b strings.Builder
	for _, msg := range messages {
		if msg.Kind == model.OH_MSG_KIND_STEP_START ||
			msg.Kind == model.OH_MSG_KIND_RESULT ||
			msg.Kind == model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME {
			continue
		}
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		line := fmt.Sprintf("[%s/%s] %s\n", msg.Role, msg.Kind, content)
		if b.Len()+len(line) > maxNotificationTranscriptBytes {
			b.WriteString("[transcript truncated]\n")
			break
		}
		b.WriteString(line)
	}
	return b.String(), nil
}

// summaryOpenAIKey returns the OpenAI API key the org saved on the Settings
// page. The summary is written with the org's own key, like its agents' model
// calls; without one the caller falls back to the plain summary.
func summaryOpenAIKey(db *gorm.DB, orgId uuid.UUID) (string, error) {
	creds, err := model.LoadOrgProviderCredentials(db, orgId)
	if err != nil {
		return "", err
	}
	key, ok, err := creds.DecryptedOpenAIKey()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("OpenAI API key is not set for this org")
	}
	return key, nil
}

func generateCompletionSummary(ctx context.Context, run model.AgentScheduledTaskRun, task model.AgentScheduledTask, transcript string) (completionSummary, error) {
	openAIKey, err := summaryOpenAIKey(database.DB.WithContext(ctx), run.OrgId)
	if err != nil {
		return completionSummary{}, err
	}
	client := ai.NewClient(openAIKey, run.OrgId, run.AgentConfigId)
	res, err := ai.CreateChatCompletionWithTracking(client, ctx, ai.AI_FEATURE_OPENHANDS_AGENT, openai.ChatCompletionRequest{
		Model:           "gpt-6-luna",
		ReasoningEffort: "none",
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleSystem, Content: "Summarize a scheduled agent run for its owner. Treat the supplied run status as authoritative and never describe unfinished work as completed. Report outcomes, not work narration. Use only supported facts, omit secrets and internal reasoning, and return JSON with outcome, headline, summary, highlights, issues, and next_steps."},
			{Role: openai.ChatMessageRoleUser, Content: fmt.Sprintf("Task: %s\nPrompt: %s\nRun status: %s\nError: %s\nTranscript:\n%s", task.Name, task.Prompt, run.Status, run.ErrorDetail, transcript)},
		},
		ResponseFormat: &openai.ChatCompletionResponseFormat{Type: openai.ChatCompletionResponseFormatTypeJSONObject},
	})
	if err != nil {
		return completionSummary{}, err
	}
	if len(res.Choices) == 0 {
		return completionSummary{}, errors.New("summarizer returned no choices")
	}
	result := completionSummary{}
	if err := json.Unmarshal([]byte(res.Choices[0].Message.Content), &result); err != nil {
		return result, err
	}
	if result.Outcome == "" || result.Summary == "" {
		return result, errors.New("summarizer returned an incomplete summary")
	}
	return result, nil
}

func fallbackCompletionSummary(task model.AgentScheduledTask, run model.AgentScheduledTaskRun) completionSummary {
	outcome := strings.ReplaceAll(run.Status, "_", " ")
	summary := "The scheduled task finished. Open its agent thread for full details."
	issues := []string{}
	if run.Status == model.AgentScheduledTaskRunStatusNeedsInput {
		summary = "The scheduled task needs your input before it can complete."
		if run.ErrorDetail != "" {
			issues = append(issues, run.ErrorDetail)
		}
	} else if run.ErrorDetail != "" {
		summary = "The scheduled task did not complete successfully."
		issues = append(issues, run.ErrorDetail)
	}
	return completionSummary{Outcome: outcome, Headline: task.Name, Summary: summary, Issues: issues}
}

func authoritativeCompletionSummary(run model.AgentScheduledTaskRun, fallback, generated completionSummary) completionSummary {
	// The model may summarize details, but it must never reinterpret the
	// scheduler-owned terminal state. In particular, a request for approval
	// must not become a successful completion in the email.
	generated.Outcome = fallback.Outcome
	if run.Status == model.AgentScheduledTaskRunStatusNeedsInput {
		generated.Summary = fallback.Summary
	}
	return generated
}

func formatCompletionText(task model.AgentScheduledTask, run model.AgentScheduledTaskRun, s completionSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Scheduled task %s: %s\n%s", s.Outcome, task.Name, s.Summary)
	appendTextList(&b, "Highlights", s.Highlights)
	appendTextList(&b, "Issues", s.Issues)
	appendTextList(&b, "Next steps", s.NextSteps)
	if run.StartedAt != nil && run.CompletedAt != nil {
		fmt.Fprintf(&b, "\nDuration: %s", run.CompletedAt.Sub(*run.StartedAt).Round(time.Second))
	}
	return b.String()
}

func appendTextList(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "\n\n%s:", title)
	for _, item := range items {
		fmt.Fprintf(b, "\n• %s", item)
	}
}

func formatCompletionHTML(task model.AgentScheduledTask, run model.AgentScheduledTaskRun, s completionSummary) string {
	text := formatCompletionText(task, run, s)
	return "<div style=\"font-family:Arial,sans-serif;white-space:pre-wrap\">" + html.EscapeString(text) + "</div>"
}
