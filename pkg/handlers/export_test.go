package handlers

import "context"

// SetAfterRoleLoadForUpdate installs a hook that runs between a permission
// handler's read of the role and its write. It returns a restore func.
func SetAfterRoleLoadForUpdate(f func()) (restore func()) {
	prev := afterRoleLoadForUpdate
	afterRoleLoadForUpdate = f
	return func() { afterRoleLoadForUpdate = prev }
}

// SetSendHTMLEmail replaces the SES send used for login codes and invites.
// It returns a restore func.
func SetSendHTMLEmail(f func(ctx context.Context, to, subject, html string) error) (restore func()) {
	prev := sendHTMLEmail
	sendHTMLEmail = f
	return func() { sendHTMLEmail = prev }
}

// FinishSandboxSetup exposes finishSandboxSetup to the tests.
var FinishSandboxSetup = finishSandboxSetup
