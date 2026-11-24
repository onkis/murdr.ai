package awsemail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"log"
	"net/mail"
	"os"
	"strings"
	"text/template"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/aws/smithy-go"
)

// LogEmailsFlag reports whether LOG_EMAILS=true: print every email (and login
// code) to the server log instead of sending it through SES.
func LogEmailsFlag() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("LOG_EMAILS")), "true")
}

// LogEmailsInsteadOfSending reports whether email goes to the server log
// rather than SES. That is the case when LOG_EMAILS=true (works with
// RUN_ENV=PRODUCTION, which the compose containers use), or when RUN_ENV is not
// PRODUCTION and SEND_EMAILS_IN_DEV is not "true".
func LogEmailsInsteadOfSending() bool {
	if LogEmailsFlag() {
		return true
	}
	sendInDev := strings.EqualFold(strings.TrimSpace(os.Getenv("SEND_EMAILS_IN_DEV")), "true")
	return os.Getenv("RUN_ENV") != "PRODUCTION" && !sendInDev
}

func SendHTMLEmail(ctx context.Context, Recipient, Subject, html string) error {
	recipient := strings.TrimSpace(Recipient)
	if _, err := mail.ParseAddress(recipient); err != nil {
		return fmt.Errorf("invalid email recipient %q: %w", recipient, err)
	}
	if LogEmailsInsteadOfSending() {
		log.Println("Logging Rather than sending Email to: ", recipient)
		log.Println("Subject: ", Subject)
		log.Println("HTML Body: ", html)
		return nil
	}
	sender := strings.TrimSpace(os.Getenv("EMAIL_SENDER"))
	if sender == "" {
		return errors.New("EMAIL_SENDER is required to send email")
	}
	if _, err := mail.ParseAddress(sender); err != nil {
		return fmt.Errorf("invalid EMAIL_SENDER %q: %w", sender, err)
	}

	loadOptions := []func(*config.LoadOptions) error{config.WithRegion("us-east-1")}
	if os.Getenv("RUN_ENV") != "PRODUCTION" {
		loadOptions = append(loadOptions, config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				os.Getenv("AWS_ACCESS_KEY_ID"),
				os.Getenv("AWS_SECRET_ACCESS_KEY"),
				"",
			),
		))
	}
	cfg, cfgErr := config.LoadDefaultConfig(ctx, loadOptions...)

	if cfgErr != nil {
		return fmt.Errorf("failed to load email configuration: %w", cfgErr)
	}

	CharSet := "UTF-8"
	// Create an SES session.
	svc := ses.NewFromConfig(cfg)

	// Assemble the email.
	input := &ses.SendEmailInput{
		Destination: &types.Destination{
			CcAddresses: []string{},
			ToAddresses: []string{
				recipient,
			},
		},
		Message: &types.Message{
			Body: &types.Body{
				Html: &types.Content{
					Charset: aws.String(CharSet),
					Data:    aws.String(html),
				},
			},
			Subject: &types.Content{
				Charset: aws.String(CharSet),
				Data:    aws.String(Subject),
			},
		},
		Source: aws.String(sender),
	}

	// Attempt to send the email.
	result, err := svc.SendEmail(ctx, input)

	// Display error messages if they occur.
	if err != nil {
		// smithy is an open source library maintained by AWS to help with error handling
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) {
			switch apiErr.ErrorCode() {
			case "MessageRejected":
				log.Println("MessageRejected:", apiErr.Error())
			case "MailFromDomainNotVerifiedException":
				log.Println("MailFromDomainNotVerifiedException:", apiErr.Error())
			case "ConfigurationSetDoesNotExistException":
				log.Println("ConfigurationSetDoesNotExistException:", apiErr.Error())
			default:
				log.Println(apiErr.Error())
			}
		} else {
			log.Println(err.Error())
		}
		return err
	}

	log.Println("Email Sent to address: " + recipient)
	log.Println(result)
	return nil
}

// Email subjects.
const (
	LoginEmailSubject  = "tiga-bot login code"
	InviteEmailSubject = "You're invited to tiga-bot"
)

func LoginEmailBody(loginCode string) (string, error) {
	tmpl, templateErr := template.New("LoginEmailBody").Parse(LOGIN_EMAIL)

	if templateErr != nil {
		return "", templateErr
	}

	buf := &bytes.Buffer{}
	//run the template...
	tempExecErr := tmpl.Execute(buf, map[string]any{
		"code": loginCode,
	})

	if tempExecErr != nil {
		return "", tempExecErr
	}
	return buf.String(), nil
}

const LOGIN_EMAIL = `
<html>

<head>
</head>

<body>
	<table width="100%" border="0" cellspacing="0" cellpadding="0" role="presentation">
		<tr>
			<td align="center">
				<div style="width: 600px; padding: 24px; background: white; font-family: sans-serif; color: #101828;">
					<div style="text-align: center; font-size: 20px; font-weight: 700; margin-bottom: 36px">tiga-bot</div>
					<div style="text-align: center; font-size: 24px; font-weight: 600; line-height: 36px">Your tiga-bot login code:</div>
					<div id="login-code" style="text-align: center; font-size: 24px; font-weight: 400; line-height: 36px">{{.code}}</div>
					<div style="padding-top: 24px; text-align: center; color: #667085; font-size: 15px; line-height: 24px">It is valid for 5 minutes</div>
				</div>
			</td>
		</tr>
	</table>

</body>

</html>
`

// InviteEmailBody is the HTML of the email sent when an admin adds a user.
// inviterName is user-supplied, so the template escapes it.
func InviteEmailBody(inviterName, loginURL string) string {
	inviter := strings.TrimSpace(inviterName)
	if inviter == "" {
		inviter = "Your team admin"
	}
	buf := &bytes.Buffer{}
	if err := inviteEmailTemplate.Execute(buf, map[string]string{
		"inviter":  inviter,
		"loginURL": loginURL,
	}); err != nil {
		// Only a write to bytes.Buffer can fail here, and it does not.
		log.Println("invite email template error | awsemail.go#InviteEmailBody", err)
	}
	return buf.String()
}

var inviteEmailTemplate = htmltemplate.Must(htmltemplate.New("InviteEmailBody").Parse(INVITE_EMAIL))

const INVITE_EMAIL = `
<html>

<head>
</head>

<body>
	<table width="100%" border="0" cellspacing="0" cellpadding="0" role="presentation">
		<tr>
			<td align="center">
				<div style="width: 600px; padding: 24px; background: white; font-family: sans-serif; color: #101828;">
					<div style="text-align: center; font-size: 24px; font-weight: 600; line-height: 36px; margin-bottom: 24px">You're invited to tiga-bot</div>
					<div style="text-align: center; font-size: 16px; line-height: 24px; margin-bottom: 24px">{{.inviter}} added you to their tiga-bot team. Sign in with this email address; we'll send you a one-time login code.</div>
					<div style="text-align: center; margin-bottom: 24px">
						<a href="{{.loginURL}}" style="display: inline-block; padding: 12px 24px; border-radius: 8px; background: #2563eb; color: white; font-weight: 600; text-decoration: none">Sign in</a>
					</div>
					<div style="text-align: center; color: #667085; font-size: 14px; line-height: 20px">Or open {{.loginURL}}</div>
				</div>
			</td>
		</tr>
	</table>

</body>

</html>
`
