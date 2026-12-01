// Package mailer sends tiga-bot's email (login codes, invites, scheduled-task
// notifications) through Resend, or prints it to the server log.
package mailer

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

	"github.com/resend/resend-go/v4"
)

// newResendClient builds the Resend client; tests replace it to point the
// client at a local server.
var newResendClient = resend.NewClient

// LogEmailsFlag reports whether LOG_EMAILS=true: print every email (and login
// code) to the server log instead of sending it through Resend.
func LogEmailsFlag() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("LOG_EMAILS")), "true")
}

// LogEmailsInsteadOfSending reports whether email goes to the server log
// rather than Resend. That is the case when LOG_EMAILS=true (works with
// RUN_ENV=PRODUCTION, which the compose containers use), or when RUN_ENV is not
// PRODUCTION and SEND_EMAILS_IN_DEV is not "true".
func LogEmailsInsteadOfSending() bool {
	if LogEmailsFlag() {
		return true
	}
	sendInDev := strings.EqualFold(strings.TrimSpace(os.Getenv("SEND_EMAILS_IN_DEV")), "true")
	return os.Getenv("RUN_ENV") != "PRODUCTION" && !sendInDev
}

// logEmail prints an email to the server log in place of sending it.
func logEmail(recipient, subject, html string) {
	log.Println("Logging Rather than sending Email to: ", recipient)
	log.Println("Subject: ", subject)
	log.Println("HTML Body: ", html)
}

// SendHTMLEmail sends an HTML email from EMAIL_SENDER through Resend.
//
// The email is printed to the server log instead when
// LogEmailsInsteadOfSending is true or RESEND_API_KEY is not set (both return
// nil), and also when the send fails (the error is still returned), so a login
// code can always be read from the log.
func SendHTMLEmail(ctx context.Context, Recipient, Subject, html string) error {
	recipient := strings.TrimSpace(Recipient)
	if _, err := mail.ParseAddress(recipient); err != nil {
		return fmt.Errorf("invalid email recipient %q: %w", recipient, err)
	}
	if LogEmailsInsteadOfSending() {
		logEmail(recipient, Subject, html)
		return nil
	}
	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if apiKey == "" {
		log.Println("RESEND_API_KEY is not set: email is logged, not sent | mailer.go#SendHTMLEmail")
		logEmail(recipient, Subject, html)
		return nil
	}
	sender := strings.TrimSpace(os.Getenv("EMAIL_SENDER"))
	if sender == "" {
		return errors.New("EMAIL_SENDER is required to send email")
	}
	if _, err := mail.ParseAddress(sender); err != nil {
		return fmt.Errorf("invalid EMAIL_SENDER %q: %w", sender, err)
	}

	sent, err := newResendClient(apiKey).Emails.SendWithContext(ctx, &resend.SendEmailRequest{
		From:    sender,
		To:      []string{recipient},
		Subject: Subject,
		Html:    html,
	})
	if err != nil {
		log.Println("failed to send email through Resend | mailer.go#SendHTMLEmail", "recipient:", recipient, "err:", err)
		logEmail(recipient, Subject, html)
		return fmt.Errorf("resend send failed: %w", err)
	}

	log.Println("Email sent to address:", recipient, "resend id:", sent.Id)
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
		log.Println("invite email template error | mailer.go#InviteEmailBody", err)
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
